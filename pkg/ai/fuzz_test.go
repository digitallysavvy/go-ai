package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzCloneApprovalJSON fuzzes ai.cloneApprovalJSON (registry row pkg/ai.cloneApprovalJSON).
func FuzzCloneApprovalJSON(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "ai.cloneApprovalJSON",
		Call: func(v any) (any, error) {
			return cloneApprovalJSON(v), nil
		},
	}, fuzzkit.Options{})
}
