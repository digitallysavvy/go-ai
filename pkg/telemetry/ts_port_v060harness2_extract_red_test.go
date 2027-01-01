//go:build tsportred

package telemetry_test

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Go records ai.extraction.fields with sorted keys, so the text differs from
// TS (insertion order: type before instructions). pkg/ai builds the field map
// (extractionFieldsTelemetry); it needs to emit FieldOrder-ordered JSON.
func TestTSPortExtractFieldsKeyOrderRed(t *testing.T) {
	tel, ended := extractTelemetry(t, telemetry.OpenTelemetryOptions{ExperimentalExtraction: true}, nil)
	if _, err := ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{Model: exModel(), State: "x", Fields: exFields(), Telemetry: telemetry2(tel)}); err != nil {
		t.Fatal(err)
	}
	const want = `{"invoiceNumber":{"type":"text","instructions":"Invoice number"}}`
	for _, s := range ended() {
		if got := asString(attrMap(s)["ai.extraction.fields"]); got != want {
			t.Errorf("span %q fields = %s, want %s", s.Name(), got, want)
		}
	}
}
