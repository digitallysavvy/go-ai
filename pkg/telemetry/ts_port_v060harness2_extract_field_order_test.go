package telemetry_test

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// ai.extraction.fields keeps the TS insertion order of the field keys (type
// before instructions), not sorted keys: pkg/ai writes the field map in
// FieldOrder (ruling 25a).
func TestTSPortExtractFieldsKeyOrder(t *testing.T) {
	tel, ended := extractTelemetry(t, telemetry.OpenTelemetryOptions{ExperimentalExtraction: true}, nil)
	if _, err := ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{Model: exModel(), State: "x", Fields: exFields(), Telemetry: telemetry2(tel)}); err != nil {
		t.Fatal(err)
	}
	const want = `{"invoiceNumber":{"type":"text","instructions":"Invoice number"}}`
	spans := ended()
	if len(spans) == 0 {
		t.Fatal("no extraction span ended")
	}
	for _, s := range spans {
		if got := asString(attrMap(s)["ai.extraction.fields"]); got != want {
			t.Errorf("span %q fields = %s, want %s", s.Name(), got, want)
		}
	}
}
