package anthropic

import (
	"reflect"
	"testing"
)

// convertAnthropicUsage(usage, rawUsage) in TS keeps the unparsed wire usage
// as result.raw (toBe: the same object). Go keeps the wire object in
// anthropicUsage.Raw (filled by UnmarshalJSON), so the TS rawUsage is the Raw
// of the usage given to convertAnthropicUsage. The replay cannot evaluate the
// identity assertion (toBe on an object), so the case is ported here.

// TS: packages/anthropic/src/convert-anthropic-usage.test.ts :: convertAnthropicUsage > should use rawUsage as raw when provided
func TestTSPortConvertAnthropicUsageRawUsageAsRaw(t *testing.T) {
	rawUsage := map[string]interface{}{
		"input_tokens": float64(10), "output_tokens": float64(20),
		"service_tier": "standard", "inference_geo": "not_available",
		"cache_creation": map[string]interface{}{"ephemeral_5m_input_tokens": float64(0), "ephemeral_1h_input_tokens": float64(0)},
	}
	usage := anthropicUsage{InputTokens: 10, OutputTokens: 20, Raw: rawUsage}
	got := convertAnthropicUsage(usage)
	if !reflect.DeepEqual(got.Raw, rawUsage) {
		t.Errorf("raw = %#v, want rawUsage %#v", got.Raw, rawUsage)
	}
}

// TS: packages/anthropic/src/convert-anthropic-usage.test.ts :: convertAnthropicUsage > compaction usage with iterations > should use rawUsage as raw even when iterations are present
func TestTSPortConvertAnthropicUsageRawUsageWithIterations(t *testing.T) {
	rawUsage := map[string]interface{}{"input_tokens": float64(45000), "output_tokens": float64(1234), "service_tier": "standard"}
	usage := anthropicUsage{
		InputTokens: 45000, OutputTokens: 1234,
		Iterations: []UsageIteration{
			{Type: "compaction", InputTokens: 180000, OutputTokens: 3500},
			{Type: "message", InputTokens: 23000, OutputTokens: 1000},
		},
		Raw: rawUsage,
	}
	got := convertAnthropicUsage(usage)
	if !reflect.DeepEqual(got.Raw, rawUsage) {
		t.Errorf("raw = %#v, want rawUsage %#v", got.Raw, rawUsage)
	}
	if got.InputTokens == nil || *got.InputTokens != 203000 {
		t.Errorf("inputTokens.total = %v, want 203000", got.InputTokens)
	}
}
