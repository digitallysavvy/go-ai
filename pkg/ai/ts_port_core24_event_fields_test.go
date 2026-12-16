package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// TS: packages/ai/src/generate-object/structured-output-events.ts, packages/ai/src/embed/embed-events.ts,
// packages/ai/src/rerank/rerank-events.ts and generate-text/generate-text-events.ts
// declare no telemetry-setting members (isEnabled, recordInputs, recordOutputs,
// functionId, metadata) on any start/step/finish/error event. This class test
// walks every public event type in pkg/ai and pkg/telemetry and fails when one
// carries such a field.
func TestTSPortCore24EventsCarryNoTelemetrySettings(t *testing.T) {
	forbidden := []string{"IsEnabled", "TelemetryEnabled", "RecordInputs", "RecordOutputs", "FunctionID", "Metadata"}
	events := []interface{}{
		ObjectOnStartEvent{}, ObjectOnStepStartEvent{}, ObjectOnStepFinishEvent{}, ObjectOnFinishEvent{},
		EmbedOnStartEvent{}, EmbedOnFinishEvent{}, RerankOnStartEvent{}, RerankOnFinishEvent{},
		OnStartEvent{}, OnStepStartEvent{}, OnStepErrorEvent{}, OnToolCallStartEvent{}, OnToolCallFinishEvent{},
		OnStepFinishEvent{}, OnFinishEvent{}, LanguageModelCallStartEvent{}, LanguageModelCallEndEvent{},
		GenerateTextAbortEvent{}, DecideOnStartEvent{}, DecideOnEndEvent{}, ExtractOnStartEvent{}, ExtractOnEndEvent{},
		StreamTextOnErrorRetryEvent{},
		telemetry.TelemetryStartEvent{}, telemetry.TelemetryStepStartEvent{}, telemetry.LanguageModelCallStartEvent{},
		telemetry.LanguageModelCallEndEvent{}, telemetry.EmbeddingModelCallStartEvent{}, telemetry.EmbeddingModelCallEndEvent{},
		telemetry.RerankingModelCallStartEvent{}, telemetry.RerankingModelCallEndEvent{},
		telemetry.TelemetryToolCallStartEvent{}, telemetry.TelemetryToolCallFinishEvent{}, telemetry.TelemetryChunkEvent{},
		telemetry.TelemetryStepFinishEvent{}, telemetry.TelemetryFinishEvent{}, telemetry.TelemetryErrorEvent{}, //nolint:staticcheck // SA1019: every event type is walked, the deprecated one too
		telemetry.TelemetryAbortEvent{},
		telemetry.DecideStartEvent{}, telemetry.DecideEndEvent{}, telemetry.ExtractStartEvent{}, telemetry.ExtractEndEvent{},
	}
	for _, ev := range events {
		rt := reflect.TypeOf(ev)
		for _, name := range forbidden {
			if _, ok := rt.FieldByName(name); ok {
				t.Errorf("%s carries telemetry setting field %s; the TS event type has none", rt, name)
			}
		}
	}
}
