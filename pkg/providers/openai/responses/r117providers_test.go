package responses

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 117: a function tool's openai namespace that functionToolNamespace
// cannot read used to send the tool without its namespace.
func TestR117providersFunctionToolNamespaceShape(t *testing.T) {
	mk := func(po interface{}) []types.Tool {
		return []types.Tool{{Type: types.ToolTypeFunction, Name: "f", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: po}}
	}
	ns := func(v interface{}) interface{} {
		return map[string]interface{}{"openai": map[string]interface{}{"namespace": v}}
	}
	for name, po := range map[string]interface{}{
		"namespace string":      ns("x"),
		"namespace list":        ns([]interface{}{}),
		"namespace no name":     ns(map[string]interface{}{"description": "d"}),
		"namespace name number": ns(map[string]interface{}{"name": float64(1)}),
		"namespace name empty":  ns(map[string]interface{}{"name": ""}),
		"namespace desc number": ns(map[string]interface{}{"name": "n", "description": float64(1)}),
		"openai string":         map[string]interface{}{"openai": "x"},
		"options string":        "x",
		"options list":          []interface{}{},
	} {
		if _, err := PrepareToolsWithError(mk(po)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, po := range map[string]interface{}{
		"namespace":      ns(map[string]interface{}{"name": "n", "description": "d"}),
		"namespace null": ns(nil),
		"no namespace":   map[string]interface{}{"openai": map[string]interface{}{"x": "y"}},
		"other provider": map[string]interface{}{"anthropic": "x"},
		"nil":            nil,
	} {
		if _, err := PrepareToolsWithError(mk(po)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
