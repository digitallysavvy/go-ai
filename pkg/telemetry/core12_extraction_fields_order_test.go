package telemetry

import (
	"context"
	"testing"
)

// Ruling 25a: ExtractStartEvent.Fields stays a plain map; FieldOrder carries
// the caller's order and ai.extraction.fields is written in it (then the rest
// sorted), each field's keys in the TS order. Without FieldOrder the fields
// are sorted, and a value that is not a map is written as before.
func TestCore12ExtractionFieldsWrittenInFieldOrder(t *testing.T) {
	fields := map[string]interface{}{
		"b": map[string]interface{}{"unit": "USD", "type": "number", "instructions": "second"},
		"a": map[string]interface{}{"items": "text", "type": "list"},
		"c": map[string]interface{}{"type": "text"},
	}
	cases := []struct {
		name   string
		fields interface{}
		order  []string
		want   string
	}{
		{"in FieldOrder, rest sorted", fields, []string{"b", "zz", "a"},
			`{"b":{"type":"number","instructions":"second","unit":"USD"},"a":{"type":"list","items":"text"},"c":{"type":"text"}}`},
		{"no FieldOrder", fields, nil,
			`{"a":{"type":"list","items":"text"},"b":{"type":"number","instructions":"second","unit":"USD"},"c":{"type":"text"}}`},
		{"not a map", []string{"x"}, []string{"x"}, `["x"]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := portcarrytelSpans(t, OpenTelemetryOptions{ExperimentalExtraction: true}, func(s *Settings, id string) {
				start := ExtractStartEvent{Settings: s, CallID: id, OperationID: "ai.extract", ModelID: "m", ModelProvider: "openai.chat", State: "x", Fields: tc.fields, FieldOrder: tc.order}
				ctx := FireOnExtractStart(context.Background(), start)
				FireOnExtractionModelCallStart(ctx, ExtractionModelCallStartEvent{Settings: s, CallID: id, OperationID: "ai.extract.doExtract", ModelID: "m", State: "x", Fields: tc.fields, FieldOrder: tc.order})
				FireOnExtractionModelCallEnd(ctx, ExtractionModelCallEndEvent{ExtractionModelCallStartEvent: ExtractionModelCallStartEvent{Settings: s, CallID: id}})
				FireOnExtractEnd(ctx, ExtractEndEvent{ExtractStartEvent: start})
			})
			spans := findSpans(rec, "extract m")
			if len(spans) != 2 {
				t.Fatalf("extract spans = %d, want 2", len(spans))
			}
			for _, sp := range spans {
				got, ok := attrValue(sp, "ai.extraction.fields")
				if s, _ := got.(string); !ok || s != tc.want {
					t.Errorf("ai.extraction.fields = %v (present %v), want %s", got, ok, tc.want)
				}
			}
		})
	}
}
