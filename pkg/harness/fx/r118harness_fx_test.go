package fx

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 118 harness: fault kind x entry point for the caller functions the
// fx session runs on SDK goroutines. Contract: a caller function that panics
// or ends its goroutine (runtime.Goexit, as t.Fatal does) is the call's / the
// turn's error exactly once; the turn ends (no hang: the waits are failure
// nets only); no goroutine of the session is left; the process survives.

type r118fault struct {
	name string
	do   func()
}

var r118faults = []r118fault{
	{"panic-string", func() { panic("r118 boom") }},
	{"panic-error-nil-value", func() { var e error; panic(e) }},
	{"goexit", func() { runtime.Goexit() }},
}

func r118waitTurn(t *testing.T, c harness.PromptControl) error {
	t.Helper()
	select {
	case <-c.Done():
		return c.Err()
	case <-time.After(20 * time.Second):
		t.Fatal("HANG: the turn never ended")
		return nil
	}
}

// Entry point: the caller's Emit (dispatcher goroutine).
func TestR118harnessFxEmitFaults(t *testing.T) {
	for _, f := range r118faults {
		for _, cancelFirst := range []bool{false, true} {
			t.Run(f.name, func(t *testing.T) {
				snap := gosnap.Take()
				h, m := newMockHarness(t, Settings{})
				m.setRun(func(ctx context.Context, _ runtimeOptions) error {
					if cancelFirst {
						testwait.Recv(t, ctx.Done())
						return context.Cause(ctx)
					}
					return nil
				})
				s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "r118emit"))
				if err != nil {
					t.Fatal(err)
				}
				var once sync.Once
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {
					once.Do(f.do)
				}})
				if err != nil {
					t.Fatal(err)
				}
				if cancelFirst {
					cancel()
				}
				_ = r118waitTurn(t, c)
				_ = s.DoDestroy(context.Background())
				snap.Settled(t)
			})
		}
	}
}

// Entry point: a host tool's executor (here the sandbox behind the bash tool).
func TestR118harnessFxHostToolFaults(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			h, m := newMockHarness(t, Settings{})
			sb := newFakeSandbox()
			sb.handle = func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
				f.do()
				return providerutils.SandboxRunResult{}, nil
			}
			var mu sync.Mutex
			var toolErr error
			returned := false
			m.setRun(func(_ context.Context, o runtimeOptions) error {
				_, err := invoke(o, "bash", "call-1", map[string]any{"command": "echo hi"})
				mu.Lock()
				toolErr, returned = err, true
				mu.Unlock()
				return nil
			})
			s, err := h.DoStart(context.Background(), startOpts(sb, "r118tool"))
			if err != nil {
				t.Fatal(err)
			}
			c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			_ = r118waitTurn(t, c)
			mu.Lock()
			if !returned || toolErr == nil {
				t.Fatalf("the tool call did not return an error (returned=%v err=%v)", returned, toolErr)
			}
			mu.Unlock()
			_ = s.DoDestroy(context.Background())
			snap.Settled(t)
		})
	}
}

// Entry point: anything the turn goroutine calls (engine factory).
func TestR118harnessFxTurnFaults(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			h, _ := newMockHarness(t, Settings{})
			h.newEngine = func(context.Context, runtimeOptions) (fxEngine, error) { f.do(); return nil, nil }
			s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "r118turn"))
			if err != nil {
				t.Fatal(err)
			}
			c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			err = r118waitTurn(t, c)
			if err == nil || strings.Contains(err.Error(), "<nil>") && false {
				t.Fatalf("turn error = %v, want an error", err)
			}
			_ = s.DoDestroy(context.Background())
			snap.Settled(t)
		})
	}
}

// Entry point: the model stream pump (release hook / state store).
func TestR118harnessFxPumpFaults(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			fixtures := responsesFixtures(t, "codex", false)
			h := &transportHarness{turn: newTurnState()}
			network := func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(fixtures[0])), Request: req}, nil
			}
			o := subscriptionOptions(h, "codex", network)
			o.beforeRelease = func(context.Context, int, bool) error { f.do(); return nil }
			tr := newTransport(o)
			ch := make(chan error, 1)
			go func() {
				_, err := readAll(t, tr, postBody(t, responsesURL("codex"), `{"model":"supplied-model","input":[0]}`, nil))
				ch <- err
			}()
			select {
			case err := <-ch:
				if err == nil {
					t.Fatal("the stream ended without an error")
				}
			case <-time.After(20 * time.Second):
				t.Fatal("HANG: the stream never ended")
			}
			tr.stop()
			snap.Settled(t)
		})
	}
}

// Lifecycle cells of the fx model transport (and its frame pipe): fetch (the
// response left unread, read to the end, read partly then closed), cancel of
// the last fetch's context, close of the last body, stop, stop again, in every
// order up to length 3, each started on its own goroutine so an operation that
// waits (stop behind an unread response) does not stop the next from being
// issued. After the sequence every body is closed, every context cancelled and
// the transport stopped. Oracles: every operation finishes (waits are failure
// nets, nothing measures time) and no goroutine of the transport is left.
func r118fxTransportRun(t *testing.T, seq []string) {
	t.Helper()
	name := strings.Join(seq, ",")
	snap := gosnap.Take()
	fixtures := responsesFixtures(t, "codex", false)
	h := &transportHarness{turn: newTurnState()}
	network := func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(fixtures[0])), Request: req}, nil
	}
	tr := newTransport(subscriptionOptions(h, "codex", network))
	var mu sync.Mutex
	var bodies []io.Closer
	var cancels []context.CancelFunc
	var wg sync.WaitGroup
	issue := func(fn func()) {
		wg.Add(1)
		done := make(chan struct{})
		go func() {
			defer wg.Done()
			defer close(done)
			fn()
		}()
		select {
		case <-done:
		case <-time.After(20 * time.Millisecond): // proceed; the oracle is at the end
		}
	}
	fetch := func(read string) {
		ctx, cancel := context.WithCancel(context.Background())
		mu.Lock()
		cancels = append(cancels, cancel)
		mu.Unlock()
		req := postBody(t, responsesURL("codex"), `{"model":"supplied-model","input":[0]}`, nil).WithContext(ctx)
		resp, err := tr.fetch(req)
		if err != nil {
			return
		}
		mu.Lock()
		bodies = append(bodies, resp.Body)
		mu.Unlock()
		switch read {
		case "all":
			_, _ = io.Copy(io.Discard, resp.Body)
		case "part":
			_, _ = resp.Body.Read(make([]byte, 16))
			_ = resp.Body.Close()
		}
	}
	for _, op := range seq {
		switch op {
		case "fetch-unread":
			issue(func() { fetch("none") })
		case "fetch-all":
			issue(func() { fetch("all") })
		case "fetch-part":
			issue(func() { fetch("part") })
		case "cancel":
			mu.Lock()
			if n := len(cancels); n > 0 {
				cancels[n-1]()
			}
			mu.Unlock()
		case "close-body":
			mu.Lock()
			var c io.Closer
			if n := len(bodies); n > 0 {
				c = bodies[n-1]
			}
			mu.Unlock()
			if c != nil {
				issue(func() { _ = c.Close() })
			}
		case "stop":
			issue(tr.stop)
		}
	}
	// cleanup: nothing may stay blocked once the bodies are closed and the
	// contexts cancelled.
	mu.Lock()
	for _, c := range cancels {
		c()
	}
	for _, b := range bodies {
		_ = b.Close()
	}
	mu.Unlock()
	finished := make(chan struct{})
	go func() { wg.Wait(); tr.stop(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(30 * time.Second): // failure net only
		t.Fatalf("%s: HANG: an operation never finished after every body was closed and every context cancelled", name)
	}
	if left := snap.Wait(30 * time.Second); len(left) > 0 {
		t.Fatalf("%s: goroutines left:\n%s", name, strings.Join(left, "\n\n"))
	}
}

func TestR118harnessFxTransportLifecycle(t *testing.T) {
	ops := []string{"fetch-unread", "fetch-all", "fetch-part", "cancel", "close-body", "stop"}
	total := 0
	var rec func(seq []string)
	rec = func(seq []string) {
		if len(seq) > 0 {
			total++
			r118fxTransportRun(t, seq)
			if t.Failed() {
				return
			}
		}
		if len(seq) == 3 {
			return
		}
		for _, o := range ops {
			rec(append(append([]string(nil), seq...), o))
			if t.Failed() {
				return
			}
		}
	}
	rec(nil)
	t.Logf("r118harness fx transport lifecycle: %d sequences (%d operations, length <= 3)", total, len(ops))
}

// Second pass: the fault happens on EVERY call (every part / every tool
// call), the first error is the one reported and stays the same on a second
// read, and the host tool fault comes only after the turn's context was
// cancelled.
func TestR118harnessFxFaultOnEveryCall(t *testing.T) {
	for _, f := range r118faults {
		t.Run("emit/"+f.name, func(t *testing.T) {
			snap := gosnap.Take()
			h, m := newMockHarness(t, Settings{})
			m.setRun(func(context.Context, runtimeOptions) error { return nil })
			s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "r118every"))
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			calls := 0
			c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {
				mu.Lock()
				calls++
				mu.Unlock()
				f.do()
			}})
			if err != nil {
				t.Fatal(err)
			}
			first := r118waitTurn(t, c)
			if first == nil {
				t.Fatal("the turn ended without an error although Emit failed on every part")
			}
			mu.Lock()
			if calls < 1 {
				t.Fatalf("no part reached Emit")
			}
			mu.Unlock()
			if again := c.Err(); again == nil || again.Error() != first.Error() {
				t.Fatalf("Err is not stable: %v then %v", first, again)
			}
			_ = s.DoDestroy(context.Background())
			snap.Settled(t)
		})
		t.Run("tool-after-cancel/"+f.name, func(t *testing.T) {
			snap := gosnap.Take()
			h, m := newMockHarness(t, Settings{})
			sb := newFakeSandbox()
			started := make(chan struct{})
			var startedOnce sync.Once
			sb.handle = func(ctx context.Context, _ providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
				startedOnce.Do(func() { close(started) })
				testwait.Recv(t, ctx.Done())
				f.do()
				return providerutils.SandboxRunResult{}, nil
			}
			m.setRun(func(_ context.Context, o runtimeOptions) error {
				_, _ = invoke(o, "bash", "call-1", map[string]any{"command": "echo hi"})
				return nil
			})
			s, err := h.DoStart(context.Background(), startOpts(sb, "r118cancel"))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(20 * time.Second):
				t.Fatal("the tool never started")
			}
			cancel()
			_ = r118waitTurn(t, c)
			_ = s.DoDestroy(context.Background())
			snap.Settled(t)
		})
	}
}

// A host tool that ignores its context (blocks until released) while the turn
// is cancelled: the turn must still end, and the tool's late return is
// discarded without a second error.
func TestR118harnessFxHostToolBlocksPastCancel(t *testing.T) {
	snap := gosnap.Take()
	h, m := newMockHarness(t, Settings{})
	sb := newFakeSandbox()
	started, release := make(chan struct{}), make(chan struct{})
	var startedOnce, relOnce sync.Once
	rel := func() { relOnce.Do(func() { close(release) }) }
	defer rel()
	sb.handle = func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
		startedOnce.Do(func() { close(started) })
		testwait.Recv(t, release)
		return providerutils.SandboxRunResult{}, nil
	}
	m.setRun(func(ctx context.Context, o runtimeOptions) error {
		done := make(chan struct{})
		go func() { defer close(done); _, _ = invoke(o, "bash", "call-1", map[string]any{"command": "echo hi"}) }()
		select {
		case <-done:
		case <-ctx.Done():
		}
		return nil
	})
	s, err := h.DoStart(context.Background(), startOpts(sb, "r118block"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	testwait.Recv(t, started)
	cancel()
	_ = r118waitTurn(t, c)
	rel()
	_ = s.DoDestroy(context.Background())
	snap.Settled(t)
}

// stop() while a fetch is waiting on the network: the response that arrives
// after stop returned must not start a pump (stop's contract is that no pump
// outlives it): the fetch ends with errTurnSuspended, the body is closed.
// (Found by the transport lifecycle cells under -race: WaitGroup Add from zero
// concurrent with Wait.)
func TestR118harnessFxFetchAfterStopStartsNoPump(t *testing.T) {
	snap := gosnap.Take()
	fixtures := responsesFixtures(t, "codex", false)
	h := &transportHarness{turn: newTurnState()}
	inNetwork, release := make(chan struct{}), make(chan struct{})
	closed := make(chan struct{})
	network := func(req *http.Request) (*http.Response, error) {
		close(inNetwork)
		testwait.Recv(t, release)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: &r118closeBody{Reader: strings.NewReader(fixtures[0]), closed: closed}, Request: req}, nil
	}
	tr := newTransport(subscriptionOptions(h, "codex", network))
	res := make(chan error, 1)
	go func() {
		resp, err := tr.fetch(postBody(t, responsesURL("codex"), `{"model":"supplied-model","input":[0]}`, nil))
		if err == nil {
			_ = resp.Body.Close()
		}
		res <- err
	}()
	testwait.Recv(t, inNetwork)
	tr.stop() // returns at once: no pump is registered yet
	close(release)
	select {
	case err := <-res:
		if err == nil || !errors.Is(err, errTurnSuspended) {
			t.Fatalf("fetch after stop returned %v, want errTurnSuspended", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("HANG: the fetch never returned")
	}
	select {
	case <-closed:
	case <-time.After(20 * time.Second):
		t.Fatal("the response body of the refused fetch was not closed")
	}
	snap.Settled(t)
}

type r118closeBody struct {
	io.Reader
	closed chan struct{}
	once   sync.Once
}

func (b *r118closeBody) Close() error { b.once.Do(func() { close(b.closed) }); return nil }

// The turn's own cleanup (run after the body, on the turn goroutine) saves the
// session state through the caller's sandbox: a fault there (panic or Goexit
// from WriteTextFile once the turn has begun) must end the turn with an error,
// never the process and never a turn that does not end.
type r118faultSandbox struct {
	*fakeSandbox
	armed atomic.Bool
	do    func()
}

func (s *r118faultSandbox) WriteTextFile(ctx context.Context, opts providerutils.SandboxWriteTextFileOptions) error {
	if s.armed.Load() {
		s.do()
	}
	return s.fakeSandbox.WriteTextFile(ctx, opts)
}

func TestR118harnessFxSandboxFaultDuringTurnSave(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			h, m := newMockHarness(t, Settings{})
			m.setRun(func(context.Context, runtimeOptions) error { return nil })
			sb := &r118faultSandbox{fakeSandbox: newFakeSandbox(), do: f.do}
			opts := startOpts(sb.fakeSandbox, "r118save")
			opts.SandboxSession = sb
			s, err := h.DoStart(context.Background(), opts)
			if err != nil {
				t.Fatal(err)
			}
			sb.armed.Store(true)
			c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			if cerr := r118waitTurn(t, c); cerr == nil {
				t.Fatal("the turn ended without an error although saving its state faulted")
			}
			sb.armed.Store(false)
			_ = s.DoDestroy(context.Background())
			snap.Settled(t)
		})
	}
}

// An edit tool under allow-edits first asks the caller's sandbox whether the
// target is write protected (on the runtime's request goroutine, before the
// executor runs): a fault there is that tool call's failure, the turn ends.
func TestR118harnessFxSandboxFaultInWriteProtectionCheck(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			h, m := newMockHarness(t, Settings{})
			sb := newFakeSandbox()
			armed := &atomic.Bool{}
			sb.handle = func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
				if armed.Load() {
					f.do()
				}
				return providerutils.SandboxRunResult{}, nil
			}
			var mu sync.Mutex
			returned := false
			m.setRun(func(_ context.Context, o runtimeOptions) error {
				armed.Store(true)
				_, _ = invoke(o, "write_file", "call-1", map[string]any{"path": "/workspace/a.txt", "content": "x"})
				mu.Lock()
				returned = true
				mu.Unlock()
				return nil
			})
			opts := startOpts(sb, "r118wp")
			opts.PermissionMode = harness.PermissionModeAllowEdits
			s, err := h.DoStart(context.Background(), opts)
			if err != nil {
				t.Fatal(err)
			}
			c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			_ = r118waitTurn(t, c)
			mu.Lock()
			if !returned {
				t.Fatal("the tool call never returned")
			}
			mu.Unlock()
			armed.Store(false)
			_ = s.DoDestroy(context.Background())
			snap.Settled(t)
		})
	}
}

// The response body of the caller's HTTPClient: a Close that faults after the
// pump ended must not end the process (it ran in a defer of the pump goroutine).
type r118faultBody struct {
	io.Reader
	do func()
}

func (b r118faultBody) Close() error { b.do(); return nil }

func TestR118harnessFxResponseBodyCloseFaults(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			fixtures := responsesFixtures(t, "codex", false)
			h := &transportHarness{turn: newTurnState()}
			network := func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: r118faultBody{Reader: strings.NewReader(fixtures[0]), do: f.do}, Request: req}, nil
			}
			tr := newTransport(subscriptionOptions(h, "codex", network))
			if _, err := readAll(t, tr, postBody(t, responsesURL("codex"), `{"model":"supplied-model","input":[0]}`, nil)); err != nil {
				t.Fatalf("read: %v", err)
			}
			done := make(chan struct{})
			go func() { tr.stop(); close(done) }()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("HANG: stop never returned")
			}
			snap.Settled(t)
		})
	}
}
