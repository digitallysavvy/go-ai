package telemetry

import (
	"context"
	"testing"
)

// TS: an empty response id / model id / referenceDate that was reported is
// kept as "" on the extraction spans; only an absent value is omitted.
func TestR100carrybExtractionEmptyStringsKeptWhenSet(t *testing.T) {
	for _, set := range []bool{false, true} {
		rec := portcarrytelSpans(t, OpenTelemetryOptions{ExperimentalExtraction: true}, func(s *Settings, id string) {
			start := ExtractStartEvent{Settings: s, CallID: id, OperationID: "ai.extract", ModelID: "m", ModelProvider: "openai.chat", State: []string{"x"}, Fields: map[string]interface{}{"a": 1}, ReferenceDateSet: set}
			ctx := FireOnExtractStart(context.Background(), start)
			FireOnExtractionModelCallStart(ctx, ExtractionModelCallStartEvent{Settings: s, CallID: id, OperationID: "ai.extract.doExtract", ModelID: "m", State: []string{"x"}, Fields: map[string]interface{}{"a": 1}, ReferenceDateSet: set})
			FireOnExtractionModelCallEnd(ctx, ExtractionModelCallEndEvent{ExtractionModelCallStartEvent: ExtractionModelCallStartEvent{Settings: s, CallID: id}, ResponseIDSet: set, ResponseModelIDSet: set})
			FireOnExtractEnd(ctx, ExtractEndEvent{ExtractStartEvent: start})
		})
		for _, sp := range findSpans(rec, "extract m") {
			_, hasDate := attrValue(sp, "ai.extraction.referenceDate")
			if hasDate != set {
				t.Errorf("set=%v: referenceDate present = %v", set, hasDate)
			}
			if sp.Parent().IsValid() {
				_, hasID := attrValue(sp, "gen_ai.response.id")
				_, hasModel := attrValue(sp, "gen_ai.response.model")
				if hasID != set || hasModel != set {
					t.Errorf("set=%v: id/model present = %v/%v", set, hasID, hasModel)
				}
			}
		}
	}
}
