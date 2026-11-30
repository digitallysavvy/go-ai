package elevenlabs

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzNormalizeProviderOptions fuzzes providers/elevenlabs.normalizeProviderOptions (registry row pkg/providers/elevenlabs.normalizeOptionValue).
func FuzzNormalizeProviderOptions(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "providers/elevenlabs.normalizeProviderOptions",
		Call: func(v any) (any, error) {
			return normalizeProviderOptions(map[string]any{"elevenlabs": map[string]any{"opt": v}}), nil
		},
	}, fuzzkit.Options{})
}
