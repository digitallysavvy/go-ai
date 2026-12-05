package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzMergeProviderOptionsDeep fuzzes providerutils/prompt.mergeProviderOptionsDeepWith (registry row pkg/providerutils/prompt.mergeProviderOptionsDeepWith).
func FuzzMergeProviderOptionsDeep(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "providerutils/prompt.mergeProviderOptionsDeepWith",
		Call: func(v any) (any, error) {
			// base and override hold the same value, so the merge follows every member of both
			return mergeProviderOptionsDeep(map[string]any{"a": v}, map[string]any{"a": v}), nil
		},
	}, fuzzkit.Options{})
}
