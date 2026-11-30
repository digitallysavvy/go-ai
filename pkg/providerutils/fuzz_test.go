package providerutils

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzNormalizeOptionsJSON fuzzes providerutils.NormalizeOptionsJSON (registry row pkg/providerutils.NormalizeOptionsJSON).
func FuzzNormalizeOptionsJSON(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "providerutils.NormalizeOptionsJSON",
		Call: func(v any) (any, error) {
			return NormalizeOptionsJSON(map[string]any{"opt": v}), nil
		},
	}, fuzzkit.Options{
		Skip: map[string]string{
			"named-self-pointer": "known defect: TH-A-3, fixed by 63acc9598 on oct27-r108-prov; un-skip after that merge, see cr-th-G.md",
		},
	})
}

// FuzzStringifyOrdered fuzzes providerutils.StringifyOrdered (registry row pkg/providerutils.StringifyOrdered).
func FuzzStringifyOrdered(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "providerutils.StringifyOrdered",
		Call: func(v any) (any, error) {
			return StringifyOrdered(v, nil), nil
		},
	}, fuzzkit.Options{})
}

// FuzzJSString fuzzes providerutils.JSString (registry row pkg/providerutils.JSString).
func FuzzJSString(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "providerutils.JSString",
		Call: func(v any) (any, error) {
			return JSString(v), nil
		},
	}, fuzzkit.Options{})
}
