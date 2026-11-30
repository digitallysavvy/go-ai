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

var references = map[string]string{
	"middleware.deepMergeProviderOptionsWith": kindsmatrix.ReferenceCommit,
}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

// pkg/middleware has no clone or copy function in clones.tsv.
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, nil)
}
