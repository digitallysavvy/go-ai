package registry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// cloneMap keeps a map that contains itself as the caller's own value.
	adversarial.Register(adversarial.Entry{
		Name: "registry.cloneMap",
		Call: func(v any) (any, error) { return cloneMap(map[string]any{"v": v}), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "registry.cloneMapPath",
		Call: func(v any) (any, error) { return cloneMapPath(map[string]any{"v": v}, cycleguard.New()), nil },
	})
}

var references = map[string]string{
	"registry.cloneMap":     kindsmatrix.ReferenceCommit,
	"registry.cloneMapPath": "none: the Path variant is new in the round-105 sweep",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
