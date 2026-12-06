package vercel

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 116, slice sweep-lifecycle2b: vercel RemoteProcess / sandboxProcessAdapter
// / streamBuffer / commandStdin against an HTTP fake whose log endpoint is
// scripted per cell (clean end, 5xx, cut mid-stream then served again, held
// open until the request ends). Every cell: readers return, Wait returns by
// its deadline, nothing is left registered.

type r116vEnv struct {
	f        *fakeServer
	sbx      *Sandbox
	logsHook atomic.Pointer[func(w http.ResponseWriter, r *http.Request, call int) bool]
	logCalls atomic.Int32
}

func r116vNew(t *testing.T, script CommandScript) *r116vEnv {
	t.Helper()
	f := newFakeServer()
	t.Cleanup(f.Close)
	f.CommandFn = func(_, _ string, _ []string, _ string, _ map[string]string) CommandScript { return script }
	e := &r116vEnv{f: f}
	orig := f.srv.Config.Handler
	f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/logs") {
			call := int(e.logCalls.Add(1))
			if h := e.logsHook.Load(); h != nil && (*h)(w, r, call) {
				return
			}
		}
		orig.ServeHTTP(w, r)
	})
	e.sbx = newTestSandbox(t, f, "sbx_r116")
	return e
}

func (e *r116vEnv) hook(fn func(w http.ResponseWriter, r *http.Request, call int) bool) {
	e.logsHook.Store(&fn)
}

func r116vWithin(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s: blocked (a hang is a failure)", what)
	}
}

func r116vReadAll(t *testing.T, p *RemoteProcess) (out, errb string, outErr, errErr error) {
	t.Helper()
	var wg sync.WaitGroup
	wg.Add(2)
	var o, e []byte
	go func() { defer wg.Done(); o, outErr = io.ReadAll(p.Stdout()) }()
	go func() { defer wg.Done(); e, errErr = io.ReadAll(p.Stderr()) }()
	r116vWithin(t, 10*time.Second, "readers", wg.Wait)
	return string(o), string(e), outErr, errErr
}

func TestR116Sweep2bVercelRemoteProcessExits(t *testing.T) {
	bg := context.Background()
	t.Run("clean-end-wait-twice", func(t *testing.T) {
		e := r116vNew(t, CommandScript{Stdout: "out", Stderr: "err", ExitCode: 3})
		p, err := e.sbx.SpawnCommand(bg, "cmd", nil, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		out, errb, oe, ee := r116vReadAll(t, p)
		if out != "out" || errb != "err" || oe != nil || ee != nil {
			t.Fatalf("read %q %q %v %v", out, errb, oe, ee)
		}
		for i := 0; i < 2; i++ {
			r116vWithin(t, 5*time.Second, "Wait", func() {
				code, err := p.Wait(bg)
				if err != nil || code != 3 {
					t.Errorf("Wait = %d %v", code, err)
				}
			})
		}
	})
	t.Run("logs-500-readers-get-an-error-not-a-clean-eof-and-nothing-hangs", func(t *testing.T) {
		e := r116vNew(t, CommandScript{Stdout: "out"})
		e.hook(func(w http.ResponseWriter, r *http.Request, call int) bool {
			http.Error(w, `{"error":{"code":"internal","message":"boom"}}`, 500)
			return true
		})
		p, err := e.sbx.SpawnCommand(bg, "cmd", nil, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _, oe, ee := r116vReadAll(t, p)
		if oe == nil || ee == nil {
			t.Errorf("a failed log stream ended both readers with a clean EOF: %v %v", oe, ee)
		}
		r116vWithin(t, 5*time.Second, "Wait", func() { _, _ = p.Wait(bg) })
	})
	t.Run("stream-cut-mid-line-is-resumed-without-duplicates", func(t *testing.T) {
		e := r116vNew(t, CommandScript{Stdout: "abcdef"})
		e.hook(func(w http.ResponseWriter, r *http.Request, call int) bool {
			if call != 1 {
				return false
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"stream":"stdout","data":"abc"}` + "\n" + `{"stream":"stdout","da`))
			w.(http.Flusher).Flush()
			hj, _ := w.(http.Hijacker)
			conn, _, _ := hj.Hijack()
			_ = conn.Close()
			return true
		})
		p, err := e.sbx.SpawnCommand(bg, "cmd", nil, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		out, _, oe, _ := r116vReadAll(t, p)
		if oe != nil || out != "abcdef" {
			t.Errorf("out = %q err = %v, want abcdef exactly once", out, oe)
		}
	})
	t.Run("logs-held-open-ctx-cancel-ends-readers-wait-and-kills", func(t *testing.T) {
		e := r116vNew(t, CommandScript{Stdout: "x"})
		e.f.blockLogs = true
		e.f.logsStarted = make(chan struct{})
		e.f.logsEnded = make(chan struct{}, 8)
		ctx, cancel := context.WithCancel(bg)
		sess := NewSession(e.sbx)
		proc, err := sess.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "x"})
		if err != nil {
			t.Fatal(err)
		}
		testwait.Recv(t, e.f.logsStarted)
		got := make(chan error, 3)
		go func() { _, err := io.ReadAll(proc.Stdout()); got <- err }()
		go func() { _, err := io.ReadAll(proc.Stderr()); got <- err }()
		go func() { _, err := proc.Wait(); got <- err }()
		time.Sleep(30 * time.Millisecond)
		cancel()
		for i := 0; i < 3; i++ {
			select {
			case <-got:
			case <-time.After(8 * time.Second):
				t.Fatalf("%d of 3 waiters still blocked after cancel", 3-i)
			}
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			e.f.mu.Lock()
			k := e.f.kills
			e.f.mu.Unlock()
			if k == 1 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Error("the cancelled spawn did not kill the remote command exactly once")
	})
	t.Run("abandoned-consumer-wait-still-returns", func(t *testing.T) {
		e := r116vNew(t, CommandScript{Stdout: strings.Repeat("x", 1<<20)})
		p, err := e.sbx.SpawnCommand(bg, "cmd", nil, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		// nobody reads stdout / stderr: the producer must not block on them
		r116vWithin(t, 8*time.Second, "Wait with unread output", func() {
			if _, err := p.Wait(bg); err != nil {
				t.Errorf("Wait: %v", err)
			}
		})
	})
	t.Run("wait-honours-its-own-deadline-when-logs-never-end", func(t *testing.T) {
		e := r116vNew(t, CommandScript{Stdout: "x"})
		e.f.blockLogs = true
		e.f.logsStarted = make(chan struct{})
		e.f.logsEnded = make(chan struct{}, 8)
		p, err := e.sbx.SpawnCommand(bg, "cmd", nil, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		testwait.Recv(t, e.f.logsStarted)
		wctx, cancel := context.WithTimeout(bg, 150*time.Millisecond)
		defer cancel()
		r116vWithin(t, 5*time.Second, "Wait", func() {
			if _, err := p.Wait(wctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Wait = %v, want the deadline", err)
			}
		})
		p.cancelLogs() // end the held request so the fake server can close
	})
	t.Run("run-wait-failure-does-not-wait-for-readers", func(t *testing.T) {
		e := r116vNew(t, CommandScript{Stdout: "x"})
		e.f.blockLogs = true
		e.f.failWait = true
		e.f.logsStarted = make(chan struct{})
		e.f.logsEnded = make(chan struct{}, 8)
		r116vWithin(t, 8*time.Second, "Run", func() {
			_, err := NewSession(e.sbx).Run(bg, providerutils.SandboxProcessOptions{Command: "x", MaxOutputLength: 100})
			if err == nil {
				t.Error("Run succeeded although Wait failed")
			}
		})
	})
}

func TestR116Sweep2bVercelStdinExits(t *testing.T) {
	bg := context.Background()
	t.Run("close-twice-write-after-close-and-after-cancel", func(t *testing.T) {
		e := r116vNew(t, CommandScript{})
		ctx, cancel := context.WithCancel(bg)
		p, err := e.sbx.SpawnCommandWithStdin(ctx, "cat", nil, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		in := p.Stdin()
		r116vWithin(t, 5*time.Second, "stdin calls", func() {
			_, _ = in.Write([]byte("a"))
			_ = in.Close()
			if err := in.Close(); err == nil {
				t.Error("second Close returned nil")
			}
			if _, err := in.Write([]byte("b")); err == nil {
				t.Error("Write after Close succeeded")
			}
			cancel()
			if _, err := in.Write([]byte("c")); err == nil {
				t.Error("Write after cancel succeeded")
			}
		})
	})
}

// A log stream that never ends (the server holds it open) must have a way out
// for a Wait that has no deadline: cancelling the spawn ctx, or killing the
// process (the command is gone, so the log stream gets a short grace and is
// then cancelled).
func TestR116Sweep2bVercelStalledLogsWayOut(t *testing.T) {
	old := killLogsGrace
	killLogsGrace = 200 * time.Millisecond
	defer func() { killLogsGrace = old }()
	for _, way := range []string{"ctx-cancel", "kill"} {
		t.Run(way, func(t *testing.T) {
			e := r116vNew(t, CommandScript{Stdout: "x"})
			e.f.blockLogs = true
			e.f.logsStarted = make(chan struct{})
			e.f.logsEnded = make(chan struct{}, 8)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			proc, err := NewSession(e.sbx).Spawn(ctx, providerutils.SandboxProcessOptions{Command: "x"})
			if err != nil {
				t.Fatal(err)
			}
			testwait.Recv(t, e.f.logsStarted)
			got := make(chan error, 1)
			go func() { _, err := proc.Wait(); got <- err }()
			time.Sleep(50 * time.Millisecond)
			select {
			case <-got:
				t.Fatal("Wait returned while the log stream was still open")
			default:
			}
			if way == "ctx-cancel" {
				cancel()
			} else {
				_ = proc.Kill()
			}
			select {
			case <-got:
			case <-time.After(5 * time.Second):
				t.Fatalf("Wait stayed blocked after %s on a stalled log stream", way)
			}
		})
	}
}
