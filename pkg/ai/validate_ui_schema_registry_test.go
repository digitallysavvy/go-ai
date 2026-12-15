package ai

import (
	"encoding/json"
	"testing"
)

// uiNonFiniteValue stands for a number out of float64 range in a decoded
// message; like JSON.stringify of Infinity it marshals as null.
func TestUINonFiniteValueMarshalsAsNull(t *testing.T) {
	out, err := json.Marshal(map[string]interface{}{"a": uiNonFiniteValue{}, "b": []interface{}{uiNonFiniteValue{}, 1.5}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(out), `{"a":null,"b":[null,1.5]}`; got != want {
		t.Fatalf("marshal = %s, want %s", got, want)
	}
	// The decoder gives the sentinel for a number it cannot hold, a float for
	// one it can.
	tree := uiNumbersToFloat(map[string]interface{}{"big": json.Number("1e999"), "small": json.Number("2")})
	m := tree.(map[string]interface{})
	if _, ok := m["big"].(uiNonFiniteValue); !ok {
		t.Errorf("1e999 decoded as %T, want uiNonFiniteValue", m["big"])
	}
	if m["small"] != 2.0 {
		t.Errorf("2 decoded as %v", m["small"])
	}
}

// The approval validator denies a kind it does not know (it is only ever called
// with requested / responded / granted / denied), instead of accepting any
// boolean.
func TestUIApprovalIssuesUnknownKindDenies(t *testing.T) {
	approval := map[string]interface{}{"id": "a", "approved": true}
	if got := uiApprovalIssues(approval, true, "bogus", false); len(got) == 0 {
		t.Fatal("an unknown approval kind accepted a valid-looking approval")
	}
	for kind, ok := range map[string]bool{"responded": true, "granted": true, "denied": false} {
		if got := uiApprovalIssues(approval, true, kind, false); (len(got) == 0) != ok {
			t.Errorf("kind %s with approved=true: issues %v, want accepted=%v", kind, got, ok)
		}
	}
}
