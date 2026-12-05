package tool

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/schemakinds"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzSanitizeAnthropicSchema fuzzes providerutils/tool.SanitizeAnthropicSchema (registry row pkg/providerutils/tool.SanitizeAnthropicSchema).
func FuzzSanitizeAnthropicSchema(f *testing.F) {
	schemakinds.Register()
	fuzzkit.Target(f, adversarial.Entry{
		Name: "providerutils/tool.SanitizeAnthropicSchema",
		Call: func(v any) (any, error) {
			return SanitizeAnthropicSchema(v), nil
		},
	}, fuzzkit.Options{ExtraKinds: []string{"schema-typed-nil-validator", "schema-typed-nil-simple", "schema-typed-nil-ordered", "schema-simple-cyclic-properties", "schema-validator-cyclic-properties", "schema-in-map-cyclic-items", "schema-custom-cyclic-defs"}})
}
