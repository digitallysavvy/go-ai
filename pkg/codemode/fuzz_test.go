package codemode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzJSOrderedExample fuzzes codemode.jsOrderedExample (registry row pkg/codemode.jsOrderedExamplePath).
func FuzzJSOrderedExample(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "codemode.jsOrderedExample",
		Call: func(v any) (any, error) {
			return jsOrderedExample(v), nil
		},
	}, fuzzkit.Options{})
}
