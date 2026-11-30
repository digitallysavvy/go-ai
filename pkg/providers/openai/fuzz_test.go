package openai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzNormalizeOpenAIJSONSchema fuzzes providers/openai.NormalizeOpenAIJSONSchema (registry row pkg/providers/openai.normalizeJSONSchemaValue).
func FuzzNormalizeOpenAIJSONSchema(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "providers/openai.NormalizeOpenAIJSONSchema",
		Call: func(v any) (any, error) {
			out, _, err := NormalizeOpenAIJSONSchema(map[string]any{"type": "object", "properties": map[string]any{"x": v}})
			return out, err
		},
	}, fuzzkit.Options{})
}
