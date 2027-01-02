package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func wfRestJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wfRestRisky(secret []byte) WorkflowAgent {
	return WorkflowAgent{Model: wf3Model(wf2ToolStep(wf2Call("call-1", "riskyTool", map[string]any{"action": "delete"})), wf2Answer("done")), ExperimentalToolApprovalSecret: secret, Tools: []types.Tool{{Name: "riskyTool", Parameters: wfRestStringInput("action"), NeedsApproval: true,
		Execute: func(_ context.Context, args map[string]any, _ types.ToolExecutionOptions) (any, error) {
			return "executed:" + args["action"].(string), nil
		},
	}}}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > tool approval > pauses before executing a tool that needs approval
func TestTSPortWfRestPause(t *testing.T) {
	st := wf2MustRun(t, wfRestRisky(nil), WorkflowStreamOptions{Messages: r69UserMessages("do something risky")})
	if len(st.Steps()) != 1 || len(st.ToolCalls()) != 1 || st.ToolCalls()[0].ToolName != "riskyTool" || len(st.ToolResults()) != 0 {
		t.Fatalf("steps = %+v", st.Steps())
	}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > tool approval > signs an approval and verifies it in a later workflow run
func TestTSPortWfRestSignedStream(t *testing.T) {
	secret := wfRestFakeSecret("workflow-tool-", "approval-secret-for-tests")
	w := &wsWritable{}
	st := wf2MustRun(t, wfRestRisky([]byte(secret)), WorkflowStreamOptions{Messages: r69UserMessages("do something risky"), Writable: w})
	if len(st.ToolCalls()) != 1 {
		t.Fatalf("calls=%v", st.ToolCalls())
	}
	parts, _ := w.snapshot()
	if strings.Contains(wfRestJSON(t, parts), secret) {
		t.Fatal("approval secret appeared in stream")
	}
	var signature string
	for _, p := range parts {
		if p.Type == provider.ChunkTypeToolApprovalRequest {
			a := p.ToolApprovalRequest
			if a == nil || a.ApprovalID != "approval-call-1" || a.ToolCallID != "call-1" || a.Signature == "" {
				t.Fatal("missing signature or incorrect approval identifiers")
			}
			signature = a.Signature
			break
		}
	}
	if signature == "" {
		t.Fatal("no signed approval request")
	}
	msgs := []types.Message{userMsg("do something risky"), {Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ToolCallContent{ToolName: "riskyTool", ToolCallID: "call-1", Arguments: map[string]any{"action": "delete"}},
		types.ToolApprovalRequestContent{ApprovalID: "approval-call-1", ToolCallID: "call-1", Signature: signature},
	}}, port2carryApprovalResponse("approval-call-1", true)}
	cfg := wfRestRisky([]byte(secret))
	cfg.Model = wf3Model(wf2Answer("approved action done"))
	resumed := wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: msgs})
	wfRestLast(t, resumed, 1, "approved action done")
	if !strings.Contains(wfRestJSON(t, resumed.Messages()), "executed:delete") {
		t.Fatal("missing approved action result")
	}
}

// Signing and verification steps do not exist in the Go history (pkg/workflow/workflow_agent.go:3159,3269).
func TestTSPortWfRestSignedGenerate(t *testing.T) {
	for _, approved := range []bool{true, false} {
		t.Run(fmt.Sprintf("approved=%t", approved), func(t *testing.T) {
			secret := wfRestFakeSecret("phase4-runtime-", "secret-not-for-workflow-history")
			var executed atomic.Int32
			tool := types.Tool{Name: "action", Parameters: tsp9bValueSchema("string"), NeedsApproval: true, Execute: func(_ context.Context, args map[string]any, _ types.ToolExecutionOptions) (any, error) {
				executed.Add(1)
				return "performed:" + args["value"].(string), nil
			}}
			cfg := WorkflowAgent{Model: wf3Seq(wf3Resp(types.FinishReasonToolCalls, types.ToolCallContent{ToolName: "action", ToolCallID: "call-1", Input: `{"value":"approved-action"}`})), ExperimentalToolApprovalSecret: []byte(secret), Tools: []types.Tool{tool}}
			issued, err := wf3Gen(t, cfg, WorkflowGenerateOptions{Prompt: "Perform the action."})
			if err != nil {
				t.Fatal(err)
			}
			raw := wfRestJSON(t, issued.ResponseMessages)
			if strings.Contains(raw, secret) || strings.Contains(wfRestJSON(t, issued.Steps), secret) {
				t.Fatal("approval secret appeared in issued history")
			}
			var msgs []types.Message
			if err := json.Unmarshal([]byte(raw), &msgs); err != nil {
				t.Fatal(err)
			}
			if len(msgs) != 1 || msgs[0].Role != types.RoleAssistant || len(msgs[0].Content) != 2 || executed.Load() != 0 {
				t.Fatalf("unexpected issue result %s", raw)
			}
			call, ok := msgs[0].Content[0].(types.ToolCallContent)
			if !ok || call.ToolCallID != "call-1" || call.ToolName != "action" || !reflect.DeepEqual(call.Arguments, map[string]any{"value": "approved-action"}) {
				t.Fatalf("unexpected issued call %s", raw)
			}
			req, ok := msgs[0].Content[1].(types.ToolApprovalRequestContent)
			if !ok || req.Signature == "" || req.ApprovalID != "approval-call-1" || req.ToolCallID != "call-1" {
				t.Fatalf("unexpected request %s", raw)
			}
			cfg.Model = wf3Seq(wf3Resp(types.FinishReasonStop, types.TextContent{Text: "Finished."}))
			resumed, err := wf3Gen(t, cfg, WorkflowGenerateOptions{Messages: tsp9bApprove(msgs, approved)})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(wfRestJSON(t, resumed.Steps), secret) {
				t.Fatal("approval secret appeared in resumed history")
			}
			want, count := "execution-denied", int32(0)
			if approved {
				want, count = "performed:approved-action", 1
			}
			if resumed.Text != "Finished." || !strings.Contains(wfRestJSON(t, resumed.ResponseMessages), want) || executed.Load() != count {
				t.Fatalf("text=%q response=%+v calls=%d", resumed.Text, resumed.ResponseMessages, executed.Load())
			}
		})
	}
}

// Go cannot compare persisted completed-work step IDs or history across a hook resume (pkg/workflow/workflow_agent.go:3412).
func TestTSPortWfRestSuspendedTool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var completed atomic.Int32
		first := tsp10TestTool("completedWork", func(context.Context, map[string]any, types.ToolExecutionOptions) (any, error) {
			completed.Add(1)
			return "completed before suspension", nil
		})
		gate := make(chan string, 1)
		waiting := make(chan struct{}, 1)
		second := tsp10TestTool("waitForInput", func(ctx context.Context, _ map[string]any, _ types.ToolExecutionOptions) (any, error) {
			waiting <- struct{}{}
			select {
			case value := <-gate:
				return value, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		model := wf3Seq(wf3Resp(types.FinishReasonToolCalls, types.ToolCallContent{ToolName: first.Name, ToolCallID: "call-1", Input: "{}"}), wf3Resp(types.FinishReasonToolCalls, types.ToolCallContent{ToolName: second.Name, ToolCallID: "call-2", Input: "{}"}), wf3Resp(types.FinishReasonStop, types.TextContent{Text: "Resumed."}))
		var res *WorkflowResult
		var err error
		done := make(chan struct{})
		go func() {
			defer close(done)
			res, err = wf2Generate(ctx, WorkflowAgent{Model: model, Tools: []types.Tool{first, second}}, WorkflowGenerateOptions{Prompt: "Do work, then wait."})
		}()
		select {
		case <-waiting:
		case <-done:
			t.Fatalf("ended before hook: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if model.callCount() != 2 || completed.Load() != 1 {
			t.Fatalf("before resume: model=%d tool=%d", model.callCount(), completed.Load())
		}
		before := wfRestJSON(t, model.calls[:2])
		gate <- "resumed input"
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if err != nil {
			t.Fatal(err)
		}
		if model.callCount() != 3 || completed.Load() != 1 || before != wfRestJSON(t, model.calls[:2]) {
			t.Fatal("completed calls changed across resume")
		}
		if res.Text != "Resumed." || !reflect.DeepEqual(wfRestOutputs(res.Steps), []any{"completed before suspension", "resumed input"}) {
			t.Fatalf("text=%q outputs=%v", res.Text, wfRestOutputs(res.Steps))
		}
	})
}
