package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const core23CAUS = "packages/ai/src/agent/create-agent-ui-stream.test.ts"

// core23Norm turns any value into its JSON-decoded form (maps, slices, float64, string, bool, nil).
func core23Norm(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// core23Subset reports the first difference of got against want with vitest toMatchObject
// semantics: objects are matched by the keys of want, arrays by length and element.
func core23Subset(got, want interface{}, path string) string {
	switch w := want.(type) {
	case map[string]interface{}:
		g, ok := got.(map[string]interface{})
		if !ok {
			return fmt.Sprintf("%s: got %v, want object", path, got)
		}
		keys := make([]string, 0, len(w))
		for k := range w {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			gv, present := g[k]
			if !present {
				return fmt.Sprintf("%s.%s: missing, want %v", path, k, w[k])
			}
			if d := core23Subset(gv, w[k], path+"."+k); d != "" {
				return d
			}
		}
		return ""
	case []interface{}:
		g, ok := got.([]interface{})
		if !ok || len(g) != len(w) {
			return fmt.Sprintf("%s: got %v, want array of %d", path, got, len(w))
		}
		for i := range w {
			if d := core23Subset(g[i], w[i], fmt.Sprintf("%s[%d]", path, i)); d != "" {
				return d
			}
		}
		return ""
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Sprintf("%s: got %#v, want %#v", path, got, want)
	}
	return ""
}

func core23J(t *testing.T, s string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad test JSON %q: %v", s, err)
	}
	return v
}

// core23TextModel is the TS createMockModel: one text-start/delta/end "response", finish stop.
// prompts records the prompt messages of every call.
type core23TextModel struct {
	functionalAgentLanguageModel
	mu      sync.Mutex
	prompts [][]types.Message
}

func newCore23TextModel() *core23TextModel {
	m := &core23TextModel{}
	m.doStream = func(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		m.mu.Lock()
		m.prompts = append(m.prompts, o.Prompt.Messages)
		m.mu.Unlock()
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "response"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}
	return m
}

func (m *core23TextModel) Provider() string { return "mock-provider" }
func (m *core23TextModel) ModelID() string  { return "mock-model-id" }

func (m *core23TextModel) callPrompts() [][]types.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([][]types.Message(nil), m.prompts...)
}

// core23DrainUI reads the chunk channel to its end and the error channel after it, with a watchdog.
func core23DrainUI(t *testing.T, chunks <-chan ai.UIMessageChunk, errs <-chan error) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for chunks != nil {
		select {
		case _, ok := <-chunks:
			if !ok {
				chunks = nil
			}
		case <-deadline:
			t.Fatal("watchdog: UI chunk stream did not end")
		}
	}
	select {
	case err := <-errs:
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
	case <-deadline:
		t.Fatal("watchdog: error channel did not close")
	}
}

// TS: packages/ai/src/agent/create-agent-ui-stream.test.ts :: createAgentUIStream > preserves generation callbacks and UI continuations (continuation: %s)
func TestTSPortCore23CreateAgentUIStreamCallbacksAndContinuations(t *testing.T) {
	for _, isContinuation := range []bool{false, true} {
		t.Run(fmt.Sprintf("continuation-%v", isContinuation), func(t *testing.T) {
			var mu sync.Mutex
			var events []string
			push := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
			var uiCalls int
			var uiEvent map[string]interface{}
			var stepFinishCalled int32
			original := ai.UIMessage{ID: "user-1", Role: "user", Parts: []ai.UIMessagePart{&ai.TextUIPart{Text: "Hello"}}}
			if isContinuation {
				original = ai.UIMessage{ID: "assistant-1", Role: "assistant", Parts: []ai.UIMessagePart{&ai.TextUIPart{Text: "Previous"}}}
			}
			a := NewToolLoopAgent(AgentConfig{Model: newCore23TextModel(), OnStepEndEvent: func(context.Context, ai.OnStepFinishEvent) { push("agent") }})
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			chunks, errs, err := CreateAgentUIStreamFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
				UIMessages: []ai.UIMessage{original},
				AgentOptions: AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{
					OnStepEnd:    func(context.Context, ai.OnStepFinishEvent) { push("generation") },
					OnStepFinish: func(context.Context, ai.OnStepFinishEvent) { atomic.AddInt32(&stepFinishCalled, 1) },
					OnEnd:        func(context.Context, ai.OnFinishEvent) { push("end") },
				}},
				UIMessageStream: ai.UIMessageStreamResultOptions{
					GenerateMessageID: func() string { return "assistant-new" },
					OnStepEnd:         func(e map[string]interface{}) { mu.Lock(); uiCalls++; uiEvent = e; mu.Unlock(); push("ui") },
					OnStepFinish:      func(map[string]interface{}) { atomic.AddInt32(&stepFinishCalled, 1) },
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			core23DrainUI(t, chunks, errs)
			mu.Lock()
			defer mu.Unlock()
			if len(events) != 4 {
				t.Fatalf("events = %v, want 4 events", events)
			}
			// The UI step callback runs on the UI stream goroutine, so its position relative to
			// the agent end callback is not fixed; the agent callbacks stay ordered.
			all := append([]string(nil), events...)
			sort.Strings(all)
			pos := map[string]int{}
			for i, e := range events {
				pos[e] = i
			}
			if !reflect.DeepEqual(all, []string{"agent", "end", "generation", "ui"}) || pos["generation"] > pos["end"] {
				t.Fatalf("events = %v, want agent, generation, end and ui once each with generation before end", events)
			}
			if uiCalls != 1 {
				t.Fatalf("UI step end calls = %d, want 1", uiCalls)
			}
			if got := uiEvent["isContinuation"]; got != isContinuation {
				t.Fatalf("isContinuation = %v, want %v", got, isContinuation)
			}
			resp := core23Norm(t, uiEvent["responseMessage"]).(map[string]interface{})
			wantID, wantMsgs := "assistant-new", 2
			wantParts := `[{"type":"step-start"},{"type":"text","text":"response","state":"done"}]`
			if isContinuation {
				wantID, wantMsgs = "assistant-1", 1
				wantParts = `[{"type":"text","text":"Previous"},{"type":"step-start"},{"type":"text","text":"response","state":"done"}]`
			}
			if resp["id"] != wantID {
				t.Fatalf("responseMessage.id = %v, want %s", resp["id"], wantID)
			}
			if msgs, _ := core23Norm(t, uiEvent["messages"]).([]interface{}); len(msgs) != wantMsgs {
				t.Fatalf("messages length = %d, want %d", len(msgs), wantMsgs)
			}
			if got := resp["parts"]; !reflect.DeepEqual(got, core23J(t, wantParts)) {
				t.Fatalf("responseMessage.parts = %v, want %s", got, wantParts)
			}
			if n := atomic.LoadInt32(&stepFinishCalled); n != 0 {
				t.Fatalf("deprecated onStepFinish called %d times, want 0", n)
			}
			if len(original.Parts) != 1 {
				t.Fatalf("input message parts = %d, want 1 (input must not be mutated)", len(original.Parts))
			}
		})
	}
}

// TS: packages/ai/src/agent/create-agent-ui-stream.test.ts :: createAgentUIStream > provides accumulated UI messages after every agent step
func TestTSPortCore23CreateAgentUIStreamAccumulatedMessages(t *testing.T) {
	var calls int32
	model := &functionalAgentLanguageModel{doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "weather", RawArguments: `{"location":"San Francisco"}`}},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool-calls"},
			}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-1"},
			{Type: provider.ChunkTypeReasoning, ID: "reasoning-1", Text: "The tool returned 72\u00b0F."},
			{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-1"},
			{Type: provider.ChunkTypeTextStart, ID: "text-1"},
			{Type: provider.ChunkTypeText, ID: "text-1", Text: "It is 72\u00b0F in San Francisco."},
			{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}}
	weather := types.Tool{Name: "weather", Parameters: map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"location": map[string]interface{}{"type": "string"}}, "required": []interface{}{"location"},
	}, Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"location": in["location"], "temperature": 72}, nil
	}}
	var mu sync.Mutex
	var agentStepEnds int
	var uiEvents []map[string]interface{}
	a := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{weather}})
	user := ai.UIMessage{ID: "user-1", Role: "user", Parts: []ai.UIMessagePart{&ai.TextUIPart{Text: "What is the weather in San Francisco?"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	chunks, errs, err := CreateAgentUIStreamFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
		UIMessages: []ai.UIMessage{user},
		AgentOptions: AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{
			OnStepEnd: func(context.Context, ai.OnStepFinishEvent) { mu.Lock(); agentStepEnds++; mu.Unlock() },
		}},
		UIMessageStream: ai.UIMessageStreamResultOptions{
			GenerateMessageID: func() string { return "assistant-1" },
			MessageMetadata: func(part map[string]interface{}) map[string]interface{} {
				return map[string]interface{}{"partType": part["type"]}
			},
			OnStepEnd: func(e map[string]interface{}) { mu.Lock(); uiEvents = append(uiEvents, e); mu.Unlock() },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	core23DrainUI(t, chunks, errs)
	mu.Lock()
	defer mu.Unlock()
	if agentStepEnds != 2 {
		t.Fatalf("agent onStepEnd calls = %d, want 2", agentStepEnds)
	}
	// TS also asserts the first onStepEnd event has no `responseMessage` property: ai.OnStepFinishEvent
	// is a typed struct without that field, so the assertion is a compile-time fact in Go.
	if len(uiEvents) != 2 {
		t.Fatalf("UI step end calls = %d, want 2", len(uiEvents))
	}
	first := uiEvents[0]
	if first["isContinuation"] != false {
		t.Fatalf("first isContinuation = %v, want false", first["isContinuation"])
	}
	msgs, _ := core23Norm(t, first["messages"]).([]interface{})
	if len(msgs) != 2 || !reflect.DeepEqual(msgs[0], core23Norm(t, user)) {
		t.Fatalf("first messages = %v, want [user message, object]", msgs)
	}
	wantFirst := core23J(t, `{"id":"assistant-1","role":"assistant","metadata":{"partType":"finish-step"},"parts":[
		{"type":"step-start"},
		{"type":"tool-weather","toolCallId":"call-1","state":"output-available","input":{"location":"San Francisco"},"output":{"location":"San Francisco","temperature":72}}]}`)
	if d := core23Subset(core23Norm(t, first["responseMessage"]), wantFirst, "first.responseMessage"); d != "" {
		t.Fatal(d)
	}
	wantSecond := core23J(t, `{"id":"assistant-1","role":"assistant","metadata":{"partType":"finish-step"},"parts":[
		{"type":"step-start"},{"type":"tool-weather"},{"type":"step-start"},
		{"type":"reasoning","text":"The tool returned 72\u00b0F."},{"type":"text","text":"It is 72\u00b0F in San Francisco."}]}`)
	if d := core23Subset(core23Norm(t, uiEvents[1]["responseMessage"]), wantSecond, "second.responseMessage"); d != "" {
		t.Fatal(d)
	}
}

func core23DataPartUIMessages() string {
	return `[{"id":"1","role":"user","parts":[{"type":"text","text":"What project?"},{"type":"data-context","data":{"project":"AI SDK"}}]}]`
}

// TS: packages/ai/src/agent/create-agent-ui-stream.test.ts :: createAgentUIStream > should convert custom data parts through the %s helper
func TestTSPortCore23CreateAgentUIStreamConvertDataPart(t *testing.T) {
	for _, helper := range []string{"stream", "response"} {
		t.Run(helper, func(t *testing.T) {
			model := newCore23TextModel()
			a := NewToolLoopAgent(AgentConfig{Model: model})
			var converted int32
			opts := CreateAgentUIStreamFromUIMessagesOptions{
				UIMessages: json.RawMessage(core23DataPartUIMessages()),
				ConvertDataPart: func(part ai.DataUIPart) types.ContentPart {
					atomic.AddInt32(&converted, 1)
					project := part.Data.(map[string]interface{})["project"].(string)
					return types.TextContent{Text: "Project: " + project}
				},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if helper == "stream" {
				chunks, errs, err := CreateAgentUIStreamFromUIMessages(ctx, a, opts)
				if err != nil {
					t.Fatal(err)
				}
				core23DrainUI(t, chunks, errs)
			} else {
				resp, err := CreateAgentUIStreamResponseFromUIMessages(ctx, a, opts)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = resp.Body.Close() }()
				if _, err := io.ReadAll(resp.Body); err != nil {
					t.Fatal(err)
				}
			}
			if n := atomic.LoadInt32(&converted); n != 1 {
				t.Fatalf("convertDataPart calls = %d, want 1", n)
			}
			prompts := model.callPrompts()
			if len(prompts) == 0 {
				t.Fatal("model was not called")
			}
			want := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What project?"}, types.TextContent{Text: "Project: AI SDK"}}}}
			if !reflect.DeepEqual(core23Norm(t, prompts[0]), core23Norm(t, want)) {
				t.Fatalf("prompt = %+v, want %+v", prompts[0], want)
			}
		})
	}
}

// TS: packages/ai/src/agent/create-agent-ui-stream.test.ts :: createAgentUIStream > should ignore data parts without a converted result (%s)
func TestTSPortCore23CreateAgentUIStreamIgnoreDataPart(t *testing.T) {
	// TS runs the case with convertDataPart undefined and with `() => undefined`; Go: a nil
	// ConvertDataPart and a function returning a nil ContentPart.
	for _, c := range []struct {
		name    string
		convert func(ai.DataUIPart) types.ContentPart
	}{
		{"undefined", nil},
		{"returns-undefined", func(ai.DataUIPart) types.ContentPart { return nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			model := newCore23TextModel()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			chunks, errs, err := CreateAgentUIStreamFromUIMessages(ctx, NewToolLoopAgent(AgentConfig{Model: model}), CreateAgentUIStreamFromUIMessagesOptions{
				UIMessages:      json.RawMessage(`[{"id":"1","role":"user","parts":[{"type":"text","text":"Hello"},{"type":"data-context","data":{"project":"AI SDK"}}]}]`),
				ConvertDataPart: c.convert,
			})
			if err != nil {
				t.Fatal(err)
			}
			core23DrainUI(t, chunks, errs)
			prompts := model.callPrompts()
			if len(prompts) == 0 {
				t.Fatal("model was not called")
			}
			want := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}
			if !reflect.DeepEqual(core23Norm(t, prompts[0]), core23Norm(t, want)) {
				t.Fatalf("prompt = %+v, want %+v", prompts[0], want)
			}
		})
	}
}

// TS: packages/ai/src/agent/create-agent-ui-stream.test.ts :: createAgentUIStream > should reject stale terminal input for a currently available tool
func TestTSPortCore23CreateAgentUIStreamRejectsStaleTerminalInput(t *testing.T) {
	a := NewToolLoopAgent(AgentConfig{Model: newCore23TextModel(), Tools: []types.Tool{currentTestTool()}})
	_, _, err := CreateAgentUIStreamFromUIMessages(context.Background(), a, CreateAgentUIStreamFromUIMessagesOptions{
		UIMessages: json.RawMessage(`[{"id":"assistant-1","role":"assistant","parts":[{"type":"tool-current","toolCallId":"call-1","state":"output-available","input":{"previous":"value"},"output":{"result":"done"}}]}]`),
	})
	const want = "Type validation failed for messages[0].parts[0].input"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}

func core23TerminalHistory() json.RawMessage {
	return json.RawMessage(`[
		{"id":"assistant-1","role":"assistant","parts":[{"type":"tool-removed","toolCallId":"call-1","state":"output-available","input":{"previous":"value"},"output":{"result":"done"}}]},
		{"id":"user-1","role":"user","parts":[{"type":"text","text":"continue"}]}]`)
}

func core23CheckDynamicTerminal(t *testing.T, tools []types.Tool) {
	t.Helper()
	var mu sync.Mutex
	var ends []map[string]interface{}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	chunks, errs, err := CreateAgentUIStreamFromUIMessages(ctx, NewToolLoopAgent(AgentConfig{Model: newCore23TextModel(), Tools: tools}), CreateAgentUIStreamFromUIMessagesOptions{
		UIMessages: core23TerminalHistory(),
		UIMessageStream: ai.UIMessageStreamResultOptions{
			OnEnd: func(e map[string]interface{}) { mu.Lock(); ends = append(ends, e); mu.Unlock() },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	core23DrainUI(t, chunks, errs)
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 1 {
		t.Fatalf("onEnd calls = %d, want 1", len(ends))
	}
	msgs, _ := core23Norm(t, ends[0]["messages"]).([]interface{})
	if len(msgs) == 0 {
		t.Fatal("onEnd messages empty")
	}
	parts, _ := msgs[0].(map[string]interface{})["parts"].([]interface{})
	if len(parts) == 0 {
		t.Fatalf("messages[0] has no parts: %v", msgs[0])
	}
	want := core23J(t, `{"type":"dynamic-tool","dynamic":false,"toolName":"removed","toolCallId":"call-1","state":"output-available","input":{"previous":"value"},"output":{"result":"done"}}`)
	if !reflect.DeepEqual(parts[0], want) {
		t.Fatalf("messages[0].parts[0] = %v, want %v", parts[0], want)
	}
}

// TS: packages/ai/src/agent/create-agent-ui-stream.test.ts :: createAgentUIStream > should expose unavailable terminal tools as dynamic parts to callbacks
func TestTSPortCore23CreateAgentUIStreamUnavailableTerminalToolDynamic(t *testing.T) {
	core23CheckDynamicTerminal(t, []types.Tool{currentTestTool()})
}

// TS: packages/ai/src/agent/create-agent-ui-stream.test.ts :: createAgentUIStream > should expose terminal tool history as dynamic parts when tools are omitted
func TestTSPortCore23CreateAgentUIStreamOmittedToolsDynamic(t *testing.T) {
	core23CheckDynamicTerminal(t, nil)
}
