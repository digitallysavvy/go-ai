package acp

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// Documented difference (bounded cancel): TS keeps a cancelled turn pending
// until the bridge's terminal sequence (text-end, finish-step, finish) arrives
// and forwards it before rejecting. Go releases the caller at once with the
// abort reason; the terminal sequence the bridge sends later is consumed by the
// session (it clears the in-flight turn) and never reaches the released caller.
func TestCancelReleasesTheCallerBeforeTheBridgeTerminalSequence(t *testing.T) {
	usage := map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}
	finishReason := map[string]any{"unified": "other", "raw": "cancelled"}
	mb := bridgetest.NewMemBridge()
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
	t.Cleanup(func() { _ = s.DoDestroy(context.Background()) })

	var mu sync.Mutex
	var events []string
	cause := errors.New("cancel active turn")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Start, then cancel"), Emit: func(p harness.StreamPart) {
		mu.Lock()
		events = append(events, p.PartType())
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !mb.WaitSent("start", 1, 3*time.Second) {
		t.Fatal("no start frame")
	}
	cancel(cause)
	// released before the bridge has sent anything after the abort
	select {
	case <-c.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the caller was not released at the abort")
	}
	if !errors.Is(c.Err(), cause) {
		t.Fatalf("Err = %v, want the abort reason", c.Err())
	}
	if !mb.WaitSent("abort", 1, 3*time.Second) {
		t.Fatal("no abort frame")
	}
	mb.Emit(map[string]any{"type": "text-start", "id": "partial"})
	mb.Emit(map[string]any{"type": "text-end", "id": "partial"})
	mb.Emit(map[string]any{"type": "finish-step", "finishReason": finishReason, "usage": usage, "harnessMetadata": map[string]any{"acp": map[string]any{"inferredStep": true}}})
	mb.Emit(map[string]any{"type": "finish", "finishReason": finishReason, "totalUsage": usage, "harnessMetadata": map[string]any{"acp": map[string]any{"stopReason": "cancelled"}}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		cleared := !s.turnInFlight && !ch.TurnDrain().Pending()
		s.mu.Unlock()
		if cleared {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the bridge's finish did not end the cancelled turn")
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 0 {
		t.Fatalf("the terminal sequence reached the released caller: %v", events)
	}
}
