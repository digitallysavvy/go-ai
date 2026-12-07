package policy

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r116vStr string
type r116vInt int
type r116vStruct struct{ Type string }

// r116vAlphabet is derived from the Go type system (reflect kinds), not from the
// spellings the code under test knows.
func r116vAlphabet() map[string]any {
	st := func(s types.ToolApprovalStatus) *types.ToolApprovalResult {
		return &types.ToolApprovalResult{Status: s}
	}
	s := "denied"
	b := true
	var nilRes *types.ToolApprovalResult
	var nilDec *PolicyDecision
	var iface any
	a := map[string]any{
		"nil": nil, "bool-true": true, "bool-false": false, "int": 1, "int0": 0, "int8": int8(1), "uint": uint(1), "float": 1.5, "float0": 0.0,
		"complex": complex(1, 2), "string-x": "x", "string-deny": "deny", "string-Denied": "Denied", "string-space": " denied", "string-approve": "approve", "string-allow": "allow",
		"string-denied": "denied", "string-approved": "approved", "string-na": "not-applicable", "string-empty": "", "string-user": "user-approval",
		"named-str-denied": r116vStr("denied"), "named-str-approved": r116vStr("approved"), "named-int": r116vInt(1),
		"bytes": []byte("denied"), "bytes-nil": []byte(nil), "slice-str": []string{"denied"}, "slice-any": []any{"denied"}, "slice-empty": []any{},
		"array": [1]string{"denied"}, "array0": [0]string{},
		"map-str-str-empty": map[string]string{}, "map-str-str-nil": map[string]string(nil),
		"map-int-str": map[int]string{1: "denied"}, "map-str-int": map[string]int{"t": 1}, "map-str-bool-t": map[string]bool{"t": true}, "map-str-bool-f": map[string]bool{"t": false},
		"map-any-any": map[any]any{"t": "denied"}, "map-str-any-nil": map[string]any(nil), "map-str-any-empty": map[string]any{},
		"map-str-slice": map[string][]string{"t": {"denied"}},
		"struct":        r116vStruct{Type: "denied"}, "struct-ptr": &r116vStruct{Type: "denied"}, "struct-empty": struct{}{},
		"result-denied": types.ToolApprovalResult{Status: "denied"}, "result-unknown": types.ToolApprovalResult{Status: "deny"}, "result-empty": types.ToolApprovalResult{},
		"result-empty-reason": types.ToolApprovalResult{Reason: &s},
		"resultptr-denied":    st("denied"), "resultptr-unknown": st("deny"), "resultptr-nil": nilRes, "resultptr-empty": &types.ToolApprovalResult{},
		"dec-denied": PolicyDecision{Type: "denied"}, "dec-unknown": PolicyDecision{Type: "deny"}, "dec-empty": PolicyDecision{}, "dec-empty-reason": PolicyDecision{Reason: "no"},
		"decptr-denied": &PolicyDecision{Type: "denied"}, "decptr-nil": nilDec, "decptr-unknown": &PolicyDecision{Type: "x"},
		"ptr-string": &s, "ptr-bool": &b, "ptr-ptr-res": &nilRes, "ptr-iface": &iface,
		"raw": json.RawMessage(`"denied"`), "raw-obj": json.RawMessage(`{"type":"denied"}`), "number": json.Number("1"),
		"func0": func() {}, "func1": func(int) bool { return false }, "func-bool": func(context.Context, map[string]any) bool { return false },
		"func-needs": func(context.Context, map[string]any, types.ToolNeedsApprovalOptions) bool { return true },
		"func-generic-deny": func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "denied"}
		},
		"func-generic-unknown": func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "deny"}
		},
		"func-generic-panic": func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("x") },
		"func-single-deny": func(map[string]any, types.SingleToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "denied"}
		},
		"func-generic-typed-nil": types.GenericToolApprovalFunc(nil), "func-single-typed-nil": types.SingleToolApprovalFunc(nil),
		"func-legacy-nil":  (func(types.ToolCall, []types.Tool, []types.Message, any, map[string]any) types.ToolApprovalResult)(nil),
		"func-unnamed-nil": (func(types.ToolApprovalOptions) types.ToolApprovalResult)(nil),
		"chan":             make(chan int), "chan-nil": (chan int)(nil),
		"opa-nil": (*OPAApproval)(nil), "shadow-nil": (*ShadowApproval)(nil),
		"opa-nilclient": NewOPAPolicy(nil, OPAPolicyOptions{}),
		"err":           fmt.Errorf("denied"),
	}
	// decision objects, nested one level: type and reason members over the alphabet
	members := map[string]any{"nil": nil, "int": 5, "bool": true, "float": 1.0, "slice": []string{"denied"}, "map": map[string]any{"x": 1}, "named": r116vStr("denied"), "bytes": []byte("denied"), "ptr": &s, "status": types.ToolApprovalStatus("denied"), "status-user": types.ToolApprovalStatusUserApproval, "unknown": "deny", "Denied": "Denied", "approved": "approved", "na": "not-applicable", "empty": "", "func": func() {}}
	for k, v := range members {
		a["obj-type-"+k] = map[string]any{"type": v}
		a["obj-reason-"+k] = map[string]any{"type": "denied", "reason": v}
		a["obj-status-"+k] = map[string]any{"status": v}
		a["obj-Type-"+k] = map[string]any{"Type": v}
		a["obj-decision-"+k] = map[string]any{"decision": v}
		a["obj-approval-"+k] = map[string]any{"approval": v}
		a["obj-allow-"+k] = map[string]any{"allow": v}
	}
	a["obj-nilmap"] = map[string]any(nil)
	a["obj-empty"] = map[string]any{}
	a["obj-reason-only"] = map[string]any{"reason": "no"}
	a["strobj-Type"] = map[string]string{"Type": "denied"}
	a["strobj-status"] = map[string]string{"status": "denied"}
	a["strobj-reasononly"] = map[string]string{"reason": "x"}
	return a
}

// runs reports whether the tool executed.
func r116vRuns(cfg any) (ran bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("PANIC %v", r)
		}
	}()
	tool := types.Tool{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		ran = true
		return "done", nil
	}}
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}, FinishReason: types.FinishReasonToolCalls}, nil
	}}
	_, err = ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "go", Tools: []types.Tool{tool}, ToolApproval: cfg, StopWhen: []ai.StopCondition{ai.IsStepCount(2)}})
	return
}

func r116vEntries(v any) map[string]any {
	enf := ShadowOptions{Enforce: true}
	tools := map[string]types.Tool{"t": {Name: "t"}}
	e := map[string]any{
		"shadow-top":         Shadow(v, enf),
		"shadow-map-any":     Shadow(map[string]any{"t": v}, enf),
		"shadow-map-tav":     Shadow(map[string]types.ToolApprovalValue{"t": v}, enf),
		"shadow-shadow":      Shadow(Shadow(v, enf), enf),
		"shadow-shadow-map":  Shadow(Shadow(map[string]any{"t": v}, enf), enf),
		"shadow-newshadow":   Shadow(NewShadow(v, enf), enf),
		"newshadow-func":     NewShadow(v, enf).Func(),
		"wrap-top-user":      WrapMCPTools(tools, v).ToolApproval,
		"wrap-top-denied":    WrapMCPTools(tools, v, types.ToolApprovalStatusDenied).ToolApproval,
		"wrap-map-any":       WrapMCPTools(tools, map[string]any{"t": v}).ToolApproval,
		"wrap-map-tav":       WrapMCPTools(tools, map[string]types.ToolApprovalValue{"t": v}).ToolApproval,
		"wrap-shadow-top":    WrapMCPTools(tools, Shadow(v, enf)).ToolApproval,
		"wrap-shadow-map":    WrapMCPTools(tools, Shadow(map[string]any{"t": v}, enf)).ToolApproval,
		"wrap-newshadow":     WrapMCPTools(tools, NewShadow(v, enf)).ToolApproval,
		"wrap-newshadow-map": WrapMCPTools(tools, NewShadow(map[string]any{"t": v}, enf)).ToolApproval,
		"wrap-map-any-fbapp": WrapMCPTools(tools, map[string]any{"t": v}, types.ToolApprovalStatusApproved).ToolApproval,
		"wrap-top-fbapp":     WrapMCPTools(tools, v, types.ToolApprovalStatusApproved).ToolApproval,
	}
	return e
}

// r116vNoRule lists the alphabet members that a human reading the configured
// value would call "approve" or "no rule for this tool".
var r116vNoRule = map[string]bool{
	"nil": true, "string-approved": true, "string-na": true,
	"named-str-approved": false,
	"result-empty":       true, "result-empty-reason": true, "resultptr-nil": true, "resultptr-empty": true,
	"dec-empty": true, "dec-empty-reason": true, "decptr-nil": true,
	"map-str-any-empty": true, "map-str-any-nil": true, "map-str-str-empty": true, "map-str-str-nil": true,
	"obj-empty": true, "obj-nilmap": true,
	"obj-type-approved": true, "obj-type-na": true, "obj-type-nil": true,
}

func r116vIsMap(v any) bool {
	switch v.(type) {
	case map[string]any, map[string]string, map[string]bool, map[string]int, map[int]string, map[any]any, map[string][]string:
		return true
	}
	return false
}

// In Enforce mode a tool runs only when the configured value approves or says
// nothing about the tool, over every entry point.
func TestR116verifyrevpolicyEnforceRunsOnlyOnApproveOrNoRule(t *testing.T) {
	alpha := r116vAlphabet()
	var names []string
	for k := range alpha {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, n := range names {
		v := alpha[n]
		for en, cfg := range r116vEntries(v) {
			perTool := en == "shadow-map-any" || en == "shadow-map-tav" || en == "shadow-shadow-map" || en == "wrap-map-any" || en == "wrap-map-tav" || en == "wrap-shadow-map" || en == "wrap-newshadow-map" || en == "wrap-map-any-fbapp"
			if !perTool && r116vIsMap(v) {
				continue // a top-level map is a per-tool map keyed by tool name
			}
			if en == "wrap-top-fbapp" || en == "wrap-map-any-fbapp" {
				continue // the caller chose approved as the fallback for "no rule"
			}
			ran, err := r116vRuns(cfg)
			if err != nil && len(err.Error()) >= 5 && err.Error()[:5] == "PANIC" {
				t.Errorf("value %s entry %s: %v", n, en, err)
			}
			allowed := r116vNoRule[n]
			if !perTool {
				// a recognised top-level static status is honoured by Shadow (as v0.5.3);
				// WrapMCPTools top-level static values are not accepted
				allowed = n == "nil"
				switch en {
				case "shadow-top", "shadow-shadow", "shadow-newshadow", "newshadow-func", "wrap-shadow-top", "wrap-newshadow", "wrap-top-denied", "wrap-top-user":
					switch n {
					case "string-approved", "string-na", "result-empty", "result-empty-reason", "resultptr-empty", "dec-empty", "dec-empty-reason":
						allowed = true
					}
				}
			}
			if ran && !allowed {
				t.Errorf("value %s entry %s: the tool ran", n, en)
			}
		}
	}
}

// A malformed OPA answer is a denial: an unknown "decision" never falls
// through to a contradicting "allow".
func TestR116verifyrevpolicyOPAMalformedDenies(t *testing.T) {
	for name, res := range map[string]any{
		"unknown-word+allow": map[string]any{"decision": "bogus", "allow": true},
		"number+allow":       map[string]any{"decision": 5, "allow": true},
		"bool+allow":         map[string]any{"decision": true, "allow": true},
		"Allow-case+allow":   map[string]any{"decision": "Allow", "allow": true},
		"strmap":             map[string]string{"decision": "bogus"},
		"list":               []any{map[string]any{"decision": "allow"}},
		"string":             "allow",
		"bool":               true,
		"number":             1.0,
		"empty-string-dec":   map[string]any{"decision": "", "allow": true},
	} {
		got := NormalizeOPADecision(res)
		if got.Type != types.ToolApprovalStatusDenied {
			t.Errorf("%s: %q, want denied", name, got.Type)
		}
	}
	for name, res := range map[string]any{
		"null-dec+allow": map[string]any{"decision": nil, "allow": true},
		"allow":          map[string]any{"decision": "allow"},
		"legacy":         map[string]any{"allow": true},
	} {
		if got := NormalizeOPADecision(res); got.Type != types.ToolApprovalStatusApproved {
			t.Errorf("%s: %q, want approved", name, got.Type)
		}
	}
}
