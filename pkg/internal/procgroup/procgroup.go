// Package procgroup is the one implementation of "start a child process the
// SDK may have to stop, and stop the WHOLE tree": the child runs in its own
// process group (unix) or job object (Windows), and a stop kills the group
// while the SDK still holds the un-reaped leader, so a pid that was reused
// can never be hit.
//
// On unix the child is the leader of a session of its own (so also of its
// process group): it has no controlling terminal, and terminal signals do not
// reach it.
//
// The rules (round 118 ruling, kept exactly):
//
//   - A raw group kill (a pgid syscall) is only issued while the leader is
//     provably not reaped. The waiter blocks until the leader has exited
//     WITHOUT reaping it (waitid WNOWAIT on Linux, kqueue NOTE_EXIT on the
//     BSDs and macOS); the zombie leader keeps the group id reserved while the
//     group is killed and the leader is then reaped under the same lock.
//   - Where the exit cannot be awaited without reaping (a platform without
//     such a call, or a failed call) the waiter marks noRawKill BEFORE it
//     calls Wait; from then on a stop uses only the os.Process handle (no raw
//     pid or pgid kill).
//   - A group of a leader that exited and was reaped is out of reach: it is
//     not signalled.
//   - When the program ignores SIGCHLD (signal.Ignore), the kernel may reap
//     an exited child by itself, so there is no zombie to keep the id
//     reserved: no raw group kill is issued at all, only the os.Process
//     handle is used, and once the exit is seen the child counts as reaped
//     and gets no signal of any kind.
//   - No raw kill is issued for a pid of 1 or less (os.Process.Release sets
//     the pid to -1, which kill(2) would read as "every process").
//
// A daemon that called setsid (or setpgid) leaves the group by design and is
// out of reach on unix without cgroups; callers must still return promptly
// (bounded pipe grace, Cmd.WaitDelay).
package procgroup

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Test hooks: assigned only by tests (the tests of this package), so the
// fallback branch of Reap can be forced on a platform that has the non-reaping
// wait, and the kills observed.
var (
	waitUnreaped     = waitExitUnreaped
	rawKillTree      = killTree
	rawKillLeftovers = killLeftovers
	handleKill       = func(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
	sigchldIgnored   = sigchldIgnoredNow
)

// errExecContext: Run was given a command from exec.CommandContext (Cancel is
// set), whose cancel would race the reap.
var errExecContext = errors.New("procgroup: build the command with exec.Command, not exec.CommandContext; Run kills its group when ctx ends")

// Proc is one started child. Reap runs cmd.Wait exactly once.
type Proc struct {
	cmd *exec.Cmd

	reapOnce sync.Once
	done     chan struct{}
	err      error

	killedOnce sync.Once
	killed     chan struct{}

	// mu orders the raw group kill against the reap: a raw kill is only issued
	// while the child is provably not reaped, so it can never reach a reused
	// pid. Kill can wait for mu while a Wait that is flushing pipes holds it
	// (bounded by cmd.WaitDelay when the caller set one).
	mu        sync.Mutex
	reaped    bool
	noRawKill bool
	plat      platformState
	stopCtx   context.Context // set by KillOnDone
}

// Start runs Setup and cmd.Start and returns the handle. Build the command
// with exec.Command and give the ctx to KillOnDone. Do not pass a command from
// exec.CommandContext: os/exec would run its Cancel from its own goroutine,
// concurrently with the reap in Wait; the default Cancel (Process.Kill) is
// ordered against the reap by the os.Process handle alone (a pidfd on Linux;
// on darwin a done flag set only after wait4 returns, which leaves a window of
// a few instructions in which a cancel can hit the just-reaped pid). Run
// rejects such a command; the module's own callers use exec.Command.
func Start(cmd *exec.Cmd) (*Proc, error) {
	Setup(cmd)
	// os/exec names a missing working directory ("chdir <dir>: ...") only when
	// SysProcAttr is nil; with Setup's attributes it would blame the program.
	if cmd.Dir != "" {
		if _, err := os.Stat(cmd.Dir); err != nil {
			if pe, ok := err.(*fs.PathError); ok {
				pe.Op = "chdir"
			}
			return nil, err
		}
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return New(cmd), nil
}

// New wraps a command that Setup prepared and that was started.
func New(cmd *exec.Cmd) *Proc {
	p := &Proc{cmd: cmd, done: make(chan struct{}), killed: make(chan struct{})}
	// With SIGCHLD ignored the kernel may reap the child by itself: from the
	// start only the os.Process handle is used (kill-audit-2 L-3).
	p.noRawKill = sigchldIgnored()
	p.attach()
	return p
}

// Done is closed once the child is reaped.
func (p *Proc) Done() <-chan struct{} { return p.done }

// Killed is closed by the first call of Kill (whether or not it reached a
// live process).
func (p *Proc) Killed() <-chan struct{} { return p.killed }

// Reaped reports whether the child was reaped.
func (p *Proc) Reaped() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reaped
}

// Reap waits for the child exactly once and returns cmd.Wait's error. When the
// child exits by itself and leftovers is set, whatever it left in its process
// group is killed first, while the exited child is still unreaped.
func (p *Proc) Reap(leftovers bool) error { return p.ReapAfter(leftovers, nil) }

// ReapAfter is Reap, but the reap itself (not the wait for the exit) waits
// for gate to be closed: until then the exited leader stays a zombie and the
// group stays reachable by Kill. A nil gate does not wait. Where the exit
// cannot be awaited without reaping, the gate is not honoured.
func (p *Proc) ReapAfter(leftovers bool, gate <-chan struct{}) error {
	p.reapOnce.Do(func() {
		defer close(p.done)
		if p.cmd.Process != nil && waitUnreaped(p.cmd.Process.Pid) {
			// The child exited. Unless SIGCHLD is ignored it is an unreaped
			// zombie that only this Wait reaps. With SIGCHLD ignored the kernel
			// may already have reaped it and its pid may be free: it counts as
			// reaped now, so neither Kill nor the leftover kill signals it
			// (kill-audit-2 L-3).
			p.mu.Lock()
			autoReaped := p.noRawKill || sigchldIgnored()
			if autoReaped {
				p.reaped = true
			}
			p.mu.Unlock()
			if !autoReaped {
				if gate != nil {
					<-gate
				}
				p.killIfStopped()
			}
			p.mu.Lock()
			if leftovers && !autoReaped {
				rawKillLeftovers(p.cmd)
			}
			p.err = p.cmd.Wait()
			p.reaped = true
			p.release()
			p.mu.Unlock()
			return
		}
		p.mu.Lock()
		p.noRawKill = true
		p.mu.Unlock()
		p.err = p.cmd.Wait()
		p.mu.Lock()
		p.reaped = true
		if leftovers {
			// No group kill by pid here; where there is a job object (Windows)
			// its handle is still open (release closes it below), and a job
			// handle is not a pid, so it is safe after the reap.
			p.killJob()
		}
		p.release()
		p.mu.Unlock()
	})
	<-p.done
	return p.err
}

// killIfStopped ends the group now when the ctx of KillOnDone is already done:
// KillOnDone kills from its own goroutine, which may not have run yet when the
// exited leader is about to be reaped (a caller that cancels and then waits), and
// after the reap the group is out of reach.
func (p *Proc) killIfStopped() {
	p.mu.Lock()
	ctx := p.stopCtx
	p.mu.Unlock()
	if ctx != nil && ctx.Err() != nil {
		p.Kill()
	}
}

// Kill ends the child and its whole group (job) unless the child was already
// reaped; once a fallback waiter is (or may be) reaping, only the os.Process
// handle (and, on Windows, the job handle) is used. Safe to call repeatedly
// and concurrently.
func (p *Proc) Kill() {
	p.killedOnce.Do(func() { close(p.killed) })
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.reaped, p.cmd.Process == nil:
	case p.noRawKill || sigchldIgnored():
		handleKill(p.cmd)
		p.killJob()
	default:
		rawKillTree(p.cmd)
		p.killJob()
	}
}

// KillOnDone kills the group when ctx ends before the child is reaped.
func (p *Proc) KillOnDone(ctx context.Context) {
	done := ctx.Done()
	if done == nil {
		return
	}
	p.mu.Lock()
	p.stopCtx = ctx
	p.mu.Unlock()
	go func() {
		select {
		case <-done:
			p.Kill()
		case <-p.done:
		}
	}()
}

// Run starts cmd (built with exec.Command, not CommandContext), kills its
// whole group when ctx ends, and waits for it like cmd.Run. grace bounds how
// long Wait waits for I/O pipes that a surviving process holds open
// (cmd.WaitDelay). Whatever the child left in its group at its exit is killed.
// A ctx that is already done fails the call without starting the child, like
// exec.CommandContext.
func Run(ctx context.Context, cmd *exec.Cmd, grace time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if cmd.Cancel != nil {
		return errExecContext
	}
	cmd.WaitDelay = grace
	p, err := Start(cmd)
	if err != nil {
		return err
	}
	p.KillOnDone(ctx)
	return p.Reap(true)
}
