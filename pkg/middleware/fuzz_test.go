package middleware

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzDeepMergeProviderOptions fuzzes middleware.deepMergeProviderOptionsWith (registry row pkg/middleware.deepMergeProviderOptionsWith).
func FuzzDeepMergeProviderOptions(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "middleware.deepMergeProviderOptionsWith",
		Call: func(v any) (any, error) {
			// base and override hold the same value, so the merge follows every member of both
			return deepMergeProviderOptions(map[string]any{"a": v}, map[string]any{"a": v}), nil
		},
	}, fuzzkit.Options{})
}
