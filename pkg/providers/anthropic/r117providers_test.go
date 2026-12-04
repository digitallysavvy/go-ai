package anthropic

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 117: a function tool's anthropic options that toolOptionsOf would read
// as "not set" (a non-bool eagerInputStreaming / deferLoading, options that are
// not an object) used to be ignored, taking allowedCallers with them.
func TestR117providersAnthropicToolOptionsTypes(t *testing.T) {
	mk := func(po interface{}) types.Tool {
		return types.Tool{Type: types.ToolTypeFunction, Name: "f", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: po}
	}
	bad := map[string]interface{}{
		"defer string":   map[string]interface{}{"anthropic": map[string]interface{}{"deferLoading": "yes"}},
		"defer number":   map[string]interface{}{"anthropic": map[string]interface{}{"deferLoading": float64(1)}},
		"eager list":     map[string]interface{}{"anthropic": map[string]interface{}{"eagerInputStreaming": []interface{}{}}},
		"options string": "x",
		"options number": float64(3),
		"options list":   []interface{}{"allowedCallers"},
	}
	for name, po := range bad {
		if p := prepareTools(prepareToolsOptions{tools: []types.Tool{mk(po)}}); p.err == nil {
			t.Errorf("%s: accepted: %v", name, p.tools)
		}
	}
	good := map[string]interface{}{
		"nil defer":   map[string]interface{}{"anthropic": map[string]interface{}{"deferLoading": nil}},
		"bool both":   map[string]interface{}{"anthropic": map[string]interface{}{"deferLoading": false, "eagerInputStreaming": true}},
		"other group": map[string]interface{}{"openai": map[string]interface{}{"x": "y"}},
	}
	for name, po := range good {
		if p := prepareTools(prepareToolsOptions{tools: []types.Tool{mk(po)}}); p.err != nil {
			t.Errorf("%s: %v", name, p.err)
		}
	}
}
