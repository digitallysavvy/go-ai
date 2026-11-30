package gateway

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// The request's provider options: members holding a typed nil are dropped
	// at any depth, a self-referencing value is left for json.Marshal to reject.
	adversarial.Register(adversarial.Entry{
		Name: "providers/gateway.gatewayPruner.prune",
		Call: func(v any) (any, error) {
			return gatewayWireProviderOptions(map[string]any{"gateway": map[string]any{"opt": v}}), nil
		},
	})
	// A fallback "when" condition: bounded by DecisionFallbackMaxConditionDepth.
	adversarial.Register(adversarial.Entry{
		Name: "providers/gateway.validateAtLeast",
		Call: func(v any) (any, error) { return nil, validateDecisionFallbackCondition(v, 1) },
	})
}

var references = map[string]string{
	"providers/gateway.gatewayPruner.prune": "none: gatewayWireProviderOptions is newer than the reference",
	"providers/gateway.validateAtLeast":     "none: decision fallback conditions are newer than the reference",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{
		{
			Row:      "pkg/providers/gateway.cloneMapStringInterface",
			Fixtures: kindsmatrix.MapAnyFixtures,
			Depth:    1,
			Copy:     func(src any) any { return cloneMapStringInterface(src.(map[string]any)) },
		},
		{
			// provider options: the top level and the option maps one level down;
			// a slice or pointer directly under the top level is shared (cr-th-H2.md O3)
			Row: "pkg/providers/gateway.cloneProviderOptions",
			Fixtures: func() map[string]any {
				return map[string]any{
					"options": map[string]any{
						"gateway": map[string]any{"order": []any{"a", "b"}, "only": []string{"x"}, "user": "u", "meta": map[string]any{"k": []any{1.0}}},
						"other":   map[string]any{"n": 1.5, "p": &struct{ A []string }{A: []string{"s"}}},
						"scalar":  "s",
					},
					"empty": map[string]any{"gateway": map[string]any{}},
				}
			},
			Depth: 2,
			Copy:  func(src any) any { return cloneProviderOptions(src.(map[string]any)) },
		},
	})
}
