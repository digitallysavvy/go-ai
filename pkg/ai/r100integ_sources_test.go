package ai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS GenerateTextEndEvent.sources is `steps.flatMap(step => step.sources)`
// (generate-text.ts, stream-text.ts onEnd): the telemetry end event carries
// the sources of every step, in order.
func TestR100integEndTelemetryCarriesSourcesOfEveryStep(t *testing.T) {
	s1 := types.SourceContent{SourceType: "url", ID: "s1", URL: "https://a.test/"}
	s2 := types.SourceContent{SourceType: "url", ID: "s2", URL: "https://b.test/"}
	call := types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}, RawArguments: "{}"}
	genCalls, streamCalls := 0, 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			genCalls++
			if genCalls == 1 {
				return &types.GenerateResult{Content: []types.ContentPart{s1}, FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{call}}, nil
			}
			return &types.GenerateResult{Text: "done", Content: []types.ContentPart{s2}, FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			streamCalls++
			if streamCalls == 1 {
				c := call
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeSource, SourceContent: &s1},
					{Type: provider.ChunkTypeToolCall, ToolCall: &c},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
				}), nil
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeSource, SourceContent: &s2},
				{Type: provider.ChunkTypeText, Text: "done"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
	tool := types.Tool{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	}}
	for _, stream := range []bool{false, true} {
		rec := &r52EndModelRecorder{}
		settings := &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{rec}}
		if stream {
			r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{IsStepCount(3)}, Telemetry: settings})
			if err != nil {
				t.Fatal(err)
			}
			if err := r.ConsumeStream(); err != nil {
				t.Fatal(err)
			}
		} else if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{IsStepCount(3)}, Telemetry: settings}); err != nil {
			t.Fatal(err)
		}
		rec.mu.Lock()
		if len(rec.ends) != 1 {
			t.Fatalf("stream=%v: %d end events", stream, len(rec.ends))
		}
		got := rec.ends[0].Sources
		rec.mu.Unlock()
		if want := []types.SourceContent{s1, s2}; !reflect.DeepEqual(got, want) {
			t.Fatalf("stream=%v: sources = %+v, want %+v", stream, got, want)
		}
	}
}
