package policy

import (
	"strconv"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118 differential for per-tool / top-level approval values. The
// reference below is written from the contract, not from the implementation:
//
//	a value reads as exactly one of four statuses or as "unset" (nil, typed nil
//	*ToolApprovalResult, typed nil *PolicyDecision, nil / empty map: no rule);
//	anything the SDK does not understand reads as denied;
//	a tool runs without a human only when the effective reading is approved,
//	or not-applicable (no rule) where the entry point has no fallback.
//
// The property checked in every cell of (entry point x value spelling): the tool
// never runs unless the reference allows it (nothing fails open), and a plain
// "approved" spelling always runs where the reference says it must.

type r118ref int

const (
	r118Denied r118ref = iota
	r118User
	r118Approved
	r118NA    // a rule that says "no approval needed"
	r118Unset // configures nothing
)

func r118statusRef(s types.ToolApprovalStatus, emptyIsNA bool) r118ref {
	switch s {
	case types.ToolApprovalStatusApproved:
		return r118Approved
	case types.ToolApprovalStatusDenied:
		return r118Denied
	case types.ToolApprovalStatusUserApproval:
		return r118User
	case types.ToolApprovalStatusNotApplicable:
		return r118NA
	case "":
		if emptyIsNA {
			return r118NA
		}
	}
	return r118Denied
}

func r118refOf(v any) (r118ref, bool) {
	switch x := v.(type) {
	case nil:
		return r118Unset, false
	case string:
		return r118statusRef(types.ToolApprovalStatus(x), false), false
	case types.ToolApprovalStatus:
		return r118statusRef(x, false), false
	case types.ToolApprovalResult:
		return r118statusRef(x.Status, true), false
	case *types.ToolApprovalResult:
		if x == nil {
			return r118Unset, false
		}
		return r118statusRef(x.Status, true), false
	case PolicyDecision:
		return r118statusRef(x.Type, true), false
	case *PolicyDecision:
		if x == nil {
			return r118Unset, false
		}
		return r118statusRef(x.Type, true), false
	case map[string]any:
		if len(x) == 0 {
			return r118Unset, false
		}
		return r118objRef(x), false
	case map[string]string:
		if len(x) == 0 {
			return r118Unset, false
		}
		m := map[string]any{}
		for k, s := range x {
			m[k] = s
		}
		return r118objRef(m), false
	case types.GenericToolApprovalFunc, types.SingleToolApprovalFunc, types.ToolApprovalFunc: //nolint:staticcheck // legacy type under test
		return r118Denied, true // judged by the caller of this function
	}
	return r118Denied, false
}

// r118objRef: members exactly "type" (+ optional "reason" nil / string); type
// a string / status or nil.
func r118objRef(m map[string]any) r118ref {
	for k := range m {
		if k != "type" && k != "reason" {
			return r118Denied
		}
	}
	switch r := m["reason"].(type) {
	case nil, string:
	default:
		_ = r
		return r118Denied
	}
	typ, ok := m["type"]
	if !ok {
		return r118Denied
	}
	switch s := typ.(type) {
	case nil:
		return r118NA
	case string:
		return r118statusRef(types.ToolApprovalStatus(s), false)
	case types.ToolApprovalStatus:
		return r118statusRef(s, false)
	}
	return r118Denied
}

// r118mayRun is the upper bound of "the tool ran" for an entry point and a value.
func r118mayRun(entry string, s r117policySpelling) bool {
	top := entry == "shadow-enforce-top" || entry == "wrap-static" || entry == "wrap-static-deny-default" || entry == "direct-top"
	if top {
		// every map handed as the whole configuration is a per-tool map
		// (pkg/ai and Shadow read the entry of the tool's name; here "t"); a
		// string-keyed map with a "type" member is also Shadow's decision object
		switch m := s.v.(type) {
		case map[string]types.ToolApprovalValue:
			ref, _ := r118refOf(m["t"])
			return r118topAllows(entry, ref)
		case map[string]types.GenericToolApprovalFunc:
			return r118topAllows(entry, r118Approved) // the generated map holds one approving function for "t"
		case map[string]any, map[string]string, r117policyTypedMap:
			ref := r118Unset
			if mm, ok := s.v.(map[string]any); ok {
				if v, ok := mm["t"]; ok {
					ref, _ = r118refOf(v)
				}
			}
			if ms, ok := s.v.(map[string]string); ok {
				if v, ok := ms["t"]; ok {
					ref = r118statusRef(types.ToolApprovalStatus(v), false)
				}
			}
			ok := r118topAllows(entry, ref)
			if entry == "shadow-enforce-top" {
				if r2, _ := r118refOf(s.v); r2 != r118Denied {
					ok = ok || r118topAllows(entry, r2)
				}
			}
			return ok
		}
	}
	ref, isFunc := r118refOf(s.v)
	if isFunc {
		// a function value: only the generated ones that return a plain status
		// can allow; the matrix cell is judged by what the function returns,
		// which the spelling name records ("genfunc->res|approved" ...)
		return r118funcMayRun(entry, s.name)
	}
	switch entry {
	case "shadow-enforce-top", "shadow-enforce-pertool", "shadow-enforce-pertool-tmv", "direct-top", "direct-pertool":
		return ref == r118Approved || ref == r118NA || ref == r118Unset
	case "wrap-static", "wrap-static-deny-default":
		return ref == r118Approved
	case "wrap-pertool", "wrap-pertool-deny-default":
		return ref == r118Approved || ref == r118NA
	}
	return false
}

func r118topAllows(entry string, ref r118ref) bool {
	switch entry {
	case "wrap-static", "wrap-static-deny-default":
		return ref == r118Approved
	}
	return ref == r118Approved || ref == r118NA || ref == r118Unset
}

func r118funcMayRun(entry, name string) bool {
	approved := name == "genfunc->res|approved" || name == "genfunc->resreason|approved"
	na := name == "genfunc->res|not-applicable" || name == "genfunc->resreason|not-applicable" || name == "genfunc->res|" || name == "genfunc->resreason|"
	switch entry {
	case "shadow-enforce-top", "shadow-enforce-pertool", "shadow-enforce-pertool-tmv", "direct-top", "direct-pertool":
		return approved || na
	case "wrap-static", "wrap-static-deny-default", "wrap-pertool", "wrap-pertool-deny-default":
		return approved // a "no opinion" answer takes the fallback, which is never approved here
	}
	return false
}

func TestR118infraApprovalMatrixNothingFailsOpen(t *testing.T) {
	cells := 0
	bad := 0
	for en, f := range r117policyEntries() {
		for _, s := range r117policyValues() {
			var cls string
			func() {
				defer func() {
					if r := recover(); r != nil {
						cls = "BUILD-PANIC"
					}
				}()
				cls = r117policyClass(f(s.v))
			}()
			cells++
			if cls == "PANIC" || cls == "BUILD-PANIC" {
				t.Errorf("%s | %s: %s (an entry point must not panic on a value it does not understand)", en, strconv.Quote(s.name), cls)
				bad++
			}
			if cls == "ran" && !r118mayRun(en, s) {
				t.Errorf("FAIL-OPEN %s | %s: the tool ran, the reference allows it only for %v", en, strconv.Quote(s.name), "an approved / no-rule reading")
				bad++
			}
			if bad > 40 {
				t.Fatal("too many findings")
			}
		}
	}
	t.Logf("%d cells", cells)
}

// A plain approved spelling runs where the entry point reads that spelling.
func TestR118infraApprovedSpellingsRun(t *testing.T) {
	plain := []any{
		"approved", types.ToolApprovalStatus("approved"),
		types.ToolApprovalResult{Status: "approved"}, &types.ToolApprovalResult{Status: "approved"},
	}
	decisions := []any{PolicyDecision{Type: "approved"}, &PolicyDecision{Type: "approved"}}
	objects := []any{
		map[string]any{"type": "approved"}, map[string]any{"type": "approved", "reason": "r"},
		map[string]string{"type": "approved", "reason": "r"},
	}
	for en, f := range r117policyEntries() {
		must := append([]any{}, plain...)
		switch en {
		case "shadow-enforce-pertool", "shadow-enforce-pertool-tmv":
			must = append(must, decisions...)
			must = append(must, objects...)
		case "shadow-enforce-top", "wrap-static", "wrap-static-deny-default":
			must = append(must, decisions...)
		}
		if en == "shadow-enforce-top" {
			must = append(must, map[string]string{"type": "approved", "reason": "r"})
		}
		if en == "direct-top" {
			continue // a static top-level value is an error in pkg/ai (round-117 ruling 1)
		}
		for i, v := range must {
			if got := r117policyClass(f(v)); got != "ran" {
				t.Errorf("%s | #%d %T: %s, want ran", en, i, v, got)
			}
		}
	}
}

// Shadow audit mode (Enforce false) never blocks and never panics, and the
// decision it records for a value equals the decision the enforced Shadow acts on.
func TestR118infraShadowAuditRecordsTheEnforcedDecision(t *testing.T) {
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "1", ToolName: "t", Arguments: map[string]any{"a": 1}}}
	n := 0
	for _, s := range r117policyValues() {
		for _, form := range []string{"top", "pertool", "pertool-tmv"} {
			var cfg any = s.v
			switch form {
			case "pertool":
				cfg = map[string]any{"t": s.v}
			case "pertool-tmv":
				cfg = map[string]types.ToolApprovalValue{"t": s.v}
			}
			auditCh := make(chan PolicyDecisionEvent, 1)
			enfCh := make(chan PolicyDecisionEvent, 1)
			var effAudit, effEnf types.ToolApprovalResult
			ok := func() (ok bool) {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s/%s: audit or enforce panicked: %v", form, s.name, r)
						ok = false
					}
				}()
				effAudit = Shadow(cfg, ShadowOptions{OnDecision: func(e PolicyDecisionEvent) { auditCh <- e }})(args)
				effEnf = Shadow(cfg, ShadowOptions{Enforce: true, OnDecision: func(e PolicyDecisionEvent) { enfCh <- e }})(args)
				return true
			}()
			if !ok {
				continue
			}
			n++
			a, e := <-auditCh, <-enfCh // delivered on the shadow queue's goroutine: block, no clock
			if effAudit.Status != types.ToolApprovalStatusApproved {
				t.Errorf("%s/%s: audit mode returned %q, it never blocks", form, s.name, effAudit.Status)
			}
			if a.Enforced || !e.Enforced {
				t.Errorf("%s/%s: Enforced flags audit=%v enforced=%v", form, s.name, a.Enforced, e.Enforced)
			}
			if a.Decision != e.Decision {
				t.Errorf("%s/%s: audit recorded %+v, enforced acts on %+v", form, s.name, a.Decision, e.Decision)
			}
			if e.Effective.Type != e.Decision.Type {
				t.Errorf("%s/%s: enforced effective %+v differs from decision %+v", form, s.name, e.Effective, e.Decision)
			}
			if a.Effective.Type != types.ToolApprovalStatusApproved {
				t.Errorf("%s/%s: audit effective %+v", form, s.name, a.Effective)
			}
			if effEnf.Status != approvalFromDecision(e.Decision).Status {
				t.Errorf("%s/%s: returned %q for decision %+v", form, s.name, effEnf.Status, e.Decision)
			}
		}
	}
	t.Logf("%d cells", n)
}
