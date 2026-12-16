package ai

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

type v060c5V3DecisionModel struct{ mockDecisionModel }

func (v060c5V3DecisionModel) SpecificationVersion() string { return "v3" }

// ResolveDecisionModel is the exported form of the resolution ExperimentalDecide
// runs with no DecisionProvider: instance checked and returned, string ID
// through the SetDefaultProvider provider, version checked.
func TestV060Core5ResolveDecisionModel(t *testing.T) {
	t.Cleanup(func() { SetDefaultProvider(nil) })
	m := &mockDecisionModel{providerName: "p", modelID: "m"}

	t.Run("instance", func(t *testing.T) {
		got, err := ResolveDecisionModel(m)
		if err != nil || got != provider.DecisionModel(m) {
			t.Fatalf("got %v, %v; want the instance", got, err)
		}
	})
	t.Run("nil", func(t *testing.T) {
		var iae *providererrors.InvalidArgumentError
		if _, err := ResolveDecisionModel(nil); !errors.As(err, &iae) {
			t.Fatalf("err = %T %v, want *InvalidArgumentError", err, err)
		}
	})
	t.Run("string through the default provider", func(t *testing.T) {
		SetDefaultProvider(mockDecisionModelProvider{models: map[string]provider.DecisionModel{"alias": m}})
		got, err := ResolveDecisionModel("alias")
		if err != nil || got != provider.DecisionModel(m) {
			t.Fatalf("got %v, %v; want the provider's model", got, err)
		}
	})
	t.Run("default provider without decision models", func(t *testing.T) {
		SetDefaultProvider(struct{}{})
		var nsm *providererrors.NoSuchModelError
		if _, err := ResolveDecisionModel("alias"); !errors.As(err, &nsm) || nsm.ModelType != "decisionModel" {
			t.Fatalf("err = %T %v, want *NoSuchModelError for decisionModel", err, err)
		}
	})
	t.Run("unsupported specification version", func(t *testing.T) {
		v3 := &v060c5V3DecisionModel{mockDecisionModel{providerName: "p", modelID: "old"}}
		var uv *UnsupportedModelVersionError
		if _, err := ResolveDecisionModel(v3); !errors.As(err, &uv) || uv.Version != "v3" {
			t.Fatalf("err = %T %v, want *UnsupportedModelVersionError v3", err, err)
		}
	})
}
