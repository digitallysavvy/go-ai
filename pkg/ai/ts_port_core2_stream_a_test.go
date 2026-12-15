package ai

import (
	"context"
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
