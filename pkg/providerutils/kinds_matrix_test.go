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
		Call: func(v any) (any, error) { return JSString(v), nil },
	})
	// StringifyOrdered walks the value with orderTree (the same guard).
	adversarial.Register(adversarial.Entry{
		Name: "providerutils.StringifyOrdered",
		Call: func(v any) (any, error) { return StringifyOrdered(v, nil), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "providerutils.orderTree",
		Call: func(v any) (any, error) {
			return StringifyOrdered(map[string]any{"v": v, "a": 1}, map[string][]string{"": {"v", "a"}, "v": {"a"}}), nil
		},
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
	"providerutils.JSString":            kindsmatrix.ReferenceCommit,
	"providerutils.jsString":            kindsmatrix.ReferenceCommit,
	"providerutils.StringifyOrdered":    kindsmatrix.ReferenceCommit,
	"providerutils.orderTree":           kindsmatrix.ReferenceCommit,
	"providerutils.optionCleaner.clean": "none: cleanOptionValue is newer than the reference",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
