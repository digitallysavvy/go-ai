package workflow

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	agentpkg "github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type wfMockModel struct {
	calls int
	opts  []*provider.GenerateOptions
}

func (m *wfMockModel) SpecificationVersion() string   { return "v3" }
func (m *wfMockModel) Provider() string               { return "mock" }
func (m *wfMockModel) ModelID() string                { return "mock-model" }
func (m *wfMockModel) SupportsTools() bool            { return true }
func (m *wfMockModel) SupportsStructuredOutput() bool { return true }
func (m *wfMockModel) SupportsImageInput() bool       { return false }
func (m *wfMockModel) DoGenerate(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.calls++
	m.opts = append(m.opts, opts)
	if m.calls == 1 {
		return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "1", ToolName: "t1", Arguments: map[string]interface{}{}}}}, nil
	}
	return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
}
func (m *wfMockModel) DoStream(_ context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	m.opts = append(m.opts, opts)
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "ok"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
	return testutil.NewMockTextStream(chunks), nil
}

type wfErrorModel struct{ wfMockModel }

func (m *wfErrorModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	return nil, errors.New("boom")
}

type wfJSONModel struct {
	wfMockModel
	opts []*provider.GenerateOptions
}

func (m *wfJSONModel) DoGenerate(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.opts = append(m.opts, opts)
	return &types.GenerateResult{Text: `{"ok":true}`, FinishReason: types.FinishReasonStop}, nil
}

func TestNewWorkflowAgentValidation(t *testing.T) {
	if _, err := NewWorkflowAgent(WorkflowAgent{}); err == nil {
		t.Fatal("expected error for nil model")
	}
	agent, err := NewWorkflowAgent(WorkflowAgent{Model: &wfMockModel{}})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(agent.StopWhen) == 0 {
		t.Fatalf("expected default stop condition")
	}
}

func TestWorkflowPromptMessagesValidation(t *testing.T) {
	agent, _ := NewWorkflowAgent(WorkflowAgent{Model: &wfMockModel{}})
	_, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{})
	if err == nil {
		t.Fatal("expected validation error")
	}
	_, err = agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "x", Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "y"}}}}})
	if err == nil {
		t.Fatal("expected mutually exclusive validation error")
	}
}

func TestWorkflowActiveToolsFiltering(t *testing.T) {
	m := &wfMockModel{}
	agent, _ := NewWorkflowAgent(WorkflowAgent{
		Model: m,
		Tools: []types.Tool{{Name: "t1"}, {Name: "t2"}},
	})
	_, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"})
	if err != nil {
		t.Fatalf("generate error: %v", err)
	}
	if len(m.opts) == 0 || len(m.opts[0].Tools) != 2 {
		t.Fatalf("expected both tools, got %+v", m.opts)
	}

	m2 := &wfMockModel{}
	agent2, _ := NewWorkflowAgent(WorkflowAgent{Model: m2, Tools: []types.Tool{{Name: "t1"}, {Name: "t2"}}, ActiveTools: []string{"t1"}})
	_, err = agent2.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"})
	if err != nil {
		t.Fatalf("generate error: %v", err)
	}
	if len(m2.opts) == 0 || len(m2.opts[0].Tools) != 1 || m2.opts[0].Tools[0].Name != "t1" {
		t.Fatalf("expected filtered tools, got %+v", m2.opts[0].Tools)
	}
}

// TestWorkflowActiveToolsEmptySliceDisablesAllTools mirrors TS's
// experimental_filterActiveTools handling of an explicit empty activeTools
// list (902ce3b): an empty (non-nil) slice must disable every tool, distinct
// from a nil slice (no restriction).
func TestWorkflowActiveToolsEmptySliceDisablesAllTools(t *testing.T) {
	m := &wfMockModel{}
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model:       m,
		Tools:       []types.Tool{{Name: "t1"}, {Name: "t2"}},
		ActiveTools: []string{},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"}); err != nil {
		t.Fatalf("generate error: %v", err)
	}
	if len(m.opts) == 0 || len(m.opts[0].Tools) != 0 {
		t.Fatalf("expected an empty ActiveTools list to disable all tools, got %+v", m.opts[0].Tools)
	}
}

func TestWorkflowStreamWithOptions(t *testing.T) {
	agent, _ := NewWorkflowAgent(WorkflowAgent{Model: &wfMockModel{}})
	res, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "hello"})
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if res == nil || res.StreamTextResult == nil {
		t.Fatalf("expected stream result")
	}
	for {
		_, e := res.Stream().Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			t.Fatalf("stream next err: %v", e)
		}
	}
}

func TestWorkflowInstructionsTelemetryAndOutputForwarding(t *testing.T) {
	model := &wfMockModel{}
	telemetry := &ai.TelemetrySettings{FunctionID: "workflow-test"}
	agent, _ := NewWorkflowAgent(WorkflowAgent{
		Model:        model,
		Instructions: "use the instructions alias",
		Output:       map[string]interface{}{"type": "object"},
		Telemetry:    telemetry,
	})
	res, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"})
	if err != nil {
		t.Fatalf("generate error: %v", err)
	}
	if res == nil || res.Output == nil {
		t.Fatalf("expected workflow result output")
	}
	if len(model.opts) == 0 {
		t.Fatal("expected model call")
	}
	if model.opts[0].Prompt.System != "use the instructions alias" {
		t.Fatalf("instructions not forwarded as system: %q", model.opts[0].Prompt.System)
	}
	if model.opts[0].Telemetry != telemetry {
		t.Fatalf("telemetry was not forwarded")
	}
}

func TestWorkflowTelemetryOptionsOverrideConstructor(t *testing.T) {
	constructorTelemetry := &ai.TelemetrySettings{FunctionID: "constructor"}
	generateTelemetry := &ai.TelemetrySettings{FunctionID: "generate"}
	streamTelemetry := &ai.TelemetrySettings{FunctionID: "stream"}

	generateModel := &wfMockModel{}
	agent, _ := NewWorkflowAgent(WorkflowAgent{
		Model:     generateModel,
		Telemetry: constructorTelemetry,
		Tools: []types.Tool{{Name: "t1", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}}},
		StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
	})
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello", Telemetry: generateTelemetry}); err != nil {
		t.Fatalf("generate error: %v", err)
	}
	if generateModel.opts[0].Telemetry != generateTelemetry {
		t.Fatalf("generate telemetry = %p, want override %p", generateModel.opts[0].Telemetry, generateTelemetry)
	}

	streamModel := &wfMockModel{}
	streamAgent, _ := NewWorkflowAgent(WorkflowAgent{Model: streamModel, Telemetry: constructorTelemetry})
	stream, err := streamAgent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "hello", Telemetry: streamTelemetry})
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	_ = stream.Steps()
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if streamModel.opts[0].Telemetry != streamTelemetry {
		t.Fatalf("stream telemetry = %p, want override %p", streamModel.opts[0].Telemetry, streamTelemetry)
	}
}

func TestWorkflowOnStepEndTakesPrecedenceOverDeprecatedOnStepFinish(t *testing.T) {
	model := &wfMockModel{}
	constructorEndCalls := 0
	constructorFinishCalls := 0
	callEndCalls := 0
	callFinishCalls := 0

	agent, _ := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name: "t1",
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "ok", nil
			},
		}},
		StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		OnStepEnd: func(context.Context, ai.OnStepFinishEvent) {
			constructorEndCalls++
		},
		OnStepFinish: func(context.Context, ai.OnStepFinishEvent) {
			constructorFinishCalls++
		},
	})

	_, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{
		Prompt: "hello",
		OnStepEnd: func(context.Context, ai.OnStepFinishEvent) {
			callEndCalls++
		},
		OnStepFinish: func(context.Context, ai.OnStepFinishEvent) {
			callFinishCalls++
		},
	})
	if err != nil {
		t.Fatalf("generate error: %v", err)
	}
	if constructorEndCalls == 0 || callEndCalls == 0 {
		t.Fatalf("expected OnStepEnd callbacks, constructor=%d call=%d", constructorEndCalls, callEndCalls)
	}
	if constructorFinishCalls != 0 || callFinishCalls != 0 {
		t.Fatalf("deprecated OnStepFinish should not run when OnStepEnd is set, constructor=%d call=%d", constructorFinishCalls, callFinishCalls)
	}
}

// TestWorkflowOnEndTakesPrecedenceOverDeprecatedOnFinish mirrors TS
// workflow-agent.ts's stable `onEnd` (with `onFinish` as its deprecated
// alias, matching generateText/streamText/ToolLoopAgent's onEnd/onFinish
// pair) — see review addendum for P0-3b: WorkflowAgent previously only
// exposed OnFinish (no stable OnEnd), which was the sole outlier vs the
// OnStepEnd/OnStepFinish pair immediately above it.
func TestWorkflowOnEndTakesPrecedenceOverDeprecatedOnFinish(t *testing.T) {
	model := &wfMockModel{}
	constructorEndCalls := 0
	constructorFinishCalls := 0
	callEndCalls := 0
	callFinishCalls := 0

	agent, _ := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name: "t1",
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "ok", nil
			},
		}},
		StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		OnEnd: func(context.Context, ai.OnFinishEvent) {
			constructorEndCalls++
		},
		OnFinish: func(context.Context, ai.OnFinishEvent) {
			constructorFinishCalls++
		},
	})

	_, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{
		Prompt: "hello",
		OnEnd: func(context.Context, ai.OnFinishEvent) {
			callEndCalls++
		},
		OnFinish: func(context.Context, ai.OnFinishEvent) {
			callFinishCalls++
		},
	})
	if err != nil {
		t.Fatalf("generate error: %v", err)
	}
	if constructorEndCalls == 0 || callEndCalls == 0 {
		t.Fatalf("expected OnEnd callbacks, constructor=%d call=%d", constructorEndCalls, callEndCalls)
	}
	if constructorFinishCalls != 0 || callFinishCalls != 0 {
		t.Fatalf("deprecated OnFinish should not run when OnEnd is set, constructor=%d call=%d", constructorFinishCalls, callFinishCalls)
	}
}

// TestWorkflowAgentGenerateBridgesOnEndFromAgentGenerateOptions covers the
// agent.AgentGenerateOptions -> WorkflowGenerateOptions bridge used by
// WorkflowAgent.Generate/.Stream (the two-argument convenience methods):
// before this fix it copied only the deprecated opts.OnFinish field, so a
// caller setting the stable opts.OnEnd had it silently dropped.
func TestWorkflowAgentGenerateBridgesOnEndFromAgentGenerateOptions(t *testing.T) {
	model := &wfMockModel{}
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name: "t1",
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "ok", nil
			},
		}},
		StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	var endCalled bool
	_, err = agent.Generate(context.Background(), "hello", &agentpkg.AgentGenerateOptions{
		Prompt: "hello",
		OnEnd:  func(_ context.Context, _ ai.OnFinishEvent) { endCalled = true },
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if !endCalled {
		t.Fatal("expected agent.AgentGenerateOptions.OnEnd to reach the underlying workflow call")
	}
}

func TestWorkflowStructuredOutputGenerateAndToolSet(t *testing.T) {
	model := &wfJSONModel{}
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model:        model,
		Instructions: []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "system message"}}}},
		ToolSet:      map[string]types.Tool{"lookup": {Description: "lookup"}},
		Output:       ai.JSONOutput(ai.JSONOutputOptions{}),
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	res, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"})
	if err != nil {
		t.Fatalf("generate error: %v", err)
	}
	// Instructions given as system messages reach the model as system
	// messages (their providerOptions survive), not as a flattened string.
	if sys := systemMessagesOf(model.opts[0]); len(sys) != 1 || sys[0].Content[0].(types.TextContent).Text != "system message" {
		t.Fatalf("unexpected system instructions: %+v", model.opts[0].Prompt)
	}
	if len(model.opts[0].Tools) != 1 || model.opts[0].Tools[0].Name != "lookup" {
		t.Fatalf("tool set was not converted: %+v", model.opts[0].Tools)
	}
	if model.opts[0].ResponseFormat == nil || model.opts[0].ResponseFormat.Type != "json" {
		t.Fatalf("expected JSON response format, got %+v", model.opts[0].ResponseFormat)
	}
	output, ok := res.Output.(map[string]interface{})
	if !ok || output["ok"] != true {
		t.Fatalf("expected parsed JSON output, got %#v", res.Output)
	}
}

func TestWorkflowToolToModelOutputPreservesRawResult(t *testing.T) {
	model := &wfMockModel{}
	raw := map[string]interface{}{"public": "visible", "secret": "hide me"}
	var gotOptions types.ToModelOutputOptions
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name: "t1",
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return raw, nil
			},
			ToModelOutput: func(_ context.Context, opts types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
				gotOptions = opts
				return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "model sees: visible"}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	res, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"})
	if err != nil {
		t.Fatalf("generate error: %v", err)
	}
	if gotOptions.ToolCall == nil || gotOptions.ToolCall.ID != "1" || gotOptions.ToolCall.ToolName != "t1" {
		t.Fatalf("ToModelOutput options = %+v, want tool call 1/t1", gotOptions)
	}
	if gotOptions.ToolCallID != "1" || !reflect.DeepEqual(gotOptions.Input, map[string]interface{}{}) || !reflect.DeepEqual(gotOptions.Output, raw) {
		t.Fatalf("ToModelOutput TS-shaped options = %+v, want toolCallId/input/output", gotOptions)
	}
	// This specifically verifies the deprecated Result field still mirrors Output.
	if !reflect.DeepEqual(gotOptions.Result, raw) { //nolint:staticcheck
		t.Fatalf("ToModelOutput result alias = %#v, want original map", gotOptions.Result) //nolint:staticcheck
	}
	if len(res.ToolResults) != 1 || !reflect.DeepEqual(res.ToolResults[0].Result, raw) {
		t.Fatalf("raw tool results = %#v, want original result", res.ToolResults)
	}
	if len(model.opts) < 2 {
		t.Fatalf("model calls = %d, want continuation call", len(model.opts))
	}
	var toolResult types.ToolResultContent
	found := false
	for _, msg := range model.opts[1].Prompt.Messages {
		for _, part := range msg.Content {
			if tr, ok := part.(types.ToolResultContent); ok && tr.ToolCallID == "1" {
				toolResult = tr
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("missing tool result in continuation messages: %+v", model.opts[1].Prompt.Messages)
	}
	if toolResult.Result != nil || toolResult.Output == nil || toolResult.Output.Type != types.ToolResultOutputText || toolResult.Output.Value != "model sees: visible" {
		t.Fatalf("tool result content = %+v, want converted model output", toolResult)
	}
}

func TestWorkflowRejectsSystemMessagesByDefault(t *testing.T) {
	agent, err := NewWorkflowAgent(WorkflowAgent{Model: &wfJSONModel{}})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	messages := []types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "system"}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hello"}}},
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: messages}); err == nil {
		t.Fatal("expected system message rejection by default")
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: messages, AllowSystemInMessages: true}); err != nil {
		t.Fatalf("allowSystemInMessages generate error: %v", err)
	}
	// TS WorkflowAgent standardizes the prompt before the run, so stream()
	// itself rejects (TestR70WorkflowRejectsSystemMessagesBeforeTheRun).
	if _, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: messages}); err == nil {
		t.Fatal("expected stream system message rejection by default")
	}
	if _, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: messages, AllowSystemInMessages: true}); err != nil {
		t.Fatalf("allowSystemInMessages stream error: %v", err)
	}
}

func collectWorkflowApprovalResponses(messages []types.Message) []types.ToolApprovalResponseContent {
	var responses []types.ToolApprovalResponseContent
	for _, msg := range messages {
		if msg.Role != types.RoleTool {
			continue
		}
		for _, part := range msg.Content {
			switch p := part.(type) {
			case types.ToolApprovalResponseContent:
				responses = append(responses, p)
			case *types.ToolApprovalResponseContent:
				if p != nil {
					responses = append(responses, *p)
				}
			}
		}
	}
	return responses
}

func approvalResponseByID(responses []types.ToolApprovalResponseContent, id string) (types.ToolApprovalResponseContent, bool) {
	for _, response := range responses {
		if response.ApprovalID == id {
			return response, true
		}
	}
	return types.ToolApprovalResponseContent{}, false
}

func TestWorkflowForwardsApprovedProviderExecutedApprovalOnResume(t *testing.T) {
	model := &wfMockModel{}
	agent, err := NewWorkflowAgent(WorkflowAgent{Model: model})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Search the docs."}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "mcp_search", Arguments: map[string]interface{}{"query": "docs"}, ProviderExecuted: true},
			types.ToolApprovalRequestContent{ApprovalID: "approval-call-1", ToolCallID: "call-1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: true},
		}},
	}})
	if err != nil {
		t.Fatalf("StreamWithOptions error: %v", err)
	}
	_ = stream.Steps()
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if len(model.opts) == 0 {
		t.Fatal("expected provider call")
	}
	responses := collectWorkflowApprovalResponses(model.opts[0].Prompt.Messages)
	response, ok := approvalResponseByID(responses, "approval-call-1")
	// TS prompt part {approvalId, approved, reason}: no providerExecuted (r73 gen CR-1).
	if !ok || !response.Approved || response.ProviderExecuted {
		t.Fatalf("provider approval response = %+v, ok=%v; want forwarded approved provider-executed response", response, ok)
	}
}

func TestWorkflowForwardsDeniedProviderExecutedApprovalOnResume(t *testing.T) {
	model := &wfMockModel{}
	agent, err := NewWorkflowAgent(WorkflowAgent{Model: model})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Search the docs."}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "mcp_search", Arguments: map[string]interface{}{"query": "docs"}, ProviderExecuted: true},
			types.ToolApprovalRequestContent{ApprovalID: "approval-call-1", ToolCallID: "call-1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: false},
		}},
	}})
	if err != nil {
		t.Fatalf("StreamWithOptions error: %v", err)
	}
	_ = stream.Steps()
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if len(model.opts) == 0 {
		t.Fatal("expected provider call")
	}
	responses := collectWorkflowApprovalResponses(model.opts[0].Prompt.Messages)
	response, ok := approvalResponseByID(responses, "approval-call-1")
	if !ok || response.Approved || response.ProviderExecuted {
		t.Fatalf("provider approval response = %+v, ok=%v; want forwarded denied provider-executed response", response, ok)
	}
}

func TestWorkflowExecutesLocalApprovalAndForwardsProviderExecutedApprovalOnResume(t *testing.T) {
	model := &wfMockModel{}
	executions := 0
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name:         "getWeather",
			ToolApproval: true,
			Execute: func(_ context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
				executions++
				if opts.ToolCallID != "local-1" || input["city"] != "London" {
					t.Fatalf("execute input=%+v opts=%+v, want local-1 London", input, opts)
				}
				return map[string]interface{}{"city": "London", "temperature": 72}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Weather in London and search the docs."}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "local-1", ToolName: "getWeather", Arguments: map[string]interface{}{"city": "London"}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-local-1", ToolCallID: "local-1"},
			types.ToolCallContent{ToolCallID: "provider-1", ToolName: "mcp_search", Arguments: map[string]interface{}{"query": "docs"}, ProviderExecuted: true},
			types.ToolApprovalRequestContent{ApprovalID: "approval-provider-1", ToolCallID: "provider-1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-local-1", Approved: true},
			types.ToolApprovalResponseContent{ApprovalID: "approval-provider-1", Approved: true},
		}},
	}})
	if err != nil {
		t.Fatalf("StreamWithOptions error: %v", err)
	}
	_ = stream.Steps()
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if executions != 1 {
		t.Fatalf("local executions = %d, want 1", executions)
	}
	if len(model.opts) == 0 {
		t.Fatal("expected provider call")
	}
	responses := collectWorkflowApprovalResponses(model.opts[0].Prompt.Messages)
	if response, ok := approvalResponseByID(responses, "approval-provider-1"); !ok || !response.Approved || response.ProviderExecuted {
		t.Fatalf("provider approval response = %+v, ok=%v; want forwarded provider-executed response", response, ok)
	}
	if response, ok := approvalResponseByID(responses, "approval-local-1"); ok {
		t.Fatalf("local approval response leaked to provider: %+v", response)
	}
	foundLocalResult := false
	for _, msg := range model.opts[0].Prompt.Messages {
		if msg.Role != types.RoleTool {
			continue
		}
		for _, part := range msg.Content {
			result, ok := part.(types.ToolResultContent)
			if ok && result.ToolCallID == "local-1" {
				foundLocalResult = true
			}
		}
	}
	if !foundLocalResult {
		t.Fatalf("missing local tool result in provider prompt: %+v", model.opts[0].Prompt.Messages)
	}
}

func TestWorkflowDoesNotExecuteApprovedToolWhenResumeInputFailsSchema(t *testing.T) {
	model := &wfMockModel{}
	executions := 0
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name: "getWeather",
			Parameters: map[string]interface{}{
				"type":     "object",
				"required": []interface{}{"city"},
				"properties": map[string]interface{}{
					"city": map[string]interface{}{"type": "string"},
				},
			},
			ToolApproval: true,
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				executions++
				return map[string]interface{}{"ok": true}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	var chunks []provider.StreamChunk
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Weather in London."}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "getWeather", Arguments: map[string]interface{}{"city": 42}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-call-1", ToolCallID: "call-1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: true},
		}},
	}, OnChunk: func(chunk provider.StreamChunk) {
		chunks = append(chunks, chunk)
	}})
	if err != nil {
		t.Fatalf("StreamWithOptions error: %v", err)
	}
	_ = stream.Steps()
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if executions != 0 {
		t.Fatalf("local executions = %d, want 0 for forged input", executions)
	}
	var sawRawToolResult, sawFinishBoundary, sawStartBoundary bool
	for _, chunk := range chunks {
		if chunk.Type == provider.ChunkTypeToolResult && chunk.ToolResult != nil && chunk.ToolResult.ToolCallID == "call-1" {
			sawRawToolResult = true
		}
		if chunk.Type == provider.ChunkTypeStreamFinish {
			sawFinishBoundary = true
		}
		if sawFinishBoundary && chunk.Type == provider.ChunkTypeStreamStart {
			sawStartBoundary = true
		}
	}
	if sawRawToolResult {
		t.Fatal("schema-invalid approval emitted raw tool-result chunk; TS only writes model-facing error output")
	}
	if !sawFinishBoundary || !sawStartBoundary {
		t.Fatalf("boundary chunks finish/start = %v/%v, want both", sawFinishBoundary, sawStartBoundary)
	}
	foundErrorResult := false
	for _, msg := range model.opts[0].Prompt.Messages {
		if msg.Role != types.RoleTool {
			continue
		}
		for _, part := range msg.Content {
			result, ok := part.(types.ToolResultContent)
			if ok && result.ToolCallID == "call-1" && result.Output != nil && result.Output.Type == types.ToolResultOutputErrorText {
				foundErrorResult = true
			}
		}
	}
	if !foundErrorResult {
		t.Fatalf("missing schema error tool result in provider prompt: %+v", model.opts[0].Prompt.Messages)
	}
}

func TestWorkflowResumeApprovedToolUsesToModelOutput(t *testing.T) {
	model := &wfMockModel{}
	raw := map[string]interface{}{"public": "weather summary", "secret": "hide me"}
	var gotOptions types.ToModelOutputOptions
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name:         "getWeather",
			ToolApproval: true,
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return raw, nil
			},
			ToModelOutput: func(_ context.Context, opts types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
				gotOptions = opts
				return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "model sees: weather summary"}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Weather in London."}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "getWeather", Arguments: map[string]interface{}{"city": "London"}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-call-1", ToolCallID: "call-1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: true},
		}},
	}})
	if err != nil {
		t.Fatalf("StreamWithOptions error: %v", err)
	}
	if _, err := stream.ReadAll(); err != nil {
		t.Fatalf("stream ReadAll error: %v", err)
	}
	if gotOptions.ToolCallID != "call-1" || gotOptions.Input["city"] != "London" || !reflect.DeepEqual(gotOptions.Output, raw) {
		t.Fatalf("ToModelOutput options = %+v, want TS-shaped toolCallId/input/output", gotOptions)
	}
	foundConverted := false
	for _, msg := range model.opts[0].Prompt.Messages {
		if msg.Role != types.RoleTool {
			continue
		}
		for _, part := range msg.Content {
			result, ok := part.(types.ToolResultContent)
			if ok && result.ToolCallID == "call-1" && result.Result == nil && result.Output != nil && result.Output.Value == "model sees: weather summary" {
				foundConverted = true
			}
		}
	}
	if !foundConverted {
		t.Fatalf("missing converted tool result in provider prompt: %+v", model.opts[0].Prompt.Messages)
	}
}

func TestWorkflowResumeDeniedLocalApprovalCreatesDenialResult(t *testing.T) {
	model := &wfMockModel{}
	executions := 0
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name:         "deleteFile",
			ToolApproval: true,
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				executions++
				return nil, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Delete /etc/passwd."}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "deleteFile", Arguments: map[string]interface{}{"path": "/etc/passwd"}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-call-1", ToolCallID: "call-1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: false, Reason: "Too dangerous"},
		}},
	}})
	if err != nil {
		t.Fatalf("StreamWithOptions error: %v", err)
	}
	if _, err := stream.ReadAll(); err != nil {
		t.Fatalf("stream ReadAll error: %v", err)
	}
	if executions != 0 {
		t.Fatalf("local executions = %d, want 0 for denied approval", executions)
	}
	foundDenied := false
	for _, msg := range model.opts[0].Prompt.Messages {
		if msg.Role != types.RoleTool {
			continue
		}
		for _, part := range msg.Content {
			result, ok := part.(types.ToolResultContent)
			if ok && result.ToolCallID == "call-1" && result.Output != nil && result.Output.Type == types.ToolResultOutputExecutionDenied && result.Output.Reason == "Too dangerous" {
				foundDenied = true
			}
		}
	}
	if !foundDenied {
		t.Fatalf("missing denied tool result in provider prompt: %+v", model.opts[0].Prompt.Messages)
	}
}

func TestWorkflowResumeLocalApprovalEmitsToolResultsAndStepBoundaries(t *testing.T) {
	model := &wfMockModel{}
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{
			{
				Name:         "getWeather",
				ToolApproval: true,
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return map[string]interface{}{"city": "London", "temperature": 72}, nil
				},
			},
			{
				Name:         "deleteFile",
				ToolApproval: true,
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					t.Fatal("denied tool should not execute")
					return nil, nil
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	var chunks []provider.StreamChunk
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Weather and delete."}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "weather-1", ToolName: "getWeather", Arguments: map[string]interface{}{"city": "London"}},
				types.ToolApprovalRequestContent{ApprovalID: "approval-weather-1", ToolCallID: "weather-1"},
				types.ToolCallContent{ToolCallID: "delete-1", ToolName: "deleteFile", Arguments: map[string]interface{}{"path": "/etc/passwd"}},
				types.ToolApprovalRequestContent{ApprovalID: "approval-delete-1", ToolCallID: "delete-1"},
			}},
			{Role: types.RoleTool, Content: []types.ContentPart{
				types.ToolApprovalResponseContent{ApprovalID: "approval-delete-1", Approved: false, Reason: "Too dangerous"},
				types.ToolApprovalResponseContent{ApprovalID: "approval-weather-1", Approved: true},
			}},
		},
		OnChunk: func(chunk provider.StreamChunk) {
			chunks = append(chunks, chunk)
		},
	})
	if err != nil {
		t.Fatalf("StreamWithOptions error: %v", err)
	}
	_ = stream.Steps()
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	var relevant []provider.StreamChunk
	for _, chunk := range chunks {
		switch chunk.Type {
		case provider.ChunkTypeToolResult, provider.ChunkTypeToolOutputDenied, provider.ChunkTypeStreamFinish, provider.ChunkTypeStreamStart, provider.ChunkTypeText:
			relevant = append(relevant, chunk)
		}
	}
	if len(relevant) < 5 {
		t.Fatalf("relevant chunks = %#v, want approval result, denial, boundaries, and model text", relevant)
	}
	if relevant[0].Type != provider.ChunkTypeToolResult || relevant[0].ToolResult == nil || relevant[0].ToolResult.ToolCallID != "weather-1" {
		t.Fatalf("first relevant chunk = %#v, want approved tool-result", relevant[0])
	}
	if got := relevant[0].ToolResult.Result.(map[string]interface{})["temperature"]; got != 72 {
		t.Fatalf("approved tool raw result temperature = %#v, want 72", got)
	}
	if relevant[1].Type != provider.ChunkTypeToolOutputDenied || relevant[1].ToolResult == nil || relevant[1].ToolResult.ToolCallID != "delete-1" {
		t.Fatalf("second relevant chunk = %#v, want tool-output-denied", relevant[1])
	}
	if relevant[2].Type != provider.ChunkTypeStreamFinish || relevant[3].Type != provider.ChunkTypeStreamStart {
		t.Fatalf("boundary chunks = %s/%s, want stream-finish/stream-start", relevant[2].Type, relevant[3].Type)
	}
	if relevant[4].Type != provider.ChunkTypeText {
		t.Fatalf("next relevant chunk = %#v, want next model text after boundaries", relevant[4])
	}
}

func TestWorkflowResumeDoesNotExecuteFabricatedApprovalWhenToolDoesNotRequireApproval(t *testing.T) {
	model := &wfMockModel{}
	executions := 0
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name: "getWeather",
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				executions++
				return map[string]interface{}{"ok": true}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Weather in London."}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "getWeather", Arguments: map[string]interface{}{"city": "London"}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-call-1", ToolCallID: "call-1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: true},
		}},
	}})
	if err != nil {
		t.Fatalf("StreamWithOptions error: %v", err)
	}
	if _, err := stream.ReadAll(); err != nil {
		t.Fatalf("stream ReadAll error: %v", err)
	}
	if executions != 0 {
		t.Fatalf("local executions = %d, want 0 for fabricated approval", executions)
	}
}

func TestWorkflowErrorAndAbortCallbacks(t *testing.T) {
	errCalled := false
	agent, _ := NewWorkflowAgent(WorkflowAgent{
		Model: &wfErrorModel{},
		OnError: func(context.Context, error) {
			errCalled = true
		},
	})
	_, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"})
	if err == nil || !errCalled {
		t.Fatalf("expected error callback and error, called=%v err=%v", errCalled, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	abortCalled := false
	agent2, _ := NewWorkflowAgent(WorkflowAgent{
		Model: &wfMockModel{},
		OnAbort: func(context.Context, []types.StepResult) {
			abortCalled = true
		},
	})
	_, err = agent2.GenerateWithOptions(ctx, WorkflowGenerateOptions{Prompt: "hello"})
	if err == nil || !abortCalled {
		t.Fatalf("expected abort callback and error, called=%v err=%v", abortCalled, err)
	}
}

// TestWorkflowAgentForwardsRepairToolCall verifies WorkflowAgent.RepairToolCall
// (eb49d29 / HANDOFF.md item 5) reaches the underlying agent's tool-call
// parsing, and that a per-call override (GenerateWithOptions) takes
// precedence over the WorkflowAgent-level setting.
// TestWorkflowAgentTagsUserAgent ports the TS "tags outgoing requests so
// usage can be attributed to WorkflowAgent" case (audit row 75763b0): the
// model call's User-Agent header must carry the "ai-sdk-agent/workflow"
// segment, not the internal ToolLoopAgent's "ai-sdk-agent/tool-loop" one.
func TestWorkflowAgentTagsUserAgent(t *testing.T) {
	model := &wfMockModel{}
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model:   model,
		Headers: map[string]string{"x-user": "custom"},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if len(model.opts) == 0 {
		t.Fatal("model was not called")
	}
	got := model.opts[0].Headers
	if got["x-user"] != "custom" {
		t.Fatalf("caller header lost: %#v", got)
	}
	ua := got["user-agent"]
	if !strings.Contains(ua, "ai-sdk-agent/workflow") {
		t.Fatalf("user-agent = %q, want it to contain ai-sdk-agent/workflow", ua)
	}
	if strings.Contains(ua, "ai-sdk-agent/tool-loop") {
		t.Fatalf("user-agent = %q, should not also carry ai-sdk-agent/tool-loop", ua)
	}
}

func TestWorkflowAgentForwardsRepairToolCall(t *testing.T) {
	model := &wfMockModel{}
	var agentLevelCalled bool
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{Name: "other"}},
		RepairToolCall: func(context.Context, ai.ToolCallRepairOptions) (*types.ToolCall, error) {
			agentLevelCalled = true
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if !agentLevelCalled {
		t.Fatal("expected WorkflowAgent.RepairToolCall to be invoked for the unknown tool call")
	}

	var callLevelCalled bool
	agentLevelCalled = false
	model2 := &wfMockModel{}
	agent2, err := NewWorkflowAgent(WorkflowAgent{
		Model: model2,
		Tools: []types.Tool{{Name: "other"}},
		RepairToolCall: func(context.Context, ai.ToolCallRepairOptions) (*types.ToolCall, error) {
			agentLevelCalled = true
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent2.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{
		Prompt: "hello",
		RepairToolCall: func(context.Context, ai.ToolCallRepairOptions) (*types.ToolCall, error) {
			callLevelCalled = true
			return nil, nil
		},
	}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if agentLevelCalled {
		t.Fatal("agent-level RepairToolCall must not fire when the per-call option is set")
	}
	if !callLevelCalled {
		t.Fatal("expected the per-call RepairToolCall to fire")
	}
}

// TestWorkflowAgentExperimentalRepairToolCallIsDeprecatedAliasOfRepairToolCall
// mirrors TS workflow-agent.ts, which resolves
// `options.repairToolCall ?? options.experimental_repairToolCall` at both the
// constructor and per-call level (`repairToolCall` was added to
// WorkflowAgent/WorkflowGenerateOptions/WorkflowStreamOptions without its
// `experimental_repairToolCall` deprecated alias).
func TestWorkflowAgentExperimentalRepairToolCallIsDeprecatedAliasOfRepairToolCall(t *testing.T) {
	model := &wfMockModel{}
	var experimentalCalled bool
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{Name: "other"}},
		ExperimentalRepairToolCall: func(context.Context, ai.ToolCallRepairOptions) (*types.ToolCall, error) {
			experimentalCalled = true
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if !experimentalCalled {
		t.Fatal("expected the deprecated ExperimentalRepairToolCall to fire when RepairToolCall is unset")
	}

	var stableCalled, experimentalCalled2 bool
	model2 := &wfMockModel{}
	agent2, err := NewWorkflowAgent(WorkflowAgent{
		Model: model2,
		Tools: []types.Tool{{Name: "other"}},
		RepairToolCall: func(context.Context, ai.ToolCallRepairOptions) (*types.ToolCall, error) {
			stableCalled = true
			return nil, nil
		},
		ExperimentalRepairToolCall: func(context.Context, ai.ToolCallRepairOptions) (*types.ToolCall, error) {
			experimentalCalled2 = true
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent2.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if !stableCalled {
		t.Fatal("expected the stable RepairToolCall to fire")
	}
	if experimentalCalled2 {
		t.Fatal("deprecated ExperimentalRepairToolCall must not fire when RepairToolCall is also set")
	}
}

// TestWorkflowAgentForwardsMaxRetries mirrors TS WorkflowAgent's
// `mergedGenerationSettings.maxRetries ?? 2` (e6064c5): WorkflowAgent.MaxRetries
// and WorkflowGenerateOptions.MaxRetries reach ai.GenerateTextOptions.MaxRetries,
// which only retries Gateway-provider transient failures (pkg/ai/generate.go
// gatewayMaxRetries).
func TestWorkflowAgentForwardsMaxRetries(t *testing.T) {
	calls := 0
	model := &testutil.MockLanguageModel{
		ProviderName: "gateway",
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls < 2 {
				return nil, gatewayerrors.NewGatewayRateLimitError("", 429, nil, "")
			}
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	maxRetries := 1
	agent, err := NewWorkflowAgent(WorkflowAgent{Model: model, MaxRetries: &maxRetries})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hi"}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 calls (1 retry), got %d", calls)
	}

	// A zero call-level MaxRetries overrides the agent-level value and
	// disables retries, so the same transient failure now fails the call.
	calls2 := 0
	model2 := &testutil.MockLanguageModel{
		ProviderName: "gateway",
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls2++
			return nil, gatewayerrors.NewGatewayRateLimitError("", 429, nil, "")
		},
	}
	agent2, err := NewWorkflowAgent(WorkflowAgent{Model: model2, MaxRetries: &maxRetries})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	zero := 0
	if _, err := agent2.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hi", MaxRetries: &zero}); err == nil {
		t.Fatal("expected an error with retries disabled at the call level")
	}
	if calls2 != 1 {
		t.Fatalf("expected exactly 1 call with retries disabled, got %d", calls2)
	}
}

// TestWorkflowAgentForwardsTimeoutAndDownload mirrors TS WorkflowAgent's
// absolute-deadline (e3325bd) and constructor-default download (eb49d29)
// settings: WorkflowAgent.Timeout/ExperimentalDownload and their per-call
// overrides reach agent.AgentConfig.Timeout/ExperimentalDownload, observable
// on LanguageModelCallOptions inside PrepareCall.
func TestWorkflowAgentForwardsTimeoutAndDownload(t *testing.T) {
	model := &wfMockModel{}
	agentTimeout := &ai.TimeoutConfig{Total: durationPtr(30 * time.Second)}
	callTimeout := &ai.TimeoutConfig{Total: durationPtr(5 * time.Second)}
	agentDownload := ai.DownloadFunction(func(context.Context, []ai.DownloadRequest) ([]*ai.DownloadResult, error) { return nil, nil })
	callDownload := ai.DownloadFunction(func(context.Context, []ai.DownloadRequest) ([]*ai.DownloadResult, error) { return nil, nil })

	var seenTimeout *ai.TimeoutConfig
	var sawDownload bool
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model:                model,
		Timeout:              agentTimeout,
		ExperimentalDownload: agentDownload,
		PrepareCall: func(ctx context.Context, opts LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			seenTimeout = opts.Timeout
			sawDownload = opts.ExperimentalDownload != nil
			return opts, nil
		},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hi"}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if seenTimeout != agentTimeout {
		t.Fatalf("expected PrepareCall to see the agent-level Timeout, got %+v", seenTimeout)
	}
	if !sawDownload {
		t.Fatal("expected PrepareCall to see the agent-level ExperimentalDownload")
	}

	seenTimeout = nil
	sawDownload = false
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{
		Prompt:               "hi",
		Timeout:              callTimeout,
		ExperimentalDownload: callDownload,
	}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if seenTimeout != callTimeout {
		t.Fatalf("expected the per-call Timeout to override the agent-level one, got %+v", seenTimeout)
	}
	if !sawDownload {
		t.Fatal("expected PrepareCall to see the per-call ExperimentalDownload")
	}
}

// TestWorkflowAgentPrepareCallStopWhenActiveToolsParity mirrors TS
// WorkflowAgent's prepareCall setting parity (d56638a): StopWhen, ActiveTools
// and ExperimentalDownload are visible on LanguageModelCallOptions and a
// PrepareCall mutation of ActiveTools is applied to the step's Tools.
func TestWorkflowAgentPrepareCallStopWhenActiveToolsParity(t *testing.T) {
	model := &wfMockModel{}
	var sawStopWhen bool
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model:    model,
		Tools:    []types.Tool{{Name: "t1"}, {Name: "t2"}},
		StopWhen: []ai.StopCondition{ai.IsStepCount(4)},
		PrepareCall: func(ctx context.Context, opts LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			sawStopWhen = len(opts.StopWhen) == 1
			// Restrict to a single tool via the hook, mirroring TS's
			// experimental_activeTools override.
			opts.ActiveTools = []string{"t1"}
			return opts, nil
		},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hi"}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if !sawStopWhen {
		t.Fatal("expected PrepareCall to see the agent-level StopWhen")
	}
	if len(model.opts) == 0 {
		t.Fatal("expected the model to be called")
	}
	if got := len(model.opts[0].Tools); got != 1 {
		t.Fatalf("expected PrepareCall's ActiveTools mutation to filter to 1 tool, got %d", got)
	}
}

// TestWorkflowAgentPrepareCallInitialInstructionsAndMessages mirrors TS
// WorkflowAgent's initial-inputs prepareCall parity (b666f57):
// LanguageModelCallOptions.InitialInstructions/InitialMessages carry the
// original, unmutated call inputs even after PrepareCall/PrepareStep rewrite
// System/Messages.
func TestWorkflowAgentPrepareCallInitialInstructionsAndMessages(t *testing.T) {
	model := &wfMockModel{}
	origMessages := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}
	var gotInitialInstructions string
	var gotInitialMessages []types.Message
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model:  model,
		System: "be nice",
		PrepareCall: func(ctx context.Context, opts LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			gotInitialInstructions = opts.InitialInstructions
			gotInitialMessages = opts.InitialMessages
			opts.System = "overridden"
			return opts, nil
		},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: origMessages}); err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}
	if gotInitialInstructions != "be nice" {
		t.Fatalf("expected InitialInstructions %q, got %q", "be nice", gotInitialInstructions)
	}
	if len(gotInitialMessages) != 1 || gotInitialMessages[0].Content[0].(types.TextContent).Text != "hi" {
		t.Fatalf("expected InitialMessages to carry the original messages, got %+v", gotInitialMessages)
	}
}

func durationPtr(d time.Duration) *time.Duration { return &d }

// wfToolSearchModel drives a two-step tool-discovery scenario: step 1 calls
// ai.ToolSearch() to surface a tool marked DeferLoading, step 2 calls that
// newly-discovered tool.
type wfToolSearchModel struct {
	calls         int
	toolNamesSeen [][]string
}

func (m *wfToolSearchModel) SpecificationVersion() string   { return "v3" }
func (m *wfToolSearchModel) Provider() string               { return "mock" }
func (m *wfToolSearchModel) ModelID() string                { return "mock-model" }
func (m *wfToolSearchModel) SupportsTools() bool            { return true }
func (m *wfToolSearchModel) SupportsStructuredOutput() bool { return true }
func (m *wfToolSearchModel) SupportsImageInput() bool       { return false }
func (m *wfToolSearchModel) DoGenerate(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.calls++
	names := make([]string, 0, len(opts.Tools))
	for _, tl := range opts.Tools {
		names = append(names, tl.Name)
	}
	m.toolNamesSeen = append(m.toolNamesSeen, names)
	switch m.calls {
	case 1:
		return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{
			{ID: "c1", ToolName: "toolSearch", Arguments: map[string]interface{}{"query": "secret"}},
		}}, nil
	case 2:
		return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{
			{ID: "c2", ToolName: "secret", Arguments: map[string]interface{}{}},
		}}, nil
	default:
		return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
	}
}
func (m *wfToolSearchModel) DoStream(_ context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "ok"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
	return testutil.NewMockTextStream(chunks), nil
}

// TestWorkflowAgentDeferredToolDiscovery closes audit row #24
// (state/parity/sep_23_2026/core-ai-part00.md): a WorkflowAgent tool marked
// DeferLoading must be hidden from the model until ai.ToolSearch() surfaces
// it, then callable on the very next step. Mirrors TS
// workflow/stream-text-iterator.ts's createToolSearchState +
// prepareToolSearch(filterActiveTools(...)), built on ai.NewToolSearchState
// / ai.ToolSearch (pkg/ai/tool_search.go, merged by P1-2c).
func TestWorkflowAgentDeferredToolDiscovery(t *testing.T) {
	model := &wfToolSearchModel{}
	secretExecuted := false
	deferredTool := types.Tool{
		Name:         "secret",
		Description:  "a secret tool",
		DeferLoading: true,
		Type:         types.ToolTypeFunction,
		Parameters:   map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(_ context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			secretExecuted = true
			return "ok", nil
		},
	}

	wa, err := NewWorkflowAgent(WorkflowAgent{
		Model:    model,
		Tools:    []types.Tool{ai.ToolSearch(), deferredTool},
		StopWhen: []ai.StopCondition{ai.IsStepCount(10)},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent() error = %v", err)
	}

	result, err := wa.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hi"})
	if err != nil {
		t.Fatalf("GenerateWithOptions() error = %v", err)
	}

	if len(model.toolNamesSeen) < 2 {
		t.Fatalf("expected at least 2 model calls, got %d", len(model.toolNamesSeen))
	}
	for _, name := range model.toolNamesSeen[0] {
		if name == "secret" {
			t.Fatalf("step 1 tools = %v, want secret hidden until discovered", model.toolNamesSeen[0])
		}
	}
	var discoveredOnStep2 bool
	for _, name := range model.toolNamesSeen[1] {
		if name == "secret" {
			discoveredOnStep2 = true
		}
	}
	if !discoveredOnStep2 {
		t.Fatalf("step 2 tools = %v, want secret discovered and visible", model.toolNamesSeen[1])
	}
	if !secretExecuted {
		t.Fatal("expected the deferred tool to be executed once discovered")
	}
	if result.FinishReason != types.FinishReasonStop {
		t.Fatalf("FinishReason = %v, want stop", result.FinishReason)
	}
}

func TestWorkflowResumeReusesExistingDenialResultAndStillEmitsDenialEvent(t *testing.T) {
	model := &wfMockModel{}
	executions := 0
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model: model,
		Tools: []types.Tool{{
			Name:         "deleteFile",
			ToolApproval: true,
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				executions++
				return nil, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorkflowAgent error: %v", err)
	}
	var mu sync.Mutex
	var chunks []provider.StreamChunk
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Delete /etc/passwd."}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "call-1", ToolName: "deleteFile", Arguments: map[string]interface{}{"path": "/etc/passwd"}},
				types.ToolApprovalRequestContent{ApprovalID: "approval-call-1", ToolCallID: "call-1"},
			}},
			{Role: types.RoleTool, Content: []types.ContentPart{
				types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: false, Reason: "Too dangerous"},
				types.ToolResultContent{ToolCallID: "call-1", ToolName: "deleteFile", Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "Too dangerous"}},
			}},
		},
		OnChunk: func(c provider.StreamChunk) { mu.Lock(); chunks = append(chunks, c); mu.Unlock() },
	})
	if err != nil {
		t.Fatalf("StreamWithOptions error: %v", err)
	}
	if _, err := stream.ReadAll(); err != nil {
		t.Fatalf("ReadAll error: %v", err)
	}
	if executions != 0 {
		t.Fatalf("executions = %d, want 0", executions)
	}
	results := 0
	for _, msg := range model.opts[0].Prompt.Messages {
		for _, part := range msg.Content {
			if r, ok := part.(types.ToolResultContent); ok && r.ToolCallID == "call-1" {
				results++
			}
		}
	}
	if results != 1 {
		t.Fatalf("tool results for call-1 in prompt = %d, want exactly 1: %+v", results, model.opts[0].Prompt.Messages)
	}
	mu.Lock()
	defer mu.Unlock()
	denied := 0
	for _, c := range chunks {
		if c.Type == provider.ChunkTypeToolOutputDenied && c.ToolResult != nil && c.ToolResult.ToolCallID == "call-1" {
			denied++
		}
	}
	if denied != 1 {
		t.Fatalf("tool-output-denied chunks = %d, want 1", denied)
	}
}

// TS #20833: approval requests are created and signed by the shared execution
// path, so they are returned from generate and from stream consumed without a
// writable, not only emitted as stream chunks.
func TestWorkflowApprovalRequestsAreTransportIndependent(t *testing.T) {
	secret := []byte("test-secret")
	newAgent := func(model provider.LanguageModel) *WorkflowAgent {
		a, err := NewWorkflowAgent(WorkflowAgent{
			Model: model,
			Tools: []types.Tool{{
				Name:         "t1",
				ToolApproval: true,
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					t.Fatal("tool must not run before approval")
					return nil, nil
				},
			}},
			ExperimentalToolApprovalSecret: secret,
		})
		if err != nil {
			t.Fatalf("NewWorkflowAgent error: %v", err)
		}
		return a
	}
	check := func(t *testing.T, steps []types.StepResult) {
		t.Helper()
		var found *types.ToolApprovalRequestContent
		for _, step := range steps {
			for _, part := range step.Content {
				if req, ok := part.(types.ToolApprovalRequestContent); ok && req.ToolCallID == "1" {
					found = &req
				}
			}
		}
		if found == nil {
			t.Fatalf("no approval request in step content: %+v", steps)
		}
		if found.Signature == "" {
			t.Fatalf("approval request is unsigned: %+v", found)
		}
		inMessages := false
		for _, step := range steps {
			for _, msg := range step.Response.Messages {
				for _, part := range msg.Content {
					if req, ok := part.(types.ToolApprovalRequestContent); ok && req.ToolCallID == "1" && req.Signature == found.Signature {
						inMessages = true
					}
				}
			}
		}
		if !inMessages {
			t.Fatalf("signed approval request missing from step response messages: %+v", steps)
		}
		if ok, err := ai.VerifyToolApprovalSignature(secret, found.Signature, found.ApprovalID, found.ToolCallID, found.ToolCall.ToolName, found.ToolCall.Arguments); err != nil || !ok {
			t.Fatalf("signature does not verify: ok=%v err=%v", ok, err)
		}
	}
	t.Run("generate", func(t *testing.T) {
		res, err := newAgent(&wfMockModel{}).GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "go"})
		if err != nil {
			t.Fatalf("Generate error: %v", err)
		}
		check(t, res.Steps)
	})
	t.Run("stream", func(t *testing.T) {
		model := &wfStreamToolCallModel{}
		res, err := newAgent(model).StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "go"})
		if err != nil {
			t.Fatalf("Stream error: %v", err)
		}
		for {
			if _, e := res.Stream().Next(); e != nil {
				if e != io.EOF {
					t.Fatalf("stream error: %v", e)
				}
				break
			}
		}
		check(t, res.Steps())
	})
}

// wfStreamToolCallModel streams a single call to tool "t1" with id "1".
type wfStreamToolCallModel struct{ wfMockModel }

func (m *wfStreamToolCallModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	call := types.ToolCall{ID: "1", ToolName: "t1", Arguments: map[string]interface{}{}}
	return testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeToolCall, ToolCall: &call},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
	}), nil
}

func approvedResumeMessages(ids ...string) []types.Message {
	assistant := []types.ContentPart{}
	responses := []types.ContentPart{}
	for _, id := range ids {
		assistant = append(assistant,
			types.ToolCallContent{ToolCallID: id, ToolName: "slow", Arguments: map[string]interface{}{}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-" + id, ToolCallID: id})
		responses = append(responses, types.ToolApprovalResponseContent{ApprovalID: "approval-" + id, Approved: true})
	}
	return []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
		{Role: types.RoleAssistant, Content: assistant},
		{Role: types.RoleTool, Content: responses},
	}
}

// TS #22135 (workflow half): approved calls resumed by the agent honor
// ToolCallConcurrency; the default runs them concurrently.
func TestWorkflowResumeApprovedToolCallConcurrency(t *testing.T) {
	run := func(t *testing.T, limit *int, want int) (maxActive int) {
		t.Helper()
		ov := newR113revharnOverlap(want)
		agent, err := NewWorkflowAgent(WorkflowAgent{
			Model:               &wfMockModel{},
			ToolCallConcurrency: limit,
			Tools: []types.Tool{{
				Name:         "slow",
				ToolApproval: true,
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					ov.hold(t)
					return "ok", nil
				},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: approvedResumeMessages("a", "b", "c")})
		if err != nil {
			t.Fatal(err)
		}
		_ = res
		return int(ov.peak.Load())
	}
	one, two := 1, 2
	if got := run(t, &one, 1); got != 1 {
		t.Fatalf("limit 1: max concurrent = %d, want 1", got)
	}
	if got := run(t, &two, 2); got != 2 {
		t.Fatalf("limit 2: max concurrent = %d, want 2", got)
	}
	if got := run(t, nil, 3); got != 3 {
		t.Fatalf("default: max concurrent = %d, want 3", got)
	}
}

func TestWorkflowRejectsInvalidToolCallConcurrency(t *testing.T) {
	zero := 0
	agent, err := NewWorkflowAgent(WorkflowAgent{Model: &wfMockModel{}, ToolCallConcurrency: &zero})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hi"}); err == nil || !strings.Contains(err.Error(), "toolCallConcurrency must be >= 1") {
		t.Fatalf("generate error = %v", err)
	}
	if _, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "hi"}); err == nil || !strings.Contains(err.Error(), "toolCallConcurrency must be >= 1") {
		t.Fatalf("stream error = %v", err)
	}
}

// TS #22135: approved calls resumed concurrently still yield results and
// stream events in model order, regardless of completion order.
func TestWorkflowResumeApprovedToolResultsStayInCallOrder(t *testing.T) {
	two := 2
	// Completion order is forced against call order, by explicit gates: all
	// three at once finish c, b, a; with a limit of two, c cannot start before
	// a slot frees, so b finishes first, then c, then a.
	finish := map[string][]string{"unbounded": {"c", "b", "a"}, "limit 2": {"b", "c", "a"}}
	for name, limit := range map[string]int{"unbounded": 0, "limit 2": two} {
		limit := limit
		gates := newR113revharnFinishOrder(finish[name]...)
		tool := types.Tool{
			Name:         "slow",
			ToolApproval: true,
			Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
				gates.finish(t, o.ToolCallID)
				return "result-" + o.ToolCallID, nil
			},
		}
		t.Run(name, func(t *testing.T) {
			messages, chunks, err := processWorkflowApprovalResume(context.Background(), workflowApprovalResumeOptions{
				messages:            approvedResumeMessages("a", "b", "c"),
				tools:               []types.Tool{tool},
				toolCallConcurrency: limit,
			})
			if err != nil {
				t.Fatal(err)
			}
			last := messages[len(messages)-1]
			var gotMsg []string
			for _, p := range last.Content {
				if r, ok := p.(types.ToolResultContent); ok {
					gotMsg = append(gotMsg, r.ToolCallID)
				}
			}
			var gotChunks []string
			for _, c := range chunks {
				if c.Type == provider.ChunkTypeToolResult {
					gotChunks = append(gotChunks, c.ToolResult.ToolCallID)
				}
			}
			want := []string{"a", "b", "c"}
			if !reflect.DeepEqual(gotMsg, want) || !reflect.DeepEqual(gotChunks, want) {
				t.Fatalf("message order %v, chunk order %v, want %v", gotMsg, gotChunks, want)
			}
		})
	}
}

// TS mapWithConcurrency: once the context is cancelled, queued approved calls
// are not started.
func TestWorkflowResumeDoesNotStartQueuedApprovedCallsAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var started []string
	tool := types.Tool{
		Name:         "slow",
		ToolApproval: true,
		Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			started = append(started, o.ToolCallID)
			mu.Unlock()
			cancel()
			return "ok", nil
		},
	}
	_, _, err := processWorkflowApprovalResume(ctx, workflowApprovalResumeOptions{
		messages:            approvedResumeMessages("a", "b", "c"),
		tools:               []types.Tool{tool},
		toolCallConcurrency: 1,
	})
	// TS mapWithConcurrency: the next claim's throwIfAborted rejects the
	// resume with the abort reason (review round 95).
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(started, []string{"a"}) {
		t.Fatalf("started = %v, want only [a]", started)
	}
}

// TS resolveToolContext: an approved tool resumed from history sees its
// context normalized by the tool's context schema (defaults applied), the
// same value the start/end callbacks report; an invalid context fails the
// resume instead of becoming a tool result.
func TestWorkflowResumeApprovedToolUsesSchemaNormalizedContext(t *testing.T) {
	ctxSchema := schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"region": map[string]interface{}{"type": "string", "default": "eu"}},
		"required":   []interface{}{"region"},
	})
	var executed, started, ended interface{}
	tool := types.Tool{
		Name:          "slow",
		ToolApproval:  true,
		ContextSchema: ctxSchema,
		Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			executed = o.ToolContext
			return "ok", nil
		},
	}
	_, _, err := processWorkflowApprovalResume(context.Background(), workflowApprovalResumeOptions{
		messages:     approvedResumeMessages("a"),
		tools:        []types.Tool{tool},
		toolsContext: map[string]interface{}{"slow": map[string]interface{}{}},
		onToolStart:  func(_ context.Context, e ai.OnToolCallStartEvent) { started = e.ToolContext },
		onToolEnd:    func(_ context.Context, e ai.OnToolCallFinishEvent) { ended = e.ToolContext },
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"region": "eu"}
	if !reflect.DeepEqual(executed, want) || !reflect.DeepEqual(started, want) || !reflect.DeepEqual(ended, want) {
		t.Fatalf("execute=%v start=%v end=%v, want %v", executed, started, ended, want)
	}

	bad := tool
	bad.ContextSchema = schema.NewSimpleJSONSchema(map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"region": map[string]interface{}{"type": "string"}}, "required": []interface{}{"region"},
	})
	_, _, err = processWorkflowApprovalResume(context.Background(), workflowApprovalResumeOptions{
		messages:     approvedResumeMessages("a"),
		tools:        []types.Tool{bad},
		toolsContext: map[string]interface{}{"slow": map[string]interface{}{}},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid tool context for slow") {
		t.Fatalf("err = %v, want invalid tool context failure", err)
	}
}

func TestWorkflowDeferredCallPauseUsesCallFlag(t *testing.T) {
	tools := []types.Tool{{Name: "search", ProviderExecuted: true, SupportsDeferredResults: true}}
	event := ai.OnStepFinishEvent{ToolCalls: []types.ToolCall{{ID: "c", ToolName: "search"}}}
	if workflowPausedStep(event, tools) {
		t.Fatal("workflow paused while awaiting a deferred provider result")
	}
	event.ToolCalls[0].ProviderExecutedSet = true
	if !workflowPausedStep(event, tools) {
		t.Fatal("workflow did not pause for an explicitly client-executed call without an executor")
	}
}
