package bridgetest

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// LifecycleReconnect is the short reconnect budget the lifecycle cells use.
func LifecycleReconnect() bridge.ReconnectOptions {
	return bridge.ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: 40 * time.Millisecond}
}

// SessionFactory builds the adapter session under test on an opened channel.
type SessionFactory func(t *testing.T, ch *bridge.Channel) harness.Session

// LifecycleOptions tunes the cells to the adapter's bridge dialect.
type LifecycleOptions struct {
	// StampStartID tags emitted frames with the turn's startId (claude-code).
	StampStartID bool
	// FinishAfterError: the bridge emits finish after an error frame (its
	// finally block); false when the bridge ends a failed turn with the error.
	FinishAfterError bool
	// Dialect, when set, is called once per cell with the fake bridge before
	// the session is built, so the adapter's bridge behaviour (what it does
	// after a stop / destroy frame) can be installed with MemBridge.OnHostFrame.
	Dialect func(mb *MemBridge)
	// Skip lists cells that do not apply to the adapter's design, with the
	// reason in the caller's comment (e.g. acp refuses DoDetach during a turn
	// and leaves the turn to a suspend, as the session layer does).
	Skip []string
	// DrainAbortedTurn: the adapter keeps an aborted turn active until the
	// bridge's finish or exit (opencode, as TS), so a cell that aborts a turn
	// whose start frame was sent must emit that finish before the next call.
	DrainAbortedTurn bool
}

const lcWait = 3 * time.Second

func lcFinish() map[string]any {
	return map[string]any{
		"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
		"totalUsage": map[string]any{"inputTokens": map[string]any{"total": 1}, "outputTokens": map[string]any{"total": 1}},
	}
}

type lcEnv struct {
	t    *testing.T
	mb   *MemBridge
	ch   *bridge.Channel
	sess harness.Session
}

func lcNew(t *testing.T, f SessionFactory, o LifecycleOptions) *lcEnv {
	t.Helper()
	mb := NewMemBridge()
	mb.StampStartID(o.StampStartID)
	if o.Dialect != nil {
		o.Dialect(mb)
	}
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	return &lcEnv{t: t, mb: mb, ch: ch, sess: f(t, ch)}
}

// prompt starts a turn; it fails the test when the call does not return in lcWait.
func (e *lcEnv) prompt(ctx context.Context, emit harness.EmitFunc) (harness.PromptControl, error) {
	e.t.Helper()
	if emit == nil {
		emit = func(harness.StreamPart) {}
	}
	type res struct {
		c   harness.PromptControl
		err error
	}
	ch := make(chan res, 1)
	go func() {
		c, err := e.sess.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: emit})
		ch <- res{c, err}
	}()
	select {
	case r := <-ch:
		return r.c, r.err
	case <-time.After(lcWait):
		e.t.Fatal("DoPromptTurn blocked: a hang is a failure")
		return nil, nil
	}
}

// done waits for the control's Done and returns its error.
func (e *lcEnv) done(c harness.PromptControl, what string) error {
	e.t.Helper()
	select {
	case <-c.Done():
		return c.Err()
	case <-time.After(lcWait):
		e.t.Fatalf("%s: Done never closed", what)
		return nil
	}
}

// nextWorks starts one more turn and finishes it: the session must not be wedged.
func (e *lcEnv) nextWorks(what string) {
	e.t.Helper()
	before := e.mb.SentCount("start")
	c, err := e.prompt(context.Background(), nil)
	if err != nil {
		e.t.Fatalf("%s: next prompt failed: %v", what, err)
	}
	if !e.mb.WaitSent("start", before+1, lcWait) {
		e.t.Fatalf("%s: next prompt sent no start frame", what)
	}
	select {
	case <-c.Done():
		e.t.Fatalf("%s: the next turn settled before any bridge event for it (a stale event of the previous turn ended it): err=%v", what, c.Err())
	default:
	}
	e.mb.Emit(lcFinish())
	if err := e.done(c, what+" next turn"); err != nil {
		e.t.Fatalf("%s: next turn error: %v", what, err)
	}
}

// compactOK checks a compaction after a finished turn is neither blocked nor
// refused as "during an active turn".
func (e *lcEnv) compactOK(what string) {
	e.t.Helper()
	deadline := time.Now().Add(lcWait)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		ch := make(chan error, 1)
		go func() { ch <- e.sess.DoCompact(ctx, "") }()
		var err error
		select {
		case err = <-ch:
		case <-time.After(lcWait):
			cancel()
			e.t.Fatalf("%s: DoCompact ignored its context and blocked", what)
		}
		cancel()
		// A turn that is still draining its last events is legitimately
		// "active" for a moment; it must not stay so.
		if err == nil || !strings.Contains(err.Error(), "active turn") {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("%s: compaction refused as active turn although the turn finished: %v", what, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// settle waits until the channel's reader has taken every frame emitted so far.
func (e *lcEnv) settle() {
	e.t.Helper()
	deadline := time.Now().Add(lcWait)
	for e.ch.LastSeenEventID() < e.mb.LastSeq() {
		if time.Now().After(deadline) {
			e.t.Fatal("channel never read the emitted frame")
		}
		time.Sleep(100 * time.Microsecond)
	}
}

func (e *lcEnv) destroy(what string) {
	e.t.Helper()
	for i := 0; i < 2; i++ { // idempotent
		ch := make(chan error, 1)
		go func() { ch <- e.sess.DoDestroy(context.Background()) }()
		select {
		case <-ch:
		case <-time.After(lcWait):
			e.t.Fatalf("%s: DoDestroy #%d blocked", what, i+1)
		}
	}
	select {
	case <-e.ch.Done():
	case <-time.After(lcWait):
		e.t.Fatalf("%s: channel still open after DoDestroy", what)
	}
}

// harnessGoroutines returns the stacks of goroutines that run code of
// pkg/harness (other than the test goroutine itself and this file).
func harnessGoroutines() []string {
	buf := make([]byte, 1<<22)
	buf = buf[:runtime.Stack(buf, true)]
	var out []string
	for _, blk := range strings.Split(string(buf), "\n\n") {
		if !strings.Contains(blk, "go-ai/pkg/harness") && !strings.Contains(blk, "go-ai/pkg/internal") {
			continue
		}
		if strings.Contains(blk, "testing.tRunner") || strings.Contains(blk, "bridgetest.lcWaitLeak") || strings.Contains(blk, "runtime.Stack") {
			continue
		}
		out = append(out, blk)
	}
	return out
}

func lcSnapshot() map[string]bool {
	m := map[string]bool{}
	for _, b := range harnessGoroutines() {
		m[strings.SplitN(b, "[", 2)[0]] = true
	}
	return m
}

func lcWaitLeak(t *testing.T, before map[string]bool, what string) {
	t.Helper()
	deadline := time.Now().Add(lcWait)
	var left []string
	for {
		left = left[:0]
		for _, b := range harnessGoroutines() {
			if !before[strings.SplitN(b, "[", 2)[0]] {
				left = append(left, b)
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %d goroutine(s) started by the session still running:\n%s", what, len(left), strings.Join(left, "\n\n"))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// RunSessionLifecycle runs the lifecycle cells (exit event x next-call check)
// against one adapter session type. Every cell asserts: the turn settles with
// a definite result, the next call works or fails immediately, a compaction
// after a finished turn is not refused, Destroy returns and is idempotent,
// and no goroutine started by the session survives.
func RunSessionLifecycle(t *testing.T, f SessionFactory, o LifecycleOptions) {
	cell := func(name string, fn func(e *lcEnv)) {
		t.Run(name, func(t *testing.T) {
			for _, s := range o.Skip {
				if s == name {
					t.Skipf("cell %q does not apply to this adapter", name)
				}
			}
			before := lcSnapshot()
			e := lcNew(t, f, o)
			fn(e)
			e.destroy(name)
			lcWaitLeak(t, before, name)
		})
	}

	cell("finish", func(e *lcEnv) {
		baseline := e.ch.CloseHandlerCount()
		defer func() {
			// every finished turn removed the close handler it registered
			if n := e.ch.CloseHandlerCount(); n != baseline {
				t.Errorf("close handlers after finished turns = %d, want %d: a turn leaves its OnClose handler registered", n, baseline)
			}
		}()
		c, err := e.prompt(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		e.mb.Emit(lcFinish())
		if err := e.done(c, "finish"); err != nil {
			t.Fatal(err)
		}
		e.compactOK("finish")
		e.nextWorks("finish")
	})

	cell("error-then-finish", func(e *lcEnv) {
		c, err := e.prompt(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		e.mb.Emit(map[string]any{"type": "error", "error": map[string]any{"name": "Error", "message": "boom"}})
		if e.done(c, "error") == nil {
			t.Fatal("bridge error frame settled the turn without an error")
		}
		if o.FinishAfterError {
			// The bridge's finally-block finish is a separate message, read
			// after the host settled the turn.
			e.mb.Emit(lcFinish())
		}
		e.settle()
		e.nextWorks("error")
		e.compactOK("error")
	})

	cell("abort-late-finish-then-immediate-next", func(e *lcEnv) {
		ctx, cancel := context.WithCancel(context.Background())
		c, err := e.prompt(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		cancel()
		_ = e.done(c, "abort-late-finish")
		e.mb.WaitSent("abort", 1, lcWait)
		e.mb.Emit(lcFinish()) // the bridge finishes the aborted turn after the host settled it
		e.settle()
		time.Sleep(50 * time.Millisecond)
		e.nextWorks("abort-late-finish")
	})

	cell("error-no-finish", func(e *lcEnv) {
		c, err := e.prompt(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		e.mb.Emit(map[string]any{"type": "error", "error": map[string]any{"name": "Error", "message": "boom"}})
		if e.done(c, "error-no-finish") == nil {
			t.Fatal("error frame settled without an error")
		}
		if o.FinishAfterError {
			e.mb.Emit(lcFinish())
			e.settle()
		}
		e.compactOK("error-no-finish")
		e.nextWorks("error-no-finish")
	})

	cell("malformed-frame", func(e *lcEnv) {
		c, err := e.prompt(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		e.mb.EmitRaw([]byte("{not json"))
		_ = e.done(c, "malformed")
		e.mb.Emit(lcFinish())
		e.settle()
		e.nextWorks("malformed")
	})

	cell("start-send-fails", func(e *lcEnv) {
		var fail atomic.Bool
		fail.Store(true)
		e.mb.FailSends(func(ft string) error {
			if ft == "start" && fail.Load() {
				return errors.New("write failed")
			}
			return nil
		})
		c, err := e.prompt(context.Background(), nil)
		if err == nil && c != nil {
			// a queued send: the turn must still settle once the channel gives up
			e.mb.Drop(1006, "x")
			_ = e.done(c, "start-send-fails")
		}
		fail.Store(false)
		e.mb.FailSends(nil)
		e.mb.RefuseConnections(nil)
		e.nextWorksOrFast("start-send-fails")
	})

	cell("start-send-fails-closed-channel", func(e *lcEnv) {
		e.ch.Close()
		<-e.ch.Done()
		c, err := e.prompt(context.Background(), nil)
		if err == nil {
			if e := e.done(c, "closed-channel"); e == nil {
				t.Fatal("turn on a closed channel settled without an error")
			}
		}
		// A second call must fail at once too, not wait for the first.
		c2, err2 := e.prompt(context.Background(), nil)
		if err2 == nil {
			_ = e.done(c2, "closed-channel second")
		}
		e.compactOK("closed-channel")
	})

	cell("peer-eof-mid-turn", func(e *lcEnv) {
		c, err := e.prompt(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		e.mb.RefuseConnections(errors.New("peer gone"))
		e.mb.Drop(1006, "eof")
		if e.done(c, "peer-eof") == nil {
			t.Fatal("peer exit mid-turn settled without an error")
		}
		c2, err2 := e.prompt(context.Background(), nil)
		if err2 == nil {
			_ = e.done(c2, "after peer exit")
		}
		e.compactOK("peer-eof")
	})

	cell("ctx-cancel-mid-turn", func(e *lcEnv) {
		ctx, cancel := context.WithCancel(context.Background())
		c, err := e.prompt(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		cancel()
		if e.done(c, "abort") == nil {
			t.Fatal("aborted turn settled without an error")
		}
		if !e.mb.WaitSent("abort", 1, lcWait) {
			t.Fatal("no abort frame sent")
		}
		e.mb.Emit(lcFinish()) // the bridge's finally-block finish
		e.settle()
		e.compactOK("abort")
		e.nextWorks("abort")
	})

	cell("ctx-cancel-no-finish-next-bounded", func(e *lcEnv) {
		ctx, cancel := context.WithCancel(context.Background())
		c, err := e.prompt(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		cancel()
		_ = e.done(c, "abort2")
		// The bridge never finishes: the next call must return by its own deadline.
		dctx, dcancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer dcancel()
		c2, err2 := e.prompt(dctx, nil)
		if err2 == nil {
			e.mb.Emit(lcFinish())
			_ = e.done(c2, "abort2 next")
		}
	})

	cell("ctx-already-cancelled", func(e *lcEnv) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		c, err := e.prompt(ctx, nil)
		if err == nil {
			if e.done(c, "pre-cancelled") == nil {
				t.Fatal("pre-cancelled turn settled without an error")
			}
			if o.DrainAbortedTurn {
				e.mb.WaitSent("start", 1, lcWait)
				e.mb.Emit(lcFinish())
				e.settle()
			}
		}
		e.compactOK("pre-cancelled")
		e.nextWorks("pre-cancelled")
	})

	cell("ctx-deadline-mid-turn", func(e *lcEnv) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		defer cancel()
		c, err := e.prompt(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if e.done(c, "deadline") == nil {
			t.Fatal("deadline turn settled without an error")
		}
		e.mb.Emit(lcFinish())
		e.settle()
		e.nextWorks("deadline")
	})

	cell("emit-panics", func(e *lcEnv) {
		c, err := e.prompt(context.Background(), func(p harness.StreamPart) { panic("callback panic") })
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		e.mb.Emit(map[string]any{"type": "text-start", "id": "1"})
		e.mb.Emit(map[string]any{"type": "text-delta", "id": "1", "delta": "x"})
		e.mb.Emit(lcFinish())
		_ = e.done(c, "emit-panics")
		e.nextWorks("emit-panics")
	})

	cell("next-call-from-callback", func(e *lcEnv) {
		var inner atomic.Pointer[harness.PromptControl]
		started := make(chan struct{})
		var once atomic.Bool
		c, err := e.prompt(context.Background(), func(p harness.StreamPart) {
			if p.PartType() == harness.PartTypeFinish && once.CompareAndSwap(false, true) {
				// second call started from inside the callback of the first
				c2, err := e.sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("again"), Emit: func(harness.StreamPart) {}})
				if err == nil {
					inner.Store(&c2)
				}
				close(started)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		e.mb.Emit(lcFinish())
		_ = e.done(c, "callback")
		select {
		case <-started:
		case <-time.After(lcWait):
			t.Fatal("second call from inside a callback blocked")
		}
		if p := inner.Load(); p != nil {
			e.mb.WaitSent("start", 2, lcWait)
			e.mb.Emit(lcFinish())
			_ = e.done(*p, "callback inner")
		}
	})

	cell("destroy-mid-turn", func(e *lcEnv) {
		c, err := e.prompt(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		e.destroy("destroy-mid-turn")
		if e.done(c, "destroy-mid-turn") == nil {
			t.Fatal("turn killed by Destroy settled without an error")
		}
		// stop / detach after destroy fail at once.
		for name, fn := range map[string]func() error{
			"stop":   func() error { _, err := e.sess.DoStop(context.Background()); return err },
			"detach": func() error { _, err := e.sess.DoDetach(context.Background()); return err },
		} {
			ch := make(chan error, 1)
			go func() { ch <- fn() }()
			select {
			case <-ch:
			case <-time.After(lcWait):
				t.Fatalf("%s after destroy blocked", name)
			}
		}
		c2, err2 := e.prompt(context.Background(), nil)
		if err2 == nil {
			_ = e.done(c2, "prompt after destroy")
		}
	})

	cell("detach-mid-turn", func(e *lcEnv) {
		c, err := e.prompt(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		dch := make(chan error, 1)
		go func() { _, err := e.sess.DoDetach(context.Background()); dch <- err }()
		select {
		case <-dch:
		case <-time.After(lcWait):
			t.Fatal("DoDetach blocked")
		}
		_ = e.done(c, "detach-mid-turn")
	})

	cell("stop-mid-turn", func(e *lcEnv) {
		c, err := e.prompt(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, lcWait)
		sch := make(chan error, 1)
		go func() { _, err := e.sess.DoStop(context.Background()); sch <- err }()
		if !e.mb.WaitSent("stop", 1, lcWait) {
			t.Fatal("no stop frame")
		}
		e.mb.Emit(map[string]any{"type": "bridge-stop", "data": map[string]any{}})
		select {
		case <-sch:
		case <-time.After(lcWait):
			t.Fatal("DoStop blocked after the bridge replied")
		}
		_ = e.done(c, "stop-mid-turn")
	})

	cell("abort-races-finish", func(e *lcEnv) {
		for i := 0; i < 20; i++ {
			n := e.mb.SentCount("start")
			ctx, cancel := context.WithCancel(context.Background())
			c, err := e.prompt(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			e.mb.WaitSent("start", n+1, lcWait)
			start := make(chan struct{})
			fin := make(chan struct{})
			go func() { <-start; cancel() }()
			go func() { <-start; e.mb.Emit(lcFinish()); close(fin) }()
			close(start)
			<-fin
			_ = e.done(c, "abort-races-finish")
			e.settle() // the racing finish has been read: a later one is a different turn's
			e.compactOK("abort-races-finish")
			// A late finish of the aborted turn may still be queued; the next
			// prompt must start and settle on its own finish.
			c2, err2 := e.prompt(context.Background(), nil)
			if err2 != nil {
				t.Fatalf("iteration %d: next prompt after abort race failed: %v", i, err2)
			}
			e.mb.WaitSent("start", n+2, lcWait)
			e.mb.Emit(lcFinish())
			_ = e.done(c2, "abort-races-finish next")
		}
	})
}

// nextWorksOrFast: the next call either works, or fails at once.
func (e *lcEnv) nextWorksOrFast(what string) {
	e.t.Helper()
	before := e.mb.SentCount("start")
	c, err := e.prompt(context.Background(), nil)
	if err != nil {
		return
	}
	if !e.mb.WaitSent("start", before+1, lcWait) {
		// The channel may be closed (send queued); the turn must settle.
		if e.ch.IsClosed() {
			_ = e.done(c, what+" next")
			return
		}
		e.t.Fatalf("%s: next prompt sent no start", what)
	}
	e.mb.Emit(lcFinish())
	_ = e.done(c, what+" next")
}
