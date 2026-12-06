package opencode

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

const r116finishFrame = `{"type":"finish","seq":1,"finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{},"outputTokens":{}}}`

func r116newSession(t *testing.T, cfg map[string]any) (*session, *r87toolsConn) {
	t.Helper()
	conn := &r87toolsConn{in: make(chan []byte, 8), closed: make(chan struct{})}
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: func(context.Context) (bridge.Conn, error) { return conn, nil }})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ch.Close)
	return newSession(sessionParams{sessionID: "s1", channel: ch, openCodeConfig: cfg, sandboxHomeDir: "/home/x", sandbox: &fakeSandbox{files: map[string]string{}}}), conn
}

func r116turnIsFinished(t *testing.T, s *session) {
	t.Helper()
	s.mu.Lock()
	drain := s.pendingTurnDrain
	s.mu.Unlock()
	select {
	case <-drain:
	case <-time.After(2 * time.Second): // failure net only
		t.Error("the turn drain never closes: the next prompt waits forever")
	}
	// finishTurn clears activeTurn before it closes the drain.
	s.mu.Lock()
	active := s.activeTurn
	s.mu.Unlock()
	if active {
		t.Error("activeTurn is still set: a compaction or the next turn is refused")
	}
}

// A start frame that cannot be sent (its config does not marshal) fails
// DoPromptTurn; the turn it wired must be finished, not left active.
func TestR116revpolicySendFailureFinishesTheTurn(t *testing.T) {
	s, _ := r116newSession(t, map[string]any{"bad": func() {}})
	_, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
	if err == nil {
		t.Fatal("expected the send to fail")
	}
	t.Logf("err: %v", err)
	r116turnIsFinished(t, s)
}

// An abort that lands while the finish part is being emitted (after the
// finish listener decided the turn was not draining) must still finish the
// turn: no later event will.
func TestR116revpolicyAbortDuringFinishEmitFinishesTheTurn(t *testing.T) {
	s, conn := r116newSession(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inEmit := make(chan struct{})
	release := make(chan struct{})
	pc := s.wireTurn(ctx, func(p harness.StreamPart) {
		if _, ok := p.(*harness.FinishPart); ok {
			close(inEmit)
			testwait.Recv(t, release)
		}
	})
	conn.in <- []byte(r116finishFrame)
	select {
	case <-inEmit:
	case <-time.After(10 * time.Second):
		t.Fatal("the finish part was never emitted")
	}
	cancel()
	select {
	case <-pc.Done(): // the abort goroutine settled the turn
	case <-time.After(10 * time.Second):
		t.Fatal("abort did not settle")
	}
	close(release)
	r116turnIsFinished(t, s)
}
