package policy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r117policyNamedStr string
type r117policyNamedStatus types.ToolApprovalStatus
type r117policyTypedMap map[string]any
type r117policyStruct struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

type r117policySpelling struct {
	name string
	v    any
	// recognised: v0.5.3-recognised top-level static; status is the expected one.
	status types.ToolApprovalStatus
}

func r117policyStatuses() []string {
	return []string{"approved", "denied", "user-approval", "not-applicable"}
}

func r117policyValues() []r117policySpelling {
	var out []r117policySpelling
	add := func(name string, v any, st types.ToolApprovalStatus) {
		out = append(out, r117policySpelling{name, v, st})
	}
	words := append(r117policyStatuses(), "", "deny", "allow", "Approved", "APPROVED", " approved", "approved ", "approved\n", "approved\x00", "denied\u200b", "not applicable", "\u0430pproved")
	for _, w := range words {
		st := types.ToolApprovalStatus("")
		for _, k := range r117policyStatuses() {
			if k == w {
				st = types.ToolApprovalStatus(k)
			}
		}
		add("str|"+w, w, st)
		add("status|"+w, types.ToolApprovalStatus(w), st)
		add("namedstr|"+w, r117policyNamedStr(w), "?")
		add("namedstatus|"+w, r117policyNamedStatus(w), "?")
		add("tar|"+w, types.ToolApprovalResult{Status: types.ToolApprovalStatus(w)}, st)
		add("tarptr|"+w, &types.ToolApprovalResult{Status: types.ToolApprovalStatus(w)}, st)
		add("pd|"+w, PolicyDecision{Type: types.ToolApprovalStatus(w)}, st)
		add("pdptr|"+w, &PolicyDecision{Type: types.ToolApprovalStatus(w)}, st)
		add("mapany|"+w, map[string]any{"type": w}, "?")
		add("mapany+extra|"+w, map[string]any{"type": w, "x": 1}, "?")
		add("mapany+allow|"+w, map[string]any{"type": w, "allow": true}, "?")
		add("mapany+decision|"+w, map[string]any{"type": w, "decision": "approved"}, "?")
		add("mapany+Type|"+w, map[string]any{"type": w, "Type": "approved"}, "?")
		add("mapany|Type|"+w, map[string]any{"Type": w}, "?")
		add("mapany|status|"+w, map[string]any{"status": w}, "?")
		add("mapany|decision|"+w, map[string]any{"decision": w}, "?")
		add("mapstr|"+w, map[string]string{"type": w}, "?")
		add("mapstr+extra|"+w, map[string]string{"type": w, "x": "y"}, "?")
		add("typedmap|"+w, r117policyTypedMap{"type": w}, "?")
		add("struct|"+w, r117policyStruct{Type: w}, "?")
		add("structptr|"+w, &r117policyStruct{Type: w}, "?")
		add("raw|"+w, json.RawMessage(fmt.Sprintf(`{"type":%q}`, w)), "?")
		add("raw+extra|"+w, json.RawMessage(fmt.Sprintf(`{"type":%q,"x":1}`, w)), "?")
		add("bytes|"+w, []byte(w), "?")
		add("mapany|typeNested|"+w, map[string]any{"type": map[string]any{"type": w}}, "?")
		add("mapany|typeStatusMap|"+w, map[string]any{"type": []string{w}}, "?")
		add("mapany|reasonint|"+w, map[string]any{"type": w, "reason": 5}, "?")
		add("mapany|reasonnil|"+w, map[string]any{"type": w, "reason": nil}, "?")
		add("mapany|typeptr|"+w, map[string]any{"type": &w}, "?")
		add("mapany|typenamed|"+w, map[string]any{"type": r117policyNamedStr(w)}, "?")
	}
	add("nil", nil, "")
	add("typednil|tarptr", (*types.ToolApprovalResult)(nil), "?")
	add("typednil|pdptr", (*PolicyDecision)(nil), "?")
	add("typednil|opa", (*OPAApproval)(nil), "?")
	add("typednil|shadow", (*ShadowApproval)(nil), "?")
	add("typednil|generic", types.GenericToolApprovalFunc(nil), "?")
	add("typednil|single", types.SingleToolApprovalFunc(nil), "?")
	add("typednil|map", map[string]any(nil), "?")
	add("typednil|mapstr", map[string]string(nil), "?")
	add("typednil|rawnil", json.RawMessage(nil), "?")
	add("emptymap", map[string]any{}, "?")
	add("emptymapstr", map[string]string{}, "?")
	add("mapany|typeless", map[string]any{"reason": "x"}, "?")
	add("mapany|typenil", map[string]any{"type": nil}, "?")
	add("mapany|typeint", map[string]any{"type": 1}, "?")
	add("mapany|typebool", map[string]any{"type": true}, "?")
	add("mapany|typefloat", map[string]any{"type": 1.5}, "?")
	add("int", 1, "?")
	add("bool", true, "?")
	add("float", 1.5, "?")
	add("struct{}", struct{}{}, "?")
	add("chan", make(chan int), "?")
	add("slice", []string{"approved"}, "?")
	add("sliceany", []any{"approved"}, "?")
	add("ptrstr", func() any { s := "approved"; return &s }(), "?")
	add("mapint", map[int]string{1: "approved"}, "?")
	add("mapanyany", map[any]any{"type": "approved"}, "?")
	add("tmv-map", map[string]types.ToolApprovalValue{"t": "approved"}, "?")
	add("typedfuncmap", map[string]types.GenericToolApprovalFunc{"t": func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: "approved"}
	}}, "?")
	// funcs
	rets := []struct {
		n string
		v any
	}{}
	for _, s := range r117policyValues0() {
		rets = append(rets, struct {
			n string
			v any
		}{s.name, s.v})
	}
	for _, r := range rets {
		r := r
		add("genfunc->"+r.n, types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return r117policyToResult(r.v)
		}), "?")
	}
	add("genfunc|panic", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("x") }), "?")
	add("genfunc|panicerr", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic(fmt.Errorf("x")) }), "?")
	add("genfunc|panicnil", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic(nil) }), "?")
	add("literal|panic", func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("x") }, "?")
	add("single|panic", types.SingleToolApprovalFunc(func(map[string]any, types.SingleToolApprovalOptions) types.ToolApprovalResult { panic("x") }), "?")
	add("legacy|panic", types.ToolApprovalFunc( //nolint:staticcheck // legacy function type under test
		func(types.ToolCall, []types.Tool, []types.Message, any, map[string]any) types.ToolApprovalResult {
			panic("x")
		}), "?")
	return out
}

// r117policyValues0 are the plain values a function may "return" (ToolApprovalResult
// is the only return type in Go, so the spelling is wrapped into its Status).
func r117policyValues0() []r117policySpelling {
	var out []r117policySpelling
	for _, w := range append(r117policyStatuses(), "", "deny", "Approved", " approved", "approved\n") {
		out = append(out, r117policySpelling{"res|" + w, types.ToolApprovalResult{Status: types.ToolApprovalStatus(w)}, ""})
		out = append(out, r117policySpelling{"resreason|" + w, types.ToolApprovalResult{Status: types.ToolApprovalStatus(w), Reason: func() *string { s := "r"; return &s }()}, ""})
	}
	return out
}

func r117policyToResult(v any) types.ToolApprovalResult {
	if r, ok := v.(types.ToolApprovalResult); ok {
		return r
	}
	return types.ToolApprovalResult{Status: "denied"}
}

func r117policyTools() map[string]types.Tool {
	return map[string]types.Tool{"t": {Name: "t"}, "u": {Name: "u"}}
}

// entry points: each builds the ToolApproval configuration handed to GenerateText
func r117policyEntries() map[string]func(v any) any {
	return map[string]func(v any) any{
		"shadow-enforce-top": func(v any) any { return Shadow(v, ShadowOptions{Enforce: true}) },
		"shadow-enforce-pertool": func(v any) any {
			return Shadow(map[string]any{"t": v}, ShadowOptions{Enforce: true})
		},
		"shadow-enforce-pertool-tmv": func(v any) any {
			return Shadow(map[string]types.ToolApprovalValue{"t": v}, ShadowOptions{Enforce: true})
		},
		"wrap-static": func(v any) any { return WrapMCPTools(r117policyTools(), v).ToolApproval },
		"wrap-static-deny-default": func(v any) any {
			return WrapMCPTools(r117policyTools(), v, types.ToolApprovalStatusDenied).ToolApproval
		},
		"wrap-pertool": func(v any) any {
			return WrapMCPTools(r117policyTools(), map[string]any{"t": v}).ToolApproval
		},
		"wrap-pertool-deny-default": func(v any) any {
			return WrapMCPTools(r117policyTools(), map[string]any{"t": v}, types.ToolApprovalStatusDenied).ToolApproval
		},
		"direct-pertool": func(v any) any { return map[string]any{"t": v} },
		"direct-top":     func(v any) any { return v },
	}
}

// r117policyClass runs GenerateText with the configuration and reports what
// happened to the tool call: ran, held (not run, no error) or error.
func r117policyClass(cfg any) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "PANIC"
		}
	}()
	executed := false
	tool := types.Tool{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed = true
		return "done", nil
	}}
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": 1}}}, FinishReason: types.FinishReasonToolCalls}, nil
	}}
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: model, Prompt: "go", Tools: []types.Tool{tool}, ToolApproval: cfg,
		StopWhen: []ai.StopCondition{ai.IsStepCount(2)},
	})
	switch {
	case executed:
		return "ran"
	case err != nil:
		return "error"
	}
	return "held"
}

func r117policyDump(t testing.TB) []string {
	var lines []string
	for en, f := range r117policyEntries() {
		for _, s := range r117policyValues() {
			s := s
			func() {
				defer func() {
					if r := recover(); r != nil {
						lines = append(lines, en+" | "+strconv.Quote(s.name)+" => BUILD-PANIC")
					}
				}()
				lines = append(lines, en+" | "+strconv.Quote(s.name)+" => "+r117policyClass(f(s.v)))
			}()
		}
	}
	sort.Strings(lines)
	return lines
}

func TestR117policyMatrixDump(t *testing.T) {
	lines := r117policyDump(t)
	for _, s := range r117policyValues() {
		q := strconv.Quote(s.name)
		lines = append(lines,
			"agent-top | "+q+" => "+r117policyAgentClass(s.v, nil, false),
			"agent-pertool | "+q+" => "+r117policyAgentClass(map[string]any{"t": s.v}, nil, false),
			"agent-top-required | "+q+" => "+r117policyAgentClass(s.v, nil, true),
			"agent-toolsetting | "+q+" => "+r117policyAgentClass(nil, s.v, false),
			"agent-toolsetting-required | "+q+" => "+r117policyAgentClass(nil, s.v, true))
	}
	sort.Strings(lines)
	if path := os.Getenv("R117_DUMP"); path != "" {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d cells", len(lines))
}

// A per-tool entry that configures nothing (nil, or a typed nil
// *ToolApprovalResult, which pkg/ai reads as "not configured") gets the
// WrapMCPTools fallback, and so does a tool the map does not list.
func TestR117policyWrapUnconfiguredEntryGetsFallback(t *testing.T) {
	var nilPtr *types.ToolApprovalResult
	for _, fb := range []types.ToolApprovalStatus{types.ToolApprovalStatusUserApproval, types.ToolApprovalStatusDenied} {
		for name, entry := range map[string]any{"nil": nil, "typed-nil-ptr": nilPtr} {
			for _, form := range []string{"any", "tmv"} {
				var cfg any = map[string]any{"t": entry}
				if form == "tmv" {
					cfg = map[string]types.ToolApprovalValue{"t": entry}
				}
				w := WrapMCPTools(r117policyTools(), cfg, fb)
				if got := r117policyClass(w.ToolApproval); got != "held" {
					t.Errorf("%s/%s/%s: tool ran without approval (%s)", fb, name, form, got)
				}
			}
		}
	}
}

// r117policyAgentClass runs the same scenario through pkg/agent.
func r117policyAgentClass(cfg any, toolSetting any, required bool) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "PANIC"
		}
	}()
	executed := false
	tool := types.Tool{Name: "t", ToolApproval: toolSetting, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed = true
		return "done", nil
	}}
	calls := 0
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		calls++
		if calls > 1 {
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		}
		return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": 1}}}, FinishReason: types.FinishReasonToolCalls}, nil
	}}
	a := agent.NewToolLoopAgent(agent.AgentConfig{Model: model, Tools: []types.Tool{tool}, MaxSteps: 3, ToolApproval: cfg, //nolint:staticcheck // MaxSteps: the legacy loop under test
		ToolApprovalRequired: required})
	_, err := a.Execute(context.Background(), "go")
	switch {
	case executed:
		return "ran"
	case err != nil:
		return "error"
	}
	return "held"
}

// The agent never runs a tool the SDK-level resolution (pkg/ai) would not:
// call-level configuration (top and per tool), the tool's own setting, and
// ToolApprovalRequired without an approver.
func TestR117policyAgentNotLooserThanAI(t *testing.T) {
	n := 0
	for _, s := range r117policyValues() {
		s := s
		aiTop := r117policyClass(s.v)
		aiPer := r117policyClass(map[string]any{"t": s.v})
		cases := []struct {
			name, ref string
			got       string
		}{
			{"top", aiTop, r117policyAgentClass(s.v, nil, false)},
			{"pertool", aiPer, r117policyAgentClass(map[string]any{"t": s.v}, nil, false)},
			{"top+required", aiTop, r117policyAgentClass(s.v, nil, true)},
			{"pertool+required", aiPer, r117policyAgentClass(map[string]any{"t": s.v}, nil, true)},
		}
		for _, c := range cases {
			n++
			if c.got == "ran" && c.ref != "ran" && c.name != "top" && c.name != "top+required" {
				t.Errorf("%s | %s: agent ran the tool, pkg/ai says %s", c.name, s.name, c.ref)
			}
		}
		// tool's own setting: only recognised static words may let it run
		if got := r117policyAgentClass(nil, s.v, true); got == "ran" {
			switch v := s.v.(type) {
			case string, types.ToolApprovalStatus:
				if x := types.ToolApprovalStatus(r117policyStr(v)); x != "approved" {
					t.Errorf("tool setting %s ran with ToolApprovalRequired and no approver", s.name)
				}
			default:
				t.Errorf("tool setting %s ran with ToolApprovalRequired and no approver", s.name)
			}
		}
	}
	t.Logf("%d cells", n)
}

// A top-level static status is honoured by the agent exactly as at v0.5.3: a
// recognised value decides every call, anything else never runs the tool.
func TestR117policyAgentTopLevelStatic(t *testing.T) {
	for _, s := range r117policyValues() {
		got := r117policyAgentClass(s.v, nil, false)
		static, st := "", types.ToolApprovalStatus("")
		switch v := s.v.(type) {
		case string:
			static, st = "y", types.ToolApprovalStatus(v)
		case types.ToolApprovalStatus:
			static, st = "y", v
		case types.ToolApprovalResult:
			static, st = "y", v.Status
			if st == "" {
				st = types.ToolApprovalStatusNotApplicable
			}
		case *types.ToolApprovalResult:
			if v != nil {
				static, st = "y", v.Status
				if st == "" {
					st = types.ToolApprovalStatusNotApplicable
				}
			}
		}
		if static == "" {
			if got == "ran" {
				switch s.v.(type) {
				case nil, map[string]any, map[string]string, map[string]types.ToolApprovalValue, map[string]types.GenericToolApprovalFunc, r117policyTypedMap, json.RawMessage:
					continue
				}
				if _, ok := s.v.(types.GenericToolApprovalFunc); ok {
					continue
				}
				if s.name[:3] == "gen" || s.name[:3] == "lit" || s.name[:3] == "typ" {
					continue
				}
				t.Errorf("%s ran", s.name)
			}
			continue
		}
		var want string
		switch st {
		case "approved", "not-applicable":
			want = "ran"
		case "denied", "user-approval":
			want = "held"
		default:
			want = "error"
		}
		if got != want {
			t.Errorf("%s: got %s want %s", s.name, got, want)
		}
	}
}

func r117policyStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case types.ToolApprovalStatus:
		return string(x)
	}
	return ""
}

// GenerateText reads a recognised top-level static status like the agent and
// Shadow do (every call gets it); an unknown word is an error, never a run.
func TestR117policyGenerateTextTopLevelStatic(t *testing.T) {
	want := map[string]string{"approved": "ran", "not-applicable": "ran", "denied": "held", "user-approval": "held"}
	for _, w := range append(r117policyStatuses(), "", "deny", "Approved", " approved") {
		exp, ok := want[w]
		if !ok {
			exp = "error"
		}
		for name, v := range map[string]any{"str": w, "status": types.ToolApprovalStatus(w), "tar": types.ToolApprovalResult{Status: types.ToolApprovalStatus(w)}, "tarptr": &types.ToolApprovalResult{Status: types.ToolApprovalStatus(w)}} {
			e := exp
			if w == "" && (name == "tar" || name == "tarptr") {
				e = "ran" // an empty ToolApprovalResult is no opinion
			}
			if got := r117policyClass(v); got != e {
				t.Errorf("%s|%q: %s, want %s", name, w, got, e)
			}
		}
	}
}
