package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// ToolApprovalRequired with no ToolApprover must not run the tool: the guard
// cannot be switched off by leaving the approver out.
func TestR116verifyrevpolicyApprovalRequiredWithoutApproverDenies(t *testing.T) {
	ran := false
	tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			ran = true
			return nil, nil
		}}
	model := &mockLanguageModel{responses: []types.GenerateResult{
		{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}, FinishReason: types.FinishReasonToolCalls},
		{Text: "ok", FinishReason: types.FinishReasonStop},
	}}
	_, err := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{tool}, MaxSteps: 3, ToolApprovalRequired: true}).
		GenerateAgent(context.Background(), AgentGenerateOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if ran {
		t.Fatal("tool ran although approval is required and no approver is set")
	}
}

// A nil map passed as a per-call ToolApproval must not replace the agent's own
// approval configuration with an empty one.
func TestR116verifyrevpolicyNilMapOverrideKeepsAgentApproval(t *testing.T) {
	deny := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	})
	for name, override := range map[string]types.ToolApprovalConfig{
		"nil":                nil,
		"nil map any":        map[string]interface{}(nil),
		"nil map typed":      map[string]types.ToolApprovalValue(nil),
		"nil map other kind": map[string]types.GenericToolApprovalFunc(nil),
	} {
		c := AgentConfig{ToolApproval: deny}.withGenerateOptions(AgentGenerateOptions{ToolApproval: override})
		if _, ok := c.ToolApproval.(types.GenericToolApprovalFunc); !ok {
			t.Errorf("%s: agent approval replaced by %T", name, c.ToolApproval)
		}
	}
}

func r116vAgentRuns(t *testing.T, cfg AgentConfig, call AgentGenerateOptions) (ran bool, err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("PANIC %v", r)
		}
	}()
	cfg.Tools = []types.Tool{{Name: "t", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			ran = true
			return nil, nil
		}}}
	cfg.MaxSteps = 3
	cfg.Model = &mockLanguageModel{responses: []types.GenerateResult{
		{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}, FinishReason: types.FinishReasonToolCalls},
		{Text: "ok", FinishReason: types.FinishReasonStop},
	}}
	call.Prompt = "go"
	_, err = NewToolLoopAgent(cfg).GenerateAgent(context.Background(), call)
	return
}

// pkg/agent as an entry point of the approval cross product: Go-kind values as
// the agent's ToolApproval, as the per-call override, as a per-tool entry, and
// ToolApprover returning false / panicking with ToolApprovalRequired. A tool
// runs only for approve / no-rule values.
func TestR116verifyrevpolicyAgentEntryPoint(t *testing.T) {
	type myStr string
	s := "denied"
	var nilRes *types.ToolApprovalResult
	deny := types.ToolApprovalResult{Status: "denied"}
	alpha := map[string]any{
		"nil": nil, "bool": true, "int": 1, "float": 1.5, "string-x": "x", "string-denied": "denied", "string-deny": "deny", "string-approved": "approved", "string-na": "not-applicable", "string-empty": "", "string-user": "user-approval",
		"named": myStr("denied"), "bytes": []byte("denied"), "slice": []any{"denied"}, "array": [1]string{"denied"},
		"map-int": map[int]string{1: "denied"}, "map-str-str": map[string]string{"t": "denied"}, "map-str-bool": map[string]bool{"t": false},
		"struct": struct{ Status string }{"denied"}, "structptr": &struct{ Status string }{"denied"},
		"res-denied": deny, "res-unknown": types.ToolApprovalResult{Status: "deny"}, "res-empty": types.ToolApprovalResult{}, "res-approved": types.ToolApprovalResult{Status: "approved"},
		"resptr-nil": nilRes, "resptr-denied": &deny, "ptr-string": &s,
		"raw": json.RawMessage(`"approved"`), "number": json.Number("1"), "chan": make(chan int), "func0": func() {}, "func-bool": func(context.Context, map[string]any) bool { return false },
		"fn-deny":  func(types.ToolApprovalOptions) types.ToolApprovalResult { return deny },
		"fn-panic": func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("x") },
		"fn-unknown": func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "deny"}
		},
		"typed-nil-fn": types.GenericToolApprovalFunc(nil), "typed-nil-single": types.SingleToolApprovalFunc(nil),
		"typed-nil-lit": (func(types.ToolApprovalOptions) types.ToolApprovalResult)(nil),
		"decision-like": map[string]any{"type": "denied"}, "decision-typo": map[string]any{"Type": "denied"},
		"nil-map-any": map[string]any(nil), "empty-map": map[string]any{},
	}
	// values that say "approve" or nothing, per entry kind
	noRuleTop := map[string]bool{"nil": true, "nil-map-any": true, "empty-map": true, "decision-like": true, "decision-typo": true} // a top-level map is a per-tool map keyed by tool name
	noRulePerTool := map[string]bool{"nil": true, "string-approved": true, "string-na": true, "res-empty": true, "res-approved": true, "resptr-nil": true}
	for name, v := range alpha {
		// top-level: agent config and per-call override
		for _, entry := range []string{"config", "override"} {
			var cfg AgentConfig
			var call AgentGenerateOptions
			if entry == "config" {
				cfg.ToolApproval = v
			} else {
				call.ToolApproval = v
			}
			ran, err := r116vAgentRuns(t, cfg, call)
			if err != nil && strings.HasPrefix(err.Error(), "PANIC") {
				t.Errorf("top %s/%s: %v", entry, name, err)
			}
			if ran && !noRuleTop[name] {
				t.Errorf("top-level %s %s: the tool ran", entry, name)
			}
		}
		// per-tool entry
		ran, _ := r116vAgentRuns(t, AgentConfig{ToolApproval: map[string]any{"t": v}}, AgentGenerateOptions{})
		if ran && !noRulePerTool[name] {
			t.Errorf("per-tool %s: the tool ran", name)
		}
		// per-tool entry on the tool itself
	}
	// ToolApprover: false and panic deny, true approves, nil denies
	for name, c := range map[string]struct {
		approver func(types.ToolCall) bool
		want     bool
	}{
		"false": {func(types.ToolCall) bool { return false }, false},
		"panic": {func(types.ToolCall) bool { panic("x") }, false},
		"true":  {func(types.ToolCall) bool { return true }, true},
		"nil":   {nil, false},
	} {
		ran, err := r116vAgentRuns(t, AgentConfig{ToolApprovalRequired: true, ToolApprover: c.approver}, AgentGenerateOptions{})
		if ran != c.want {
			t.Errorf("ToolApprover %s: ran=%v err=%v, want %v", name, ran, err, c.want)
		}
	}
}

type r116vSandbox struct{}

// A typed nil sandbox as a per-call override does not replace the agent's.
func TestR116verifyrevpolicyTypedNilSandboxOverrideKeepsAgentSandbox(t *testing.T) {
	agentSandbox := &r116vSandbox{}
	for name, override := range map[string]interface{}{"nil": nil, "typed nil ptr": (*r116vSandbox)(nil), "nil map": map[string]any(nil)} {
		c := AgentConfig{ExperimentalSandbox: agentSandbox}.withGenerateOptions(AgentGenerateOptions{ExperimentalSandbox: override})
		if c.ExperimentalSandbox != agentSandbox {
			t.Errorf("%s: sandbox replaced by %#v", name, c.ExperimentalSandbox)
		}
	}
}
