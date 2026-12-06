//go:build unix

package procgroup

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

const pgBound = 10 * time.Second

func pgCmd(script string) *exec.Cmd { return exec.Command("sh", "-c", script) }

func pgWithin(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(pgBound):
		t.Fatalf("%s did not return", what)
	}
}

// Contract (P1): Kill ends the whole group while the leader is not reaped, for
// every child shape; a daemon that left the group is out of reach.
func TestProcKillStopsTheWholeGroup(t *testing.T) {
	for _, sh := range proctest.Shapes() {
		t.Run(sh.Name, func(t *testing.T) {
			dir := t.TempDir()
			proctest.Cleanup(t, dir)
			p, err := Start(pgCmd(sh.Script(dir)))
			if err != nil {
				t.Fatal(err)
			}
			sh.WaitStarted(t, dir)
			p.Kill()
			pgWithin(t, "Reap", func() { _ = p.Reap(false) })
			sh.Expect(t, dir)
			select {
			case <-p.Killed():
			default:
				t.Fatal("Killed is not closed after Kill")
			}
		})
	}
}

// Contract (P1): KillOnDone: the end of the ctx (cancel or deadline) ends the
// whole group.
func TestProcKillOnDoneStopsTheWholeGroup(t *testing.T) {
	for _, sh := range proctest.Shapes() {
		for _, reason := range []string{"cancel", "deadline"} {
			if sh.LeaderExits {
				continue // reaped at once: see TestReapAfterGateKeepsTheGroupReachable
			}
			t.Run(sh.Name+"/"+reason, func(t *testing.T) {
				dir := t.TempDir()
				proctest.Cleanup(t, dir)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if reason == "deadline" {
					var c2 context.CancelFunc
					ctx, c2 = context.WithTimeout(ctx, 2*time.Second)
					defer c2()
				}
				p, err := Start(pgCmd(sh.Script(dir)))
				if err != nil {
					t.Fatal(err)
				}
				p.KillOnDone(ctx)
				sh.WaitStarted(t, dir)
				if reason == "cancel" {
					cancel()
				}
				pgWithin(t, "Reap", func() { _ = p.Reap(false) })
				sh.Expect(t, dir)
			})
		}
	}
}

// Contract (P1 / P3): Run kills the group at the end of the ctx and bounds the
// wait for pipes that a process outside the group holds; with the leader gone
// by itself it kills what the leader left behind.
func TestRunStopsTheWholeGroup(t *testing.T) {
	for _, sh := range proctest.Shapes() {
		for _, reason := range []string{"cancel", "deadline", "exit"} {
			if reason == "exit" && !sh.LeaderExits {
				continue
			}
			t.Run(sh.Name+"/"+reason, func(t *testing.T) {
				dir := t.TempDir()
				proctest.Cleanup(t, dir)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if reason == "deadline" {
					var c2 context.CancelFunc
					ctx, c2 = context.WithTimeout(ctx, 2*time.Second)
					defer c2()
				}
				cmd := pgCmd(sh.Script(dir))
				var out syncBuf
				cmd.Stdout, cmd.Stderr = &out, &out // not files: a copy goroutine holds Wait
				done := make(chan struct{})
				go func() { _ = Run(ctx, cmd, 500*time.Millisecond); close(done) }()
				if reason != "exit" {
					sh.WaitStarted(t, dir)
				}
				if reason == "cancel" {
					cancel()
				}
				select {
				case <-done:
				case <-time.After(pgBound):
					t.Fatal("Run did not return")
				}
				sh.Expect(t, dir)
			})
		}
	}
}

// A ctx that is already done fails Run without starting the child.
func TestRunWithDoneContextDoesNotStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cmd := pgCmd("exit 0")
	if err := Run(ctx, cmd, time.Second); err != context.Canceled {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if cmd.Process != nil {
		t.Fatal("the child was started")
	}
}

// Reap(false) leaves what the shell left behind alone (a command that starts a
// background child keeps it); Reap(true) kills it while the leader is unreaped.
func TestReapLeftovers(t *testing.T) {
	for _, kill := range []bool{false, true} {
		dir := t.TempDir()
		proctest.Cleanup(t, dir)
		sh := proctest.Shapes()[3] // holds-stdout: the leader exits at once
		p, err := Start(pgCmd(sh.Script(dir)))
		if err != nil {
			t.Fatal(err)
		}
		pgWithin(t, "Reap", func() { _ = p.Reap(kill) })
		gc := proctest.ReadPID(dir, "gc.pid")
		if kill {
			if !proctest.WaitGone(gc) {
				t.Fatal("Reap(true) left the child behind")
			}
		} else if !proctest.Alive(gc) {
			t.Fatal("Reap(false) killed what the command left behind")
		}
	}
}

// ReapAfter: until the gate is closed the exited leader stays a zombie, so a
// stop (the ctx) still reaches the group of a child it left behind.
func TestReapAfterGateKeepsTheGroupReachable(t *testing.T) {
	dir := t.TempDir()
	proctest.Cleanup(t, dir)
	sh := proctest.Shapes()[3] // holds-stdout: the leader exits at once
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := Start(pgCmd(sh.Script(dir)))
	if err != nil {
		t.Fatal(err)
	}
	p.KillOnDone(ctx)
	gate := make(chan struct{})
	done := make(chan struct{})
	go func() { _ = p.ReapAfter(false, gate); close(done) }()
	sh.WaitStarted(t, dir)
	if !proctest.WaitGone(proctest.ReadPID(dir, "leader.pid")) {
		t.Fatal("the leader did not exit")
	}
	if p.Reaped() {
		t.Fatal("reaped before the gate was closed")
	}
	cancel()
	<-p.Killed()
	// Killed closes before the kill runs: wait for its effect, then reap.
	if !proctest.WaitGone(proctest.ReadPID(dir, "gc.pid")) {
		t.Fatal("the ctx did not end the group of the exited leader")
	}
	close(gate)
	pgWithin(t, "ReapAfter", func() { <-done })
	sh.Expect(t, dir)
}

// A caller that cancels the ctx and then waits at once: the exited leader must
// not be reaped before the stop reached its group (the goroutine of KillOnDone
// may not have run yet). Generated: repeated, no pause between cancel and Reap.
func TestReapRightAfterCancelStillKillsTheGroup(t *testing.T) {
	sh := proctest.Shapes()[3] // holds-stdout: the leader exits at once
	n := 60
	if testing.Short() {
		n = 15
	}
	for i := 0; i < n; i++ {
		dir := t.TempDir()
		proctest.Cleanup(t, dir)
		ctx, cancel := context.WithCancel(context.Background())
		p, err := Start(pgCmd(sh.Script(dir)))
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		p.KillOnDone(ctx)
		sh.WaitStarted(t, dir)
		if !proctest.WaitGone(proctest.ReadPID(dir, "leader.pid")) {
			cancel()
			t.Fatal("the leader did not exit")
		}
		cancel()
		pgWithin(t, "Reap", func() { _ = p.Reap(false) })
		sh.Expect(t, dir)
	}
}
