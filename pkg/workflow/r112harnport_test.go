package workflow

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func r112harnportBool(v bool) *bool { return &v }

// r112harnportRun runs one tool call round and returns the messages the tool
// and the start callback received. hookTool puts the tool in a PrepareCall /
// PrepareStep result instead of the agent's own tool set.
func r112harnportRun(t *testing.T, mode, hook string, agentSetting, callSetting *bool) (toolMessages, startMessages []types.Message) {
	t.Helper()
	var mu sync.Mutex
	call := 0
	m := &testutil.MockLanguageModel{ProviderName: "mock", ModelName: "m", ToolSupport: true}
	m.DoStreamFunc = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		mu.Lock()
		call++
		n := call
		mu.Unlock()
		if n == 1 {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "test-call-id", ToolName: "testTool", Arguments: map[string]interface{}{"query": "weather"}}},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
			}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
	}
	m.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		mu.Lock()
		call++
		n := call
		mu.Unlock()
		if n == 1 {
			return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "test-call-id", ToolName: "testTool", Arguments: map[string]interface{}{"query": "weather"}}}, FinishReason: types.FinishReasonToolCalls}, nil
		}
		return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
	}
	tool := types.Tool{Name: "testTool", Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		mu.Lock()
		toolMessages = o.Messages
		mu.Unlock()
		return map[string]interface{}{"result": "success"}, nil
	}}
	cfg := WorkflowAgent{
		Model: m, Instructions: "sys", IncludeMessagesInToolExecution: agentSetting,
		OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) {
			mu.Lock()
			startMessages = e.Messages
			mu.Unlock()
		},
	}
	switch hook {
	case "":
		cfg.Tools = []types.Tool{tool}
	case "prepareCall":
		cfg.PrepareCall = func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			o.Tools = []types.Tool{tool}
			return o, nil
		}
	case "prepareStep":
		cfg.Tools = []types.Tool{tool}
		cfg.PrepareStep = func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			o.Tools = []types.Tool{tool}
			return o, nil
		}
	}
	a, err := NewWorkflowAgent(cfg)
	if err != nil {
		t.Fatal(err)
	}
	prior := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the weather?"}}}}
	if mode == "generate" {
		if _, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: prior, IncludeMessagesInToolExecution: callSetting}); err != nil {
			t.Fatal(err)
		}
		return
	}
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: prior, IncludeMessagesInToolExecution: callSetting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReadAll(); err != nil {
		t.Fatal(err)
	}
	return
}

// TS workflow-agent.test.ts > "includeMessagesInToolExecution": "passes the
// conversation by default", "passes no messages to tools when disabled on the
// agent", "passes no messages to tools when disabled for a call", "lets a call
// override the agent setting"; both modes, and for a tool that a PrepareCall
// or PrepareStep result supplies. The callbacks always keep the conversation.
func TestR112harnportIncludeMessagesInToolExecution(t *testing.T) {
	cases := []struct {
		name         string
		agent, call  *bool
		wantMessages bool
	}{
		{"passes the conversation by default", nil, nil, true},
		{"explicit true on the agent", r112harnportBool(true), nil, true},
		{"passes no messages to tools when disabled on the agent", r112harnportBool(false), nil, false},
		{"passes no messages to tools when disabled for a call", nil, r112harnportBool(false), false},
		{"lets a call override the agent setting (true over false)", r112harnportBool(false), r112harnportBool(true), true},
		{"lets a call override the agent setting (false over true)", r112harnportBool(true), r112harnportBool(false), false},
	}
	for _, mode := range []string{"stream", "generate"} {
		for _, hook := range []string{"", "prepareCall", "prepareStep"} {
			for _, c := range cases {
				t.Run(fmt.Sprintf("%s/%s/%s", mode, hook, c.name), func(t *testing.T) {
					tool, start := r112harnportRun(t, mode, hook, c.agent, c.call)
					if len(start) != 1 || start[0].Role != types.RoleUser {
						t.Fatalf("callback messages = %v, want the one user message", r76integRoles(start))
					}
					if c.wantMessages {
						if len(tool) != 1 || tool[0].Role != types.RoleUser {
							t.Fatalf("tool messages = %q, want the conversation", r76integRoles(tool))
						}
						return
					}
					if tool == nil || len(tool) != 0 {
						t.Fatalf("tool messages = %#v, want an empty non-nil slice", tool)
					}
				})
			}
		}
	}
}

// An approved tool resumed from history gets no messages either; its start
// callback keeps them.
func TestR112harnportIncludeMessagesInToolExecutionResume(t *testing.T) {
	for _, tc := range []struct {
		name         string
		agent, call  *bool
		wantMessages bool
	}{
		{"default", nil, nil, true},
		{"agent false", r112harnportBool(false), nil, false},
		{"call false", nil, r112harnportBool(false), false},
		{"call true over agent false", r112harnportBool(false), r112harnportBool(true), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var execMessages, startMessages []types.Message
			agent, err := NewWorkflowAgent(WorkflowAgent{
				Model: &wfMockModel{}, IncludeMessagesInToolExecution: tc.agent,
				Tools: []types.Tool{{
					Name: "getWeather", ToolApproval: true,
					Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
						execMessages = o.Messages
						return "sunny", nil
					},
				}},
				OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { startMessages = e.Messages },
			})
			if err != nil {
				t.Fatal(err)
			}
			st, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: workflowApprovalMessages(""), IncludeMessagesInToolExecution: tc.call})
			if err != nil {
				t.Fatal(err)
			}
			_ = st.Steps()
			if len(startMessages) == 0 {
				t.Fatal("the start callback must keep the conversation")
			}
			if tc.wantMessages && len(execMessages) != len(startMessages) {
				t.Fatalf("exec messages = %d, want %d", len(execMessages), len(startMessages))
			}
			if !tc.wantMessages && (execMessages == nil || len(execMessages) != 0) {
				t.Fatalf("exec messages = %#v, want empty non-nil", execMessages)
			}
		})
	}
}
