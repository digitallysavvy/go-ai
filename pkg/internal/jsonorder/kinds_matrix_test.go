package jsonorder

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.Plain",
		Call: func(v any) (any, error) { return Plain(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.plain",
		Call: func(v any) (any, error) { return plain(v, cycleguard.New()), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.Stringify",
		Call: func(v any) (any, error) { return Stringify(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.stringify",
		Call: func(v any) (any, error) { return stringify(v, cycleguard.New()), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.isCyclic",
		Call: func(v any) (any, error) { return isCyclic(v), nil },
		Check: func(k adversarial.Kind, o adversarial.Outcome) error {
			// the walker must agree with encoding/json about a cycle it can see
			// (an unexported embedded struct is not walked: json sees its promoted fields)
			if k.Cyclic && (k.Group == adversarial.GroupMap || k.Group == adversarial.GroupSlice) && o.Out != "true" {
				return errString("cyclic kind " + k.Name + " answered " + o.Out + ", want true")
			}
			return nil
		},
	})
	// The walkers below are reached through the exported ToJSONValue (which
	// calls isCyclic first, then the non-finite rebuilds) and Hinted.MarshalJSON.
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.isCyclic.walk",
		Call: func(v any) (any, error) { return ToJSONValue(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.nullNonFiniteDepth",
		Call: func(v any) (any, error) { return ToJSONValue(map[string]any{"v": v, "n": 1.5}), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.replaceNonFinite",
		Call: func(v any) (any, error) { return ToJSONValue(&struct{ V any }{V: v}), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.reorder",
		// Hinted marshals, parses and re-stringifies: 1 to 2 s on each 10,000-deep chain
		// (the cost of the encoder, not of a guard; cr-th-H2.md, observation O1).
		Kinds: kindsmatrix.KindsWithout("deep-chain-map-10k", "deep-chain-slice-10k", "deep-chain-ptr-10k"),
		Check: kindsmatrix.ErrorOnCycle("", adversarial.GroupMarshaler),
		Call: func(v any) (any, error) {
			b, err := Hinted{V: v, Hint: v}.MarshalJSON()
			return string(b), err
		},
	})
}

// The walkers below the encoder, called without the encoding/json pass that
// ToJSONValue and Hinted.MarshalJSON run first (whose output for a shared
// ladder is itself exponential): the registry ladder test runs these.
func init() {
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.nullNonFinite",
		Call: func(v any) (any, error) { return nullNonFinite(map[string]any{"v": v, "n": 1.5}), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonorder.replaceNonFinite.direct",
		Call: func(v any) (any, error) {
			n := 0
			out, ok := replaceNonFinite(reflect.ValueOf(&struct{ V any }{V: v}), 1.5, &n, 0)
			return ok && out.IsValid(), nil
		},
	})
}

type errString string

func (e errString) Error() string { return string(e) }

var references = map[string]string{
	"internal/jsonorder.Plain":                   kindsmatrix.ReferenceCommit,
	"internal/jsonorder.plain":                   "none: the Path-guarded walker is new (round 105)",
	"internal/jsonorder.Stringify":               kindsmatrix.ReferenceCommit,
	"internal/jsonorder.stringify":               "none: the Path-guarded walker is new (round 105)",
	"internal/jsonorder.isCyclic":                kindsmatrix.ReferenceCommit,
	"internal/jsonorder.isCyclic.walk":           kindsmatrix.ReferenceCommit,
	"internal/jsonorder.nullNonFiniteDepth":      kindsmatrix.ReferenceCommit,
	"internal/jsonorder.replaceNonFinite":        kindsmatrix.ReferenceCommit,
	"internal/jsonorder.reorder":                 kindsmatrix.ReferenceCommit,
	"internal/jsonorder.nullNonFinite":           "none: the walkers under the encoder pass, called directly (round 116)",
	"internal/jsonorder.replaceNonFinite.direct": "none: the walkers under the encoder pass, called directly (round 116)",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
