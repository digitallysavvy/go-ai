package typesafeai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	adversarial.Register(adversarial.Entry{
		Name: "providers/typesafeai.jsonStrings",
		// a 10,000-deep pointer chain costs 1 s (10 s and more under -race): cr-th-H2.md O6
		Kinds: kindsmatrix.KindsWithout("deep-chain-ptr-10k"),
		Call:  func(v any) (any, error) { return jsonStrings(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "providers/typesafeai.jsonStringsPath",
		// same walker as jsonStrings: the 1 s pointer chain runs there
		Kinds: kindsmatrix.KindsWithout("deep-chain-ptr-10k"),
		Call:  func(v any) (any, error) { return jsonStringsPath(v, cycleguard.New()), nil },
	})
}

var references = map[string]string{
	"providers/typesafeai.jsonStrings":     "none: decision model is newer than the reference",
	"providers/typesafeai.jsonStringsPath": "none: decision model is newer than the reference",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
