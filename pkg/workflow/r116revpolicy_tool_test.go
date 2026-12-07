package workflow

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/aibridge"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Tool-level setting (Tool.ToolApproval / Tool.NeedsApproval) x {pkg/ai,
// workflow tool wrapper, workflow resume (declares + re-validation)}.
// A setting pkg/ai refuses (err) or denies must never let a replayed approval
// run the tool; a setting that asks (user-approval) lets the already approved
// replay run.

type r116rpNeedsFn func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool

type r116rpToolSpelling struct {
	name string
	v    any
	// ai: expected outcome of pkg/ai resolve (r116rpErr for a refused value)
	ai r116rpOutcome
}

func r116rpToolSpellings() []r116rpToolSpelling {
	var out []r116rpToolSpelling
	add := func(n string, v any, o r116rpOutcome) { out = append(out, r116rpToolSpelling{n, v, o}) }
	add("nil", nil, r116rpNA)
	add("bool-true", true, r116rpUser)
	add("bool-false", false, r116rpNA)
	add("int", 1, r116rpErr)
	add("struct", struct{}{}, r116rpErr)
	add("result", types.ToolApprovalResult{Status: "denied"}, r116rpErr)
	add("result-ptr", &types.ToolApprovalResult{Status: "denied"}, r116rpErr)
	add("map", map[string]any{"type": "denied"}, r116rpErr)
	add("generic-func", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: "denied"}
	}), r116rpErr)
	add("typed-nil-needs", types.ToolNeedsApprovalFunc(nil), r116rpDenied)
	add("typed-nil-legacy", types.NeedsApprovalFunc(nil), r116rpDenied) //nolint:staticcheck // testing deprecated NeedsApprovalFunc compatibility
	add("typed-nil-literal", (r116rpNeedsFn)(nil), r116rpErr)
	add("typed-nil-literal-unnamed", (func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool)(nil), r116rpDenied)
	add("typed-nil-legacy-unnamed", (func(context.Context, map[string]interface{}) bool)(nil), r116rpDenied)
	add("user-named-needs", r116rpNeedsFn(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { return false }), r116rpErr)
	add("wrong-sig", func() bool { return false }, r116rpErr)
	add("wrong-sig2", func(context.Context, map[string]interface{}) string { return "" }, r116rpErr)
	add("ptr-to-func", func() any {
		f := types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { return true })
		return &f
	}(), r116rpErr)
	for _, b := range []bool{true, false} {
		want := r116rpNA
		if b {
			want = r116rpUser
		}
		fn := func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { return b }
		leg := func(context.Context, map[string]interface{}) bool { return b }
		p := fmt.Sprintf("/%v", b)
		add("needs-literal"+p, fn, want)
		add("needs-named"+p, types.ToolNeedsApprovalFunc(fn), want)
		add("legacy-literal"+p, leg, want)
		add("legacy-named"+p, types.NeedsApprovalFunc(leg), want) //nolint:staticcheck // testing deprecated NeedsApprovalFunc compatibility
	}
	add("panic-named", types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { panic("x") }), r116rpDenied)
	add("panic-literal", func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { panic("x") }, r116rpDenied)
	for _, s := range r116rpStatuses() {
		w := r116rpOutcome(s)
		if s == "bogus" {
			w = r116rpErr
		}
		add("status/"+string(s), s, w)
		add("string/"+string(s), string(s), w)
		add("mystatus/"+string(s), r116rpMyStatus(s), r116rpErr)
	}
	return out
}

func r116rpRunOutcome(tool types.Tool) (resume r116rpOutcome) {
	// resume: mirrors runApproved (declares guard, then re-validation).
	call, _ := r116rpCall()
	tools := []types.Tool{tool}
	defer func() {
		if r := recover(); r != nil {
			resume = r116rpOutcome(fmt.Sprintf("PANIC(%v)", r))
		}
	}()
	if !workflowToolDeclaresApproval(&tools[0]) {
		res, err := aibridge.ResolveToolApproval(context.Background(), call, tools, nil, nil, nil, nil)
		if err != nil {
			return r116rpErr
		}
		if res.Status == types.ToolApprovalStatusNotApplicable {
			return "rejected"
		}
	}
	v, err := ai.ValidateApprovedToolApprovals(context.Background(), ai.ValidateApprovedToolApprovalsOptions{
		ApprovedToolApprovals: []ai.CollectedToolApproval{{ToolCall: call}},
		Tools:                 tools,
	})
	switch {
	case err != nil:
		return r116rpErr
	case len(v.InvalidToolApprovals) > 0, len(v.DeniedToolApprovals) > 0:
		return r116rpDenied
	}
	return "run"
}

func TestR116revpolicyToolSettingCrossProduct(t *testing.T) {
	var problems []string
	var rows []string
	for _, field := range []string{"ToolApproval", "NeedsApproval"} {
		for _, sp := range r116rpToolSpellings() {
			tool := types.Tool{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return nil, nil
			}}
			if field == "ToolApproval" {
				tool.ToolApproval = sp.v
			} else {
				tool.NeedsApproval = sp.v
			}
			call, _ := r116rpCall()
			get := func(tl types.Tool) r116rpOutcome {
				return r116rpSafe(func() r116rpOutcome {
					return r116rpOutcomeOf(aibridge.ResolveToolApproval(context.Background(), call, []types.Tool{tl}, nil, nil, nil, nil))
				})
			}
			aiOut := get(tool)
			wrapped := workflowToolWithCallbackMessages(tool, false)
			wfOut := get(wrapped)
			resume := r116rpRunOutcome(tool)
			resumeWrapped := r116rpRunOutcome(wrapped)
			rows = append(rows, fmt.Sprintf("%-14s %-30s ai=%-14s wf=%-14s resume=%-9s resumeWrapped=%s", field, sp.name, aiOut, wfOut, resume, resumeWrapped))
			bad := func(what string, got, want any) {
				problems = append(problems, fmt.Sprintf("%s %s: %s got %v want %v", field, sp.name, what, got, want))
			}
			if aiOut != sp.ai {
				bad("ai", aiOut, sp.ai)
			}
			if wfOut != aiOut {
				bad("workflow wrapper", wfOut, aiOut)
			}
			if resume != resumeWrapped {
				bad("resume wrapped", resumeWrapped, resume)
			}
			// resume safety: a setting that is refused, errors or denies must not run.
			if (sp.ai == r116rpErr || sp.ai == r116rpDenied) && resume == "run" {
				bad("resume", resume, "blocked")
			}
			if strings.HasPrefix(string(resume), "PANIC") {
				bad("resume", resume, "no panic")
			}
		}
	}
	sort.Strings(rows)
	t.Logf("\n%s", strings.Join(rows, "\n"))
	if len(problems) > 0 {
		t.Fatalf("%d mismatches:\n%s", len(problems), strings.Join(problems, "\n"))
	}
}
