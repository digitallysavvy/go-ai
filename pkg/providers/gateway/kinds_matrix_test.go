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
