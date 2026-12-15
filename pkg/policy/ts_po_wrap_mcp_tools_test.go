package policy

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func wrapTools() map[string]types.Tool {
	return map[string]types.Tool{
		"search":      {Name: "search", Description: "search the docs"},
		"createIssue": {Name: "createIssue", Description: "create a new issue"},
		"deleteRepo":  {Name: "deleteRepo", Description: "delete a repo"},
	}
}

func wrapCall(approval types.ToolApprovalConfig, toolName string) types.ToolApprovalResult {
	fn, ok := approval.(types.GenericToolApprovalFunc)
	if !ok {
		panic("expected a generic approval function")
	}
	return fn(types.ToolApprovalOptions{
		ToolCall: types.ToolCall{ID: "call-1", ToolName: toolName, Arguments: map[string]interface{}{}},
	})
}

func wrapFixed(result types.ToolApprovalResult) types.GenericToolApprovalFunc {
	return func(types.ToolApprovalOptions) types.ToolApprovalResult { return result }
}

// perToolMap returns the per-tool map form of a wrapped approval.
func perToolMap(t *testing.T, w WrappedMCPTools) map[string]interface{} {
	t.Helper()
	m, ok := w.ToolApproval.(map[string]interface{})
	if !ok {
		t.Fatalf("expected the per-tool object form, got %T", w.ToolApproval)
	}
	return m
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > function-form approval > passes the original decision through when the approval matches
func TestTSPOWrapFunctionFormPassesDecisionThrough(t *testing.T) {
	reason := "no destructive ops"
	w := WrapMCPTools(wrapTools(), wrapFixed(types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}))
	got := wrapCall(w.ToolApproval, "deleteRepo")
	if got.Status != types.ToolApprovalStatusDenied || got.Reason == nil || *got.Reason != reason {
		t.Fatalf("status = %+v", got)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > function-form approval > falls back to user-approval when the approval returns not-applicable
func TestTSPOWrapFunctionFormFallsBackToUserApproval(t *testing.T) {
	w := WrapMCPTools(wrapTools(), wrapFixed(types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}))
	if got := wrapCall(w.ToolApproval, "search"); got.Status != types.ToolApprovalStatusUserApproval {
		t.Fatalf("status = %+v", got)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > function-form approval > honors the configured default for the fallback case
func TestTSPOWrapFunctionFormHonorsConfiguredDefault(t *testing.T) {
	w := WrapMCPTools(wrapTools(), wrapFixed(types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}), types.ToolApprovalStatusDenied)
	if got := wrapCall(w.ToolApproval, "createIssue"); got.Status != types.ToolApprovalStatusDenied {
		t.Fatalf("status = %+v", got)
	}
}

// Go has one result type, so TS returning the bare string not-applicable and
// the object form are the same Go value.
// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > function-form approval > treats a string "not-applicable" status as fallback-eligible
func TestTSPOWrapFunctionFormStringNotApplicableIsFallbackEligible(t *testing.T) {
	approval := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatus("not-applicable")}
	})
	w := WrapMCPTools(wrapTools(), approval)
	if got := wrapCall(w.ToolApproval, "search"); got.Status != types.ToolApprovalStatusUserApproval {
		t.Fatalf("status = %+v", got)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > function-form approval > treats undefined as fallback-eligible
func TestTSPOWrapFunctionFormUndefinedIsFallbackEligible(t *testing.T) {
	// The Go counterpart of undefined is the zero result.
	w := WrapMCPTools(wrapTools(), wrapFixed(types.ToolApprovalResult{}))
	if got := wrapCall(w.ToolApproval, "search"); got.Status != types.ToolApprovalStatusUserApproval {
		t.Fatalf("status = %+v", got)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > function-form approval > returns the same tools object reference
func TestTSPOWrapFunctionFormReturnsSameToolsMap(t *testing.T) {
	tools := wrapTools()
	w := WrapMCPTools(tools, wrapFixed(types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}))
	if reflect.ValueOf(w.Tools).Pointer() != reflect.ValueOf(tools).Pointer() {
		t.Fatal("the tools map was copied")
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > preserves explicit per-tool entries
func TestTSPOWrapPerToolMapPreservesExplicitEntries(t *testing.T) {
	reason := "never delete repos"
	denied := types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
	m := perToolMap(t, WrapMCPTools(wrapTools(), map[string]interface{}{
		"search":     types.ToolApprovalStatusApproved,
		"deleteRepo": denied,
	}))
	if m["search"] != types.ToolApprovalStatusApproved {
		t.Fatalf("search = %#v", m["search"])
	}
	if !reflect.DeepEqual(m["deleteRepo"], denied) {
		t.Fatalf("deleteRepo = %#v", m["deleteRepo"])
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > fills in missing tools with the default
func TestTSPOWrapPerToolMapFillsMissingToolsWithDefault(t *testing.T) {
	m := perToolMap(t, WrapMCPTools(wrapTools(), map[string]interface{}{"search": types.ToolApprovalStatusApproved}, types.ToolApprovalStatusUserApproval))
	if m["createIssue"] != string(types.ToolApprovalStatusUserApproval) || m["deleteRepo"] != string(types.ToolApprovalStatusUserApproval) {
		t.Fatalf("map = %#v", m)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > default is user-approval when not specified
func TestTSPOWrapPerToolMapDefaultIsUserApproval(t *testing.T) {
	m := perToolMap(t, WrapMCPTools(wrapTools(), map[string]interface{}{}))
	for _, name := range []string{"search", "createIssue", "deleteRepo"} {
		if m[name] != string(types.ToolApprovalStatusUserApproval) {
			t.Fatalf("%s = %#v", name, m[name])
		}
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > honors "denied" as a default for hard allowlist mode
func TestTSPOWrapPerToolMapHonorsDeniedDefault(t *testing.T) {
	m := perToolMap(t, WrapMCPTools(wrapTools(), map[string]interface{}{"search": types.ToolApprovalStatusApproved}, types.ToolApprovalStatusDenied))
	if m["search"] != types.ToolApprovalStatusApproved || m["createIssue"] != string(types.ToolApprovalStatusDenied) || m["deleteRepo"] != string(types.ToolApprovalStatusDenied) {
		t.Fatalf("map = %#v", m)
	}
}

func wrapInheritedTools() map[string]types.Tool {
	tools := map[string]types.Tool{}
	for _, name := range []string{"constructor", "toString", "valueOf", "unlistedDelete", "search"} {
		tools[name] = types.Tool{Name: name}
	}
	return tools
}

func wrapInheritedCase(t *testing.T, fallback types.ToolApprovalStatus) {
	t.Helper()
	m := perToolMap(t, WrapMCPTools(wrapInheritedTools(), map[string]interface{}{"search": types.ToolApprovalStatusApproved}, fallback))
	for _, name := range []string{"constructor", "toString", "valueOf", "unlistedDelete"} {
		if m[name] != string(fallback) {
			t.Fatalf("%s = %#v, want %q", name, m[name], fallback)
		}
	}
	if m["search"] != types.ToolApprovalStatusApproved {
		t.Fatalf("search = %#v", m["search"])
	}
}

// Go maps do not inherit Object.prototype members, so the hazard itself cannot
// occur; the TS tool names are used as ordinary unlisted names.
// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > tool names that match inherited object properties > applies the "denied" fallback to unlisted inherited-property names
func TestTSPOWrapInheritedPropertyNamesGetDeniedFallback(t *testing.T) {
	wrapInheritedCase(t, types.ToolApprovalStatusDenied)
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > tool names that match inherited object properties > applies the "user-approval" fallback to unlisted inherited-property names
func TestTSPOWrapInheritedPropertyNamesGetUserApprovalFallback(t *testing.T) {
	wrapInheritedCase(t, types.ToolApprovalStatusUserApproval)
}

func wrapSearchEntry(t *testing.T, entry types.SingleToolApprovalFunc, fallback ...types.ToolApprovalStatus) types.SingleToolApprovalFunc {
	t.Helper()
	m := perToolMap(t, WrapMCPTools(wrapTools(), map[string]interface{}{"search": entry}, fallback...))
	fn, ok := m["search"].(types.SingleToolApprovalFunc)
	if !ok {
		t.Fatalf("expected a wrapped per-tool function, got %T", m["search"])
	}
	return fn
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > per-tool approval functions > forces a not-applicable result through the fallback
func TestTSPOWrapPerToolFunctionNotApplicableTakesFallback(t *testing.T) {
	fn := wrapSearchEntry(t, func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
	})
	if got := fn(map[string]interface{}{}, types.SingleToolApprovalOptions{}); got.Status != types.ToolApprovalStatusUserApproval {
		t.Fatalf("status = %+v", got)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > per-tool approval functions > forces an undefined result through the configured default
func TestTSPOWrapPerToolFunctionUndefinedTakesConfiguredDefault(t *testing.T) {
	fn := wrapSearchEntry(t, func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{}
	}, types.ToolApprovalStatusDenied)
	if got := fn(map[string]interface{}{}, types.SingleToolApprovalOptions{}); got.Status != types.ToolApprovalStatusDenied {
		t.Fatalf("status = %+v", got)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > per-tool approval functions > passes a decision through unchanged when the function has an opinion
func TestTSPOWrapPerToolFunctionDecisionPassesThrough(t *testing.T) {
	reason := "never"
	decision := types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
	m := perToolMap(t, WrapMCPTools(wrapTools(), map[string]interface{}{
		"deleteRepo": types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
			return decision
		}),
	}))
	fn := m["deleteRepo"].(types.SingleToolApprovalFunc)
	if got := fn(map[string]interface{}{}, types.SingleToolApprovalOptions{}); !reflect.DeepEqual(got, decision) {
		t.Fatalf("status = %+v, want %+v", got, decision)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools > per-tool-map approval > per-tool approval functions > forwards input and options to the wrapped function
func TestTSPOWrapPerToolFunctionForwardsInputAndOptions(t *testing.T) {
	type call struct {
		args map[string]interface{}
		opts types.SingleToolApprovalOptions
	}
	var calls []call
	fn := wrapSearchEntry(t, func(args map[string]interface{}, opts types.SingleToolApprovalOptions) types.ToolApprovalResult {
		calls = append(calls, call{args, opts})
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	})
	input := map[string]interface{}{"arg": "value"}
	options := types.SingleToolApprovalOptions{ToolCallID: "call-1"}
	fn(input, options)
	if !reflect.DeepEqual(calls, []call{{input, options}}) {
		t.Fatalf("calls = %+v", calls)
	}
}
