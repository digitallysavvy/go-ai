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
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 117 harness: lifecycle cells of the libfx session. Every operation
// (a prompt whose runtime finishes at once, blocks until its context ends,
// ignores its context until released, fails like an exited peer, or whose
// Emit callback panics; cancel of the last prompt's context; suspend;
// continue; stop; destroy, twice) in every order up to length 3, each started
// on its own goroutine so an operation that waits (a prompt behind an active
// turn) does not stop the next one from being issued. After the sequence the
// stubborn runtime is released, every context is cancelled and the session is
// destroyed. Oracles: every operation and every control finishes (the waits
// are failure nets; nothing measures time); no panic of a caller's callback
// ends the process; a panic of Emit is routed to the turn's error; and no
// goroutine of the session, its turns or the test runtime is left (identity:
// the stack names one of the session's functions).

func r117fLeft() []string {
	buf := make([]byte, 1<<22)
	n := runtime.Stack(buf, true)
	var out []string
	for _, g := range strings.Split(string(buf[:n]), "\n\n") {
		if strings.Contains(g, "fx.(*activeTurn)") || strings.Contains(g, "fx.(*libfxSession)") ||
			strings.Contains(g, "(*mockEngine).Prompt.func") || strings.Contains(g, "r117fMarker") {
			if !strings.Contains(g, "r117fRun") {
				out = append(out, g)
			}
		}
	}
	return out
}

//go:noinline
func r117fMarker(f func()) { f(); runtime.KeepAlive(f) }

func r117fRun(t *testing.T, seq []string) {
	t.Helper()
	name := strings.Join(seq, ",")
	h, m := newMockHarness(t, Settings{})
	rel := make(chan struct{})
	var relOnce sync.Once
	release := func() { relOnce.Do(func() { close(rel) }) }
	defer release()
	var kindMu sync.Mutex
	kind := ""
	m.setRun(func(ctx context.Context, o runtimeOptions) error {
		kindMu.Lock()
		k := kind
		kindMu.Unlock()
		switch k {
		case "block":
			testwait.Recv(t, ctx.Done())
			return context.Cause(ctx)
		case "stubborn":
			r117fMarker(func() { <-rel })
			return nil
		case "error":
			return errors.New("peer exited")
		}
		return nil
	})
	ctx, cancelAll := context.WithCancel(context.Background())
	defer cancelAll()
	sb := newFakeSandbox()
	sess, err := h.DoStart(ctx, startOpts(sb, "r117"))
	if err != nil {
		t.Fatalf("%s: start: %v", name, err)
	}

	var wg sync.WaitGroup
	var cmu sync.Mutex
	var controls []harness.PromptControl
	var cancels []context.CancelFunc
	panicSeen := false
	var pmu sync.Mutex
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
		case <-time.After(20 * time.Millisecond): // proceed with the next operation; the oracle is at the end
		}
	}
	for _, op := range seq {
		switch {
		case strings.HasPrefix(op, "prompt:"):
			k := strings.TrimPrefix(op, "prompt:")
			emit := func(harness.StreamPart) {}
			if k == "emitpanic" {
				k = "fast"
				emit = func(p harness.StreamPart) {
					pmu.Lock()
					panicSeen = true
					pmu.Unlock()
					panic("emit boom")
				}
			}
			kindMu.Lock()
			kind = k
			kindMu.Unlock()
			pctx, cancel := context.WithCancel(ctx)
			cmu.Lock()
			cancels = append(cancels, cancel)
			cmu.Unlock()
			issue(func() {
				c, err := sess.DoPromptTurn(pctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: emit})
				if err == nil {
					cmu.Lock()
					controls = append(controls, c)
					cmu.Unlock()
				}
			})
		case op == "cancel":
			cmu.Lock()
			if n := len(cancels); n > 0 {
				cancels[n-1]()
			}
			cmu.Unlock()
		case op == "suspend":
			issue(func() { _, _ = sess.DoSuspendTurn(ctx) })
		case op == "continue":
			issue(func() {
				c, err := sess.DoContinueTurn(ctx, harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}})
				if err == nil {
					cmu.Lock()
					controls = append(controls, c)
					cmu.Unlock()
				}
			})
		case op == "stop":
			issue(func() { _, _ = sess.DoStop(ctx) })
		case op == "destroy":
			issue(func() { _ = sess.DoDestroy(ctx) })
		}
	}
	// the end: release the stubborn runtime, cancel every context, destroy twice.
	release()
	cmu.Lock()
	for _, c := range cancels {
		c()
	}
	cmu.Unlock()
	net := func(what string, fn func()) {
		d := make(chan struct{})
		go func() { fn(); close(d) }()
		select {
		case <-d:
		case <-time.After(60 * time.Second): // failure net only
			t.Fatalf("%s: %s hangs", name, what)
		}
	}
	net("operations", wg.Wait)
	net("destroy", func() { _ = sess.DoDestroy(context.Background()); _ = sess.DoDestroy(context.Background()) })
	cmu.Lock()
	ctrls := append([]harness.PromptControl(nil), controls...)
	cmu.Unlock()
	for i, c := range ctrls {
		c := c
		net("control done", func() { <-c.Done() })
		_ = i
	}
	pmu.Lock()
	sawPanic := panicSeen
	pmu.Unlock()
	if sawPanic {
		routed := false
		for _, c := range ctrls {
			// the turn's own failure (an abort, an error) wins over the panic;
			// otherwise the panic is the error
			if err := c.Err(); err != nil {
				routed = true
			}
		}
		if !routed && len(ctrls) > 0 {
			t.Errorf("%s: a panic of Emit was not routed to the turn's error", name)
		}
	}
	deadline := time.Now().Add(60 * time.Second) // failure net only
	for {
		left := r117fLeft()
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: goroutines left:\n%s", name, strings.Join(left, "\n\n"))
		}
		runtime.Gosched()
	}
}

func TestR117harnessFxSessionLifecycle(t *testing.T) {
	ops := []string{"prompt:fast", "prompt:block", "prompt:stubborn", "prompt:error", "prompt:emitpanic", "cancel", "suspend", "continue", "stop", "destroy"}
	max := 3
	if testing.Short() {
		max = 2
	}
	total := 0
	var rec func(seq []string)
	rec = func(seq []string) {
		if len(seq) > 0 {
			total++
			r117fRun(t, seq)
			if t.Failed() {
				return
			}
		}
		if len(seq) == max {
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
	t.Logf("r117harness fx session lifecycle: %d sequences (%d operations, length <= %d)", total, len(ops), max)
}

// A panic of Emit on the first part is the turn's error and the turn ends (mutation: delete deliverPart's recover and
// the process ends).
func TestR117harnessFxEmitPanicIsTheTurnsError(t *testing.T) {
	h, m := newMockHarness(t, Settings{})
	m.setRun(func(context.Context, runtimeOptions) error { return nil })
	s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "r117emit"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(context.Background()) //nolint:errcheck
	var mu sync.Mutex
	seen := 0
	c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {
		mu.Lock()
		seen++
		first := seen == 1
		mu.Unlock()
		if first {
			panic("emit boom")
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	cerr := waitDone(t, c)
	mu.Lock()
	defer mu.Unlock()
	if cerr == nil || !strings.Contains(cerr.Error(), "emit boom") {
		t.Fatalf("turn error = %v, want the Emit panic", cerr)
	}
	if seen < 1 {
		t.Fatalf("no part reached Emit")
	}
}

// A panic of the caller's sandbox inside a host tool (here the bash tool) is
// that tool call's failure, not the end of the process (callback sweep: the
// executor runs on the runtime's request goroutine).
func TestR117harnessFxHostToolPanicIsAToolFailure(t *testing.T) {
	h, m := newMockHarness(t, Settings{})
	sb := newFakeSandbox()
	sb.handle = func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
		panic("sandbox boom")
	}
	var mu sync.Mutex
	var toolErr error
	m.setRun(func(_ context.Context, o runtimeOptions) error {
		_, err := invoke(o, "bash", "call-1", map[string]any{"command": "echo hi"})
		mu.Lock()
		toolErr = err
		mu.Unlock()
		return nil
	})
	s, err := h.DoStart(context.Background(), startOpts(sb, "r117tool"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(context.Background()) //nolint:errcheck
	_ = doTurn(t, s, harness.PromptTurnOptions{Prompt: harness.TextPrompt("go")})
	mu.Lock()
	defer mu.Unlock()
	if toolErr == nil || !strings.Contains(toolErr.Error(), "panicked") {
		t.Fatalf("tool error = %v, want the panic as the tool's failure", toolErr)
	}
}

// Anything the turn goroutine calls may panic (the caller's sandbox, an
// engine): the turn ends with the panic as its error and the session is still
// usable.
func TestR117harnessFxTurnPanicIsTheTurnsError(t *testing.T) {
	h, _ := newMockHarness(t, Settings{})
	h.newEngine = func(context.Context, runtimeOptions) (fxEngine, error) { panic("engine boom") }
	s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "r117turn"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(context.Background()) //nolint:errcheck
	c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	if cerr := waitDone(t, c); cerr == nil || !strings.Contains(cerr.Error(), "engine boom") {
		t.Fatalf("turn error = %v", cerr)
	}
}

// The model stream pump is its own goroutine: a panic of the release hook (or
// of the caller's sandbox behind the state store) ends the stream with an
// error instead of the process.
func TestR117harnessFxPumpPanicIsTheStreamsError(t *testing.T) {
	fixtures := responsesFixtures(t, "codex", false)
	h := &transportHarness{turn: newTurnState()}
	network := func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(fixtures[0])), Request: req}, nil
	}
	o := subscriptionOptions(h, "codex", network)
	o.beforeRelease = func(context.Context, int, bool) error { panic("release boom") }
	tr := newTransport(o)
	defer tr.stop()
	_, err := readAll(t, tr, postBody(t, responsesURL("codex"), `{"model":"supplied-model","input":[0]}`, nil))
	if err == nil || !strings.Contains(err.Error(), "release boom") {
		t.Fatalf("stream error = %v, want the panic", err)
	}
}

// Second pass: Emit panics on every part (so also on the final one), with a
// different value each time, with and without a cancelled turn context: the
// turn ends, Err reports the FIRST panic (or the turn's own failure when there
// is one), and later parts still reach Emit (documented: delivery continues).
func TestR117harnessFxEmitPanicEveryPart(t *testing.T) {
	for _, cancelFirst := range []bool{false, true} {
		h, m := newMockHarness(t, Settings{})
		m.setRun(func(ctx context.Context, _ runtimeOptions) error {
			if cancelFirst {
				testwait.Recv(t, ctx.Done())
				return context.Cause(ctx)
			}
			return nil
		})
		s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "r117every"))
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		n := 0
		ctx, cancel := context.WithCancel(context.Background())
		c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {
			mu.Lock()
			n++
			v := n
			mu.Unlock()
			switch v % 3 {
			case 0:
				panic(errors.New("error-value"))
			case 1:
				panic("first-or-later string")
			}
			panic(v)
		}})
		if err != nil {
			t.Fatal(err)
		}
		if cancelFirst {
			cancel()
		}
		cerr := waitDone(t, c)
		mu.Lock()
		parts := n
		mu.Unlock()
		if parts == 0 {
			t.Fatalf("cancel=%v: no part reached Emit", cancelFirst)
		}
		if cerr == nil {
			t.Fatalf("cancel=%v: the turn ended without an error although Emit panicked on %d parts", cancelFirst, parts)
		}
		if !cancelFirst && !strings.Contains(cerr.Error(), "first-or-later string") {
			t.Fatalf("Err = %v, want the first panic", cerr)
		}
		if again := c.Err(); again == nil || again.Error() != cerr.Error() {
			t.Fatalf("Err is not stable: %v then %v", cerr, again)
		}
		cancel()
		_ = s.DoDestroy(context.Background())
	}
}
