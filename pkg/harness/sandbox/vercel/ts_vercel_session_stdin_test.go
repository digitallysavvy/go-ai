package vercel

// Ports of the spawn stdin / abort cases of vercel-sandbox-session.test.ts.
// TS mocks the native Command (writeStdin, closeStdin, kill, wait, logs) and
// drives a WritableStream; Go runs the product Session against an in-memory
// HTTP server that records the stdin, kill and wait requests and can hold any
// of them until the caller's context ends. Idiom: AbortSignal.reason is the
// context.Cause, writer.write / writer.close are Stdin().Write / Close (which
// block until the process accepted the data), "rejects" is a returned error.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	httpinternal "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type stdinWire struct {
	t  *testing.T
	mu sync.Mutex

	cmdBodies   []string
	stdinBodies []string
	kills       int
	waits       int

	holdWait bool
	// waitStatus, when set, answers the wait request with that error status.
	waitStatus int
	holdLogs   bool
	// stdinFn answers the n-th (1-based) data or close request (not the
	// offset probe): status 0 means 200 with bytesWritten; hold blocks the
	// request until the client gives up.
	stdinFn func(n int, req stdinReq) (status int, hold bool)
	// killStatus answers the n-th kill request (0 = 200).
	killStatus func(n int) int
	release    chan struct{}
	srv        *httptest.Server
	dataCount  int
}

type stdinReq struct {
	Data   string `json:"data"`
	Offset *int64 `json:"offset"`
	Close  bool   `json:"close"`
}

func newStdinWire(t *testing.T) *stdinWire {
	t.Helper()
	w := &stdinWire{t: t, release: make(chan struct{})}
	w.srv = httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(func() { close(w.release); w.srv.Close() })
	return w
}

func (w *stdinWire) hold(r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-w.release:
	}
}

func (w *stdinWire) serve(rw http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	body := string(b)
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/v2/sandboxes/sb":
		_, _ = r99toolsWritef(rw, r87toolsSandboxJSON, "running")
	case strings.HasSuffix(p, "/stdin"):
		var req stdinReq
		_ = json.Unmarshal(b, &req)
		w.mu.Lock()
		w.stdinBodies = append(w.stdinBodies, body)
		probe := req.Data == "" && !req.Close
		n := 0
		if !probe {
			w.dataCount++
			n = w.dataCount
		}
		fn := w.stdinFn
		w.mu.Unlock()
		status, hold := 0, false
		if fn != nil && !probe {
			status, hold = fn(n, req)
		}
		if hold {
			w.hold(r)
			return
		}
		if status != 0 {
			rw.WriteHeader(status)
			_, _ = r99toolsWrite(rw, `{"error":{"code":"bad_request","message":"stdin failed"}}`)
			return
		}
		written := int64(0)
		if req.Offset != nil {
			written = *req.Offset
		}
		d, _ := base64.StdEncoding.DecodeString(req.Data)
		_, _ = r99toolsWritef(rw, `{"command":{"id":"c1"},"bytesWritten":%d}`, written+int64(len(d)))
	case strings.HasSuffix(p, "/kill"):
		w.mu.Lock()
		w.kills++
		n := w.kills
		fn := w.killStatus
		w.mu.Unlock()
		if fn != nil {
			if st := fn(n); st != 0 {
				rw.WriteHeader(st)
				_, _ = r99toolsWrite(rw, `{"error":{"code":"bad_request","message":"kill failed"}}`)
				return
			}
		}
		_, _ = r99toolsWrite(rw, `{"command":{"id":"c1"}}`)
	case strings.HasSuffix(p, "/logs"):
		rw.Header().Set("Content-Type", "application/x-ndjson")
		rw.WriteHeader(200)
		if f, ok := rw.(http.Flusher); ok {
			f.Flush()
		}
		if w.holdLogs {
			w.hold(r)
		}
	case strings.HasSuffix(p, "/cmd"):
		w.mu.Lock()
		w.cmdBodies = append(w.cmdBodies, body)
		w.mu.Unlock()
		_, _ = r99toolsWrite(rw, `{"command":{"id":"c1","name":"bash","args":[],"cwd":"/","sessionId":"sess","exitCode":null,"startedAt":1}}`)
	case strings.Contains(p, "/cmd/c1"):
		w.mu.Lock()
		w.waits++
		hold := w.holdWait
		failWith := w.waitStatus
		w.mu.Unlock()
		if hold {
			w.hold(r)
			return
		}
		if failWith != 0 {
			rw.WriteHeader(failWith)
			_, _ = r99toolsWrite(rw, `{"error":{"code":"bad_request","message":"wait failed"}}`)
			return
		}
		_, _ = r99toolsWrite(rw, `{"command":{"id":"c1","exitCode":0}}`)
	default:
		rw.WriteHeader(404)
	}
}

// sandbox returns a sandbox on this server; startCancel, when set, makes the
// transport cancel the caller's context once the command POST is answered (TS
// runCommand resolving although the signal aborted during startup).
func (w *stdinWire) sandbox(startCancel func()) *Sandbox {
	w.t.Helper()
	orig := httpinternal.DefaultHTTPClient.Transport
	if startCancel != nil {
		httpinternal.DefaultHTTPClient.Transport = stdinStartCancel{base: http.DefaultTransport, fire: startCancel}
	}
	client := NewAPIClient(w.srv.URL, Credentials{Token: "t", ProjectID: "p"})
	httpinternal.DefaultHTTPClient.Transport = orig
	sb, err := GetSandbox(context.Background(), client, "sb", nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return sb
}

type stdinStartCancel struct {
	base http.RoundTripper
	fire func()
}

func (s stdinStartCancel) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := s.base.RoundTrip(req)
	if err == nil && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/cmd") {
		resp.Body = r100toolsaCancelOnClose{resp.Body, s.fire}
	}
	return resp, err
}

func (w *stdinWire) counts() (kills, waits, stdinData, closes int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range w.stdinBodies {
		var r stdinReq
		_ = json.Unmarshal([]byte(b), &r)
		switch {
		case r.Close:
			closes++
		case r.Data != "":
			stdinData++
		}
	}
	return w.kills, w.waits, stdinData, closes
}

// dataChunks are the decoded bytes of each stdin data request, in arrival order.
func (w *stdinWire) dataChunks() [][]byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out [][]byte
	for _, b := range w.stdinBodies {
		var r stdinReq
		_ = json.Unmarshal([]byte(b), &r)
		if r.Data != "" {
			d, _ := base64.StdEncoding.DecodeString(r.Data)
			out = append(out, d)
		}
	}
	return out
}

func stdinEventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// stdinConsistently checks cond stays true for d (the "has not been sent
// yet" assertions).
func stdinConsistently(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if !cond() {
			t.Fatalf("%s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func spawnStdin(t *testing.T, sb *Sandbox, ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, io.WriteCloser) {
	t.Helper()
	p, err := NewSession(sb).Spawn(ctx, opts)
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if !opts.Stdin {
		return p, nil
	}
	wp, ok := p.(providerutils.WritableSandboxProcess)
	if !ok {
		t.Fatalf("process %T has no stdin", p)
	}
	return p, wp.Stdin()
}

func cmdBodyOf(w *stdinWire) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.cmdBodies) == 0 {
		return ""
	}
	return w.cmdBodies[0]
}

func TestTSVercelSessionSpawnStdin(t *testing.T) {
	bg := context.Background()

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > enables writable stdin and forwards bytes and the abort signal
	t.Run("enables writable stdin and forwards bytes and the abort signal", func(t *testing.T) {
		w := newStdinWire(t)
		ctx, cancel := context.WithCancelCause(bg)
		defer cancel(nil)
		_, stdin := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{
			Command: "cat", Stdin: true, WorkingDirectory: "/work", Env: map[string]string{"EXAMPLE": "value"},
		})
		var cmd struct {
			Command     string            `json:"command"`
			Args        []string          `json:"args"`
			CWD         string            `json:"cwd"`
			Env         map[string]string `json:"env"`
			AttachStdin bool              `json:"attachStdin"`
		}
		if err := json.Unmarshal([]byte(cmdBodyOf(w)), &cmd); err != nil {
			t.Fatal(err)
		}
		if cmd.Command != "bash" || strings.Join(cmd.Args, "|") != "-c|cat" || cmd.CWD != "/work" || cmd.Env["EXAMPLE"] != "value" || !cmd.AttachStdin {
			t.Fatalf("command request = %+v", cmd)
		}
		chunks := [][]byte{{0, 255, 128}, {10}}
		for _, c := range chunks {
			if n, err := stdin.Write(c); err != nil || n != len(c) {
				t.Fatalf("Write = %d, %v", n, err)
			}
		}
		if err := stdin.Close(); err != nil {
			t.Fatal(err)
		}
		got := w.dataChunks()
		if len(got) != 2 || string(got[0]) != string(chunks[0]) || string(got[1]) != string(chunks[1]) {
			t.Fatalf("stdin chunks = %v, want %v", got, chunks)
		}
		kills, waits, _, closes := w.counts()
		if closes != 1 || kills != 0 || waits != 0 {
			t.Fatalf("closes=%d kills=%d waits=%d, want 1 0 0", closes, kills, waits)
		}
		// The abort signal is forwarded to every stdin request: that part of
		// the TS assertion is covered by the in-flight cancellation cases below.
		if _, err := stdin.Write([]byte{1}); err == nil {
			t.Fatal("Write after Close succeeded")
		}
		if _, _, data, _ := w.counts(); data != 2 {
			t.Fatalf("stdin data requests = %d, want 2", data)
		}
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > waits for pending writes before sending more bytes or EOF
	t.Run("waits for pending writes before sending more bytes or EOF", func(t *testing.T) {
		w := newStdinWire(t)
		first, second := make(chan struct{}), make(chan struct{})
		w.stdinFn = func(n int, req stdinReq) (int, bool) {
			switch n {
			case 1:
				<-first
			case 2:
				<-second
			}
			return 0, false
		}
		_, stdin := spawnStdin(t, w.sandbox(nil), bg, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		errs := make(chan error, 3)
		go func() { _, err := stdin.Write([]byte{1}); errs <- err }()
		stdinEventually(t, "first write request", func() bool { _, _, d, _ := w.counts(); return d == 1 })
		go func() { _, err := stdin.Write([]byte{2}); errs <- err }()
		time.Sleep(50 * time.Millisecond)
		go func() { errs <- stdin.Close() }()
		time.Sleep(50 * time.Millisecond)
		stdinConsistently(t, "a second write or EOF was sent while the first write was pending", 100*time.Millisecond, func() bool {
			_, _, d, c := w.counts()
			return d == 1 && c == 0
		})
		close(first)
		stdinEventually(t, "second write request", func() bool { _, _, d, _ := w.counts(); return d == 2 })
		stdinConsistently(t, "EOF was sent while the second write was pending", 100*time.Millisecond, func() bool {
			_, _, _, c := w.counts()
			return c == 0
		})
		close(second)
		for i := 0; i < 3; i++ {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		got := w.dataChunks()
		if len(got) != 2 || got[0][0] != 1 || got[1][0] != 2 {
			t.Fatalf("stdin chunks = %v, want [1] then [2]", got)
		}
		if _, _, _, c := w.counts(); c != 1 {
			t.Fatalf("EOF requests = %d, want 1", c)
		}
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > cancels an in-flight write and rejects queued writes on signal abortion
	t.Run("cancels an in-flight write and rejects queued writes on signal abortion", func(t *testing.T) {
		w := newStdinWire(t)
		w.stdinFn = func(n int, _ stdinReq) (int, bool) { return 0, n == 1 }
		reason := errors.New("input cancelled")
		ctx, cancel := context.WithCancelCause(bg)
		defer cancel(nil)
		_, stdin := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		errs := make(chan error, 2)
		go func() { _, err := stdin.Write([]byte{1}); errs <- err }()
		stdinEventually(t, "first write request", func() bool { _, _, d, _ := w.counts(); return d == 1 })
		go func() { _, err := stdin.Write([]byte{2}); errs <- err }()
		time.Sleep(50 * time.Millisecond)
		cancel(reason)
		for i := 0; i < 2; i++ {
			if err := <-errs; !errors.Is(err, reason) {
				t.Fatalf("write %d = %v, want the abort reason", i, err)
			}
		}
		stdinEventually(t, "one kill", func() bool { k, _, _, _ := w.counts(); return k == 1 })
		kills, _, data, closes := w.counts()
		if data != 1 || closes != 0 || kills != 1 {
			t.Fatalf("data=%d closes=%d kills=%d, want 1 0 1", data, closes, kills)
		}
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > cancels an in-flight close on signal abortion without retrying EOF
	t.Run("cancels an in-flight close on signal abortion without retrying EOF", func(t *testing.T) {
		w := newStdinWire(t)
		w.stdinFn = func(int, stdinReq) (int, bool) { return 0, true }
		reason := errors.New("input cancelled")
		ctx, cancel := context.WithCancelCause(bg)
		defer cancel(nil)
		_, stdin := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		errs := make(chan error, 1)
		go func() { errs <- stdin.Close() }()
		stdinEventually(t, "close request", func() bool { _, _, _, c := w.counts(); return c == 1 })
		cancel(reason)
		if err := <-errs; !errors.Is(err, reason) {
			t.Fatalf("Close = %v, want the abort reason", err)
		}
		stdinEventually(t, "one kill", func() bool { k, _, _, _ := w.counts(); return k == 1 })
		time.Sleep(50 * time.Millisecond)
		kills, _, _, closes := w.counts()
		if closes != 1 || kills != 1 {
			t.Fatalf("close requests=%d kills=%d, want 1 1 (no retried EOF)", closes, kills)
		}
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > handles signal abortion while the command is starting
	t.Run("handles signal abortion while the command is starting", func(t *testing.T) {
		w := newStdinWire(t)
		reason := errors.New("input cancelled")
		ctx, cancel := context.WithCancelCause(bg)
		defer cancel(nil)
		_, stdin := spawnStdin(t, w.sandbox(func() { cancel(reason) }), ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		if _, err := stdin.Write([]byte{1}); !errors.Is(err, reason) {
			t.Fatalf("Write = %v, want the abort reason", err)
		}
		if err := stdin.Close(); !errors.Is(err, reason) {
			t.Fatalf("Close = %v, want the abort reason", err)
		}
		stdinEventually(t, "one kill", func() bool { k, _, _, _ := w.counts(); return k == 1 })
		time.Sleep(50 * time.Millisecond)
		kills, _, data, closes := w.counts()
		if kills != 1 || data != 0 || closes != 0 {
			t.Fatalf("kills=%d data=%d closes=%d, want 1 0 0", kills, data, closes)
		}
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > preserves the abort reason if killing fails and allows an explicit retry
	t.Run("preserves the abort reason if killing fails and allows an explicit retry", func(t *testing.T) {
		w := newStdinWire(t)
		w.holdWait = true
		w.killStatus = func(n int) int {
			if n == 1 {
				return 400
			}
			return 0
		}
		reason := errors.New("input cancelled")
		ctx, cancel := context.WithCancelCause(bg)
		defer cancel(nil)
		p, stdin := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
		waitErr := make(chan error, 1)
		go func() { _, err := p.Wait(); waitErr <- err }()
		stdinEventually(t, "wait request", func() bool { _, wt, _, _ := w.counts(); return wt == 1 })
		cancel(reason)
		if err := <-waitErr; !errors.Is(err, reason) {
			t.Fatalf("Wait = %v, want the abort reason (not the kill failure)", err)
		}
		if _, err := stdin.Write([]byte{1}); !errors.Is(err, reason) {
			t.Fatalf("Write = %v, want the abort reason", err)
		}
		stdinEventually(t, "failed kill", func() bool { k, _, _, _ := w.counts(); return k == 1 })
		kills, waits, _, closes := w.counts()
		if closes != 0 || waits != 1 || kills != 1 {
			t.Fatalf("closes=%d waits=%d kills=%d, want 0 1 1", closes, waits, kills)
		}
		if err := p.Kill(); err != nil {
			t.Fatalf("explicit Kill retry = %v", err)
		}
		if k, _, _, _ := w.counts(); k != 2 {
			t.Fatalf("kills = %d, want 2", k)
		}
	})

	for _, op := range []string{"write", "close"} {
		// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > preserves a %s failure after signal abortion without sending EOF again
		t.Run("preserves a "+op+" failure after signal abortion without sending EOF again", func(t *testing.T) {
			w := newStdinWire(t)
			w.stdinFn = func(int, stdinReq) (int, bool) { return 400, false }
			ctx, cancel := context.WithCancelCause(bg)
			defer cancel(nil)
			_, stdin := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
			var failure error
			if op == "write" {
				_, failure = stdin.Write([]byte{1})
			} else {
				failure = stdin.Close()
			}
			if failure == nil || !strings.Contains(failure.Error(), "stdin failed") {
				t.Fatalf("%s = %v, want the stdin failure", op, failure)
			}
			wantCloses := 0
			if op == "close" {
				wantCloses = 1
			}
			if k, _, _, c := w.counts(); k != 0 || c != wantCloses {
				t.Fatalf("kills=%d closes=%d, want 0 %d", k, c, wantCloses)
			}
			cancel(errors.New("later abort"))
			_, err := stdin.Write([]byte{2})
			if err == nil || err.Error() != failure.Error() {
				t.Fatalf("Write after the abort = %v, want the original failure %v", err, failure)
			}
			stdinEventually(t, "one kill", func() bool { k, _, _, _ := w.counts(); return k == 1 })
			if _, _, _, c := w.counts(); c != wantCloses {
				t.Fatalf("close requests = %d, want %d", c, wantCloses)
			}
		})
	}

	for _, stdin := range []string{"undefined", "false", "true"} {
		// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > kills the running process and cancels wait and logs when stdin is %s
		t.Run("kills the running process and cancels wait and logs when stdin is "+stdin, func(t *testing.T) {
			w := newStdinWire(t)
			w.holdWait, w.holdLogs = true, true
			reason := errors.New("process cancelled")
			ctx, cancel := context.WithCancelCause(bg)
			defer cancel(nil)
			p, in := spawnStdin(t, w.sandbox(nil), ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: stdin == "true"})
			readErr := make(chan error, 2)
			for _, r := range []io.Reader{p.Stdout(), p.Stderr()} {
				go func() { _, err := io.ReadAll(r); readErr <- err }()
			}
			if _, waits, _, _ := w.counts(); waits != 0 {
				t.Fatalf("wait requested before Wait(): %d", waits)
			}
			waitErr := make(chan error, 1)
			go func() { _, err := p.Wait(); waitErr <- err }()
			stdinEventually(t, "wait request", func() bool { _, wt, _, _ := w.counts(); return wt == 1 })
			cancel(reason)
			if err := <-waitErr; !errors.Is(err, reason) {
				t.Fatalf("Wait = %v, want the abort reason", err)
			}
			for i := 0; i < 2; i++ {
				if err := <-readErr; !errors.Is(err, reason) {
					t.Fatalf("output stream read = %v, want the abort reason", err)
				}
			}
			if in != nil {
				if _, err := in.Write([]byte{1}); !errors.Is(err, reason) {
					t.Fatalf("stdin Write = %v, want the abort reason", err)
				}
			}
			stdinEventually(t, "one kill", func() bool { k, _, _, _ := w.counts(); return k == 1 })
			kills, waits, _, closes := w.counts()
			if kills != 1 || closes != 0 || waits != 1 {
				t.Fatalf("kills=%d closes=%d waits=%d, want 1 0 1", kills, closes, waits)
			}
		})
	}

	for _, stdin := range []string{"undefined", "false"} {
		// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > spawn > kills a command aborted during startup when stdin is %s
		t.Run("kills a command aborted during startup when stdin is "+stdin, func(t *testing.T) {
			w := newStdinWire(t)
			reason := errors.New("startup cancelled")
			ctx, cancel := context.WithCancelCause(bg)
			defer cancel(nil)
			p, _ := spawnStdin(t, w.sandbox(func() { cancel(reason) }), ctx, providerutils.SandboxProcessOptions{Command: "sleep 10"})
			stdinEventually(t, "one kill", func() bool { k, _, _, _ := w.counts(); return k == 1 })
			time.Sleep(50 * time.Millisecond)
			if kills, _, _, closes := w.counts(); kills != 1 || closes != 0 {
				t.Fatalf("kills=%d closes=%d, want 1 0", kills, closes)
			}
			if _, err := p.Wait(); !errors.Is(err, reason) {
				t.Fatalf("Wait = %v, want the abort reason", err)
			}
		})
	}
}
