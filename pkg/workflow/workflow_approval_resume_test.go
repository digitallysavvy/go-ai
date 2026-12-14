package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/mcp"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func workflowApprovalMessages(signature string) []types.Message {
	return []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Weather?"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "weather-1", ToolName: "getWeather", Arguments: map[string]interface{}{"city": "London"}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-weather-1", ToolCallID: "weather-1", Signature: signature},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-weather-1", Approved: true},
		}},
	}
}

func lastToolResultInPrompt(t *testing.T, model *wfMockModel, toolCallID string) types.ToolResultContent {
	t.Helper()
	if len(model.opts) == 0 {
		t.Fatal("expected provider call")
	}
	for _, msg := range model.opts[0].Prompt.Messages {
		for _, part := range msg.Content {
			if tr, ok := part.(types.ToolResultContent); ok && tr.ToolCallID == toolCallID {
				return tr
			}
		}
	}
	t.Fatalf("no tool result for %s in %+v", toolCallID, model.opts[0].Prompt.Messages)
	return types.ToolResultContent{}
}

// TS 69d7128 / 11109ae: WorkflowAgent reuses the core validator, so a forged
// (unsigned or tampered) approval is reported to the model and never executed.
func TestWorkflowResumeRejectsForgedSignedApproval(t *testing.T) {
	secret := []byte("workflow-secret")
	validSig, err := ai.SignToolApproval(secret, "approval-weather-1", "weather-1", "getWeather", map[string]interface{}{"city": "London"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		signature string
		wantExec  int
		wantError string
	}{
		// An empty signature is Go's representation of an absent one (TS
		// signature == null): reported as "missing signature".
		{name: "missing", signature: "", wantError: "missing signature"},
		{name: "forged", signature: "Zm9yZ2Vk", wantError: "invalid signature"},
		{name: "valid", signature: validSig, wantExec: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &wfMockModel{}
			executions := 0
			agent, err := NewWorkflowAgent(WorkflowAgent{
				Model:                          model,
				ExperimentalToolApprovalSecret: secret,
				Tools: []types.Tool{{
					Name:         "getWeather",
					ToolApproval: true,
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						executions++
						return "sunny", nil
					},
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: workflowApprovalMessages(tc.signature)})
			if err != nil {
				t.Fatal(err)
			}
			_ = stream.Steps()
			if executions != tc.wantExec {
				t.Fatalf("executions = %d, want %d", executions, tc.wantExec)
			}
			tr := lastToolResultInPrompt(t, model, "weather-1")
			if tc.wantError == "" {
				if tr.Output != nil && tr.Output.Type == types.ToolResultOutputErrorText {
					t.Fatalf("valid approval produced error: %+v", tr.Output)
				}
				return
			}
			if tr.Output == nil || tr.Output.Type != types.ToolResultOutputErrorText || !strings.Contains(tr.Output.Value.(string), tc.wantError) {
				t.Fatalf("tool result = %+v, want error-text containing %q", tr.Output, tc.wantError)
			}
		})
	}
}

// TS writeApprovalToolResults: a failed approved tool streams a plain
// tool-result whose output is the error text (tool-output-available), not a
// tool-output-error.
func TestWorkflowResumeStreamsFailedApprovedToolAsToolError(t *testing.T) {
	model := &wfMockModel{}
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name:         "getWeather",
			ToolApproval: true,
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return nil, errors.New("weather service down")
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var chunks []provider.StreamChunk
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Messages: workflowApprovalMessages(""),
		OnChunk:  func(c provider.StreamChunk) { chunks = append(chunks, c) },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Steps()
	var got *types.ToolResult
	for _, c := range chunks {
		if c.Type == provider.ChunkTypeToolResult && c.ToolResult != nil && c.ToolResult.ToolCallID == "weather-1" {
			got = c.ToolResult
		}
	}
	if got == nil || got.Error != nil || got.Result != "Error: weather service down" {
		t.Fatalf("tool chunk = %+v, want tool result carrying the error text", got)
	}
	ui, ok := ToUIMessageChunk(ModelCallStreamPart{Type: provider.ChunkTypeToolResult, ToolResult: got})
	if !ok || ui["type"] != "tool-output-available" || ui["output"] != "Error: weather service down" {
		t.Fatalf("ui chunk = %v, want tool-output-available with error text", ui)
	}
	tr := lastToolResultInPrompt(t, model, "weather-1")
	if tr.Output == nil || tr.Output.Type != types.ToolResultOutputErrorText || tr.Output.Value != "Error: weather service down" {
		t.Fatalf("prompt tool result = %+v", tr.Output)
	}
}

// TS 238aff0: approved tools receive the conversation messages and fire the
// tool execution start/end callbacks.
func TestWorkflowResumePassesMessagesAndFiresToolCallbacks(t *testing.T) {
	model := &wfMockModel{}
	var execMessages []types.Message
	var starts, ends []string
	var endErr error
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name:         "getWeather",
			ToolApproval: true,
			Execute: func(_ context.Context, _ map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
				execMessages = opts.Messages
				return "sunny", nil
			},
		}},
		OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { starts = append(starts, e.ToolCallID) },
	})
	if err != nil {
		t.Fatal(err)
	}
	messages := workflowApprovalMessages("")
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Messages: messages,
		OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) {
			ends = append(ends, e.ToolCallID)
			endErr = e.Error //nolint:staticcheck // ToolOutput.Error is the replacement, but this asserts the legacy field is still populated for callbacks not yet migrated
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Steps()
	if len(execMessages) != len(messages) {
		t.Fatalf("execute messages = %d, want %d", len(execMessages), len(messages))
	}
	if len(starts) != 1 || starts[0] != "weather-1" || len(ends) != 1 || ends[0] != "weather-1" || endErr != nil {
		t.Fatalf("callbacks start=%v end=%v err=%v", starts, ends, endErr)
	}
}

func TestWorkflowResumeRejectsUnknownApprovalID(t *testing.T) {
	agent, err := NewWorkflowAgent(WorkflowAgent{Model: &wfMockModel{}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "nope", Approved: true}}},
	}})
	if !ai.IsInvalidToolApprovalError(err) {
		t.Fatalf("err = %v", err)
	}
}

// TS guards resume with `!tool.needsApproval` (truthiness): a function setting
// counts as declaring approval without being called, so an approved call whose
// function now answers false still runs.
func TestWorkflowResumeFunctionNeedsApprovalIsTruthy(t *testing.T) {
	model := &wfMockModel{}
	executions := 0
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name: "getWeather",
			NeedsApproval: types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
				return false
			}),
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				executions++
				return "sunny", nil
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: workflowApprovalMessages("")})
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Steps()
	tr := lastToolResultInPrompt(t, model, "weather-1")
	if executions != 1 || (tr.Output != nil && tr.Output.Type == types.ToolResultOutputErrorText) {
		t.Fatalf("executions=%d output=%+v, want the approved call to run", executions, tr.Output)
	}
}

func TestWorkflowMCPRequestTimeoutReturnsAToolError(t *testing.T) {
	model := &wfMockModel{}
	mcpErr := &mcp.MCPClientError{
		Message: "Request timed out after 100ms",
		Cause:   &mcp.TimeoutError{TimeoutMS: 100},
	}
	workflow, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name: "getWeather", ToolApproval: true,
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return nil, mcpErr
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var aborts, errors int
	ctx := context.Background()
	_, err = workflow.GenerateWithOptions(ctx, WorkflowGenerateOptions{
		Messages: workflowApprovalMessages(""),
		OnError:  func(context.Context, error) { errors++ },
		OnAbort:  func(context.Context, []types.StepResult) { aborts++ },
	})
	if err != nil || errors != 0 || aborts != 0 || isWorkflowAbort(ctx, mcpErr) {
		t.Fatalf("workflow err = %v, run errors = %d, aborts = %d, timeout treated as abort = %t", err, errors, aborts, isWorkflowAbort(ctx, mcpErr))
	}
	tr := lastToolResultInPrompt(t, model, "weather-1")
	if tr.Output == nil || tr.Output.Type != types.ToolResultOutputErrorText || !strings.Contains(tr.Output.Value.(string), mcpErr.Message) {
		t.Fatalf("tool result = %+v, want MCP timeout as a tool error", tr.Output)
	}
}
