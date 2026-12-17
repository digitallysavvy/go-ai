package fx

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

func countCommand(sb *fakeSandbox, command string) int {
	n := 0
	for _, c := range sb.commandList() {
		if c == command {
			n++
		}
	}
	return n
}

// TS: packages/harness-fx/src/fx-harness.test.ts :: fx session state > returns lifecycle state that later turns do not change
func TestTSFxLifecycleStateIsNotChangedByLaterTurns(t *testing.T) {
	h, _ := newMockHarness(t, Settings{})
	ctx := context.Background()
	s, err := h.DoStart(ctx, startOpts(newFakeSandbox(), "state-session"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(ctx) //nolint:errcheck
	before, err := s.DoSuspendTurn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	if err := doTurn(t, s, harness.PromptTurnOptions{Prompt: harness.TextPrompt("go")}); err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(snapshot) {
		t.Errorf("returned lifecycle state changed:\nbefore %s\nafter  %s", snapshot, after)
	}
	// TS: expect(sessionStateOf(before).checkpoint).toBeUndefined()
	var data struct {
		Session map[string]json.RawMessage `json:"session"`
	}
	var wire struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(snapshot, &wire); err != nil || json.Unmarshal(wire.Data, &data) != nil || data.Session == nil {
		t.Fatalf("lifecycle data = %s", snapshot)
	}
	if _, ok := data.Session["checkpoint"]; ok {
		t.Errorf("state before any turn carries a checkpoint: %s", snapshot)
	}
}

// TS: packages/harness-fx/src/fx-harness.test.ts :: fx session state > runs an approval-gated tool only after the host approves it
func TestTSFxApprovalGatedToolRunsOnlyAfterHostApproves(t *testing.T) {
	h, m := newMockHarness(t, Settings{})
	sb := newFakeSandbox()
	ctx := context.Background()
	m.setRun(func(_ context.Context, o runtimeOptions) error {
		_, _ = invoke(o, "bash", "bash-id", map[string]any{"command": "gated-effect"})
		return nil
	})
	start := startOpts(sb, "state-session")
	start.PermissionMode = harness.PermissionModeAllowReads
	s, err := h.DoStart(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(ctx) //nolint:errcheck
	waiting := newSignal()
	first, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("run it"), Emit: func(p harness.StreamPart) {
		if p.PartType() == harness.PartTypeToolApprovalRequest {
			waiting.fire()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	waiting.wait(t)
	continueFrom, err := s.DoSuspendTurn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = waitDone(t, first)
	resumeOpts := start
	resumeOpts.ContinueFrom = continueFrom
	resumed, err := h.DoStart(ctx, resumeOpts)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.DoDestroy(ctx) //nolint:errcheck
	continued, err := resumed.DoContinueTurn(ctx, harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if n := countCommand(sb, "gated-effect"); n != 0 {
		t.Fatalf("effect ran %d times before approval", n)
	}
	if err := continued.(harness.ToolApprovalSubmitter).SubmitToolApproval(ctx, harness.ToolApprovalSubmission{ApprovalID: "fx:bash-id", Approved: true}); err != nil {
		t.Fatal(err)
	}
	if err := waitDone(t, continued); err != nil {
		t.Fatal(err)
	}
	if n := countCommand(sb, "gated-effect"); n != 1 {
		t.Errorf("effect ran %d times after approval, want 1", n)
	}
}
