package schema

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzApplyDefaults fuzzes schema.ApplyDefaults (registry row pkg/schema.ApplyDefaults).
func FuzzApplyDefaults(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "schema.ApplyDefaults",
		Call: func(v any) (any, error) {
			return ApplyDefaults(v, NewSimpleJSONSchema(map[string]any{"type": "object", "default": map[string]any{}})), nil
		},
	}, fuzzkit.Options{})
}

// FuzzValidate fuzzes schema.Validate (registry row pkg/schema.validateJSONSchemaValue).
func FuzzValidate(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "schema.Validate",
		Call: func(v any) (any, error) {
			return nil, NewJSONSchema(map[string]any{"type": "object"}).Validate(v)
		},
	}, fuzzkit.Options{})
}
