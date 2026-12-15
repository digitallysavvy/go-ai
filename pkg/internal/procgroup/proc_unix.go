//go:build unix

package procgroup

import (
	"errors"
	"os/exec"
	"os/signal"
	"syscall"
)

// platformState is the per-process state the platform needs (none on unix).
type platformState struct{}

// Setup puts the child in a session of its own (call it before Start). The
// child is then also the leader of a process group of its own (pgid == pid),
// so a stop can end the whole tree: a shell's children, or a server started
// through `npx`, keep running in grandchildren that Process.Kill never reaches.
//
// A session, not only a group: a child in a new group of the caller's session
// is a BACKGROUND group of the caller's terminal, and a command that opens
// /dev/tty (sudo, ssh, git credential prompts) would be stopped by SIGTTIN and
// wait for ever. In a session of its own the child has no controlling
// terminal: opening /dev/tty fails at once (ENXIO), and terminal signals
// (Ctrl-C, Ctrl-Z, a hangup) do not reach it.
//
// Setsid runs in the child after fork (setsid(2) fails only for a process that
// already leads a group, which a fresh child never does, whatever the parent's
// state is). Setpgid and Foreground are cleared because the child would then
// call setpgid(0, 0) as a session leader and fail with EPERM, and Setctty is
// cleared because the child must have no controlling terminal.
func Setup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
	cmd.SysProcAttr.Setpgid = false
	cmd.SysProcAttr.Foreground = false
	cmd.SysProcAttr.Setctty = false
}

func (p *Proc) attach()  { _ = p.plat }
func (p *Proc) release() {}
func (p *Proc) killJob() {}

// sigchldIgnoredNow reports whether the program ignores SIGCHLD
// (signal.Ignore): the kernel then reaps exited children by itself.
func sigchldIgnoredNow() bool { return signal.Ignored(syscall.SIGCHLD) }

// rawTarget reports whether pid may be used for a raw group kill: a real
// child pid. 0, 1 and negative values would address the caller's group,
// init's group or every process (a Released os.Process has Pid -1).
func rawTarget(pid int) bool { return pid > 1 }

// killTree kills the child's process group, then the child itself.
func killTree(cmd *exec.Cmd) {
	if !rawTarget(cmd.Process.Pid) {
		_ = cmd.Process.Kill()
		return
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = cmd.Process.Kill()
		return
	}
	_ = cmd.Process.Kill()
}

// killLeftovers ends what the child left behind in its process group. It must
// run while the child is exited but NOT yet reaped: the zombie leader keeps the
// group id reserved, so the kill can only reach the child's own group (after
// the reap the pid, and so the group id, could be reused).
func killLeftovers(cmd *exec.Cmd) {
	if cmd.Process != nil && rawTarget(cmd.Process.Pid) {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
