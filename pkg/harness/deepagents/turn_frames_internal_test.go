package deepagents

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// The deepagents wire has no turn id (same as codex): a frame belongs to the turn that was live when
// the bridge wrote it, and the stream is one ordered sequence. A turn therefore
// owns the frames after its start and none before it. The session keeps that
// boundary exact: a cancelled turn still owes its terminal frame, the next
// prompt waits (bounded) until it was read, and a frame the channel read before
// a turn began is never replayed into it (by seq, malformed frames included).

type tfConn struct {
	in     chan []byte
	closed chan struct{}
	drop   chan struct{}
	once   sync.Once
}

func (c *tfConn) Receive() ([]byte, error) {
	select {
	case m := <-c.in:
		return m, nil
	case <-c.drop:
		return nil, &bridge.CloseError{Code: 1006}
	case <-c.closed:
		return nil, &bridge.CloseError{Code: 1000}
	}
}
func (c *tfConn) Send([]byte) error { return nil }
func (c *tfConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

type tfHarness struct {
	t     *testing.T
	s     *session
	ch    *bridge.Channel
	mu    sync.Mutex
	conns []*tfConn
	next  int
	cur   *tfConn
	seq   int
}

func newTFHarness(t *testing.T) *tfHarness {
	t.Helper()
	h := &tfHarness{t: t}
	for i := 0; i < 2; i++ {
		h.conns = append(h.conns, &tfConn{in: make(chan []byte, 64), closed: make(chan struct{}), drop: make(chan struct{})})
	}
	h.ch = bridge.NewChannel(bridge.ChannelOptions{
		Connect: func(context.Context) (bridge.Conn, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			c := h.conns[h.next]
			h.cur = c
			if h.next < len(h.conns)-1 {
				h.next++
			}
			return c, nil
		},
		Reconnect: bridge.ReconnectOptions{InitialDelay: 1, MaxDelay: 2, MaxElapsed: 3e9},
	})
	if err := h.ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.ch.Close)
	h.s = newSession(sessionParams{sessionID: "s1", channel: h.ch, homeDir: "/home/user", sandbox: bridgetest.NewSandbox()})
	return h
}

func (h *tfHarness) conn() *tfConn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cur
}

// frame sends one bridge frame with the next seq and returns that seq.
func (h *tfHarness) frame(typ string) int {
	h.t.Helper()
	h.seq++
	var body string
	switch typ {
	case "stream-start":
		body = `"type":"stream-start"`
	case "text-start", "text-end":
		body = fmt.Sprintf(`"type":%q,"id":"t"`, typ)
	case "text-delta":
		body = `"type":"text-delta","id":"t","delta":"x"`
	case "finish":
		body = `"type":"finish","finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{},"outputTokens":{}}`
	case "malformed": // a finish whose usage is not a valid wire shape
		body = `"type":"finish","finishReason":{"unified":"stop"},"totalUsage":{}`
	default:
		h.t.Fatalf("unknown frame %q", typ)
	}
	h.conn().in <- []byte(fmt.Sprintf(`{%s,"seq":%d}`, body, h.seq))
	return h.seq
}

// read waits until the channel has read frame seq (watchdog-bounded).
func (h *tfHarness) read(seq int) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for h.ch.LastSeenEventID() < float64(seq) {
		if time.Now().After(deadline) {
			h.t.Fatalf("frame %d not read", seq)
		}
		runtime.Gosched()
	}
}

func (h *tfHarness) drop() {
	h.t.Helper()
	reconnected := make(chan struct{})
	var once sync.Once
	unsub := h.ch.OnReconnect(func() { once.Do(func() { close(reconnected) }) })
	defer unsub()
	close(h.conn().drop)
	tfWait(h.t, reconnected, "the reconnect")
}

func tfWait(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("%s did not settle", what)
	}
}

type tfTurn struct {
	control harness.PromptControl
	mu      sync.Mutex
	parts   []string
}

func (tt *tfTurn) joined() string {
	tt.mu.Lock()
	defer tt.mu.Unlock()
	return strings.Join(tt.parts, ",")
}

func (tt *tfTurn) emit(p harness.StreamPart) {
	tt.mu.Lock()
	tt.parts = append(tt.parts, p.PartType())
	tt.mu.Unlock()
}

// startAsync starts a prompt turn the way a caller does; it may wait for the
// cancelled turn's owed terminal, so it returns a channel that yields once the
// start returned.
func (h *tfHarness) startAsync(ctx context.Context, prompt string) (*tfTurn, <-chan error) {
	tt := &tfTurn{}
	started := make(chan error, 1)
	go func() {
		c, err := h.s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt(prompt), Emit: tt.emit})
		tt.control = c
		started <- err
	}()
	return tt, started
}

func (h *tfHarness) awaitStart(started <-chan error, what string) {
	h.t.Helper()
	select {
	case err := <-started:
		if err != nil {
			h.t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(3 * time.Second):
		h.t.Fatalf("%s did not start", what)
	}
}

// cancelled starts a first turn, reads one frame of it and cancels it.
func (h *tfHarness) cancelled() {
	h.t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	first, started := h.startAsync(ctx, "Count.")
	h.awaitStart(started, "the first turn")
	h.read(h.frame("text-delta"))
	cancel(errors.New("cancelled"))
	tfWait(h.t, first.control.Done(), "the aborted turn")
}

func (h *tfHarness) ownFrames() {
	h.t.Helper()
	for _, f := range []string{"stream-start", "text-start", "text-delta", "text-end", "finish"} {
		h.frame(f)
	}
}

const tfOwn = "stream-start,text-start,text-delta,text-end,finish"

func (h *tfHarness) assertTurn(tt *tfTurn, wantParts, wantErr string) {
	h.t.Helper()
	tfWait(h.t, tt.control.Done(), "the turn")
	if got := tt.joined(); got != wantParts {
		h.t.Fatalf("parts = %q, want %q", got, wantParts)
	}
	switch err := tt.control.Err(); {
	case wantErr == "" && err != nil:
		h.t.Fatalf("err = %v", err)
	case wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)):
		h.t.Fatalf("err = %v, want it to contain %q", err, wantErr)
	}
}

func TestTurnOnlyConsumesItsOwnFrames(t *testing.T) {
	t.Run("late terminal of turn 1 read before turn 2 starts", func(t *testing.T) {
		h := newTFHarness(t)
		h.cancelled()
		h.read(h.frame("finish"))
		second, started := h.startAsync(context.Background(), "Answer.")
		h.awaitStart(started, "turn 2")
		h.ownFrames()
		h.assertTurn(second, tfOwn, "")
	})
	t.Run("late terminal of turn 1 arrives at the start of turn 2", func(t *testing.T) {
		h := newTFHarness(t)
		h.cancelled()
		second, started := h.startAsync(context.Background(), "Answer.")
		// turn 2's start waits for the owed terminal, so none of turn 2's frames can precede it
		h.frame("finish")
		h.awaitStart(started, "turn 2")
		h.ownFrames()
		h.assertTurn(second, tfOwn, "")
	})
	t.Run("late terminal of turn 1 lands after the prompt waited for it, with frames before it", func(t *testing.T) {
		h := newTFHarness(t)
		h.cancelled()
		second, started := h.startAsync(context.Background(), "Answer.")
		h.frame("text-delta") // the aborted turn's own tail
		h.frame("text-end")
		h.frame("finish")
		h.awaitStart(started, "turn 2")
		h.ownFrames()
		h.assertTurn(second, tfOwn, "")
	})
	t.Run("late terminal of turn 1 after a reconnect", func(t *testing.T) {
		h := newTFHarness(t)
		h.cancelled()
		h.drop()
		second, started := h.startAsync(context.Background(), "Answer.")
		h.frame("text-delta")
		h.frame("finish") // replayed over the new connection
		h.awaitStart(started, "turn 2")
		h.ownFrames()
		h.assertTurn(second, tfOwn, "")
	})
	t.Run("malformed terminal of turn 1 is dropped, not delivered to turn 2", func(t *testing.T) {
		h := newTFHarness(t)
		h.cancelled()
		second, started := h.startAsync(context.Background(), "Answer.")
		h.frame("malformed")
		h.awaitStart(started, "turn 2")
		h.ownFrames()
		h.assertTurn(second, tfOwn, "")
	})
	t.Run("malformed frame read between turns is dropped and counted", func(t *testing.T) {
		h := newTFHarness(t)
		h.cancelled()
		h.read(h.frame("finish"))
		h.read(h.frame("malformed"))
		second, started := h.startAsync(context.Background(), "Answer.")
		h.awaitStart(started, "turn 2")
		h.ownFrames()
		h.assertTurn(second, tfOwn, "")
		if got := h.ch.StaleFrames(); got != 1 {
			t.Fatalf("stale frames counted = %d, want 1", got)
		}
	})
	t.Run("malformed frame between turn 2's valid frames is its protocol error", func(t *testing.T) {
		h := newTFHarness(t)
		h.cancelled()
		h.read(h.frame("finish"))
		second, started := h.startAsync(context.Background(), "Answer.")
		h.awaitStart(started, "turn 2")
		h.frame("stream-start")
		h.frame("malformed")
		h.frame("text-start")
		h.assertTurn(second, "stream-start,error", "invalid finish frame")
	})
	t.Run("duplicate terminal frame does not reach turn 3", func(t *testing.T) {
		h := newTFHarness(t)
		h.cancelled()
		h.read(h.frame("finish"))
		second, started := h.startAsync(context.Background(), "Answer.")
		h.awaitStart(started, "turn 2")
		h.ownFrames()
		h.assertTurn(second, tfOwn, "")
		h.read(h.frame("finish")) // the duplicate
		third, started3 := h.startAsync(context.Background(), "Again.")
		h.awaitStart(started3, "turn 3")
		h.ownFrames()
		h.assertTurn(third, tfOwn, "")
	})
	t.Run("a bridge that never ends the cancelled turn does not hang the next prompt", func(t *testing.T) {
		old := abortedTurnGrace
		abortedTurnGrace = 20 * time.Millisecond
		t.Cleanup(func() { abortedTurnGrace = old })
		h := newTFHarness(t)
		h.cancelled()
		second, started := h.startAsync(context.Background(), "Answer.")
		h.awaitStart(started, "turn 2 after the grace")
		h.ownFrames()
		h.assertTurn(second, tfOwn, "")
	})
	t.Run("the next prompt's own context ends the wait", func(t *testing.T) {
		h := newTFHarness(t)
		h.cancelled()
		ctx, cancel := context.WithCancelCause(context.Background())
		_, started := h.startAsync(ctx, "Answer.")
		cancel(errors.New("gave up"))
		select {
		case err := <-started:
			if err == nil || !strings.Contains(err.Error(), "gave up") {
				t.Fatalf("err = %v, want the cancel cause", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("the wait ignored the context")
		}
	})
}
