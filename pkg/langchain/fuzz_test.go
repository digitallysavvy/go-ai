package langchain

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzStableJSONString fuzzes langchain.stableJSONString (registry row pkg/langchain.stableJSONString).
func FuzzStableJSONString(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "langchain.stableJSONString",
		Call: func(v any) (any, error) {
			return stableJSONString(v), nil
		},
	}, fuzzkit.Options{})
}
