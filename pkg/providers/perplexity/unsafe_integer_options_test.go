package perplexity

import (
	"strings"
	"testing"
)

// TS perplexityLanguageModelOptions: max_steps z.number().int().positive(),
// max_tool_calls .int().nonnegative(), web_search max_results
// .int().positive(). zod v4 .int() accepts only safe integers
// (|n| <= 2^53-1), so a whole number above that is rejected, not clamped.
func TestPerplexityIntOptionsRejectUnsafeIntegers(t *testing.T) {
	const unsafe = float64(1 << 60)
	const safeMax = float64(1<<53 - 1)
	cases := []struct {
		name    string
		raw     map[string]interface{}
		wantErr string
	}{
		{"max_steps unsafe", map[string]interface{}{"max_steps": unsafe}, "max_steps"},
		{"max_steps 2^63", map[string]interface{}{"max_steps": float64(1 << 63)}, "max_steps"},
		{"max_tool_calls unsafe", map[string]interface{}{"max_tool_calls": unsafe}, "max_tool_calls"},
		{"web_search max_results unsafe", map[string]interface{}{"tools": []interface{}{
			map[string]interface{}{"type": "web_search", "max_results": unsafe},
		}}, "max_results"},
		{"max_steps safe max", map[string]interface{}{"max_steps": safeMax}, ""},
		{"max_tool_calls safe max", map[string]interface{}{"max_tool_calls": safeMax}, ""},
		{"web_search max_results safe max", map[string]interface{}{"tools": []interface{}{
			map[string]interface{}{"type": "web_search", "max_results": safeMax},
		}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := parsePerplexityAgentOptions(tc.raw)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want an error naming %s", err, tc.wantErr)
			}
		})
	}
}
