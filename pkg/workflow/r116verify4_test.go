package workflow

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Resume of a signed approval with a per-call secret override, end to end:
// the approval is signed under the agent's secret; the call resumes with each
// kind of override. An override replaces the agent's secret only when it is
// explicitly provided (non-empty); a mismatch denies (the tool never runs).
func TestR116verify4ResumeSignedApprovalWithSecretOverride(t *testing.T) {
	agentSecret := []byte("agent-secret")
	sigFor := func(secret []byte) string {
		sig, err := ai.SignToolApproval(secret, "approval-weather-1", "weather-1", "getWeather", map[string]interface{}{"city": "London"})
		if err != nil {
			t.Fatal(err)
		}
		return sig
	}
	type kase struct {
		name      string
		agent     []byte // the agent's secret
		override  []byte
		signedBy  []byte // nil: unsigned
		wantExec  bool
		wantError string
	}
	cases := []kase{
		{"no override", agentSecret, nil, agentSecret, true, ""},
		{"same override", agentSecret, []byte("agent-secret"), agentSecret, true, ""},
		{"different override", agentSecret, []byte("other"), agentSecret, false, "invalid signature"},
		{"empty non-nil override keeps the agent's", agentSecret, []byte{}, agentSecret, true, ""},
		{"empty non-nil override, unsigned approval still rejected", agentSecret, []byte{}, nil, false, "missing signature"},
		{"nil override, unsigned approval rejected", agentSecret, nil, nil, false, "missing signature"},
		{"signed under the override, agent differs", agentSecret, []byte("other"), []byte("other"), true, ""},
		{"agent has no secret, override verifies", nil, []byte("other"), []byte("other"), true, ""},
		{"agent has no secret, override rejects unsigned", nil, []byte("other"), nil, false, "missing signature"},
		{"agent has no secret, override rejects forged", nil, []byte("other"), []byte("third"), false, "invalid signature"},
	}
	for _, where := range []string{"stream", "generate"} {
		for _, tc := range cases {
			tc, where := tc, where
			t.Run(where+"/"+tc.name, func(t *testing.T) {
				signature := ""
				if tc.signedBy != nil {
					signature = sigFor(tc.signedBy)
				}
				model := &wfMockModel{}
				executions := 0
				agent, err := NewWorkflowAgent(WorkflowAgent{
					Model:                          model,
					ExperimentalToolApprovalSecret: tc.agent,
					Tools: []types.Tool{{
						Name:         "getWeather",
						ToolApproval: true,
						Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
							executions++
							return "sunny", nil
						},
					}},
				})
				if err != nil {
					t.Fatal(err)
				}
				msgs := workflowApprovalMessages(signature)
				if where == "stream" {
					stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: msgs, ExperimentalToolApprovalSecret: tc.override})
					if err != nil {
						t.Fatal(err)
					}
					_ = stream.Steps()
				} else {
					if _, err := agent.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: msgs, ExperimentalToolApprovalSecret: tc.override}); err != nil {
						t.Fatal(err)
					}
				}
				if (executions == 1) != tc.wantExec || executions > 1 {
					t.Fatalf("executions = %d, want exec=%v", executions, tc.wantExec)
				}
				if !tc.wantExec {
					tr := lastToolResultInPrompt(t, model, "weather-1")
					if tr.Output == nil || tr.Output.Type != types.ToolResultOutputErrorText || !strings.Contains(tr.Output.Value.(string), tc.wantError) {
						t.Fatalf("tool result = %+v, want error-text containing %q", tr.Output, tc.wantError)
					}
				}
			})
		}
	}
}

// An unset (typed nil) per-call runtime context keeps the agent's: the tool and
// an approval function both see the agent's, through generate and stream.
func TestR116verify4RuntimeContextOverrideKinds(t *testing.T) {
	var nilMap map[string]any
	var nilPtr *struct{ Role string }
	agentCtx := map[string]any{"role": "admin"}
	for _, entry := range []string{"generate", "stream"} {
		for _, k := range []struct {
			name     string
			override interface{}
			keep     bool
		}{{"nil", nil, true}, {"typed-nil-map", nilMap, true}, {"typed-nil-ptr", nilPtr, true}, {"empty-map", map[string]any{}, false}, {"real", map[string]any{"role": "guest"}, false}} {
			var toolSaw, approvalSaw interface{}
			tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
				Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
					toolSaw = o.RuntimeContext
					return "ok", nil
				}}
			approval := types.GenericToolApprovalFunc(func(a types.ToolApprovalOptions) types.ToolApprovalResult {
				approvalSaw = a.RuntimeContext
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
			})
			a, err := NewWorkflowAgent(WorkflowAgent{Model: &r116v3Model{}, Tools: []types.Tool{tool}, ToolApproval: approval, RuntimeContext: agentCtx})
			if err != nil {
				t.Fatal(err)
			}
			if entry == "generate" {
				_, err = a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "go", RuntimeContext: k.override})
			} else {
				var st *WorkflowStreamResult
				if st, err = a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "go", RuntimeContext: k.override}); err == nil {
					err = st.ConsumeStream()
				}
			}
			if err != nil {
				t.Fatalf("%s %s: %v", entry, k.name, err)
			}
			for who, saw := range map[string]interface{}{"tool": toolSaw, "approval": approvalSaw} {
				isAgents := fmt.Sprintf("%v", saw) == fmt.Sprintf("%v", agentCtx)
				if isAgents != k.keep {
					t.Errorf("%s %s: %s saw %#v; the agent's runtime context kept = %v, want %v", entry, k.name, who, saw, isAgents, k.keep)
				}
			}
		}
	}
}
