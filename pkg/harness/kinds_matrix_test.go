package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// stripDeep copies a host tool's output: a cycle is kept as the caller's
	// value (the part's encoding reports it), never walked.
	adversarial.Register(adversarial.Entry{
		Name: "harness.stripDeep",
		Call: func(v any) (any, error) { return stripDeep(v, "/work"), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "harness.stripDeepPath",
		Call: func(v any) (any, error) { return stripDeepPath(v, "/work", cycleguard.New()), nil },
	})
	// hasNonFinite only sees a value decoded from JSON, which cannot be cyclic:
	// the cyclic kinds are not run (cr-th-H2.md, "decoded-only walkers").
	adversarial.Register(adversarial.Entry{
		Name:  "harness.hasNonFinite",
		Kinds: kindsmatrix.AcyclicKinds(),
		Call:  func(v any) (any, error) { return hasNonFinite(v, 0), nil },
	})
}

var references = map[string]string{
	"harness.stripDeep":     kindsmatrix.ReferenceCommit,
	"harness.stripDeepPath": "none: stripDeepPath takes a cycleguard.Path, added in the round-105 sweep",
	"harness.hasNonFinite":  kindsmatrix.ReferenceCommit,
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
