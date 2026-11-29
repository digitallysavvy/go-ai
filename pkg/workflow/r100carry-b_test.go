package workflow

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS 8a75476672: packages/workflow/src/workflow-agent-empty-text-metadata.test.ts

var r100carrybMeta = json.RawMessage(`{"openai":{"itemId":"msg_x","phase":"final_answer"}}`)

// r100carrybModel replays one generate result and one stream per call: the
// first call returns the tool call, the second the final content.
type r100carrybModel struct {
	wfMockModel
	finalContent []types.ContentPart
	finalChunks  []provider.StreamChunk
	genCalls     int
	streamCalls  int
}

func (m *r100carrybModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.genCalls++
	if m.genCalls == 1 {
		return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls,
			ToolCalls: []types.ToolCall{{ID: "call_x", ToolName: "send_message", Arguments: map[string]interface{}{"text": "Hello"}}}}, nil
	}
	return &types.GenerateResult{FinishReason: types.FinishReasonStop, Content: m.finalContent}, nil
}

func (m *r100carrybModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	m.streamCalls++
	if m.streamCalls == 1 {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call_x", ToolName: "send_message", Arguments: map[string]interface{}{"text": "Hello"}}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
		}), nil
	}
	return testutil.NewMockTextStream(append(append([]provider.StreamChunk(nil), m.finalChunks...),
		provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop})), nil
}

func r100carrybAgent(t *testing.T, m *r100carrybModel) *WorkflowAgent {
	t.Helper()
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{{
		Name:       "send_message",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"text": map[string]interface{}{"type": "string"}}, "required": []string{"text"}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "OK", nil
		},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func r100carrybRoles(msgs []types.Message) []types.MessageRole {
	var out []types.MessageRole
	for _, m := range msgs {
		out = append(out, m.Role)
	}
	return out
}

func r100carrybAssertEmptyMeta(t *testing.T, msg types.Message) {
	t.Helper()
	if msg.Role != types.RoleAssistant || len(msg.Content) != 1 {
		t.Fatalf("message = %+v", msg)
	}
	text, ok := msg.Content[0].(types.TextContent)
	if !ok || text.Text != "" {
		t.Fatalf("part = %#v", msg.Content[0])
	}
	got, _ := json.Marshal(text.ProviderOptions)
	if string(got) != string(r100carrybMeta) {
		t.Fatalf("providerOptions = %s, want %s", got, r100carrybMeta)
	}
}

// generate: keeps empty text with provider metadata in responseMessages.
func TestR100carrybGenerateKeepsEmptyTextWithMetadata(t *testing.T) {
	m := &r100carrybModel{finalContent: []types.ContentPart{types.TextContent{Text: "", ProviderMetadata: r100carrybMeta}}}
	res, err := r100carrybAgent(t, m).GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "Say hello"})
	if err != nil {
		t.Fatal(err)
	}
	r100carrybAssertEmptyMeta(t, res.ResponseMessages[len(res.ResponseMessages)-1])
}

// generate: omits empty text without provider metadata.
func TestR100carrybGenerateOmitsEmptyTextWithoutMetadata(t *testing.T) {
	m := &r100carrybModel{finalContent: []types.ContentPart{types.TextContent{Text: ""}}}
	res, err := r100carrybAgent(t, m).GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "Say hello"})
	if err != nil {
		t.Fatal(err)
	}
	roles := r100carrybRoles(res.ResponseMessages)
	if len(roles) != 2 || roles[0] != types.RoleAssistant || roles[1] != types.RoleTool {
		t.Fatalf("roles = %v", roles)
	}
}

// generate: keeps empty text in the same message as reasoning, in order.
func TestR100carrybGenerateKeepsEmptyTextWithReasoningInOrder(t *testing.T) {
	m := &r100carrybModel{finalContent: []types.ContentPart{
		types.ReasoningContent{Text: "", ProviderMetadata: json.RawMessage(`{"openai":{"itemId":"rs_y"}}`)},
		types.TextContent{Text: "", ProviderMetadata: r100carrybMeta},
	}}
	res, err := r100carrybAgent(t, m).GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "Say hello"})
	if err != nil {
		t.Fatal(err)
	}
	last := res.ResponseMessages[len(res.ResponseMessages)-1]
	if last.Role != types.RoleAssistant || len(last.Content) != 2 {
		t.Fatalf("last = %+v", last)
	}
	if _, ok := last.Content[0].(types.ReasoningContent); !ok {
		t.Fatalf("part 0 = %#v", last.Content[0])
	}
	if _, ok := last.Content[1].(types.TextContent); !ok {
		t.Fatalf("part 1 = %#v", last.Content[1])
	}
	assistants := 0
	for _, r := range r100carrybRoles(res.ResponseMessages) {
		if r == types.RoleAssistant {
			assistants++
		}
	}
	if assistants != 2 {
		t.Fatalf("assistant messages = %d, want 2", assistants)
	}
}

// stream: keeps empty text with provider metadata on text-start / text-end.
func TestR100carrybStreamKeepsEmptyTextWithMetadata(t *testing.T) {
	for _, where := range []string{"text-start", "text-end"} {
		where := where
		t.Run(where, func(t *testing.T) {
			start := provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "1"}
			end := provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "1"}
			if where == "text-start" {
				start.ProviderMetadata = r100carrybMeta
			} else {
				end.ProviderMetadata = r100carrybMeta
			}
			m := &r100carrybModel{finalChunks: []provider.StreamChunk{start, end}}
			st, err := r100carrybAgent(t, m).StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "Say hello"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.ReadAll(); err != nil {
				t.Fatal(err)
			}
			msgs := st.Messages()
			r100carrybAssertEmptyMeta(t, msgs[len(msgs)-1])
			r100carrybAssertRoles(t, st.Messages(), types.RoleUser, types.RoleAssistant, types.RoleTool, types.RoleAssistant)
			r100carrybAssertRoles(t, st.ResponseMessages(), types.RoleAssistant, types.RoleTool, types.RoleAssistant)
		})
	}
}

// stream: omits empty text without provider metadata.
func TestR100carrybStreamOmitsEmptyTextWithoutMetadata(t *testing.T) {
	m := &r100carrybModel{finalChunks: []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
	}}
	st, err := r100carrybAgent(t, m).StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "Say hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReadAll(); err != nil {
		t.Fatal(err)
	}
	r100carrybAssertRoles(t, st.Messages(), types.RoleUser, types.RoleAssistant, types.RoleTool)
	r100carrybAssertRoles(t, st.ResponseMessages(), types.RoleAssistant, types.RoleTool)
}

func r100carrybAssertRoles(t *testing.T, msgs []types.Message, want ...types.MessageRole) {
	t.Helper()
	got := r100carrybRoles(msgs)
	if len(got) != len(want) {
		t.Fatalf("roles = %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("roles = %v, want %v", got, want)
		}
	}
}

// Messages is the whole conversation, with or without a user OnEnd callback
// (TS stream result `messages`), and carries the resumed approval's tool
// message ahead of the first step.
func TestR100carrybStreamMessagesIsWholeConversation(t *testing.T) {
	m := &r100carrybModel{finalChunks: []provider.StreamChunk{{Type: provider.ChunkTypeText, ID: "1", Text: "done"}}}
	for _, withOnEnd := range []bool{false, true} {
		var ended []types.Message
		opts := WorkflowStreamOptions{Prompt: "Say hello"}
		if withOnEnd {
			opts.OnEnd = func(_ context.Context, e ai.OnFinishEvent) { ended = e.Messages }
		}
		m.streamCalls = 0
		st, err := r100carrybAgent(t, m).StreamWithOptions(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.ReadAll(); err != nil {
			t.Fatal(err)
		}
		r100carrybAssertRoles(t, st.Messages(), types.RoleUser, types.RoleAssistant, types.RoleTool, types.RoleAssistant)
		if withOnEnd && len(ended) != 4 {
			t.Fatalf("OnEnd messages = %d, want 4", len(ended))
		}
	}
}

// TS getToolCallbackMessages: an approved tool resumed from history, its start
// and end callbacks all receive the conversation without system messages (and
// without a trailing assistant message), as a tool run in the loop does.
func TestR100carrybResumeToolCallbackMessagesDropSystem(t *testing.T) {
	model := &wfMockModel{}
	var execMessages, startMessages, endMessages []types.Message
	agent, err := NewWorkflowAgent(WorkflowAgent{
		Model:                 model,
		AllowSystemInMessages: true,
		Tools: []types.Tool{{
			Name:         "getWeather",
			ToolApproval: true,
			Execute: func(_ context.Context, _ map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
				execMessages = opts.Messages
				return "sunny", nil
			},
		}},
		OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { startMessages = e.Messages },
	})
	if err != nil {
		t.Fatal(err)
	}
	messages := append([]types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "be brief"}}}}, workflowApprovalMessages("")...)
	stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Messages:           messages,
		OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) { endMessages = e.Messages },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Steps()
	for name, got := range map[string][]types.Message{"execute": execMessages, "start": startMessages, "end": endMessages} {
		if len(got) != len(messages)-1 {
			t.Fatalf("%s messages = %d, want %d without the system message", name, len(got), len(messages)-1)
		}
		for _, m := range got {
			if m.Role == types.RoleSystem {
				t.Fatalf("%s messages hold a system message", name)
			}
		}
	}
}
