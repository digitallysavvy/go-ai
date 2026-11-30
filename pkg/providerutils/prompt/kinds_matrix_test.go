package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	adversarial.Register(adversarial.Entry{
		Name: "providerutils/prompt.anthropicJSONShaped",
		Call: func(v any) (any, error) { return anthropicJSONShaped(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "providerutils/prompt.containsJSONSchemaReference",
		Call: func(v any) (any, error) { return containsJSONSchemaReference(v), nil },
	})
	// base and override hold the same value, so the merge follows every member of both.
	adversarial.Register(adversarial.Entry{
		Name: "providerutils/prompt.mergeProviderOptionsDeepWith",
		Call: func(v any) (any, error) {
			return mergeProviderOptionsDeep(map[string]any{"a": v}, map[string]any{"a": v}), nil
		},
	})
}

var references = map[string]string{
	"providerutils/prompt.anthropicJSONShaped":          "none: cycle-guarded in the round-105 sweep",
	"providerutils/prompt.containsJSONSchemaReference":  "none: cycle-guarded in the round-105 sweep",
	"providerutils/prompt.mergeProviderOptionsDeepWith": "none: mergeProviderOptionsDeepWith is new in the round-105 sweep",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
