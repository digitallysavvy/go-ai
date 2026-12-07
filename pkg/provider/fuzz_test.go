package provider

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzSerializableConfig fuzzes provider.SerializableConfig (registry row pkg/provider.SerializableConfig).
func FuzzSerializableConfig(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "provider.SerializableConfig",
		Call: func(v any) (any, error) {
			return SerializableConfig(v), nil
		},
	}, fuzzkit.Options{})
}
