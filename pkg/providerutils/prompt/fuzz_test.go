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
	}, fuzzkit.Options{
		Skip: map[string]string{
			"named-self-pointer": "known defect: TH-A-3, fixed by 63acc9598 on oct27-r108-prov; un-skip after that merge, see cr-th-G.md",
		},
	})
}
