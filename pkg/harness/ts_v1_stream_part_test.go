package harness

import (
	"reflect"
	"testing"
)

// TS: packages/harness/src/v1/harness-v1-stream-part.test.ts :: harnessV1StreamPartSchema > accepts an interrupted %s
func TestTSStreamPartAcceptsInterrupted(t *testing.T) {
	for _, tc := range []struct{ typ, usageKey string }{{"finish-step", "usage"}, {"finish", "totalUsage"}} {
		t.Run(tc.typ, func(t *testing.T) {
			raw := `{"type":"` + tc.typ + `","finishReason":{"unified":"interrupted"},"` + tc.usageKey + `":{"inputTokens":{},"outputTokens":{}}}`
			part, err := DecodeStreamPart([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			var got FinishReason
			var usage Usage
			switch p := part.(type) {
			case *FinishStepPart:
				got, usage = p.FinishReason, p.Usage
			case *FinishPart:
				got, usage = p.FinishReason, p.TotalUsage
			default:
				t.Fatalf("part = %T", part)
			}
			if got.Unified != "interrupted" || got.Raw != "" || !reflect.DeepEqual(usage, Usage{}) {
				t.Fatalf("finishReason = %+v usage = %+v", got, usage)
			}
		})
	}
}
