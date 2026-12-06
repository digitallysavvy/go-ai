package opencode

import (
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

type r116vConn struct {
	in     chan []byte
	closed chan struct{}
	once   sync.Once
	mu     sync.Mutex
	sent   []string
}

func (c *r116vConn) Receive() ([]byte, error) {
	select {
	case m := <-c.in:
		return m, nil
	case <-c.closed:
		return nil, &bridge.CloseError{Code: 1006}
	}
}
func (c *r116vConn) Send(b []byte) error {
	c.mu.Lock()
	c.sent = append(c.sent, string(b))
	c.mu.Unlock()
	return nil
}
func (c *r116vConn) Close() error { c.once.Do(func() { close(c.closed) }); return nil }
func (c *r116vConn) frames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.sent...)
}

func r116vSession(t *testing.T) (*session, *bridge.Channel, *r116vConn) {
	t.Helper()
	conn := &r116vConn{in: make(chan []byte, 32), closed: make(chan struct{})}
	var calls int
	ch := bridge.NewChannel(bridge.ChannelOptions{
		Connect: func(context.Context) (bridge.Conn, error) {
			calls++
			if calls > 1 {
				return nil, errors.New("bridge process is gone")
			}
			return conn, nil
		},
		Reconnect: bridge.ReconnectOptions{MaxElapsed: 80 * time.Millisecond, InitialDelay: 5 * time.Millisecond, MaxDelay: 10 * time.Millisecond},
	})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ch.Close)
	return newSession(sessionParams{sessionID: "s1", channel: ch, sandboxHomeDir: "/home/x", sandbox: &fakeSandbox{files: map[string]string{}}}), ch, conn
}

func r116vFrame(kind string, seq int) []byte {
	switch kind {
	case "finish":
		return []byte(fmt.Sprintf(`{"type":"finish","seq":%d,"finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{},"outputTokens":{}}}`, seq))
	case "error":
		return []byte(fmt.Sprintf(`{"type":"error","seq":%d,"error":{"message":"boom"}}`, seq))
	case "error-malformed":
		return []byte(fmt.Sprintf(`{"type":"error","seq":%d,"error":5}`, seq))
	case "text":
		return []byte(fmt.Sprintf(`{"type":"text-delta","seq":%d,"id":"t","delta":"x"}`, seq))
	}
	return nil
}

type r116vEvent struct {
	name  string
	steps []string // finish, error, error-malformed, cancel, close, chclose, destroy, suspend
	// open: the turn is expected to stay open (waiting for the bridge's stop)
	open bool
}

// Every path out of a turn: terminal events and the order they interleave in.
var r116vEvents = []r116vEvent{
	{name: "finish", steps: []string{"finish"}},
	{name: "error", steps: []string{"error"}},
	{name: "error-malformed", steps: []string{"error-malformed"}},
	{name: "bridge-exit", steps: []string{"close"}},
	{name: "channel-close", steps: []string{"chclose"}},
	{name: "destroy", steps: []string{"destroy"}},
	{name: "suspend", steps: []string{"suspend"}},
	{name: "error-then-bridge-dies", steps: []string{"error", "close"}},
	{name: "error-then-finish", steps: []string{"error", "finish"}},
	{name: "finish-then-error", steps: []string{"finish", "error"}},
	{name: "finish-then-cancel", steps: []string{"finish", "cancel"}},
	{name: "cancel-then-finish", steps: []string{"cancel", "finish"}},
	{name: "cancel-then-error-then-finish", steps: []string{"cancel", "error", "finish"}},
	{name: "cancel-then-error-then-bridge-dies", steps: []string{"cancel", "error", "close"}},
	{name: "cancel-then-bridge-dies", steps: []string{"cancel", "close"}},
	{name: "cancel-then-channel-close", steps: []string{"cancel", "chclose"}},
	{name: "cancel-then-destroy", steps: []string{"cancel", "destroy"}},
	{name: "cancel-only", steps: []string{"cancel"}, open: true},
	{name: "cancel-then-error", steps: []string{"cancel", "error"}, open: true},
	{name: "cancel-twice-then-finish", steps: []string{"cancel", "cancel", "finish"}},
	{name: "error-then-cancel", steps: []string{"error", "cancel"}},
	{name: "close-then-cancel", steps: []string{"close", "cancel"}},
}

// Moments: where in the turn's life the event lands.
var r116vMoments = []string{"wired-no-start", "started", "after-text", "compaction-pending", "second-prompt-queued"}

func TestR116verifyrevpolicyEveryPathOutOfATurn(t *testing.T) {
	for _, ev := range r116vEvents {
		for _, moment := range r116vMoments {
			ev, moment := ev, moment
			t.Run(ev.name+"/"+moment, func(t *testing.T) {
				s, ch, conn := r116vSession(t)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				emit := func(harness.StreamPart) {}
				seq := 0
				next := func(k string) []byte { seq++; return r116vFrame(k, seq) }
				if moment == "compaction-pending" {
					s.mu.Lock()
					s.pendingCompaction = append(s.pendingCompaction, &harness.TextDeltaPart{})
					s.mu.Unlock()
				}
				if moment == "wired-no-start" {
					s.wireTurn(ctx, emit)
				} else {
					if _, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: emit}); err != nil {
						t.Fatal(err)
					}
				}
				if moment == "after-text" {
					conn.in <- next("text")
					time.Sleep(10 * time.Millisecond)
				}
				var queued chan error
				if moment == "second-prompt-queued" {
					queued = make(chan error, 1)
					go func() {
						pc, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("again"), Emit: emit})
						if err == nil {
							_ = pc
						}
						queued <- err
					}()
					time.Sleep(10 * time.Millisecond)
				}
				channelClosed := false
				for _, st := range ev.steps {
					switch st {
					case "finish", "error", "error-malformed":
						conn.in <- next(st)
					case "cancel":
						cancel()
					case "close":
						_ = conn.Close()
						time.Sleep(150 * time.Millisecond) // reconnect budget runs out
						channelClosed = true
					case "chclose":
						ch.Close()
						channelClosed = true
					case "destroy":
						_ = s.DoDestroy(context.Background())
						channelClosed = true
					case "suspend":
						testwait.Recv(t, ch.Suspend())
						channelClosed = true
					}
					time.Sleep(10 * time.Millisecond)
				}
				if ev.open {
					s.mu.Lock()
					active := s.activeTurn
					s.mu.Unlock()
					if !active {
						t.Logf("note: turn already finished though bridge has not stopped")
					}
					return
				}
				// the first turn (the queued prompt, if any, may have started a second one)
				deadline := time.Now().Add(3 * time.Second)
				var active bool
				for {
					s.mu.Lock()
					active = s.activeTurn
					s.mu.Unlock()
					if !active || time.Now().After(deadline) {
						break
					}
					if queued != nil {
						select {
						case <-queued:
							queued = nil
						default:
						}
					}
					if !channelClosed {
						// a queued prompt that started its own turn: end it
						conn.in <- next("finish")
					}
					time.Sleep(10 * time.Millisecond)
				}
				if active {
					t.Fatalf("activeTurn still set after %v at %s", ev.steps, moment)
				}
				// The queued prompt starts its own turn once the first one is
				// over; the loop above can see "inactive" before it has wired
				// it. Wait for it to return, then end its turn too (otherwise
				// the following prompt below waits for a turn nobody finishes).
				if queued != nil {
					select {
					case <-queued:
					case <-time.After(5 * time.Second):
						t.Fatalf("queued prompt never returned after %v", ev.steps)
					}
					queued = nil
					for dl := time.Now().Add(3 * time.Second); !channelClosed && time.Now().Before(dl); time.Sleep(10 * time.Millisecond) {
						s.mu.Lock()
						still := s.activeTurn
						s.mu.Unlock()
						if !still {
							break
						}
						conn.in <- next("finish")
					}
				}
				s.mu.Lock()
				drain := s.pendingTurnDrain
				s.mu.Unlock()
				select {
				case <-drain:
				case <-time.After(2 * time.Second):
					t.Fatalf("drain never closes after %v at %s", ev.steps, moment)
				}
				// a following compaction proceeds (it is not refused as "active turn")
				cctx, ccancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
				err := s.DoCompact(cctx, "")
				ccancel()
				if err != nil && strings.Contains(err.Error(), "compacting during an active turn") {
					t.Fatalf("compaction refused after %v at %s: %v", ev.steps, moment, err)
				}
				// a following prompt proceeds (returns, error or not) without hanging
				if ev.name != "destroy" && ev.name != "cancel-then-destroy" {
					pctx, pcancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer pcancel()
					done := make(chan error, 1)
					go func() {
						_, err := s.DoPromptTurn(pctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("next"), Emit: emit})
						done <- err
					}()
					select {
					case err := <-done:
						if err != nil && errors.Is(err, context.DeadlineExceeded) {
							t.Fatalf("following prompt blocked after %v at %s", ev.steps, moment)
						}
					case <-time.After(3 * time.Second):
						t.Fatalf("following prompt hangs after %v at %s", ev.steps, moment)
					}
				}
			})
		}
	}
}

// A context that is already cancelled when the turn starts: the abort frame
// must not go out before the start frame (the bridge would run an un-aborted
// turn nobody listens to).
func TestR116verifyrevpolicyPreCancelledContextAbortOrder(t *testing.T) {
	for i := 0; i < 30; i++ {
		s, _, conn := r116vSession(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
		time.Sleep(50 * time.Millisecond)
		startIdx, abortIdx := -1, -1
		for j, f := range conn.frames() {
			if strings.Contains(f, `"type":"start"`) && startIdx < 0 {
				startIdx = j
			}
			if strings.Contains(f, `"type":"abort"`) && abortIdx < 0 {
				abortIdx = j
			}
		}
		if err == nil && startIdx >= 0 && (abortIdx < 0 || abortIdx < startIdx) {
			t.Fatalf("iteration %d: start frame sent (idx %d) but abort idx %d (frames %v)", i, startIdx, abortIdx, conn.frames())
		}
	}
}

// The window between a listener's read of "draining" and its settle: the
// terminal frame is being emitted (blocked in Emit) when the second event
// lands. Generated over (frame, second event); each row must end with the turn
// finished once the bridge has said everything it will say.
func TestR116verifyrevpolicyEventLandsWhileTerminalFrameIsEmitting(t *testing.T) {
	for _, frame := range []string{"finish", "error"} {
		for _, second := range []string{"cancel", "close", "chclose", "none"} {
			for _, then := range []string{"", "finish"} { // does the bridge still send finish afterwards
				frame, second, then := frame, second, then
				t.Run(frame+"/"+second+"/"+then, func(t *testing.T) {
					s, ch, conn := r116vSession(t)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					inEmit, release := make(chan struct{}), make(chan struct{})
					var once sync.Once
					blockOn := "*harness.FinishPart"
					if frame == "error" {
						blockOn = "*harness.ErrorPart"
					}
					pc := s.wireTurn(ctx, func(p harness.StreamPart) {
						if fmt.Sprintf("%T", p) == blockOn {
							once.Do(func() { close(inEmit); <-release })
						}
					})
					seq := 1
					conn.in <- r116vFrame(frame, seq)
					select {
					case <-inEmit:
					case <-time.After(5 * time.Second):
						t.Fatal("terminal frame never emitted")
					}
					switch second {
					case "cancel":
						cancel()
						select {
						case <-pc.Done():
						case <-time.After(5 * time.Second):
							t.Fatal("abort did not settle")
						}
					case "close":
						_ = conn.Close()
						time.Sleep(150 * time.Millisecond)
					case "chclose":
						ch.Close()
						time.Sleep(50 * time.Millisecond)
					}
					close(release)
					if then == "finish" && second != "close" && second != "chclose" {
						seq++
						conn.in <- r116vFrame("finish", seq)
					}
					// open only when an abort was followed by an error frame and no finish
					mustFinish := frame != "error" || second != "cancel" || then != ""
					deadline := time.Now().Add(3 * time.Second)
					for time.Now().Before(deadline) {
						s.mu.Lock()
						active := s.activeTurn
						s.mu.Unlock()
						if !active {
							return
						}
						time.Sleep(10 * time.Millisecond)
					}
					if mustFinish {
						t.Fatalf("turn still active: frame %s, then %s, finish after %q", frame, second, then)
					}
				})
			}
		}
	}
}
