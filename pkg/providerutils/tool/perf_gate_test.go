package tool

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func perfSchema(n int) map[string]interface{} {
	props := map[string]interface{}{}
	for i := 0; i < n; i++ {
		props[fmt.Sprint("p", i)] = map[string]interface{}{"type": "string", "description": "d", "minLength": 2.0,
			"items": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}}}}
	}
	return map[string]interface{}{"type": "object", "properties": props, "required": []interface{}{"p0"}}
}

func perfTools(n int) []types.Tool {
	out := make([]types.Tool, n)
	for i := range out {
		out[i] = types.Tool{Name: fmt.Sprint("tool", i), Description: "does something", Parameters: perfSchema(8)}
	}
	return out
}

// TestPerfGate holds the schema sanitizer and the tool converters (run on every
// request) to the baseline x 1.5 allocations and bytes. SanitizeAnthropicSchema
// is the one whose cycle check was added in round 105.
func TestPerfGate(t *testing.T) {
	t.Run("SanitizeAnthropicSchema500", func(t *testing.T) {
		s := perfSchema(500)
		perfgate.Check(t, "providerutils/tool/SanitizeAnthropicSchema500", func() { _ = SanitizeAnthropicSchema(s) })
	})
	t.Run("ToAnthropicFormat50Tools", func(t *testing.T) {
		tools := perfTools(50)
		perfgate.Check(t, "providerutils/tool/ToAnthropicFormat50Tools", func() { _ = ToAnthropicFormat(tools) })
	})
	t.Run("ToOpenAIFormat50Tools", func(t *testing.T) {
		tools := perfTools(50)
		perfgate.Check(t, "providerutils/tool/ToOpenAIFormat50Tools", func() { _ = ToOpenAIFormat(tools) })
	})
}

// TestScaling holds the sanitizer and the converter to linear (bound 14 at 8x).
func TestScaling(t *testing.T) {
	t.Run("SanitizeAnthropicSchema", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "providerutils/tool/SanitizeAnthropicSchema", N: 62, Build: func(n int) func() {
			s := perfSchema(n)
			return func() { _ = SanitizeAnthropicSchema(s) }
		}})
	})
	t.Run("ToAnthropicFormat", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "providerutils/tool/ToAnthropicFormat", N: 12, Build: func(n int) func() {
			tools := perfTools(n)
			return func() { _ = ToAnthropicFormat(tools) }
		}})
	})
}
