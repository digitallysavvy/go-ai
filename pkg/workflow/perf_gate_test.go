package workflow

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
)

func perfDef() SerializableToolDef {
	return SerializableToolDef{Name: "search", Parameters: map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"query": map[string]interface{}{"type": "string"},
			"items": map[string]interface{}{"type": "array", "items": map[string]interface{}{
				"type": "object", "properties": map[string]interface{}{
					"a": map[string]interface{}{"type": "number", "default": 1.0},
					"b": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}}}}},
		},
	}}
}

// perfValid fails the test when the input is not accepted: a gate on a path
// that returns early would measure nothing.
func perfValid(t *testing.T, def SerializableToolDef, in map[string]interface{}) {
	t.Helper()
	if _, err := ValidateSerializableToolInput(def, in); err != nil {
		t.Fatalf("perf input rejected (the gate would measure an early return): %v", err)
	}
}

func perfInput(n int) map[string]interface{} {
	items := make([]interface{}, n)
	for i := range items {
		items[i] = map[string]interface{}{"a": float64(i), "b": []interface{}{"x", "y"}}
	}
	return map[string]interface{}{"query": "q", "items": items}
}

// TestPerfGate holds the durable-boundary input validation (a cycle check, the
// defaults, the Ajv-ordered walk, run for every tool call) to the baseline x
// 1.5 allocations and bytes.
func TestPerfGate(t *testing.T) {
	t.Run("ValidateSerializableToolInput1k", func(t *testing.T) {
		def, in := perfDef(), perfInput(1000)
		perfValid(t, def, in)
		perfgate.Check(t, "workflow/ValidateSerializableToolInput1k", func() { _, _ = ValidateSerializableToolInput(def, in) })
	})
	t.Run("ValidateSerializableToolInputSmall", func(t *testing.T) {
		def, in := perfDef(), perfInput(3)
		perfValid(t, def, in)
		perfgate.Check(t, "workflow/ValidateSerializableToolInputSmall", func() { _, _ = ValidateSerializableToolInput(def, in) })
	})
}

// TestScaling holds the validation to linear in the size of the input.
func TestScaling(t *testing.T) {
	perfgate.CheckScaling(t, perfgate.Scale{ID: "workflow/ValidateSerializableToolInput", N: 125, Build: func(n int) func() {
		def, in := perfDef(), perfInput(n)
		return func() { _, _ = ValidateSerializableToolInput(def, in) }
	}})
}
