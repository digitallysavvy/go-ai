package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > logWarnings > should call logWarnings with empty array when no warnings are present
//
// TS spies on the internal logWarnings function and sees one call with an
// empty list; logWarnings itself (packages/ai/src/logger/log-warnings.ts)
// returns at once for an empty list, before the AI_SDK_LOG_WARNINGS global or
// the first-call notice. The Go analog of the spy is the global logger set by
// SetLogWarnings, which never sees an empty batch, and the default logger,
// which writes nothing (not even the first-call notice) for a call whose
// model reports no warnings.
func TestTSPortCore2_StreamLogWarningsEmptyList(t *testing.T) {
	buf := setupLogWarnings(t)
	mu, calls := tsPortCore1LogWarnings(t)
	// the custom logger replaced the default one; both are covered below
	step := append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}}}, r87cstreambText("1", "Hello", ", ", "world!")...)
	step = append(step, r87cstreambFinish(types.FinishReasonStop, "stop"))
	r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, step), Prompt: "prompt"})
	mu.Lock()
	if len(*calls) != 0 {
		t.Fatalf("custom logger called with %+v for an empty warning list", *calls)
	}
	mu.Unlock()

	SetLogWarnings(nil)
	r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, step), Prompt: "prompt"})
	LogWarnings(LogWarningsOptions{Warnings: []types.Warning{}, Provider: "mock-provider", Model: "mock-model-id"})
	if buf.Len() != 0 {
		t.Fatalf("default logger wrote %q for an empty warning list", buf.String())
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.stream > should send delayed asynchronous tool results
//
// Same snapshot as "should send tool results" except the tool waits 50 ms:
// the tool-result part still precedes finish-step, and the step's tool
// execution time reflects the wait (TS shows 60 with its mocked clock; the Go
// clock is real, so the bound is the 50 ms delay).
func TestTSPortCore2_StreamDelayedAsyncToolResultFull(t *testing.T) {
	tool := types.Tool{Name: "tool1", Title: "Tool 1", Parameters: r71streamValueSchema, Execute: func(_ context.Context, args map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		time.Sleep(50 * time.Millisecond)
		return args["value"].(string) + "-result", nil
	}}
	_, parts := r73streamParts(t, StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{
			{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id"}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", RawArguments: `{ "value": "value" }`}},
			r77streamFinishStop(),
		}),
		Prompt: "test-input",
		Tools:  []types.Tool{tool},
	})
	out := r80streamPartsJSON(parts)
	var perf *types.StepPerformance
	for i, p := range parts {
		switch p.Type {
		case provider.ChunkTypeToolResult:
			res := p.ToolResult
			out[i]["toolCallId"], out[i]["toolName"], out[i]["input"], out[i]["output"], out[i]["dynamic"] = res.ToolCallID, res.ToolName, res.Input, res.Result, res.Dynamic
		case provider.ChunkTypeFinishStep:
			perf = p.Performance
		}
	}
	r75streamAssertJSON(t, "parts", out, `[{"type":"start"},{"type":"start-step"},
		{"type":"tool-call","toolCallId":"call-1","toolName":"tool1","input":{"value":"value"},"title":"Tool 1"},
		{"type":"tool-result","toolCallId":"call-1","toolName":"tool1","input":{"value":"value"},"output":"value-result","dynamic":false},
		`+strings.Replace(strings.Replace(r80streamFinishParts, "%s", "false", 1), "%STOP%", "stop-condition", 1)+`]`)
	if perf == nil || perf.ToolExecutionMs["call-1"] < 50 {
		t.Fatalf("performance = %+v, want toolExecutionMs[call-1] >= 50", perf)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.fullStream (deprecated) > should expose the same stream parts as result.stream
func TestTSPortCore2_FullStreamAliasParts(t *testing.T) {
	_, parts := r73streamParts(t, StreamTextOptions{
		Model:  r71streamModel(nil, []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello"}, {Type: provider.ChunkTypeTextEnd, ID: "1"}, r77streamFinishStop()}),
		Prompt: "test-input",
	})
	var types_ []string
	var text string
	for _, p := range parts {
		name := tsPartName(&p)
		if i := strings.IndexByte(name, ':'); i >= 0 {
			name = name[:i]
		}
		types_ = append(types_, name)
		if p.Type == provider.ChunkTypeText {
			text = p.Text
		}
	}
	want := []string{"start", "start-step", "text-start", "text-delta", "text-end", "finish-step", "finish"}
	if strings.Join(types_, ",") != strings.Join(want, ",") || text != "Hello" {
		t.Fatalf("part types = %v, text = %q; want %v and Hello", types_, text, want)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > dynamic tools > single dynamic tool call and result > should include dynamic tool call and result in the ui message stream
func TestTSPortCore2_DynamicToolUIMessageStream(t *testing.T) {
	r72streamAssertUI(t, StreamTextOptions{Model: r71streamModel(nil, []provider.StreamChunk{
		{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "dynamicTool"}},
		{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: `{ "value": "value" }`},
		{Type: provider.ChunkTypeToolInputEnd, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1"}},
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "dynamicTool", RawArguments: `{ "value": "value" }`}},
		r87cstreamFinish(types.FinishReasonToolCalls, ""),
	}), Tools: []types.Tool{{Name: "dynamicTool", Type: types.ToolTypeDynamic, Parameters: r87cstreamZodValueSchema, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"value": "test-result"}, nil
	}}}, Prompt: "prompt", Internal: r87cstreamDefaultInternal()},
		`[{"type":"start"},{"type":"start-step"},
		{"type":"tool-input-start","toolCallId":"call-1","toolName":"dynamicTool","dynamic":true},
		{"type":"tool-input-delta","toolCallId":"call-1","inputTextDelta":"{ \"value\": \"value\" }"},
		{"type":"tool-input-available","toolCallId":"call-1","toolName":"dynamicTool","input":{"value":"value"},"dynamic":true},
		{"type":"tool-output-available","toolCallId":"call-1","output":{"value":"test-result"},"dynamic":true},
		{"type":"finish-step"},{"type":"finish","finishReason":"tool-calls"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.stream > should pass through providerMetadata on tool-input-start
func TestTSPortCore2_ToolInputStartProviderMetadata(t *testing.T) {
	pmd := json.RawMessage(`{"testProvider":{"someKey":"someValue"}}`)
	_, parts := r73streamParts(t, StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{
			{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id"}},
			{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "test-tool"}, ProviderMetadata: pmd},
			{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: `{"value":"test"}`},
			{Type: provider.ChunkTypeToolInputEnd, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1"}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "test-tool", RawArguments: `{"value":"test"}`}},
			r87cstreamFinish(types.FinishReasonToolCalls, ""),
		}),
		Tools:      []types.Tool{{Name: "test-tool", Parameters: r71streamValueSchema}},
		ToolChoice: types.RequiredToolChoice(),
		Prompt:     "test-input",
	})
	for _, p := range parts {
		if p.Type == provider.ChunkTypeToolInputStart {
			if string(p.ProviderMetadata) != string(pmd) {
				t.Fatalf("tool-input-start providerMetadata = %s, want %s", p.ProviderMetadata, pmd)
			}
			return
		}
	}
	t.Fatal("no tool-input-start part")
}
