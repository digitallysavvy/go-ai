//go:build unix

package local

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const r120pgBound = 10 * time.Second

// Contract (P1 / P3): when the ctx of Run ends (cancel or deadline), no
// process of the command's group is alive after Run returned (also a
// grandchild that holds the pipes after the shell exited by itself), and Run
// returns promptly even when a process that left the group (setsid) holds the
// pipes.
func TestR120LocalRunStopsTheWholeGroup(t *testing.T) {
	for _, sh := range proctest.Shapes() {
		for _, reason := range []string{"cancel", "deadline"} {
			t.Run(sh.Name+"/"+reason, func(t *testing.T) {
				s := r116lNew(t)
				dir := t.TempDir()
				proctest.Cleanup(t, dir)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if reason == "deadline" {
					var c2 context.CancelFunc
					ctx, c2 = context.WithTimeout(ctx, 2*time.Second)
					defer c2()
				}
				done := make(chan error, 1)
				go func() {
					_, err := s.Run(ctx, providerutils.SandboxProcessOptions{Command: sh.Script(dir)})
					done <- err
				}()
				sh.WaitStarted(t, dir)
				if reason == "cancel" {
					cancel()
				}
				select {
				case <-done:
				case <-time.After(r120pgBound):
					t.Fatal("Run did not return after the ctx ended")
				}
				sh.Expect(t, dir)
			})
		}
	}
}

// Contract (P1): Spawn: Kill, the ctx, Stop and Destroy end the whole group
// while the shell is running. A shell that exited by itself is reaped at once
// (its exit code is available), so the group of a child that outlives it is out
// of reach by design (see TestR117harnessLocalGroupKillCells).
func TestR120LocalSpawnStopsTheWholeGroup(t *testing.T) {
	for _, sh := range proctest.Shapes() {
		if sh.LeaderExits {
			continue
		}
		for _, reason := range []string{"cancel", "kill", "stop", "destroy"} {
			t.Run(sh.Name+"/"+reason, func(t *testing.T) {
				s := r116lNew(t)
				dir := t.TempDir()
				proctest.Cleanup(t, dir)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: sh.Script(dir)})
				if err != nil {
					t.Fatal(err)
				}
				sh.WaitStarted(t, dir)
				switch reason {
				case "cancel":
					cancel()
				case "kill":
					_ = p.Kill()
				case "stop":
					_ = s.Stop(context.Background())
				case "destroy":
					_ = s.Destroy(context.Background())
				}
				waited := make(chan struct{})
				go func() { _, _ = p.Wait(); close(waited) }()
				select {
				case <-waited:
				case <-time.After(r120pgBound):
					t.Fatal("Wait did not return after the stop")
				}
				sh.Expect(t, dir)
			})
		}
	}
}
