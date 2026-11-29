package ai

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS standardizePrompt rejects a system-role message in `messages` unless
// allowSystemInMessages is set, before any step runs. a5c83bcf8 lets a
// PrepareStep system message into later steps; these cases prove a
// caller-supplied system message still fails on every path, with no model call
// and no tool execution.
func TestR100stream2CallerSystemMessageStillRejected(t *testing.T) {
	system := types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "caller system"}}}
	user := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}
	approvalCall := types.ToolCall{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"city": "Paris"}}
	resume := []types.Message{
		system, user,
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "weather", Input: `{"city":"Paris"}`},
			types.ToolApprovalRequestContent{ApprovalID: "ap-1", ToolCallID: "call-1", ToolCall: approvalCall},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "ap-1", Approved: true}}},
	}
	prepareSystem := func(ctx context.Context, o PrepareStepOptions) PrepareStepOptions {
		return integPort2SystemPrepareStep(ctx, o)
	}
	cases := []struct {
		name     string
		messages []types.Message
		prepare  func(context.Context, PrepareStepOptions) PrepareStepOptions
	}{
		{"no PrepareStep", []types.Message{system, user}, nil},
		{"PrepareStep returning nothing", []types.Message{system, user},
			func(context.Context, PrepareStepOptions) PrepareStepOptions { return PrepareStepOptions{} }},
		{"PrepareStep adding its own system message", []types.Message{system, user}, prepareSystem},
		{"multi-step PrepareStep on later steps", []types.Message{system, user},
			func(ctx context.Context, o PrepareStepOptions) PrepareStepOptions {
				if o.StepNumber == 0 {
					return PrepareStepOptions{}
				}
				return prepareSystem(ctx, o)
			}},
		{"system message later in the list", []types.Message{user, system}, nil},
		{"approval resume", resume, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var executed, modelCalls atomic.Int32
			model := &testutil.MockLanguageModel{
				ProviderName: "p", ModelName: "m", ToolSupport: true,
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					n := modelCalls.Add(1)
					if n == 1 && tc.name != "approval resume" {
						return testutil.NewMockTextStream(port2streamWeatherCall()), nil
					}
					return testutil.NewMockTextStream(port2streamTextChunks("done")), nil
				},
			}
			tools := []types.Tool{{
				Name:       "weather",
				Parameters: valueStringSchema(),
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executed.Add(1)
					return "sunny", nil
				},
			}}
			opts := StreamTextOptions{
				Model: model, Messages: tc.messages, Tools: tools,
				StopWhen: []StopCondition{IsStepCount(3)}, PrepareStep: tc.prepare,
			}
			result, err := StreamText(context.Background(), opts)
			if err == nil && result != nil {
				err = result.ConsumeStream()
			}
			if err == nil || !strings.Contains(err.Error(), "System messages are not allowed") {
				t.Fatalf("err = %v, want the system message rejection", err)
			}
			if modelCalls.Load() != 0 || executed.Load() != 0 {
				t.Fatalf("model calls = %d, tool executions = %d, want 0 and 0", modelCalls.Load(), executed.Load())
			}
			// Control: the same call passes once the flag is set, so the
			// rejection above is the system-message check and nothing else.
			if tc.name == "approval resume" {
				return
			}
			opts.AllowSystemMessages = true
			ok, err := StreamText(context.Background(), opts)
			if err == nil {
				err = ok.ConsumeStream()
			}
			if err != nil {
				t.Fatalf("with AllowSystemMessages: %v", err)
			}
		})
	}
}
