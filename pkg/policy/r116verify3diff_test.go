package policy

// Differential probe: the same file runs on the v0.5.3 export and on the tip
// (public API of v0.5.3 only). With R116V3_OUT set it writes one row per
// (entry, value, fallback): the decision a tool call "t" gets. The test
// TestR116verify3Differential compares the two row files.

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r116v3Str string

func r116v3Values() [][2]any {
	reason := "why"
	var nilRes *types.ToolApprovalResult
	var nilDec *PolicyDecision
	res := func(s types.ToolApprovalStatus) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: s, Reason: &reason}
	}
	vals := [][2]any{
		{"nil", nil},
		{"str-approved", "approved"}, {"str-denied", "denied"}, {"str-user", "user-approval"}, {"str-na", "not-applicable"},
		{"str-empty", ""}, {"str-bogus", "deny"}, {"str-case", "Approved"},
		{"st-approved", types.ToolApprovalStatusApproved}, {"st-denied", types.ToolApprovalStatusDenied},
		{"st-user", types.ToolApprovalStatusUserApproval}, {"st-na", types.ToolApprovalStatusNotApplicable},
		{"named-denied", r116v3Str("denied")},
		{"res-approved", res("approved")}, {"res-denied", res("denied")}, {"res-user", res("user-approval")},
		{"res-na", res("not-applicable")}, {"res-empty", types.ToolApprovalResult{}}, {"res-bogus", res("nope")},
		{"resptr-approved", &types.ToolApprovalResult{Status: "approved"}}, {"resptr-denied", &types.ToolApprovalResult{Status: "denied"}},
		{"resptr-nil", nilRes},
		{"pd-approved", PolicyDecision{Type: "approved"}}, {"pd-denied", PolicyDecision{Type: "denied", Reason: "r"}},
		{"pd-user", PolicyDecision{Type: "user-approval"}}, {"pd-na", PolicyDecision{Type: "not-applicable"}},
		{"pd-empty", PolicyDecision{}}, {"pd-bogus", PolicyDecision{Type: "deny"}},
		{"pdptr-approved", &PolicyDecision{Type: "approved"}}, {"pdptr-denied", &PolicyDecision{Type: "denied"}},
		{"pdptr-user", &PolicyDecision{Type: "user-approval"}}, {"pdptr-nil", nilDec},
		{"obj-approved", map[string]any{"type": "approved"}}, {"obj-denied", map[string]any{"type": "denied", "reason": "x"}},
		{"obj-user", map[string]any{"type": "user-approval"}}, {"obj-na", map[string]any{"type": "not-applicable"}},
		{"obj-empty", map[string]any{}}, {"obj-bogus", map[string]any{"type": "deny"}},
		{"obj-typed-denied", map[string]any{"type": types.ToolApprovalStatusDenied}},
		{"obj-ss-denied", map[string]string{"type": "denied"}}, {"obj-ss-approved", map[string]string{"type": "approved"}},
		{"obj-int", map[string]any{"type": 1}},
		{"fn-approved", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "approved"}
		})},
		{"fn-denied", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "denied"}
		})},
		{"fn-user", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "user-approval"}
		})},
		{"fn-zero", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{}
		})},
		{"fn-na", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "not-applicable"}
		})},
		{"fn-panic", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("x") })},
		{"fn-nil", types.GenericToolApprovalFunc(nil)},
		{"lit-denied", func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "denied"}
		}},
		{"lit-approved", func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "approved"}
		}},
		{"legacy-denied", types.ToolApprovalFunc(func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // testing deprecated ToolApprovalFunc compatibility
			return types.ToolApprovalResult{Status: "denied"}
		})},
		{"legacy-approved", types.ToolApprovalFunc(func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // testing deprecated ToolApprovalFunc compatibility
			return types.ToolApprovalResult{Status: "approved"}
		})},
		{"single-denied", types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "denied"}
		})},
		{"single-user", types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "user-approval"}
		})},
		{"single-zero", types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{}
		})},
		{"int", 1}, {"bool", true}, {"slice", []string{"denied"}},
		{"map-str-fn", map[string]types.GenericToolApprovalFunc{"t": func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "denied"}
		}}},
	}
	return vals
}

// r116v3Resolve turns what WrapMCPTools returns into the decision tool "t" gets.
func r116v3Resolve(cfg any, args types.ToolApprovalOptions) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "PANIC"
		}
	}()
	var val any
	switch v := cfg.(type) {
	case types.GenericToolApprovalFunc:
		return string(v(args).Status)
	case map[string]interface{}:
		val = v[args.ToolCall.ToolName]
	case map[string]types.ToolApprovalValue:
		val = v[args.ToolCall.ToolName]
	default:
		return fmt.Sprintf("ERR(%T)", cfg)
	}
	switch v := val.(type) {
	case nil:
		return "unset"
	case string:
		return v
	case types.ToolApprovalStatus:
		return string(v)
	case types.ToolApprovalResult:
		return string(v.Status)
	case types.GenericToolApprovalFunc:
		return string(v(args).Status)
	case types.SingleToolApprovalFunc:
		return string(v(args.ToolCall.Arguments, types.SingleToolApprovalOptions{}).Status)
	case types.ToolApprovalFunc: //nolint:staticcheck // testing deprecated ToolApprovalFunc compatibility
		return string(v(args.ToolCall, nil, nil, nil, nil).Status)
	}
	return fmt.Sprintf("ERR(%T)", val)
}

func r116v3Rows() []string {
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": 1}}}
	tools := map[string]types.Tool{"t": {Name: "t"}}
	var rows []string
	add := func(entry, name, out string) { rows = append(rows, entry+"|"+name+"|"+out) }
	shadow := func(approval types.ToolApprovalConfig) (out string) {
		defer func() {
			if r := recover(); r != nil {
				out = "PANIC"
			}
		}()
		return string(Shadow(approval, ShadowOptions{Enforce: true})(args).Status)
	}
	for _, kv := range r116v3Values() {
		name, v := kv[0].(string), kv[1]
		add("shadow-top", name, shadow(v))
		add("shadow-perany", name, shadow(map[string]any{"t": v}))
		add("shadow-pertv", name, shadow(map[string]types.ToolApprovalValue{"t": v}))
		add("shadow-shadow", name, shadow(Shadow(v, ShadowOptions{Enforce: true})))
		for _, fb := range []types.ToolApprovalStatus{"", "approved", "denied", "not-applicable"} {
			wrap := func(a types.ToolApprovalConfig) (out string) {
				defer func() {
					if r := recover(); r != nil {
						out = "PANIC"
					}
				}()
				return r116v3Resolve(WrapMCPTools(tools, a, fb).ToolApproval, args)
			}
			add("wrap-top/"+string(fb), name, wrap(v))
			add("wrap-perany/"+string(fb), name, wrap(map[string]any{"t": v}))
			add("wrap-pertv/"+string(fb), name, wrap(map[string]types.ToolApprovalValue{"t": v}))
		}
	}
	// OPAPolicy over canned answers (v0.5.3 public API).
	answers := [][2]any{
		{"nil", nil}, {"allow-true", map[string]any{"allow": true}}, {"allow-false", map[string]any{"allow": false}},
		{"dec-allow", map[string]any{"decision": "allow"}}, {"dec-deny", map[string]any{"decision": "deny"}},
		{"dec-ra", map[string]any{"decision": "requires-approval"}}, {"dec-na", map[string]any{"decision": "not-applicable"}},
		{"dec-bogus", map[string]any{"decision": "bogus"}}, {"dec-bogus-allow", map[string]any{"decision": "bogus", "allow": true}},
		{"dec-allow-allowfalse", map[string]any{"decision": "allow", "allow": false}},
		{"dec-deny-allowtrue", map[string]any{"decision": "deny", "allow": true}},
		{"dec-int", map[string]any{"decision": 1}}, {"dec-null-allow", map[string]any{"decision": nil, "allow": true}},
		{"dec-Allow", map[string]any{"decision": "Allow"}}, {"dec-allowed", map[string]any{"decision": "allowed"}},
		{"empty", map[string]any{}}, {"string", "allow"}, {"bool", true}, {"list", []any{"allow"}},
		{"ss-allow", map[string]string{"decision": "allow"}}, {"sb-true", map[string]bool{"allow": true}},
		{"other", map[string]any{"x": 1}}, {"allow-str", map[string]any{"allow": "true"}},
		{"float", 1.0},
	}
	for _, kv := range answers {
		name, ans := kv[0].(string), kv[1]
		client := r116v3Client{ans: ans}
		approval := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
		add("opa", name, func() (out string) {
			defer func() {
				if r := recover(); r != nil {
					out = "PANIC"
				}
			}()
			return string(approval(args).Status)
		}())
		add("shadow-opa", name, shadow(OPAPolicy(client, OPAPolicyOptions{Path: "p"})))
		for _, fb := range []types.ToolApprovalStatus{"", "approved", "denied"} {
			add("wrap-opa/"+string(fb), name, r116v3Resolve(WrapMCPTools(tools, OPAPolicy(client, OPAPolicyOptions{Path: "p"}), fb).ToolApproval, args))
		}
	}
	errClient := r116v3Client{err: fmt.Errorf("boom")}
	add("opa", "client-error", string(OPAPolicy(errClient, OPAPolicyOptions{Path: "p"})(args).Status))
	return rows
}

type r116v3Client struct {
	ans any
	err error
}

func (c r116v3Client) Evaluate(ctx context.Context, path string, input any) (any, error) {
	return c.ans, c.err
}

func TestR116verify3ProbeWrite(t *testing.T) {
	out := os.Getenv("R116V3_OUT")
	if out == "" {
		t.Skip("probe output not requested")
	}
	rows := r116v3Rows()
	if err := os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func r116v3Rank(s string) int {
	switch s {
	case "approved", "not-applicable", "", "unset":
		return 0
	case "user-approval":
		return 1
	}
	return 2 // denied, ERR, PANIC
}

// TestR116verify3Differential compares the tip against rows generated on the
// v0.5.3 export (R116V3_BASE = rows file). Every row must be equal or stricter.
// The stricter rows are written to R116V3_STRICTER for the migration check.
func TestR116verify3Differential(t *testing.T) {
	basePath := os.Getenv("R116V3_BASE")
	if basePath == "" {
		t.Skip("no v0.5.3 rows")
	}
	data, err := os.ReadFile(basePath)
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		i := strings.LastIndex(line, "|")
		base[line[:i]] = line[i+1:]
	}
	var stricter, looser []string
	for _, row := range r116v3Rows() {
		i := strings.LastIndex(row, "|")
		key, got := row[:i], row[i+1:]
		want, ok := base[key]
		if !ok {
			t.Fatalf("no base row for %s", key)
		}
		switch {
		case r116v3Rank(got) < r116v3Rank(want):
			if r116v3LooserOK(key) {
				continue
			}
			looser = append(looser, fmt.Sprintf("%s: v0.5.3=%s tip=%s", key, want, got))
		case r116v3Rank(got) > r116v3Rank(want):
			stricter = append(stricter, fmt.Sprintf("%s: v0.5.3=%s tip=%s", key, want, got))
		}
	}
	sort.Strings(stricter)
	if p := os.Getenv("R116V3_STRICTER"); p != "" {
		_ = os.WriteFile(p, []byte(strings.Join(stricter, "\n")+"\n"), 0o644)
	}
	for _, l := range looser {
		t.Errorf("LOOSER than v0.5.3: %s", l)
	}
	t.Logf("%d rows, %d stricter, %d looser", len(base), len(stricter), len(looser))
}

// r116v3LooserOK lists the rows where the tip is deliberately looser than
// v0.5.3 because v0.5.3 ignored what the caller wrote:
//   - WrapMCPTools with a top-level static value (ruling b): v0.5.3 gave every
//     tool the fallback; the tip honours the recognised spelling.
//   - an unnamed function literal: v0.5.3 never called it (the literal matched no
//     case), the tip calls it, so its answer applies.
//   - a per-tool typed nil *ToolApprovalResult under WrapMCPTools (round 117):
//     v0.5.3 passed it on and pkg/ai failed the call (error), then pkg/ai read it
//     as "not configured" and ran the tool unwrapped; the tip gives it the
//     fallback like a nil entry (TS `configured == null`), never a run the
//     caller did not configure.
func r116v3LooserOK(key string) bool {
	parts := strings.SplitN(key, "|", 2)
	entry, name := parts[0], parts[1]
	if (strings.HasPrefix(entry, "wrap-perany/") || strings.HasPrefix(entry, "wrap-pertv/")) && name == "resptr-nil" {
		return true
	}
	if strings.HasPrefix(entry, "wrap-top/") {
		for _, p := range []string{"st-", "res-", "resptr-", "pd-", "pdptr-", "str-"} {
			if strings.HasPrefix(name, p) {
				return true
			}
		}
	}
	return strings.HasPrefix(name, "lit-")
}
