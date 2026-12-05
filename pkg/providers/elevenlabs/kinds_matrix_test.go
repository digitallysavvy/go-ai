package elevenlabs

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	adversarial.Register(adversarial.Entry{
		Name: "providers/elevenlabs.normalizeProviderOptions",
		Call: func(v any) (any, error) {
			return normalizeProviderOptions(map[string]any{"elevenlabs": map[string]any{"opt": v}}), nil
		},
	})
}

var references = map[string]string{
	"providers/elevenlabs.normalizeProviderOptions": kindsmatrix.ReferenceCommit,
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
