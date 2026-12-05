package bedrock

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 117: anthropic.taskBudget (a Go extra) of the wrong shape must fail
// the call; it used to be ignored and the request went out without the
// caller's token budget.
func TestR117providersBedrockTaskBudgetShape(t *testing.T) {
	m := NewLanguageModel(r102clsaProvider(), "anthropic.claude-sonnet-4-5-20250929-v1:0")
	run := func(v interface{}) error {
		_, err := m.getArgs(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"taskBudget": v}}})
		return err
	}
	for name, v := range map[string]interface{}{
		"string": "x", "number": float64(5), "bool": true, "list": []interface{}{},
		"no type": map[string]interface{}{"total": float64(30000)}, "type number": map[string]interface{}{"type": float64(1), "total": float64(30000)},
		"no total": map[string]interface{}{"type": "tokens"}, "total string": map[string]interface{}{"type": "tokens", "total": "30000"},
		"remaining string": map[string]interface{}{"type": "tokens", "total": float64(30000), "remaining": "5"},
	} {
		if err := run(v); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, v := range map[string]interface{}{
		"null": nil, "full": map[string]interface{}{"type": "tokens", "total": float64(30000), "remaining": float64(100)},
	} {
		if err := run(v); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
