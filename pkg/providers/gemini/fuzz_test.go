package gemini

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/schemakinds"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzSanitizeResponseJSONSchema fuzzes providers/gemini.sanitizeResponseJSONSchema (registry row pkg/providers/gemini.sanitizeResponseJSONSchema).
func FuzzSanitizeResponseJSONSchema(f *testing.F) {
	schemakinds.Register()
	fuzzkit.Target(f, adversarial.Entry{
		Name: "providers/gemini.sanitizeResponseJSONSchema",
		Call: func(v any) (any, error) {
			return sanitizeResponseJSONSchema(v), nil
		},
	}, fuzzkit.Options{
		Skip: map[string]string{
			"schema-typed-nil-validator": "known defect: TH-A-2, fixed by 2027a60a1 on oct27-r108-prov; un-skip after that merge, see cr-th-G.md",
		},
		ExtraKinds: []string{"schema-typed-nil-validator", "schema-typed-nil-simple", "schema-typed-nil-ordered", "schema-simple-cyclic-properties", "schema-validator-cyclic-properties", "schema-in-map-cyclic-items", "schema-custom-cyclic-defs"},
	})
}
