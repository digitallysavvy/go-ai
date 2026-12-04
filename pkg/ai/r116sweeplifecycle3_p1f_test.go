//go:build !windows

package ai

// Round 116 lifecycle sweep 3 (helper P1), part f: shellSandboxProcess
// (spawned /bin/sh processes) across its exits and the caller's Wait / Kill /
// ctx cancel in every order. Every cell reaps its process.

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

func TestR116SweepLifecycle3ShellSandboxProcess(t *testing.T) {
	type cmd struct {
		src      string
		long     bool // runs until killed
		wantCode int
	}
	cmds := map[string]cmd{
		"exit0":   {src: "echo out; echo err >&2; exit 0", wantCode: 0},
		"exit3":   {src: "exit 3", wantCode: 3},
		"running": {src: "exec sleep 60", long: true},
	}
	events := []string{"wait", "wait-twice", "wait-concurrent", "kill-then-wait", "kill-twice-then-wait", "wait-then-kill", "kill-racing-wait", "ctx-cancel-then-wait", "ctx-cancel-racing-wait"}
	for cname, c := range cmds {
		for _, ev := range events {
			cname, c, ev := cname, c, ev
			if c.long && (ev == "wait" || ev == "wait-twice" || ev == "wait-concurrent" || ev == "wait-then-kill") {
				continue
			}
			t.Run(cname+"/"+ev, func(t *testing.T) {
				base := gosnap.Take()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				sp, err := NewShellSandbox().Spawn(ctx, SandboxProcessOptions{Command: c.src})
				if err != nil {
					t.Fatal(err)
				}
				p := sp.(*shellSandboxProcess)
				if code, exited := p.ExitCode(); exited || code != -1 {
					t.Fatalf("ExitCode before Wait = %d, %v", code, exited)
				}
				if !c.long {
					// drain the pipes first (Wait closes them)
					_, _ = io.Copy(io.Discard, p.Stdout())
					_, _ = io.Copy(io.Discard, p.Stderr())
				}
				wait := func() (SandboxProcessResult, error) {
					type r struct {
						res SandboxProcessResult
						err error
					}
					ch := make(chan r, 1)
					go func() { res, err := p.Wait(); ch <- r{res, err} }()
					select {
					case x := <-ch:
						return x.res, x.err
					case <-time.After(15 * time.Second):
						t.Fatal("Wait never returned")
						return SandboxProcessResult{}, nil
					}
				}
				var res SandboxProcessResult
				var werr error
				switch ev {
				case "wait":
					res, werr = wait()
				case "wait-twice":
					res, werr = wait()
					res2, err2 := wait()
					if res2 != res || (err2 == nil) != (werr == nil) {
						t.Errorf("second Wait = %+v, %v; first %+v, %v", res2, err2, res, werr)
					}
				case "wait-concurrent":
					var wg sync.WaitGroup
					results := make([]SandboxProcessResult, 4)
					for i := range results {
						wg.Add(1)
						go func() { defer wg.Done(); results[i], _ = p.Wait() }()
					}
					r116s2Within(t, "concurrent Waits", wg.Wait)
					for _, r := range results {
						if r.ExitCode != c.wantCode {
							t.Errorf("concurrent Wait code = %d", r.ExitCode)
						}
					}
					res = results[0]
				case "kill-then-wait":
					if err := p.Kill(); err != nil {
						t.Errorf("Kill = %v", err)
					}
					res, werr = wait()
				case "kill-twice-then-wait":
					_ = p.Kill()
					_ = p.Kill()
					res, werr = wait()
				case "wait-then-kill":
					res, werr = wait()
					r116s2Within(t, "Kill after exit", func() {
						if err := p.Kill(); err != nil {
							t.Errorf("Kill after the process ended = %v", err)
						}
					})
				case "kill-racing-wait":
					done := make(chan struct{})
					go func() { defer close(done); _ = p.Kill() }()
					res, werr = wait()
					<-done
				case "ctx-cancel-then-wait":
					cancel()
					res, werr = wait()
					if c.long && !errors.Is(werr, context.Canceled) {
						t.Errorf("Wait after a cancelled ctx = %v, want context.Canceled", werr)
					}
				case "ctx-cancel-racing-wait":
					go cancel()
					res, werr = wait()
				}
				if code, exited := p.ExitCode(); !exited || code != res.ExitCode {
					t.Errorf("ExitCode after Wait = %d, %v (Wait said %d)", code, exited, res.ExitCode)
				}
				if !c.long && (ev == "wait" || ev == "wait-twice" || ev == "wait-then-kill") {
					if res.ExitCode != c.wantCode || werr != nil {
						t.Errorf("Wait = %+v, %v; want code %d", res, werr, c.wantCode)
					}
				}
				if c.long && res.ExitCode == 0 {
					t.Errorf("a killed process reported exit code 0")
				}
				// Kill / Wait after the end are immediate and idempotent.
				r116s2Within(t, "Kill and Wait after the end", func() { _ = p.Kill(); _, _ = p.Wait() })
				base.Settled(t)
			})
		}
	}
}
