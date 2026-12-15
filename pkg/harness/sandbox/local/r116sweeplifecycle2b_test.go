package local

import (
	"bytes"
	"context"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 116, slice sweep-lifecycle2b: local.process. Real /bin/sh children,
// each cell bounded; every cell ends with the session stopped and its process
// map empty. Only PIDs a cell started are signalled.

func r116lNew(t *testing.T) *Session {
	t.Helper()
	s, err := newTestProvider(t).CreateSession(context.Background(), harness.CreateSandboxSessionOptions{SessionID: "r116"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Destroy(context.Background()) })
	return s.(*Session)
}

func r116lWithin(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s: blocked (a hang is a failure)", what)
	}
}

func r116lProcs(s *Session) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.procs)
}

func r116lWaitProcs(t *testing.T, s *Session) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for r116lProcs(s) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d process(es) still registered after exit", r116lProcs(s))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestR116Sweep2bLocalProcessExits(t *testing.T) {
	ctx := context.Background()
	t.Run("exit-codes-and-wait-twice-and-kill-after-exit", func(t *testing.T) {
		s := r116lNew(t)
		for _, code := range []int{0, 3} {
			p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "echo out; echo err >&2; exit " + strconv.Itoa(code)})
			if err != nil {
				t.Fatal(err)
			}
			var out, errb bytes.Buffer
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); _, _ = io.Copy(&out, p.Stdout()) }()
			go func() { defer wg.Done(); _, _ = io.Copy(&errb, p.Stderr()) }()
			r116lWithin(t, 5*time.Second, "read to the end", wg.Wait)
			r116lWithin(t, 5*time.Second, "Wait", func() {
				for i := 0; i < 2; i++ { // twice, and concurrently
					var w sync.WaitGroup
					for j := 0; j < 3; j++ {
						w.Add(1)
						go func() {
							defer w.Done()
							r, err := p.Wait()
							if err != nil || r.ExitCode != code {
								t.Errorf("Wait = %+v %v, want exit %d", r, err, code)
							}
						}()
					}
					w.Wait()
				}
			})
			if err := p.Kill(); err != nil {
				t.Errorf("Kill after exit: %v", err)
			}
			_ = p.Kill()
			if !strings.Contains(out.String(), "out") || !strings.Contains(errb.String(), "err") {
				t.Errorf("output lost: %q %q", out.String(), errb.String())
			}
		}
		r116lWaitProcs(t, s)
	})
	t.Run("child-closes-stdout-but-keeps-running-stderr-still-read", func(t *testing.T) {
		s := r116lNew(t)
		res := make(chan providerutils.SandboxRunResult, 1)
		go func() {
			r, _ := s.Run(ctx, providerutils.SandboxProcessOptions{Command: "exec 1>&-; sleep 0.2; echo late >&2"})
			res <- r
		}()
		select {
		case r := <-res:
			if !strings.Contains(r.Stderr, "late") {
				t.Errorf("stderr after stdout closed was lost: %q", r.Stderr)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Run blocked when the child closed only stdout")
		}
		r116lWaitProcs(t, s)
	})
	t.Run("ctx-cancel-while-output-is-read", func(t *testing.T) {
		s := r116lNew(t)
		cctx, cancel := context.WithCancel(ctx)
		p, err := s.Spawn(cctx, providerutils.SandboxProcessOptions{Command: "while :; do echo xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx; done"})
		if err != nil {
			t.Fatal(err)
		}
		var n int64
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			buf := make([]byte, 4096)
			for {
				k, err := p.Stdout().Read(buf)
				n += int64(k)
				if n > 64*1024 {
					cancel()
				}
				if err != nil {
					return
				}
			}
		}()
		r116lWithin(t, 5*time.Second, "reader after cancel", func() { <-readDone })
		r116lWithin(t, 5*time.Second, "Wait after cancel", func() {
			if _, err := p.Wait(); err == nil {
				t.Error("a cancelled process reported no error")
			}
		})
		r116lWaitProcs(t, s)
	})
	t.Run("run-with-ctx-cancel-returns", func(t *testing.T) {
		s := r116lNew(t)
		cctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer cancel()
		r116lWithin(t, 5*time.Second, "Run", func() {
			_, _ = s.Run(cctx, providerutils.SandboxProcessOptions{Command: "sleep 30"})
		})
		r116lWaitProcs(t, s)
	})
	t.Run("child-ignores-term-stop-kills-it", func(t *testing.T) {
		s := r116lNew(t)
		p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "trap '' TERM HUP INT; while :; do sleep 0.05; done"})
		if err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = io.Copy(io.Discard, p.Stdout()) }()
		go func() { _, _ = io.Copy(io.Discard, p.Stderr()) }()
		time.Sleep(100 * time.Millisecond)
		r116lWithin(t, 5*time.Second, "Stop + Wait", func() {
			_ = s.Stop(ctx)
			_, _ = p.Wait()
		})
		r116lWaitProcs(t, s)
		if _, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "true"}); err == nil {
			t.Error("Spawn after Stop succeeded")
		}
		_ = s.Stop(ctx) // idempotent
	})
	t.Run("output-larger-than-limit-is-bounded-and-the-child-ends", func(t *testing.T) {
		s := r116lNew(t)
		var r providerutils.SandboxRunResult
		// 1 MB is many pipe buffers (64 KB) past the limit, so the reader must
		// keep draining after it stops keeping; 8 MB through tr took longer
		// than the hang bound on a loaded machine.
		r116lWithin(t, 10*time.Second, "Run with MaxOutputLength", func() {
			r, _ = s.Run(ctx, providerutils.SandboxProcessOptions{Command: "head -c 1000000 /dev/zero | tr '\\0' x", MaxOutputLength: 1000})
		})
		if len(r.Stdout) > 1000 || r.StdoutLength < 1000000 {
			t.Errorf("stdout %d bytes kept, length %d", len(r.Stdout), r.StdoutLength)
		}
		r116lWaitProcs(t, s)
	})
	t.Run("unread-output-then-kill-ends-the-child", func(t *testing.T) {
		s := r116lNew(t)
		p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "head -c 8000000 /dev/zero | tr '\\0' x; echo done"})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond) // the pipe is full: the child is blocked in write
		r116lWithin(t, 5*time.Second, "Kill + Wait of a child blocked on a full pipe", func() {
			_ = p.Kill()
			_, _ = p.Wait()
		})
		r116lWaitProcs(t, s)
	})
	t.Run("stdin-process-kill-and-late-write", func(t *testing.T) {
		s := r116lNew(t)
		p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		if err != nil {
			t.Fatal(err)
		}
		w, ok := p.(providerutils.WritableSandboxProcess)
		if !ok {
			t.Fatal("not writable")
		}
		go func() { _, _ = io.Copy(io.Discard, p.Stdout()) }()
		_ = p.Kill()
		r116lWithin(t, 5*time.Second, "Wait", func() { _, _ = p.Wait() })
		r116lWithin(t, 5*time.Second, "late write and double close", func() {
			_, _ = w.Stdin().Write([]byte("x\n")) // EPIPE, not a crash or a hang
			_ = w.Stdin().Close()
			_ = w.Stdin().Close()
		})
		r116lWaitProcs(t, s)
	})
	t.Run("stop-racing-spawn", func(t *testing.T) {
		for i := 0; i < 20; i++ {
			s := r116lNew(t)
			var wg sync.WaitGroup
			wg.Add(2)
			var p providerutils.SandboxProcess
			go func() { defer wg.Done(); p, _ = s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "sleep 30"}) }()
			go func() { defer wg.Done(); _ = s.Stop(ctx) }()
			r116lWithin(t, 5*time.Second, "race", wg.Wait)
			if p != nil {
				go func() { _, _ = io.Copy(io.Discard, p.Stdout()) }()
				r116lWithin(t, 5*time.Second, "Wait of a raced spawn", func() { _, _ = p.Wait() })
			}
			r116lWaitProcs(t, s)
		}
	})
	t.Run("grandchild-in-the-group-dies-with-the-leader", func(t *testing.T) {
		s := r116lNew(t)
		hold, record := r116hold(t)
		p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: hold + " & echo $!; wait"})
		if err != nil {
			t.Fatal(err)
		}
		line := make([]byte, 32)
		n, _ := p.Stdout().Read(line)
		pid, _ := strconv.Atoi(strings.TrimSpace(string(line[:n])))
		_ = p.Kill()
		r116lWithin(t, 5*time.Second, "Wait", func() { _, _ = p.Wait() })
		if pid <= 0 {
			t.Fatalf("no grandchild pid in %q", line[:n])
		}
		record(pid)
		deadline := time.Now().Add(3 * time.Second)
		for r116running(t, pid) && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if r116running(t, pid) {
			t.Errorf("grandchild %d survived the group kill (left to the release, not killed)", pid)
		}
	})
	t.Run("leader-exits-first-leftover-group-member-is-a-known-limitation", func(t *testing.T) {
		s := r116lNew(t)
		hold, record := r116hold(t)
		p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: hold + " & echo $!; exit 0"})
		if err != nil {
			t.Fatal(err)
		}
		line := make([]byte, 32)
		n, _ := p.Stdout().Read(line)
		pid, _ := strconv.Atoi(strings.TrimSpace(string(line[:n])))
		r116lWithin(t, 5*time.Second, "Wait", func() { _, _ = p.Wait() })
		r116lWaitProcs(t, s)
		_ = s.Stop(ctx)
		time.Sleep(200 * time.Millisecond)
		if pid <= 0 {
			t.Fatalf("no grandchild pid in %q", line[:n])
		}
		record(pid)
		alive := r116running(t, pid)
		if alive {
			// It ends at the test's release; it is not signalled here.
			// KNOWN LIMITATION (low, not fixed): once the leader exited the session
			// forgets the process group; killing it by number later could hit an
			// unrelated group that reused the number, which is worse than the leak.
			t.Logf("a group member (pid %d) outlived Stop of the session after its leader exited (known limitation)", pid)
		}
	})
}
