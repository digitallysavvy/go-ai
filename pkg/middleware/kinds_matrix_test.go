package middleware

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// W4 kind matrix of pkg/middleware: the provider-options merge of
// walkers.tsv ("middleware.deepMergeProviderOptionsWith") over every
// adversarial value kind, in a child process (see kindsmatrix).

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"v": v}
}

func init() {
	adversarial.Register(adversarial.Entry{
		Name:    "middleware.deepMergeProviderOptionsWith",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return []any{
				deepMergeProviderOptionsWith(asMap(v), asMap(v), nil),
				deepMergeProviderOptions(map[string]any{"openai": map[string]any{"k": v}}, map[string]any{"openai": map[string]any{"k": v}}),
			}, nil
		},
	})
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

// kindsDiffs lists acyclic kinds whose outcome differs from the 4f4eb4625 golden on purpose.
var kindsDiffs = kindsmatrix.Diffs{}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Matrix(t, kindsDiffs) }

// pkg/middleware has no clone or copy function in clones.tsv.
func TestCloneNoAliasing(t *testing.T) {
	t.Log("no clone / copy function of pkg/middleware is listed in pkg/internal/registrylint/clones.tsv")
}
