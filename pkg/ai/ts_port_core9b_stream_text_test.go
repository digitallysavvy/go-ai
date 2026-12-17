package ai

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// stream-text.test.ts, remaining cases.

// tsp9bCallIDExecutor is the TS executeLanguageModelCall integration that
// sets the active context to the call id while execute runs.
type tsp9bCallIDExecutor struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	active string
	callID string
}

func (x *tsp9bCallIDExecutor) ExecuteLanguageModelCall(ctx context.Context, e telemetry.LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
	x.mu.Lock()
	x.active, x.callID = e.CallID, e.CallID
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		x.active = ""
		x.mu.Unlock()
	}()
	return execute(ctx)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > telemetry model-call context > should execute doStream inside executeLanguageModelCall context
func TestTSPortCore9b_StreamTextDoStreamInsideExecuteLanguageModelCall(t *testing.T) {
	x := &tsp9bCallIDExecutor{}
	var captured string
	model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			x.mu.Lock()
			captured = x.active
			x.mu.Unlock()
			return testutil.NewMockTextStream([]provider.StreamChunk{
				r87cstreamMeta("id-0"),
				{Type: provider.ChunkTypeTextStart, ID: "1"},
				{Type: provider.ChunkTypeText, ID: "1", Text: "done"},
				{Type: provider.ChunkTypeTextEnd, ID: "1"},
				r87cstreamFinish(types.FinishReasonStop, "stop"),
			}), nil
		}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "prompt",
		Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{x}},
		Internal:  r87cstreamDefaultInternal()})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if captured != "test-telemetry-call-id" || x.callID != "test-telemetry-call-id" {
		t.Fatalf("doStream ran in context %q (call id %q), want test-telemetry-call-id", captured, x.callID)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.steps > should measure output timing from tool input deltas and tool calls
//
// TS mocks now() as 1000, 1000, 1100, 1200, 1500, 1500. Go reads the clock,
// so the case runs in a synctest bubble with the model stream delivering
// the tool-input-delta at +100ms, the tool call at +200ms and the finish at
// +500ms (the same instants).
func TestTSPortCore9b_StreamTextOutputTimingFromToolParts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
			DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				return &r63DelayedStream{
					chunks: []provider.StreamChunk{
						{Type: provider.ChunkTypeStreamStart},
						{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1"}},
						{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: "{"},
						{Type: provider.ChunkTypeToolInputEnd, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1"}},
						{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", RawArguments: `{ "value": "value" }`}},
						r87cstreamFinish(types.FinishReasonToolCalls, "tool-calls"),
					},
					delays: []time.Duration{0, 0, 100 * time.Millisecond, 0, 100 * time.Millisecond, 300 * time.Millisecond},
				}, nil
			}}
		r := r71streamRun(t, StreamTextOptions{Model: model, Prompt: "prompt", Internal: r87cstreamDefaultInternal(),
			Tools: []types.Tool{{Name: "tool1", Parameters: r71streamValueSchema}}})
		got, err := json.Marshal(r.FinalStep().Performance)
		if err != nil {
			t.Fatal(err)
		}
		r75streamAssertJSON(t, "performance", json.RawMessage(got), `{"effectiveOutputTokensPerSecond":20,"outputTokensPerSecond":25,"inputTokensPerSecond":30,"effectiveTotalTokensPerSecond":26,"stepTimeMs":500,"responseTimeMs":500,"toolExecutionMs":{},"timeToFirstOutputMs":100,"timeBetweenOutputChunksMs":{"min":100,"p10":100,"median":100,"avg":100,"p90":100,"max":100}}`)
	})
}
