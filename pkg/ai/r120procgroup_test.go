//go:build unix

package ai

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

// r120pgBound is how long a stopping call may take after the stop: the pipe
// grace (500 ms) plus slack for a loaded machine. A hang is minutes.
const r120pgBound = 10 * time.Second

// Contract (P1 / P3): when the ctx of Run ends (cancel or deadline), no
// process of the command's group is alive after Run returned, and Run returns
// promptly even when a process that left the group (setsid) holds the pipes.
func TestR120ShellSandboxRunStopsTheWholeGroup(t *testing.T) {
	for _, sh := range proctest.Shapes() {
		for _, reason := range []string{"cancel", "deadline"} {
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
				done := make(chan error, 1)
				go func() {
					_, err := NewShellSandbox().Run(ctx, SandboxProcessOptions{Command: sh.Script(dir)})
					done <- err
				}()
				sh.WaitStarted(t, dir)
				if reason == "cancel" {
					cancel()
				}
				select {
				case <-done:
				case <-time.After(r120pgBound):
					t.Fatalf("Run did not return after the ctx ended")
				}
				sh.Expect(t, dir)
			})
		}
	}
}

// Contract (P1): Spawn: the ctx ending, or Kill, ends the whole group.
func TestR120ShellSandboxSpawnStopsTheWholeGroup(t *testing.T) {
	for _, sh := range proctest.Shapes() {
		for _, reason := range []string{"cancel", "kill"} {
			t.Run(sh.Name+"/"+reason, func(t *testing.T) {
				dir := t.TempDir()
				proctest.Cleanup(t, dir)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				p, err := NewShellSandbox().Spawn(ctx, SandboxProcessOptions{Command: sh.Script(dir)})
				if err != nil {
					t.Fatal(err)
				}
				sh.WaitStarted(t, dir)
				if reason == "cancel" {
					cancel()
				} else if err := p.Kill(); err != nil {
					t.Fatal(err)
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
