//go:build tsportred

package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Red case of the ported row: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onStepStart > should apply prepareStep model call settings only to the current step
// Red (finding): the TS telemetry onLanguageModelCallStart event carries the
// call's reasoning setting (the TS case compares it per step); the Go
// telemetry.LanguageModelCallStartEvent has no such field.
func TestTSPortCore1_TelemetryModelCallStartCarriesReasoning(t *testing.T) {
	if _, ok := reflect.TypeOf(telemetry.LanguageModelCallStartEvent{}).FieldByName("Reasoning"); !ok {
		t.Fatal("telemetry.LanguageModelCallStartEvent has no Reasoning field; TS telemetry events carry reasoning")
	}
}
