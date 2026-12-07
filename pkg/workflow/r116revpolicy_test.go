package workflow

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/aibridge"
	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r116revpolicy generated cross product: every Go spelling of a call-level
// tool approval configuration x every entry point that evaluates one.
//
// Contract (outcome of the tool call "t", tool without a setting of its own):
//   - a spelling pkg/ai documents (r116revpolicyAIAccepts) is called and its
//     status honoured by pkg/ai and by the workflow wrapper; a panic in the
//     caller's function is "denied";
//   - policy.Shadow(Enforce) honours the same spellings plus string-keyed maps
//     of any value type and decision objects; every other value, and every
//     unknown status, is "denied" with a reason, never "not-applicable";
//   - Shadow(Audit) is "approved" for every spelling, never blocks;
//   - WrapMCPTools(...).ToolApproval evaluated by pkg/ai equals Shadow(Enforce)
//     except that "not-applicable" and "no opinion" become the fallback
//     (user-approval).
// "err" (pkg/ai refuses the call) counts as a block, like "denied" and
// "user-approval"; only "approved" and "not-applicable" let the tool run.

type r116rpOutcome string

const (
	r116rpApproved r116rpOutcome = "approved"
	r116rpNA       r116rpOutcome = "not-applicable"
	r116rpUser     r116rpOutcome = "user-approval"
	r116rpDenied   r116rpOutcome = "denied"
	r116rpErr      r116rpOutcome = "err"
)

type r116rpGen func(opts types.ToolApprovalOptions) types.ToolApprovalResult
type r116rpMyGeneric func(opts types.ToolApprovalOptions) types.ToolApprovalResult
type r116rpMyStatus string
type r116rpMyKey string

type r116rpRecv struct{ s types.ToolApprovalStatus }

func (r *r116rpRecv) Method(types.ToolApprovalOptions) types.ToolApprovalResult {
	return types.ToolApprovalResult{Status: r.s}
}
func (r *r116rpRecv) WrongSig(*r116rpRecv, types.ToolApprovalOptions) types.ToolApprovalResult {
	return types.ToolApprovalResult{Status: r.s}
}

type r116rpSpelling struct {
	name string
	cfg  any
	// intent is what the caller meant; "" = a value no package understands.
	intent r116rpOutcome
	// ai: pkg/ai documents this spelling (the workflow wrapper must agree).
	ai bool
	// policy: policy.Shadow / WrapMCPTools understand this spelling.
	policy bool
}

func r116rpStatuses() []types.ToolApprovalStatus {
	return []types.ToolApprovalStatus{
		types.ToolApprovalStatusApproved, types.ToolApprovalStatusDenied,
		types.ToolApprovalStatusUserApproval, types.ToolApprovalStatusNotApplicable, "bogus",
	}
}

func r116rpIntent(s types.ToolApprovalStatus) r116rpOutcome {
	switch s {
	case "bogus":
		return r116rpDenied // unknown status: pkg/ai errors, policy denies
	}
	return r116rpOutcome(s)
}

type r116rpEntry struct {
	name   string
	v      any
	ai     bool // pkg/ai accepts as a per-tool entry
	policy bool // Shadow accepts as a per-tool entry
}

func r116rpEntries(s types.ToolApprovalStatus) []r116rpEntry {
	res := types.ToolApprovalResult{Status: s}
	gen := func(types.ToolApprovalOptions) types.ToolApprovalResult { return res }
	single := func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult { return res }
	legacy := func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult {
		return res
	}
	return []r116rpEntry{
		{"status-const", s, true, true},
		{"string", string(s), true, true},
		{"myStatus", r116rpMyStatus(s), false, false},
		{"result", res, true, true},
		{"result-ptr", &res, true, true},
		{"decision", policy.PolicyDecision{Type: s}, false, true},
		{"decision-ptr", &policy.PolicyDecision{Type: s}, false, true},
		{"obj-any", map[string]any{"type": string(s)}, false, true},
		{"obj-string", map[string]string{"type": string(s)}, false, true},
		{"obj-typed", map[string]any{"type": s}, false, true},
		{"obj-int", map[string]any{"type": 5}, false, true},
		{"obj-slice", map[string]any{"type": []string{string(s)}}, false, true},
		{"gen-literal", gen, true, true},
		{"gen-named", types.GenericToolApprovalFunc(gen), true, true},
		{"single-literal", single, true, true},
		{"single-named", types.SingleToolApprovalFunc(single), true, true},
		{"legacy-literal", legacy, true, true},
		{"legacy-named", types.ToolApprovalFunc(legacy), true, true}, //nolint:staticcheck // testing deprecated ToolApprovalFunc compatibility
		{"user-named-func", r116rpMyGeneric(gen), false, false},
		{"gen-ptr", func() any { g := types.GenericToolApprovalFunc(gen); return &g }(), false, false},
		{"method-value", (&r116rpRecv{s}).Method, true, true},
		{"wrong-sig", func() types.ToolApprovalResult { return res }, false, false},
		{"wrong-result", func(types.ToolApprovalOptions) string { return string(s) }, false, false},
		{"bool-true", true, false, false},
		{"bool-false", false, false, false},
		{"int", 1, false, false},
		{"struct", struct{ Type string }{string(s)}, false, false},
		{"nested-map", map[string]any{"t": string(s)}, false, true}, // a decision object with members but no "type" is unreadable: denied (verify-revpolicy)
		{"panic-gen", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("boom") }), true, true},
		{"typed-nil-gen", types.GenericToolApprovalFunc(nil), true, true},
		{"typed-nil-single", types.SingleToolApprovalFunc(nil), true, true},
		{"typed-nil-literal", (func(types.ToolApprovalOptions) types.ToolApprovalResult)(nil), true, true},
		{"nil", nil, true, true},
		{"result-ptr-nil", (*types.ToolApprovalResult)(nil), true, true},
	}
}

func r116rpEntryIntent(name string, s types.ToolApprovalStatus) (r116rpOutcome, bool) {
	switch name {
	case "panic-gen", "typed-nil-gen", "typed-nil-single", "typed-nil-literal":
		return r116rpDenied, true
	case "nil", "result-ptr-nil":
		return r116rpNA, true
	case "obj-int", "obj-slice", "nested-map":
		return r116rpDenied, true
	case "myStatus", "user-named-func", "gen-ptr", "wrong-sig", "wrong-result", "bool-true", "bool-false", "int", "struct":
		return r116rpDenied, true // unsupported: block
	}
	return r116rpIntent(s), true
}

func r116rpSpellings() []r116rpSpelling {
	var out []r116rpSpelling
	add := func(name string, cfg any, intent r116rpOutcome, ai, pol bool) {
		out = append(out, r116rpSpelling{name, cfg, intent, ai, pol})
	}
	// top-level, non-map spellings
	add("nil", nil, r116rpNA, true, true)
	add("string-denied", "denied", r116rpDenied, false, false)
	add("status-denied", types.ToolApprovalStatusDenied, r116rpDenied, false, false)
	add("bool-false", false, r116rpDenied, false, false)
	add("bool-true", true, r116rpDenied, false, false)
	add("result-denied", types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}, r116rpDenied, false, false)
	add("typed-nil-map-any", map[string]interface{}(nil), r116rpNA, true, true)
	add("typed-nil-map-value", map[string]types.ToolApprovalValue(nil), r116rpNA, true, true)
	add("empty-map-any", map[string]interface{}{}, r116rpNA, true, true)
	add("typed-nil-gen", types.GenericToolApprovalFunc(nil), r116rpDenied, true, true)
	add("typed-nil-legacy", types.ToolApprovalFunc(nil), r116rpDenied, true, true) //nolint:staticcheck // testing deprecated ToolApprovalFunc compatibility
	add("typed-nil-literal", (func(types.ToolApprovalOptions) types.ToolApprovalResult)(nil), r116rpDenied, true, true)
	add("absent-entry", map[string]interface{}{"other": "denied"}, r116rpNA, true, true)
	add("absent-entry-typed", map[string]types.GenericToolApprovalFunc{"other": func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: "denied"}
	}}, r116rpNA, false, true)
	add("nil-typed-func-map", map[string]types.GenericToolApprovalFunc(nil), r116rpNA, false, true)
	add("nil-typed-status-map", map[string]types.ToolApprovalStatus(nil), r116rpNA, false, true)
	add("nil-nonstring-map", map[int]string(nil), r116rpDenied, false, false)
	add("nonstring-map", map[int]string{1: "denied"}, r116rpDenied, false, false)
	add("pointer-to-map", &map[string]interface{}{"t": "denied"}, r116rpDenied, false, false)
	add("struct", struct{ T string }{"denied"}, r116rpDenied, false, false)
	add("slice", []string{"denied"}, r116rpDenied, false, false)
	add("channel", make(chan int), r116rpDenied, false, false)
	add("int", 7, r116rpDenied, false, false)
	for _, s := range r116rpStatuses() {
		res := types.ToolApprovalResult{Status: s}
		gen := func(types.ToolApprovalOptions) types.ToolApprovalResult { return res }
		legacy := func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult {
			return res
		}
		in := r116rpIntent(s)
		p := "/" + string(s)
		add("gen-literal"+p, gen, in, true, true)
		add("gen-named"+p, types.GenericToolApprovalFunc(gen), in, true, true)
		add("gen-type-r116rpGen"+p, r116rpGen(gen), r116rpDenied, false, false)
		add("user-named-func"+p, r116rpMyGeneric(gen), r116rpDenied, false, false)
		add("legacy-literal"+p, legacy, in, true, true)
		add("legacy-named"+p, types.ToolApprovalFunc(legacy), in, true, true) //nolint:staticcheck // testing deprecated ToolApprovalFunc compatibility
		add("method-value"+p, (&r116rpRecv{s}).Method, in, true, true)
		add("method-expr"+p, (*r116rpRecv).WrongSig, r116rpDenied, false, false)
		add("closure-single"+p, func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult { return res }, r116rpDenied, false, false)
		add("panic"+p, types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("boom") }), r116rpDenied, true, true)
		for _, e := range r116rpEntries(s) {
			ei, _ := r116rpEntryIntent(e.name, s)
			// map entry shapes
			add("map-any/"+e.name+p, map[string]interface{}{"t": e.v}, ei, e.ai, e.policy)
			add("map-value/"+e.name+p, map[string]types.ToolApprovalValue{"t": e.v}, ei, e.ai, e.policy)
			add("map-mykey/"+e.name+p, map[r116rpMyKey]interface{}{"t": e.v}, ei, false, e.policy)
			add("map-nonstring/"+e.name+p, map[int]interface{}{1: e.v}, r116rpDenied, false, false)
		}
		// homogeneous typed maps
		add("map-gen/"+p, map[string]types.GenericToolApprovalFunc{"t": gen}, in, false, true)
		add("map-gen-literal/"+p, map[string]func(types.ToolApprovalOptions) types.ToolApprovalResult{"t": gen}, in, false, true)
		add("map-status/"+p, map[string]types.ToolApprovalStatus{"t": s}, in, false, true)
		add("map-string/"+p, map[string]string{"t": string(s)}, in, false, true)
		add("map-mystatus/"+p, map[string]r116rpMyStatus{"t": r116rpMyStatus(s)}, r116rpDenied, false, true)
		add("map-bool/"+p, map[string]bool{"t": true}, r116rpDenied, false, true)
		add("map-result/"+p, map[string]types.ToolApprovalResult{"t": res}, in, false, true)
		add("map-mykey-status/"+p, map[r116rpMyKey]types.ToolApprovalStatus{"t": s}, in, false, true)
		add("map-nested/"+p, map[string]interface{}{"t": map[string]interface{}{"t": string(s)}}, r116rpDenied, false, true) // object without "type": unreadable, denied
	}
	return out
}

func r116rpOutcomeOf(res types.ToolApprovalResult, err error) r116rpOutcome {
	if err != nil {
		return r116rpErr
	}
	return r116rpOutcome(res.Status)
}

func r116rpBlocks(o r116rpOutcome) bool {
	return o == r116rpDenied || o == r116rpUser || o == r116rpErr
}

func r116rpCall() (types.ToolCall, []types.Tool) {
	return types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}},
		[]types.Tool{{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, nil
		}}}
}

func r116rpEval(cfg any) (res types.ToolApprovalResult, err error) {
	call, tools := r116rpCall()
	return aibridge.ResolveToolApproval(context.Background(), call, tools, nil, nil, nil, cfg)
}

func r116rpSafe(f func() r116rpOutcome) (o r116rpOutcome) {
	defer func() {
		if r := recover(); r != nil {
			o = r116rpOutcome(fmt.Sprintf("PANIC(%v)", r))
		}
	}()
	return f()
}

func TestR116revpolicyApprovalSpellingsCrossProduct(t *testing.T) {
	_ = ai.ToolApprovalStatusApproved // pkg/ai registers aibridge.ResolveToolApproval
	call, tools := r116rpCall()
	opts := types.ToolApprovalOptions{ToolCall: call, Tools: tools}
	var problems []string
	table := map[string]int{}
	spellings := r116rpSpellings()
	for _, sp := range spellings {
		sp := sp
		bad := func(entry string, got r116rpOutcome, want string) {
			problems = append(problems, fmt.Sprintf("%-48s %-20s got %-14s want %s", sp.name, entry, got, want))
		}
		// pkg/ai
		aiOut := r116rpSafe(func() r116rpOutcome { return r116rpOutcomeOf(r116rpEval(sp.cfg)) })
		// workflow wrapper
		wfOut := r116rpSafe(func() r116rpOutcome { return r116rpOutcomeOf(r116rpEval(workflowToolApproval(sp.cfg))) })
		// policy
		shEnf := r116rpSafe(func() r116rpOutcome {
			return r116rpOutcome(policy.Shadow(sp.cfg, policy.ShadowOptions{Enforce: true})(opts).Status)
		})
		shAud := r116rpSafe(func() r116rpOutcome {
			return r116rpOutcome(policy.Shadow(sp.cfg)(opts).Status)
		})
		wrap := r116rpSafe(func() r116rpOutcome {
			w := policy.WrapMCPTools(map[string]types.Tool{"t": tools[0]}, sp.cfg)
			return r116rpOutcomeOf(r116rpEval(w.ToolApproval))
		})
		wrapAudit := r116rpSafe(func() r116rpOutcome {
			w := policy.WrapMCPTools(map[string]types.Tool{"t": tools[0]}, policy.Shadow(sp.cfg))
			return r116rpOutcomeOf(r116rpEval(w.ToolApproval))
		})
		table[fmt.Sprintf("ai=%s wf=%s enf=%s aud=%s wrap=%s", aiOut, wfOut, shEnf, shAud, wrap)]++

		// R1 safety: nothing meant to gate runs.
		if r116rpBlocks(sp.intent) {
			for _, e := range []struct {
				n string
				o r116rpOutcome
			}{{"ai", aiOut}, {"workflow", wfOut}, {"shadow-enforce", shEnf}, {"wrap", wrap}} {
				if !r116rpBlocks(e.o) {
					bad(e.n, e.o, "blocking ("+string(sp.intent)+")")
				}
			}
		}
		// pkg/ai
		switch {
		case sp.ai:
			if aiOut != sp.intent && (sp.intent != r116rpDenied || aiOut != r116rpErr) {
				bad("ai", aiOut, string(sp.intent))
			}
		default:
			if aiOut != r116rpErr && aiOut != r116rpDenied {
				bad("ai", aiOut, "err/denied (not documented)")
			}
		}
		// workflow == ai
		if wfOut != aiOut {
			bad("workflow", wfOut, "same as ai "+string(aiOut))
		}
		// shadow enforce
		if sp.policy {
			if shEnf != sp.intent {
				bad("shadow-enforce", shEnf, string(sp.intent))
			}
		} else if shEnf != r116rpDenied {
			bad("shadow-enforce", shEnf, "denied (unsupported)")
		}
		// audit never blocks
		if shAud != r116rpApproved {
			bad("shadow-audit", shAud, "approved")
		}
		if wrapAudit != r116rpApproved && wrapAudit != r116rpUser {
			// WrapMCPTools(Shadow audit): approved decision stays approved.
			bad("wrap(shadow-audit)", wrapAudit, "approved")
		}
		// wrap: NA -> user-approval fallback, otherwise as enforce
		wantWrap := shEnf
		if wantWrap == r116rpNA {
			wantWrap = r116rpUser
		}
		if o, ok := r116rpWrapOverride(sp); ok {
			wantWrap = o
		}
		if wrap != wantWrap && (wantWrap != r116rpDenied || wrap != r116rpErr) {
			bad("wrap", wrap, string(wantWrap))
		}
	}
	var keys []string
	for k, n := range table {
		keys = append(keys, fmt.Sprintf("%5d  %s", n, k))
	}
	sort.Strings(keys)
	t.Logf("%d spellings; outcome combinations:\n%s", len(spellings), strings.Join(keys, "\n"))
	if len(problems) > 0 {
		sort.Strings(problems)
		t.Fatalf("%d mismatches:\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

// r116rpWrapOverride documents the two deliberate differences of
// WrapMCPTools from Shadow(Enforce):
//   - a static "no opinion" entry of a per-tool map (status, string, result)
//     is kept as written (TS wrapMcpTools: "Static status the user explicitly
//     configured: keep it as-is"; only functions are forced through the
//     fallback). A typed nil result pointer is not one: pkg/ai reads it as
//     "not configured", so WrapMCPTools gives it the fallback like an absent
//     entry (round 117 policy P1, unconfiguredApprovalEntry); it has no
//     override here;
//   - a decision object / PolicyDecision entry stays in the per-tool map and
//     pkg/ai refuses it (error = blocked), where Shadow reads it.
func r116rpWrapOverride(sp r116rpSpelling) (r116rpOutcome, bool) {
	n := sp.name
	isMap := strings.HasPrefix(n, "map-") && !strings.HasPrefix(n, "map-nonstring") && !strings.HasPrefix(n, "map-bool") && !strings.HasPrefix(n, "map-mystatus")
	if !isMap {
		return "", false
	}
	if strings.HasSuffix(n, "/not-applicable") && !strings.Contains(n, "/result-ptr-nil/") {
		for _, p := range []string{"map-any/status-const", "map-any/string", "map-any/result", "map-value/status-const", "map-value/string", "map-value/result",
			"map-mykey/status-const", "map-mykey/string", "map-mykey/result", "map-status/", "map-string/", "map-result/", "map-mykey-status/"} {
			if strings.HasPrefix(n, p) {
				return r116rpNA, true
			}
		}
	}
	for _, p := range []string{"/decision", "/obj-", "/nested-map"} {
		if strings.Contains(n, p) || strings.HasPrefix(n, "map-nested/") {
			return r116rpErr, true
		}
	}
	if strings.HasPrefix(n, "map-nested/") {
		return r116rpErr, true
	}
	return "", false
}
