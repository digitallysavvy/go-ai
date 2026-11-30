package moonshot

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzNormalizeJSONSchemaForMFJS fuzzes providers/moonshot.NormalizeJSONSchemaForMFJS (registry row pkg/providers/moonshot.mfjsPlain).
func FuzzNormalizeJSONSchemaForMFJS(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "providers/moonshot.NormalizeJSONSchemaForMFJS",
		Call: func(v any) (any, error) {
			return NormalizeJSONSchemaForMFJS(map[string]any{"type": "object", "properties": map[string]any{"x": v}})
		},
	}, fuzzkit.Options{})
}
