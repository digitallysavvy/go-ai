package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Every JSON shape (objects over a key alphabet x value alphabet, one to three
// members, decoded the two ways encoding/json offers) as a decision object:
// the decision is the stated status only for {"type": <status word>[, "reason":
// string|null]}; {} and {"type": null[, "reason"...]} are no rule; everything
// else denies with a reason. Independent oracle, no shared code.
func TestR117policyDecisionObjectJSONShapes(t *testing.T) {
	keys := []string{"type", "reason", "Type", "decision", "allow", "status", "", "type ", "reason\u200b"}
	vals := []string{`"approved"`, `"denied"`, `"user-approval"`, `"not-applicable"`, `"deny"`, `"Approved"`, `""`, `null`, `true`, `1`, `1.5`, `[]`, `["approved"]`, `{}`, `{"type":"approved"}`, `"x"`}
	oracle := func(m map[string]json.RawMessage) (types.ToolApprovalStatus, bool) {
		for k := range m {
			if k != "type" && k != "reason" {
				return types.ToolApprovalStatusDenied, false
			}
		}
		if len(m) == 0 {
			return types.ToolApprovalStatusNotApplicable, true
		}
		if r, ok := m["reason"]; ok {
			var s *string
			if err := json.Unmarshal(r, &s); err != nil {
				return types.ToolApprovalStatusDenied, false
			}
		}
		raw, ok := m["type"]
		if !ok {
			return types.ToolApprovalStatusDenied, false
		}
		if string(raw) == "null" {
			return types.ToolApprovalStatusNotApplicable, true
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return types.ToolApprovalStatusDenied, false
		}
		switch types.ToolApprovalStatus(s) {
		case "approved", "denied", "user-approval", "not-applicable":
			return types.ToolApprovalStatus(s), true
		}
		return types.ToolApprovalStatusDenied, false
	}
	n := 0
	check := func(doc string) {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(doc), &raw); err != nil {
			return // duplicate-key or invalid docs do not occur in the generator
		}
		want, understood := oracle(raw)
		for _, useNumber := range []bool{false, true} {
			dec := json.NewDecoder(bytes.NewReader([]byte(doc)))
			if useNumber {
				dec.UseNumber()
			}
			var v map[string]any
			if err := dec.Decode(&v); err != nil {
				t.Fatal(err)
			}
			got := decisionFromApproval(v)
			n++
			if got.Type != want {
				t.Errorf("%s (UseNumber=%v): got %s want %s", doc, useNumber, got.Type, want)
			}
			if !understood && got.Reason == "" {
				t.Errorf("%s: denial without a reason", doc)
			}
			// a string-map and a typed holder never read looser
			if m := (map[string]string{}); true {
				ok := true
				for k, r := range raw {
					var s string
					if json.Unmarshal(r, &s) != nil {
						ok = false
						break
					}
					m[k] = s
				}
				if ok {
					if g := decisionFromApproval(m); g.Type != want && want != types.ToolApprovalStatusNotApplicable {
						t.Errorf("%s as map[string]string: got %s want %s", doc, g.Type, want)
					}
				}
			}
		}
	}
	check(`{}`)
	for _, k1 := range keys {
		for _, v1 := range vals {
			check(fmt.Sprintf(`{%q:%s}`, k1, v1))
			for _, k2 := range keys {
				if k2 == k1 {
					continue
				}
				for _, v2 := range vals {
					check(fmt.Sprintf(`{%q:%s,%q:%s}`, k1, v1, k2, v2))
				}
			}
		}
	}
	for _, v1 := range vals {
		for _, v2 := range vals {
			for _, k3 := range keys[2:] {
				check(fmt.Sprintf(`{"type":%s,"reason":%s,%q:1}`, v1, v2, k3))
			}
		}
	}
	t.Logf("%d cases", n)
}
