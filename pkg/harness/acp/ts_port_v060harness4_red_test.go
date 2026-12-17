//go:build tsportred

package acp

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// RED: TS keeps control.done pending after an abort until the bridge's
// terminal sequence arrives, and forwards that sequence (text-end,
// finish-step, finish) to the caller before rejecting with the abort reason.
// Go (TestR133ACPCancelIsBounded, a documented difference) rejects at once and
// drops the sequence, so a caller that cancels never sees the usage or stop
// reason of the cancelled turn.
//
// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > waits for the bridge terminal sequence after cancellation before rejecting the turn
func TestTSPortH4CancelWaitsForBridgeTerminalSequence(t *testing.T) {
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
	if !mb.WaitSent("abort", 1, 3*time.Second) {
		t.Fatal("no abort frame")
	}
	select {
	case <-c.Done():
		t.Fatal("the turn settled before the bridge's terminal sequence")
	default:
	}
	mb.Emit(map[string]any{"type": "text-start", "id": "partial"})
	mb.Emit(map[string]any{"type": "text-end", "id": "partial"})
	mb.Emit(map[string]any{"type": "finish-step", "finishReason": finishReason, "usage": usage, "harnessMetadata": map[string]any{"acp": map[string]any{"inferredStep": true}}})
	mb.Emit(map[string]any{"type": "finish", "finishReason": finishReason, "totalUsage": usage, "harnessMetadata": map[string]any{"acp": map[string]any{"stopReason": "cancelled"}}})
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("watchdog: the turn never settled")
	}
	if !errors.Is(c.Err(), cause) {
		t.Errorf("Err = %v, want the abort reason", c.Err())
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"text-start", "text-end", "finish-step", "finish"}; !reflect.DeepEqual(events, want) {
		t.Errorf("events = %v, want %v", events, want)
	}
}
