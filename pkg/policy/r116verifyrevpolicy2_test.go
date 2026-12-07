package policy

import (
	"context"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116v2Args() types.ToolApprovalOptions {
	return types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c", ToolName: "t", Arguments: map[string]any{}}}
}

func r116v2Reason(r types.ToolApprovalResult) string {
	if r.Reason == nil {
		return ""
	}
	return *r.Reason
}

// An OPA answer with no result (undefined path), a null result, a result of
// another kind, or an object without decision / allow denies under enforce;
// only an explicit not-applicable is no opinion. Audit records and never blocks.
func TestR116verifyrevpolicyOPAUndefinedResultDenies(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       types.ToolApprovalStatus
	}{
		{"absent", `{}`, "denied"},
		{"null", `{"result":null}`, "denied"},
		{"number", `{"result":5}`, "denied"},
		{"string", `{"result":"allow"}`, "denied"},
		{"bool", `{"result":true}`, "denied"},
		{"list", `{"result":[]}`, "denied"},
		{"empty-object", `{"result":{}}`, "denied"},
		{"no-decision-no-allow", `{"result":{"foo":1}}`, "denied"},
		{"decision-number", `{"result":{"decision":5}}`, "denied"},
		{"decision-unknown-allow", `{"result":{"decision":"x","allow":true}}`, "denied"},
		{"allow-contradicts", `{"result":{"decision":"allow","allow":false}}`, "denied"},
		{"allow-string", `{"result":{"allow":"yes"}}`, "denied"},
		{"explicit-na", `{"result":{"decision":"not-applicable"}}`, "not-applicable"},
		{"allow", `{"result":{"decision":"allow"}}`, "approved"},
		{"null-decision-allow", `{"result":{"decision":null,"allow":true}}`, "approved"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(c.body)) }))
		client := HTTPPolicyClient(srv.URL)
		got := Shadow(OPAPolicy(client, OPAPolicyOptions{Path: "mistyped/path"}), ShadowOptions{Enforce: true})(r116v2Args())
		if got.Status != c.want {
			t.Errorf("%s enforce: %q, want %q", c.name, got.Status, c.want)
		}
		if c.name == "absent" && !strings.Contains(r116v2Reason(got), `no result for "mistyped/path"`) {
			t.Errorf("absent: reason %q", r116v2Reason(got))
		}
		if a := Shadow(OPAPolicy(client, OPAPolicyOptions{Path: "p"}))(r116v2Args()); a.Status != "approved" {
			t.Errorf("%s audit blocks: %q", c.name, a.Status)
		}
		srv.Close()
	}
}

type r116v2Hang struct{ release chan struct{} }

func (h r116v2Hang) Evaluate(context.Context, string, any) (any, error) {
	<-h.release // ignores its context
	return map[string]any{"decision": "allow"}, nil
}

// A policy server that never answers must not block an approval call forever:
// a timeout is a denial under enforce (audit approves and records it).
func TestR116verifyrevpolicyHungOPADenies(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	for name, client := range map[string]PolicyClient{"http": HTTPPolicyClient(srv.URL), "ignores-ctx": r116v2Hang{release}} {
		opts := OPAPolicyOptions{Path: "p", Timeout: 50 * time.Millisecond}
		got := Shadow(OPAPolicy(client, opts), ShadowOptions{Enforce: true})(r116v2Args())
		if got.Status != "denied" || !strings.Contains(r116v2Reason(got), "deadline") {
			t.Errorf("%s: %q %q, want denied by deadline", name, got.Status, r116v2Reason(got))
		}
		// no wall-clock bound: the ignoring client is released only at the end of
		// the test, so a call that returned at all returned at the deadline.
		if a := Shadow(OPAPolicy(client, opts))(r116v2Args()); a.Status != "approved" {
			t.Errorf("%s: audit blocks: %q", name, a.Status)
		}
		// the object form and WrapMCPTools too
		w := WrapMCPTools(map[string]types.Tool{"t": {Name: "t"}}, NewOPAPolicy(client, opts), types.ToolApprovalStatusApproved).ToolApproval.(types.GenericToolApprovalFunc)
		if got := w(r116v2Args()); got.Status != "denied" {
			t.Errorf("%s: wrap %q, want denied", name, got.Status)
		}
	}
	// capability middleware: tools are removed
	mw := OPACapabilityMiddleware(r116v2Hang{release}, CapabilityMiddlewareOptions{Path: "p", Timeout: 50 * time.Millisecond})
	params := &provider.GenerateOptions{Tools: []types.Tool{{Name: "t"}}}
	out, err := mw.TransformParams(context.Background(), "generate", params, nil)
	if err != nil || len(out.Tools) != 0 {
		t.Errorf("capability: tools %v err %v", out.Tools, err)
	}
	// a cancelled caller context
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, _ = mw.TransformParams(ctx, "generate", params, nil)
	if len(out.Tools) != 0 {
		t.Errorf("capability cancel: tools kept")
	}
}

// Whitelist property for per-tool decision objects: bounded-exhaustive over key
// sets (the real keys, case variants, near-misses) x value kinds, nested one
// level, seeded random beyond two keys.
func TestR116verifyrevpolicyDecisionObjectWhitelist(t *testing.T) {
	keys := []string{"type", "Type", "type ", "reason", "Reason", "status", "decision", "allow", ""}
	alpha := r116vAlphabet()
	var vnames []string
	for k := range alpha {
		if strings.HasPrefix(k, "obj-") || strings.HasPrefix(k, "strobj-") {
			continue
		}
		vnames = append(vnames, k)
	}
	sort.Strings(vnames)
	vals := []any{"approved", "denied", "user-approval", "not-applicable", "", "deny", "Denied", types.ToolApprovalStatus("denied"), types.ToolApprovalStatusApproved, nil}
	for i, n := range vnames {
		if i%4 == 0 || strings.HasPrefix(n, "string-") || strings.HasPrefix(n, "result") {
			vals = append(vals, alpha[n])
		}
	}
	vals = append(vals, map[string]any{"type": "denied"}, map[string]any{"type": "approved"}, []any{map[string]any{"type": "approved"}})
	statusOK := func(v any) (types.ToolApprovalStatus, bool) {
		switch s := v.(type) {
		case string:
			return types.ToolApprovalStatus(s), true
		case types.ToolApprovalStatus:
			return s, true
		}
		return "", false
	}
	check := func(obj map[string]any) {
		d := decisionFromApproval(obj)
		// independent reference: which objects may approve or say nothing
		readable := len(obj) == 0
		var wantStatus types.ToolApprovalStatus
		if !readable {
			readable = true
			for k := range obj {
				if k != "type" && k != "reason" {
					readable = false
				}
			}
			if r, ok := obj["reason"]; ok && r != nil {
				if _, isStr := r.(string); !isStr {
					readable = false
				}
			}
			tv, ok := obj["type"]
			if !ok {
				readable = false
			} else if tv != nil {
				s, isStatus := statusOK(tv)
				switch {
				case !isStatus:
					readable = false
				case s == "approved" || s == "denied" || s == "user-approval" || s == "not-applicable":
					wantStatus = s
				default:
					readable = false
				}
			}
		}
		if !readable {
			if d.Type != types.ToolApprovalStatusDenied {
				t.Fatalf("object %#v: %q, want denied", obj, d.Type)
			}
			return
		}
		want := wantStatus
		if want == "" {
			want = types.ToolApprovalStatusNotApplicable
		}
		if d.Type != want {
			t.Fatalf("object %#v: %q, want %q", obj, d.Type, want)
		}
	}
	// all key sets of size <= 2 x all values
	n := 0
	check(map[string]any{})
	for i, k1 := range keys {
		for _, v1 := range vals {
			check(map[string]any{k1: v1})
			n++
			for _, k2 := range keys[i+1:] {
				for _, v2 := range vals {
					check(map[string]any{k1: v1, k2: v2})
					n++
				}
			}
		}
	}
	rng := rand.New(rand.NewSource(116))
	for i := 0; i < 20000; i++ {
		obj := map[string]any{}
		for j := 0; j < 3+rng.Intn(2); j++ {
			obj[keys[rng.Intn(len(keys))]] = vals[rng.Intn(len(vals))]
		}
		check(obj)
		n++
	}
	// string maps
	for _, k := range keys {
		for _, v := range []string{"approved", "denied", "user-approval", "not-applicable", "", "deny", "Approved"} {
			d := decisionFromApproval(map[string]string{k: v})
			ok := k == "type" && (v == "approved" || v == "not-applicable" || v == "")
			if (d.Type == types.ToolApprovalStatusApproved || d.Type == types.ToolApprovalStatusNotApplicable) && !ok && k != "reason" {
				t.Fatalf("string map {%q:%q}: %q", k, v, d.Type)
			}
		}
	}
	t.Logf("%d objects", n)
}

// The OPA normalizer: approved only for the documented shapes.
func TestR116verifyrevpolicyNormalizeOPAWhitelist(t *testing.T) {
	keys := []string{"decision", "Decision", "allow", "Allow", "reason", "result", "x"}
	alpha := r116vAlphabet()
	vals := []any{"allow", "deny", "requires-approval", "not-applicable", "Allow", "", true, false, nil, 1, 1.5, []any{}, map[string]any{}}
	for _, n := range []string{"bytes", "struct", "ptr-string", "raw", "func0", "chan"} {
		vals = append(vals, alpha[n])
	}
	check := func(obj map[string]any) {
		d := NormalizeOPADecision(obj)
		dec, hasDec := obj["decision"]
		al, hasAl := obj["allow"].(bool)
		word, _ := dec.(string)
		wantApprove := false
		switch {
		case hasDec && dec != nil:
			wantApprove = word == "allow" && (!hasAl || al)
		case hasAl:
			wantApprove = al
		}
		wantNA := hasDec && word == "not-applicable"
		if (d.Type == types.ToolApprovalStatusApproved) != wantApprove {
			t.Fatalf("%#v: %q, wantApprove %v", obj, d.Type, wantApprove)
		}
		if (d.Type == types.ToolApprovalStatusNotApplicable) != wantNA {
			t.Fatalf("%#v: %q, wantNA %v", obj, d.Type, wantNA)
		}
	}
	for i, k1 := range keys {
		for _, v1 := range vals {
			check(map[string]any{k1: v1})
			for _, k2 := range keys[i+1:] {
				for _, v2 := range vals {
					check(map[string]any{k1: v1, k2: v2})
					for _, k3 := range keys {
						check(map[string]any{k1: v1, k2: v2, k3: "allow"})
					}
				}
			}
		}
	}
	for _, v := range []any{nil, "allow", 1, true, []any{}, struct{}{}, (*int)(nil), map[int]string{}} {
		if d := NormalizeOPADecision(v); d.Type != types.ToolApprovalStatusDenied {
			t.Errorf("%#v: %q", v, d.Type)
		}
	}
}

type r116vV053Row struct{ kind, status, enforce, audit string }

// v0.5.3 decisions (run on the git archive export) of a top-level static value
// handed to Shadow: kind, status word, enforce decision, audit decision.
var r116vV053Rows = []r116vV053Row{
	{"decision", "", "not-applicable", "approved"},
	{"decision", "approved", "approved", "approved"},
	{"decision", "denied", "denied", "approved"},
	{"decision", "deny", "deny", "approved"},
	{"decision", "not-applicable", "not-applicable", "approved"},
	{"decision", "user-approval", "user-approval", "approved"},
	{"named", "", "not-applicable", "approved"},
	{"named", "approved", "not-applicable", "approved"},
	{"named", "denied", "not-applicable", "approved"},
	{"named", "deny", "not-applicable", "approved"},
	{"named", "not-applicable", "not-applicable", "approved"},
	{"named", "user-approval", "not-applicable", "approved"},
	{"nilptr", "", "not-applicable", "approved"},
	{"result", "", "not-applicable", "approved"},
	{"result", "approved", "approved", "approved"},
	{"result", "denied", "denied", "approved"},
	{"result", "deny", "not-applicable", "approved"},
	{"result", "not-applicable", "not-applicable", "approved"},
	{"result", "user-approval", "user-approval", "approved"},
	{"resultptr", "", "not-applicable", "approved"},
	{"resultptr", "approved", "approved", "approved"},
	{"resultptr", "denied", "denied", "approved"},
	{"resultptr", "deny", "not-applicable", "approved"},
	{"resultptr", "not-applicable", "not-applicable", "approved"},
	{"resultptr", "user-approval", "user-approval", "approved"},
	{"status", "", "not-applicable", "approved"},
	{"status", "approved", "approved", "approved"},
	{"status", "denied", "denied", "approved"},
	{"status", "deny", "not-applicable", "approved"},
	{"status", "not-applicable", "not-applicable", "approved"},
	{"status", "user-approval", "user-approval", "approved"},
	{"string", "", "not-applicable", "approved"},
	{"string", "approved", "approved", "approved"},
	{"string", "denied", "denied", "approved"},
	{"string", "deny", "not-applicable", "approved"},
	{"string", "not-applicable", "not-applicable", "approved"},
	{"string", "user-approval", "user-approval", "approved"},
}

type r116vRowName string

// Top-level static values: every recognised spelling (the four status words as
// string / ToolApprovalStatus, ToolApprovalResult by value and non-nil pointer
// with one of the four statuses or an empty status) decides at the tip exactly
// as v0.5.3 did; every other spelling is equal or stricter, and audit never
// blocks.
func TestR116verifyrevpolicyTopLevelStaticValuesMatchV053(t *testing.T) {
	rank := map[string]int{"approved": 0, "not-applicable": 1, "user-approval": 2, "denied": 3}
	args := r116v2Args()
	four := map[string]bool{"approved": true, "denied": true, "user-approval": true, "not-applicable": true}
	for _, row := range r116vV053Rows {
		res := types.ToolApprovalResult{Status: types.ToolApprovalStatus(row.status)}
		var v any
		switch row.kind {
		case "string":
			v = row.status
		case "status":
			v = types.ToolApprovalStatus(row.status)
		case "result":
			v = res
		case "resultptr":
			v = &res
		case "named":
			v = r116vRowName(row.status)
		case "decision":
			v = PolicyDecision{Type: types.ToolApprovalStatus(row.status)}
		case "nilptr":
			v = (*types.ToolApprovalResult)(nil)
		}
		enforce := string(Shadow(v, ShadowOptions{Enforce: true})(args).Status)
		audit := string(Shadow(v)(args).Status)
		recognised := (row.kind == "string" || row.kind == "status") && four[row.status] ||
			(row.kind == "result" || row.kind == "resultptr" || row.kind == "decision") && (four[row.status] || row.status == "")
		if audit != row.audit {
			t.Errorf("%s %q: audit %q, v0.5.3 %q", row.kind, row.status, audit, row.audit)
		}
		if recognised && enforce != row.enforce {
			t.Errorf("%s %q: enforce %q, v0.5.3 %q (recognised spelling must be unchanged)", row.kind, row.status, enforce, row.enforce)
		}
		if !recognised && rank[enforce] < rank[row.enforce] {
			t.Errorf("%s %q: enforce %q is less strict than v0.5.3 %q", row.kind, row.status, enforce, row.enforce)
		}
		if !recognised && enforce != "denied" {
			t.Errorf("%s %q: unrecognised top-level value gives %q, want denied", row.kind, row.status, enforce)
		}
	}
}
