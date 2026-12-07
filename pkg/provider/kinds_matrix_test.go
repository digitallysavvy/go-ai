package provider

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// W4 kind matrix of pkg/provider: SerializableConfig and the decision-question
// and credential-pair walkers of walkers.tsv ("provider.<name>") over every
// adversarial value kind, in a child process (see kindsmatrix).

func init() {
	adversarial.Register(adversarial.Entry{
		Name:    "provider.SerializableConfig",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return []any{SerializableConfig(v), SerializableConfig(map[string]any{"opts": v, "list": []any{v}})}, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "provider.DecisionQuestionsJSON",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return DecisionQuestionsJSON(map[string]DecisionQuestion{"q": {Instructions: v, Criteria: v}}), nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "provider.decisionJSONValue",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			out, converted := decisionJSONValue(v, cycleguard.New())
			return []any{out, converted}, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "provider.dropCredentialPairValues",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			m := map[string]any{"name": "key", "value": v}
			dropCredentialPairValues(m)
			return m, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "provider.pairValueLooksLikeToken",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return pairValueLooksLikeToken(v, cycleguard.New()), nil },
	})
}

// selfPointer is a pointer type that points to itself (type P *P).
type selfPointer *selfPointer

type holdsSelfPointerMap struct {
	H map[string]selfPointer `json:"h"`
}

// TestSelfReferencingPointerTypes: a loop over a caller's struct field TYPE
// (headerKindOfMap) that follows pointers without a bound (ruling 4 of
// R110_CARRYIN). Not a walker (no recursion). v0.5.2 returned. Closed by r110corefix.
func TestSelfReferencingPointerTypes(t *testing.T) {
	t.Run("SerializableConfig_map_of_selfPointer", func(t *testing.T) {
		kindsmatrix.MustReturn(t, "TH-H1-4", func() { _ = SerializableConfig(holdsSelfPointerMap{H: map[string]selfPointer{"a": nil}}) })
	})
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

var references = map[string]string{
	"provider.SerializableConfig":       kindsmatrix.ReferenceCommit,
	"provider.DecisionQuestionsJSON":    kindsmatrix.ReferenceCommit,
	"provider.decisionJSONValue":        kindsmatrix.ReferenceCommit,
	"provider.dropCredentialPairValues": kindsmatrix.ReferenceCommit,
	"provider.pairValueLooksLikeToken":  kindsmatrix.ReferenceCommit,
}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

// pkg/provider has no clone or copy function in clones.tsv.
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, nil)
}
