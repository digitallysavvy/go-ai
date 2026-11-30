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
			m := map[string]any{"a": v}
			return deepMergeProviderOptions(map[string]any{"a": map[string]any{"b": 1}}, m), nil
		},
	}, fuzzkit.Options{
		Skip: map[string]string{
			"named-self-pointer": "known defect: TH-A-3, fixed by 63acc9598 on oct27-r108-prov; un-skip after that merge, see cr-th-G.md",
		},
	})
}
