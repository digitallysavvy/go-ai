package cycleguard_test

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// cycleWalk.walk is the walk behind cycleguard.Check and cycleguard.HasCycle: a cyclic kind is
	// an error; a json.Marshaler is a leaf (encoding/json calls it).
	adversarial.Register(adversarial.Entry{
		Name:  "internal/cycleguard.cycleWalk.walk",
		Check: kindsmatrix.ErrorOnCycle("reference cycle", adversarial.GroupMarshaler),
		Call:  func(v any) (any, error) { return cycleguard.HasCycle(v), cycleguard.Check(v) },
	})
}

var references = map[string]string{
	"internal/cycleguard.cycleWalk.walk": "none: pkg/internal/cycleguard is new in the round-105 sweep",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
