package providerutils

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	adversarial.Register(adversarial.Entry{
		Name: "providerutils.JSString",
		Call: func(v any) (any, error) { return JSString(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "providerutils.jsString",
		// same walker as JSString: the 10,000-deep chains (1 s each) run on JSString only
		Kinds: kindsmatrix.KindsWithout("deep-chain-map-10k", "deep-chain-slice-10k", "deep-chain-ptr-10k", "deep-chain-map-20k"),
		Call:  func(v any) (any, error) { return JSString(v), nil },
	})
	// StringifyOrdered walks the value with orderTree (the same guard).
	adversarial.Register(adversarial.Entry{
		Name: "providerutils.StringifyOrdered",
		Call: func(v any) (any, error) { return StringifyOrdered(v, nil), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "providerutils.orderTree",
		// same walker as StringifyOrdered: the deep chains run there
		Kinds: kindsmatrix.KindsWithout("deep-chain-map-10k", "deep-chain-slice-10k", "deep-chain-ptr-10k", "deep-chain-map-20k", "wide-map-10k"),
		Call: func(v any) (any, error) {
			return StringifyOrdered(map[string]any{"v": v, "a": 1}, map[string][]string{"": {"v", "a"}, "v": {"a"}}), nil
		},
	})
	// TS stringifyWithBigIntAndCycles: a repeated ancestor is "[Circular]";
	// the walk is bounded by cycleguard.MaxDepth.
	adversarial.Register(adversarial.Entry{
		Name: "providerutils.StringifyWithBigIntAndCycles",
		Call: func(v any) (any, error) { return StringifyWithBigIntAndCycles(v) },
	})
	adversarial.Register(adversarial.Entry{
		Name: "providerutils.bigIntCycleWalker.items",
		// same walker as StringifyWithBigIntAndCycles: the deep chains run there
		Kinds: kindsmatrix.KindsWithout("deep-chain-map-10k", "deep-chain-slice-10k", "deep-chain-ptr-10k", "deep-chain-map-20k"),
		Call:  func(v any) (any, error) { return StringifyWithBigIntAndCycles([]any{v, v}) },
	})
	// A self-referencing option value is left as it is (json.Marshal reports it).
	adversarial.Register(adversarial.Entry{
		Name: "providerutils.optionCleaner.clean",
		Call: func(v any) (any, error) {
			out, ok := cleanOptionValue(map[string]any{"opt": v})
			return out, boolErr(ok)
		},
	})
}

func boolErr(bool) error { return nil }

var references = map[string]string{
	"providerutils.JSString":                     kindsmatrix.ReferenceCommit,
	"providerutils.jsString":                     kindsmatrix.ReferenceCommit,
	"providerutils.StringifyOrdered":             kindsmatrix.ReferenceCommit,
	"providerutils.orderTree":                    kindsmatrix.ReferenceCommit,
	"providerutils.optionCleaner.clean":          "none: cleanOptionValue is newer than the reference",
	"providerutils.StringifyWithBigIntAndCycles": "none: StringifyWithBigIntAndCycles is newer than the reference",
	"providerutils.bigIntCycleWalker.items":      "none: StringifyWithBigIntAndCycles is newer than the reference",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
