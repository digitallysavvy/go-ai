package cycleguard

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestR108kindsGuardAcceptsEveryKind(t *testing.T) {
	r108kindsRun(t, "Check", 3000, func(v interface{}) interface{} {
		var out []string
		for _, in := range []interface{}{v, map[string]interface{}{"a": v, "b": []interface{}{v, v}}, &v} {
			// Every value is acyclic: Check must not report a cycle.
			if err := Check(in); err != nil {
				out = append(out, err.Error())
				continue
			}
			out = append(out, "ok")
		}
		return out
	})
	r108kindsRun(t, "HasCycle", 3000, func(v interface{}) interface{} {
		return []bool{HasCycle(v), hasCycle(v, false), HasCycle(map[string]interface{}{"a": v, "b": v})}
	})
	r108kindsRun(t, "Sprint", 3000, func(v interface{}) interface{} {
		return []string{Sprint(v), Sprint([]interface{}{v, v})}
	})
	r108kindsRun(t, "Path", 3000, func(v interface{}) interface{} {
		p := New()
		ref, err := p.Enter(v)
		if err != nil {
			return err.Error()
		}
		ref2, err2 := p.Enter([]interface{}{v})
		p.Leave(ref2)
		p.Leave(ref)
		return fmt.Sprint(err2, p.Depth())
	})
}

// Every acyclic value json can encode is not reported as a cycle, and Sprint
// is fmt.Sprint for it.
func TestR108kindsCheckAgreesWithJSONOnEveryKind(t *testing.T) {
	for i := 0; i < 3000; i++ {
		g := r108kindsNew(int64(i)*31 + 5)
		var v interface{}
		if i < 58 {
			v = g.make(i, 2)
		} else {
			v = g.value(3)
		}
		if err := Check(v); err != nil {
			t.Fatalf("i=%d %T: acyclic value reported: %v", i, v, err)
		}
		if _, err := json.Marshal(v); err != nil && Check(v) != nil {
			t.Fatalf("i=%d: %v", i, err)
		}
		if got, want := Sprint(v), fmt.Sprint(v); got != want {
			t.Fatalf("i=%d %T: Sprint = %q, fmt.Sprint = %q", i, v, got, want)
		}
	}
}
