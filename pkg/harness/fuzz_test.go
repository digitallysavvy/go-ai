package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzStripDeep fuzzes harness.stripDeep (registry row pkg/harness.stripDeepPath).
func FuzzStripDeep(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "harness.stripDeep",
		Call: func(v any) (any, error) {
			return stripDeep(v, "/work"), nil
		},
	}, fuzzkit.Options{})
}
