package agent

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const core23CAUSR = "packages/ai/src/agent/create-agent-ui-stream-response.test.ts"

// core23ToModelOutputRun is the TS "when using tools toModelOutput" beforeEach: one stream call, a
// history with a finished tool call whose toModelOutput must be applied, and the whole response
// body read as SSE events.
func core23ToModelOutputRun(t *testing.T) (calls []*provider.GenerateOptions, events []string) {
	t.Helper()
	var mu sync.Mutex
	model := &functionalAgentLanguageModel{doStream: func(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		mu.Lock()
		calls = append(calls, o)
		mu.Unlock()
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"},
			{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"}, {Type: provider.ChunkTypeText, ID: "1", Text: ", "}, {Type: provider.ChunkTypeText, ID: "1", Text: "world!"},
			{Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}}
	a := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{{
		Name: "example", Description: "Example tool",
		Parameters:   map[string]interface{}{"type": "object", "properties": map[string]interface{}{"input": map[string]interface{}{"type": "string"}}, "required": []interface{}{"input"}, "additionalProperties": false},
		OutputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}},
		ToModelOutput: func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			out := o.Output.(map[string]interface{})
			return &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{types.TextContentBlock{Text: out["value"].(string)}}}, nil
		},
	}}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := CreateAgentUIStreamResponseFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
		UIMessages: json.RawMessage(`[
			{"role":"user","id":"msg-1","parts":[{"type":"text","text":"Hello, world!"}]},
			{"role":"assistant","id":"msg-2","parts":[{"type":"tool-example","toolCallId":"call-1","state":"output-available","input":{"input":"Hello, world!"},"output":{"value":"Example tool: Hello, world!"}}]}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range strings.SplitAfter(string(body), "\n\n") {
		if e != "" {
			events = append(events, e)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]*provider.GenerateOptions(nil), calls...), events
}

// TS: packages/ai/src/agent/create-agent-ui-stream-response.test.ts :: createAgentUIStreamResponse > when using tools toModelOutput > should have a single call that contains the tool result as text
func TestTSPortCore23UIResponseToModelOutputSingleCall(t *testing.T) {
	calls, _ := core23ToModelOutputRun(t)
	if len(calls) != 1 {
		t.Fatalf("model calls = %d, want 1", len(calls))
	}
	o := calls[0]
	msgs := core23Norm(t, o.Prompt.Messages).([]interface{})
	want := core23J(t, `[
		{"role":"user","content":[{"type":"text","text":"Hello, world!"}]},
		{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call-1","toolName":"example"}]},
		{"role":"tool","content":[{"type":"tool-result","toolCallId":"call-1","toolName":"example","output":{"type":"content"}}]}]`)
	if d := core23Subset(msgs, want, "prompt"); d != "" {
		t.Fatalf("%s\nprompt = %v", d, msgs)
	}
	// assistant tool-call input {"input":"Hello, world!"}
	call := o.Prompt.Messages[1].Content[0].(types.ToolCallContent)
	var in map[string]interface{}
	if call.Input != "" {
		_ = json.Unmarshal([]byte(call.Input), &in)
	} else {
		in = call.Arguments
	}
	if !reflect.DeepEqual(in, map[string]interface{}{"input": "Hello, world!"}) {
		t.Fatalf("tool-call input = %v", in)
	}
	// tool-result output {type: content, value: [{type: text, text: "Example tool: Hello, world!"}]}
	res := o.Prompt.Messages[2].Content[0].(types.ToolResultContent)
	if res.Output == nil || res.Output.Type != types.ToolResultOutputContent || len(res.Output.Content) != 1 {
		t.Fatalf("tool-result output = %+v", res.Output)
	}
	if b, ok := res.Output.Content[0].(types.TextContentBlock); !ok || b.Text != "Example tool: Hello, world!" {
		t.Fatalf("tool-result output block = %#v", res.Output.Content[0])
	}
	if o.ToolChoice.Type != "auto" && o.ToolChoice.Type != "" {
		t.Fatalf("toolChoice = %+v, want auto", o.ToolChoice)
	}
	if o.IncludeRawChunks {
		t.Fatal("includeRawChunks = true, want false")
	}
	if ua := o.Headers["user-agent"]; !strings.Contains(ua, "ai-sdk-agent/tool-loop") {
		t.Fatalf("user-agent = %q", ua)
	}
	if len(o.Tools) != 1 || o.Tools[0].Name != "example" || o.Tools[0].Description != "Example tool" {
		t.Fatalf("tools = %+v", o.Tools)
	}
	wantSchema := core23J(t, `{"type":"object","properties":{"input":{"type":"string"}},"required":["input"],"additionalProperties":false}`)
	if got := core23Norm(t, o.Tools[0].Parameters); !reflect.DeepEqual(got, wantSchema) {
		t.Fatalf("tool input schema = %v, want %v", got, wantSchema)
	}
}

// TS: packages/ai/src/agent/create-agent-ui-stream-response.test.ts :: createAgentUIStreamResponse > when using tools toModelOutput > should return the UI message stream response
func TestTSPortCore23UIResponseToModelOutputEvents(t *testing.T) {
	_, events := core23ToModelOutputRun(t)
	want := []string{
		`data: {"type":"start","messageId":"msg-2"}` + "\n\n",
		`data: {"type":"start-step"}` + "\n\n",
		`data: {"type":"text-start","id":"1"}` + "\n\n",
		`data: {"type":"text-delta","id":"1","delta":"Hello"}` + "\n\n",
		`data: {"type":"text-delta","id":"1","delta":", "}` + "\n\n",
		`data: {"type":"text-delta","id":"1","delta":"world!"}` + "\n\n",
		`data: {"type":"text-end","id":"1"}` + "\n\n",
		`data: {"type":"finish-step"}` + "\n\n",
		`data: {"type":"finish","finishReason":"stop"}` + "\n\n",
		"data: [DONE]\n\n",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %q\nwant %q", events, want)
	}
}

// TS: packages/ai/src/agent/create-agent-ui-stream-response.test.ts :: createAgentUIStreamResponse > when using onFinish without originalMessages > should call onFinish callback and complete stream without errors
func TestTSPortCore23UIResponseOnFinishWithoutOriginalMessages(t *testing.T) {
	model := &functionalAgentLanguageModel{doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Done!"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}}
	a := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{{
		Name: "testTool", Description: "Test tool",
		Parameters:   map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}},
		OutputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"result": map[string]interface{}{"type": "string"}}, "required": []interface{}{"result"}},
	}}})
	var mu sync.Mutex
	var finishMessages interface{}
	finishCalled := false
	var stepEnds []map[string]interface{}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// OriginalMessages is not given: CreateAgentUIStreamFromUIMessages fills it from the input.
	resp, err := CreateAgentUIStreamResponseFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
		UIMessages: json.RawMessage(`[
			{"role":"user","id":"msg-1","parts":[{"type":"text","text":"Run test tool"}]},
			{"role":"assistant","id":"msg-2","parts":[{"type":"tool-testTool","toolCallId":"call-1","state":"output-available","input":{"value":"test"},"output":{"result":"success"}}]}]`),
		UIMessageStream: ai.UIMessageStreamResultOptions{
			OnEnd: func(e map[string]interface{}) {
				mu.Lock()
				finishCalled = true
				finishMessages = e["messages"]
				mu.Unlock()
			},
			OnStepEnd: func(e map[string]interface{}) { mu.Lock(); stepEnds = append(stepEnds, e); mu.Unlock() },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"type":"finish"`) {
		t.Fatalf("response has no finish chunk: %s", body)
	}
	mu.Lock()
	defer mu.Unlock()
	if !finishCalled {
		t.Fatal("onFinish (onEnd) was not called")
	}
	if msgs, _ := core23Norm(t, finishMessages).([]interface{}); len(msgs) != 2 {
		t.Fatalf("onEnd messages = %v, want 2", msgs)
	}
	if len(stepEnds) != 1 {
		t.Fatalf("UI step end calls = %d, want 1", len(stepEnds))
	}
	// TS: parts: arrayContaining([objectContaining({type: 'text', text: 'Done!'})]).
	got := core23Norm(t, stepEnds[0]["responseMessage"]).(map[string]interface{})
	if got["id"] != "msg-2" || got["role"] != "assistant" {
		t.Fatalf("responseMessage = %v", got)
	}
	found := false
	for _, p := range got["parts"].([]interface{}) {
		if pm, ok := p.(map[string]interface{}); ok && pm["type"] == "text" && pm["text"] == "Done!" {
			found = true
		}
	}
	if !found {
		t.Fatalf("responseMessage.parts has no text part Done!: %v", got["parts"])
	}
}

// TS: packages/ai/src/agent/create-agent-ui-stream-response.test.ts :: createAgentUIStreamResponse > should pass sandbox to tool execution
func TestTSPortCore23UIResponseSandboxToToolExecution(t *testing.T) {
	type sandbox struct{ description string }
	sb := &sandbox{description: "test sandbox"}
	var mu sync.Mutex
	var received interface{}
	var n int
	model := &functionalAgentLanguageModel{doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		mu.Lock()
		n++
		first := n == 1
		mu.Unlock()
		if first {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "testTool", RawArguments: `{ "value": "test" }`}},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool-calls"},
			}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Done"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}}
	a := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{{
		Name: "testTool", Description: "Test tool",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}},
		Execute: func(_ context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			received = o.ExperimentalSandbox
			mu.Unlock()
			return in["value"].(string) + "-result", nil
		},
	}}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := CreateAgentUIStreamResponseFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
		UIMessages:   json.RawMessage(`[{"role":"user","id":"msg-1","parts":[{"type":"text","text":"Run the test tool"}]}]`),
		AgentOptions: AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{ExperimentalSandbox: sb}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if received != interface{}(sb) {
		t.Fatalf("tool received sandbox %v, want the one passed to the call", received)
	}
}

// TS: packages/ai/src/agent/pipe-agent-ui-stream-to-response.test.ts :: pipeAgentUIStreamToResponse > calls onUIMessageStepEnd with the accumulated response message
func TestTSPortCore23PipeAgentUIStepEnd(t *testing.T) {
	model := &functionalAgentLanguageModel{doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "text-1"}, {Type: provider.ChunkTypeText, ID: "text-1", Text: "Hello!"}, {Type: provider.ChunkTypeTextEnd, ID: "text-1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}}
	var mu sync.Mutex
	var stepEnds []map[string]interface{}
	var out strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := PipeAgentUIStreamFromUIMessagesToResponse(ctx, NewToolLoopAgent(AgentConfig{Model: model}), CreateAgentUIStreamFromUIMessagesOptions{
		UIMessages: json.RawMessage(`[{"id":"user-1","role":"user","parts":[{"type":"text","text":"Say hello."}]}]`),
		UIMessageStream: ai.UIMessageStreamResultOptions{
			GenerateMessageID: func() string { return "assistant-1" },
			OnStepEnd:         func(e map[string]interface{}) { mu.Lock(); stepEnds = append(stepEnds, e); mu.Unlock() },
		},
	}, &out)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(stepEnds) != 1 {
		t.Fatalf("UI step end calls = %d, want 1", len(stepEnds))
	}
	want := core23J(t, `{"id":"assistant-1","role":"assistant","parts":[{"type":"step-start"},{"type":"text","text":"Hello!"}]}`)
	if d := core23Subset(core23Norm(t, stepEnds[0]["responseMessage"]), want, "responseMessage"); d != "" {
		t.Fatal(d)
	}
}
