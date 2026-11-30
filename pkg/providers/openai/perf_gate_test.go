package openai

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
)

func perfSchema(n int) map[string]interface{} {
	props := map[string]interface{}{}
	for i := 0; i < n; i++ {
		props[fmt.Sprint("p", i)] = map[string]interface{}{"type": "string", "description": "d", "pattern": "^[a-z]+$",
			"propertyNames": map[string]interface{}{"type": "string"}}
	}
	return map[string]interface{}{"type": "object", "properties": props}
}

// TestPerfGate holds the structured-output schema normalizer (run on every
// request with a response schema) to the baseline x 1.5 allocations and bytes.
func TestPerfGate(t *testing.T) {
	s := perfSchema(500)
	if out, _, err := NormalizeOpenAIJSONSchema(s); err != nil || out == nil {
		t.Fatalf("perf schema rejected (the gate would measure an early return): %v", err)
	}
	perfgate.Check(t, "providers/openai/NormalizeOpenAIJSONSchema500", func() { _, _, _ = NormalizeOpenAIJSONSchema(s) })
}

// TestScaling holds the normalizer to linear in the size of the schema.
func TestScaling(t *testing.T) {
	perfgate.CheckScaling(t, perfgate.Scale{ID: "providers/openai/NormalizeOpenAIJSONSchema", N: 62, Build: func(n int) func() {
		s := perfSchema(n)
		return func() { _, _, _ = NormalizeOpenAIJSONSchema(s) }
	}})
}
