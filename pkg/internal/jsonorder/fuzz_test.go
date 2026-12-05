package jsonorder

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzPlain fuzzes internal/jsonorder.Plain (registry row pkg/internal/jsonorder.Plain).
func FuzzPlain(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "internal/jsonorder.Plain",
		Call: func(v any) (any, error) {
			return Plain(v), nil
		},
	}, fuzzkit.Options{})
}

// FuzzStringify fuzzes internal/jsonorder.Stringify (registry row pkg/internal/jsonorder.Stringify).
func FuzzStringify(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "internal/jsonorder.Stringify",
		Call: func(v any) (any, error) {
			return Stringify(v), nil
		},
	}, fuzzkit.Options{})
}
