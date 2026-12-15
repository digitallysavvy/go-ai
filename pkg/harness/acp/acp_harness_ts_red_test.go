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
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
)

// RED (finding R133-H7-1, medium): the Go session releases the caller and
// settles the control with the abort cause as soon as the abort frame is out
// (session.go "The caller is released at once"); TS keeps control.done pending
// until the bridge's terminal sequence arrived and delivers those events first.
// Run: go test -tags tsportred -run TestTSACPHarnessWaitsForBridgeTerminalSequenceAfterCancellation ./pkg/harness/acp/
// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > waits for the bridge terminal sequence after cancellation before rejecting the turn
// Go idiom: a context cancelled with a cause replaces the AbortSignal reason; the turn's Done/Err replace `control.done` rejecting.
func TestTSACPHarnessWaitsForBridgeTerminalSequenceAfterCancellation(t *testing.T) {
	var mu sync.Mutex
	var frames []string
	turnCh := make(chan *bridgetest.Turn, 1)
	aborted := make(chan struct{}, 1)
	srv := bridgetest.NewServer(bridgetest.Options{
		PublicKey: bridgeauthkeys.Testing().PublicKey,
		OnFrame: func(ft string) {
			mu.Lock()
			frames = append(frames, ft)
			mu.Unlock()
			if ft == "abort" {
				aborted <- struct{}{}
			}
		},
		OnStart: func(turn *bridgetest.Turn, _ map[string]any) { turnCh <- turn },
	})
	t.Cleanup(srv.Close)
	h, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "codex-acp" }))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-1", SessionWorkDir: "/workspace/user-project", SandboxSession: newFakeSandbox(srv)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.DoDestroy(context.Background()) }()
	abortError := errors.New("cancel active turn")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	var evMu sync.Mutex
	var events []string
	control, err := sess.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Start, then cancel"), Emit: func(p harness.StreamPart) {
		evMu.Lock()
		events = append(events, p.PartType())
		evMu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	var turn *bridgetest.Turn
	select {
	case turn = <-turnCh:
	case <-time.After(5 * time.Second):
		t.Fatal("no start frame")
	}
	cancel(abortError)
	select {
	case <-aborted:
	case <-time.After(5 * time.Second):
		t.Fatal("no abort frame")
	}
	mu.Lock()
	got := append([]string(nil), frames...)
	mu.Unlock()
	if len(got) < 2 || got[len(got)-2] != "start" || got[len(got)-1] != "abort" {
		t.Fatalf("frames = %v, want [... start abort]", got)
	}
	select {
	case <-control.Done():
		t.Fatal("the turn settled before the bridge's terminal sequence")
	case <-time.After(100 * time.Millisecond):
	}
	usage := map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}
	finishReason := map[string]any{"unified": "other", "raw": "cancelled"}
	turn.Emit(map[string]any{"type": "text-start", "id": "partial"})
	turn.Emit(map[string]any{"type": "text-end", "id": "partial"})
	turn.Emit(map[string]any{"type": "finish-step", "finishReason": finishReason, "usage": usage, "harnessMetadata": map[string]any{"acp": map[string]any{"inferredStep": true}}})
	turn.Emit(map[string]any{"type": "finish", "finishReason": finishReason, "totalUsage": usage, "harnessMetadata": map[string]any{"acp": map[string]any{"stopReason": "cancelled"}}})
	select {
	case <-control.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the turn did not settle after the terminal sequence")
	}
	if control.Err() != abortError { //nolint:errorlint // TS rejects with the abort reason itself
		t.Fatalf("Err = %v, want the abort reason", control.Err())
	}
	evMu.Lock()
	defer evMu.Unlock()
	if !reflect.DeepEqual(events, []string{"text-start", "text-end", "finish-step", "finish"}) {
		t.Fatalf("events = %v", events)
	}
}
