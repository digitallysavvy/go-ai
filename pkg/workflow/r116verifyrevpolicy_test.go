package workflow

import (
	"context"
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

type r116vBox struct{ name string }

// A per-call sandbox that is nil or a typed nil never replaces the agent's:
// driven through the public GenerateWithOptions, observed by the tool.
func TestR116verifyrevpolicyWorkflowSandboxOverrideThroughGenerate(t *testing.T) {
	agentBox := &r116vBox{"agent"}
	for name, override := range map[string]interface{}{
		"nil": nil, "typed nil ptr": (*r116vBox)(nil), "nil map": map[string]any(nil), "real": &r116vBox{"call"},
	} {
		var seen interface{}
		tool := types.Tool{Name: "t1", Parameters: map[string]interface{}{"type": "object"},
			Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
				seen = o.ExperimentalSandbox
				return "ok", nil
			}}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: &wfMockModel{}, Tools: []types.Tool{tool}, ExperimentalSandbox: agentBox})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "go", ExperimentalSandbox: override}); err != nil {
			t.Fatal(err)
		}
		want := interface{}(agentBox)
		if name == "real" {
			want = override
		}
		if seen != want {
			t.Errorf("%s: tool saw %#v, want %#v", name, seen, want)
		}
	}
}
