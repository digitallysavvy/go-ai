package anthropic

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/schemakinds"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	schemakinds.Register()
	// A schema in any form: a cyclic one is "circular" (not an error) and
	// SupportsNativeStructuredOutputSchema answers false for it.
	adversarial.Register(adversarial.Entry{
		Name: "providers/anthropic.hasCircularSchemaReference",
		Call: func(v any) (any, error) { return hasCircularSchemaReference(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "providers/anthropic.nativeSOStats",
		Call: func(v any) (any, error) { return SupportsNativeStructuredOutputSchema(v), nil },
	})
}

var references = map[string]string{
	"providers/anthropic.hasCircularSchemaReference": "none: added in the round-105 sweep",
	"providers/anthropic.nativeSOStats":              "none: SupportsNativeStructuredOutputSchema is newer than the reference",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
