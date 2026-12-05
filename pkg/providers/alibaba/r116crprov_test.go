package alibaba

import (
	"encoding/json"
	"testing"
)

// ParseProviderOptions reads the JSON view of the options, so a pointer or a
// json.Number spelling of a legacy alias passes the check its camelCase option
// passes (v0.5.3 honoured them); thinking_budget: 0 is rejected like TS
// z.number().positive().
func TestR116crprovAlibabaLegacyAliasSpellings(t *testing.T) {
	n, b := 1024, true
	for name, v := range map[string]interface{}{
		"thinking_budget ptr":      &n,
		"thinking_budget Number":   json.Number("1024"),
		"thinking-budget int":      1024,
		"enable_thinking ptr":      &b,
		"parallel_tool_calls bool": true,
	} {
		key := map[string]string{"thinking_budget ptr": "thinking_budget", "thinking_budget Number": "thinking_budget", "thinking-budget int": "thinking-budget", "enable_thinking ptr": "enable_thinking", "parallel_tool_calls bool": "parallel_tool_calls"}[name]
		if err := validateChatProviderOptions(map[string]interface{}{"alibaba": map[string]interface{}{key: v}}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, key := range []string{"thinkingBudget", "thinking_budget", "thinking-budget"} {
		if err := validateChatProviderOptions(map[string]interface{}{"alibaba": map[string]interface{}{key: 0}}); err == nil {
			t.Errorf("%s: 0 must be rejected (TS positive())", key)
		}
	}
}
