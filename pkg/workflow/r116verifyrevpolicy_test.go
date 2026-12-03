package workflow

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A nil map as a per-call ToolApproval must not replace the agent's own
// approval configuration with an empty one (TS: a null override falls back).
func TestR116verifyrevpolicyNilMapOverrideKeepsAgentApproval(t *testing.T) {
	deny := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	})
	w := &WorkflowAgent{ToolApproval: deny}
	for name, override := range map[string]types.ToolApprovalConfig{
		"nil":           nil,
		"nil map any":   map[string]interface{}(nil),
		"nil map typed": map[string]types.ToolApprovalValue(nil),
		"nil map other": map[string]types.GenericToolApprovalFunc(nil),
	} {
		for _, where := range []string{"stream", "generate"} {
			var got types.ToolApprovalConfig
			if where == "stream" {
				got = w.effectiveToolApproval(WorkflowStreamOptions{ToolApproval: override}, WorkflowGenerateOptions{})
			} else {
				got = w.effectiveToolApproval(WorkflowStreamOptions{}, WorkflowGenerateOptions{ToolApproval: override})
			}
			if _, ok := got.(types.GenericToolApprovalFunc); !ok {
				t.Errorf("%s/%s: agent approval replaced by %T", name, where, got)
			}
		}
	}
}

func TestR116verifyrevpolicyEmptySecretOverrideKeepsAgentSecret(t *testing.T) {
	w := &WorkflowAgent{ExperimentalToolApprovalSecret: []byte("agent-secret")}
	for name, override := range map[string][]byte{"nil": nil, "empty": {}} {
		if got := w.effectiveToolApprovalSecret(WorkflowStreamOptions{ExperimentalToolApprovalSecret: override}, WorkflowGenerateOptions{ExperimentalToolApprovalSecret: override}); string(got) != "agent-secret" {
			t.Errorf("%s: secret replaced by %q", name, got)
		}
	}
	if got := w.effectiveToolApprovalSecret(WorkflowStreamOptions{ExperimentalToolApprovalSecret: []byte("call")}, WorkflowGenerateOptions{}); string(got) != "call" {
		t.Errorf("non-empty override ignored: %q", got)
	}
}
