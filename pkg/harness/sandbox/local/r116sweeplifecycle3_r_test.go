//go:build unix

package local

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 116 sweep-lifecycle3, local.Session (stopped + procs). Real /bin/sh
// children; a child records its own pid in a file of its session directory
// (`echo $$ > f; exec sleep`: $$ is the sleeper), and only those pids are
// checked or killed.

func r116sl3Pid(t *testing.T, s *Session, name string) int {
	t.Helper()
	path := filepath.Join(s.workDir, name)
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := os.ReadFile(path)
		if err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				return pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no pid file %s", name)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func r116sl3Gone(t *testing.T, pid int, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for r116pidAlive(pid) {
		if time.Now().After(deadline) {
			r116pidKill(pid) // a pid this cell started
			t.Fatalf("%s: pid %d still alive", what, pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func r116sl3Spawn(t *testing.T, s *Session, ctx context.Context, i int) (providerutils.SandboxProcess, string) {
	t.Helper()
	name := "pid" + strconv.Itoa(i)
	p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "echo $$ > " + name + "; exec sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, p.Stdout()) }()
	go func() { _, _ = io.Copy(io.Discard, p.Stderr()) }()
	return p, name
}

func TestR116SweepLifecycle3LocalSession(t *testing.T) {
	ctx := context.Background()
	t.Run("stop-with-live-processes-kills-all-and-clears-procs", func(t *testing.T) {
		s := r116lNew(t)
		var pids []int
		var procs []providerutils.SandboxProcess
		for i := 0; i < 4; i++ {
			p, name := r116sl3Spawn(t, s, ctx, i)
			procs = append(procs, p)
			pids = append(pids, r116sl3Pid(t, s, name))
		}
		if r116lProcs(s) != 4 {
			t.Fatalf("registered = %d", r116lProcs(s))
		}
		r116lWithin(t, 5*time.Second, "Stop", func() {
			if err := s.Stop(ctx); err != nil {
				t.Errorf("Stop: %v", err)
			}
		})
		for i, p := range procs {
			r116lWithin(t, 5*time.Second, "Wait", func() { _, _ = p.Wait() })
			r116sl3Gone(t, pids[i], "Stop")
		}
		r116lWaitProcs(t, s)
		for i := 0; i < 2; i++ {
			if err := s.Stop(ctx); err != nil {
				t.Errorf("second Stop: %v", err)
			}
		}
		if _, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "true"}); err == nil {
			t.Error("Spawn after Stop succeeded")
		}
		if _, err := s.Run(ctx, providerutils.SandboxProcessOptions{Command: "true"}); err == nil {
			t.Error("Run after Stop succeeded")
		}
	})
	t.Run("concurrent-stops-and-destroys", func(t *testing.T) {
		s := r116lNew(t)
		p, name := r116sl3Spawn(t, s, ctx, 0)
		pid := r116sl3Pid(t, s, name)
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if i%2 == 0 {
					_ = s.Stop(ctx)
				} else {
					_ = s.Destroy(ctx)
				}
			}(i)
		}
		r116lWithin(t, 5*time.Second, "concurrent Stop / Destroy", wg.Wait)
		r116lWithin(t, 5*time.Second, "Wait", func() { _, _ = p.Wait() })
		r116sl3Gone(t, pid, "Stop/Destroy")
		r116lWaitProcs(t, s)
	})
	t.Run("destroy-twice-removes-dir-and-refuses-spawn", func(t *testing.T) {
		s := r116lNew(t)
		p, name := r116sl3Spawn(t, s, ctx, 0)
		pid := r116sl3Pid(t, s, name)
		for i := 0; i < 2; i++ {
			r116lWithin(t, 5*time.Second, "Destroy", func() {
				if err := s.Destroy(ctx); err != nil {
					t.Errorf("Destroy #%d: %v", i+1, err)
				}
			})
		}
		r116lWithin(t, 5*time.Second, "Wait", func() { _, _ = p.Wait() })
		r116sl3Gone(t, pid, "Destroy")
		if _, err := os.Stat(s.dir); !os.IsNotExist(err) {
			t.Errorf("session dir still there: %v", err)
		}
		if _, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "true"}); err == nil {
			t.Error("Spawn after Destroy succeeded")
		}
		r116lWaitProcs(t, s)
	})
	t.Run("destroy-racing-spawn", func(t *testing.T) {
		for i := 0; i < 20; i++ {
			s := r116lNew(t)
			var wg sync.WaitGroup
			var p providerutils.SandboxProcess
			wg.Add(2)
			go func() {
				defer wg.Done()
				p, _ = s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "exec sleep 60"})
			}()
			go func() { defer wg.Done(); _ = s.Destroy(ctx) }()
			r116lWithin(t, 5*time.Second, "race", wg.Wait)
			if p != nil {
				go func() { _, _ = io.Copy(io.Discard, p.Stdout()) }()
				r116lWithin(t, 5*time.Second, "Wait of a raced spawn", func() { _, _ = p.Wait() })
			}
			r116lWaitProcs(t, s)
		}
	})
	t.Run("ctx-cancel-kills-and-deregisters-then-session-still-spawns", func(t *testing.T) {
		s := r116lNew(t)
		cctx, cancel := context.WithCancel(ctx)
		p, name := r116sl3Spawn(t, s, cctx, 0)
		pid := r116sl3Pid(t, s, name)
		cancel()
		r116lWithin(t, 5*time.Second, "Wait", func() {
			if _, err := p.Wait(); err == nil {
				t.Error("cancelled process reported no error")
			}
		})
		r116sl3Gone(t, pid, "ctx cancel")
		r116lWaitProcs(t, s)
		var r providerutils.SandboxRunResult
		r116lWithin(t, 5*time.Second, "Run after a cancelled process", func() {
			r, _ = s.Run(ctx, providerutils.SandboxProcessOptions{Command: "echo ok"})
		})
		if !strings.Contains(r.Stdout, "ok") {
			t.Errorf("next Run = %+v", r)
		}
	})
	t.Run("process-exits-by-itself-is-deregistered-many", func(t *testing.T) {
		s := r116lNew(t)
		for i := 0; i < 10; i++ {
			r116lWithin(t, 5*time.Second, "Run", func() {
				if _, err := s.Run(ctx, providerutils.SandboxProcessOptions{Command: "exit 0"}); err != nil {
					t.Error(err)
				}
			})
		}
		r116lWaitProcs(t, s)
	})
}
