package cycleguard

import "testing"

// Mutation survivors of the nightly job (round 112): hasCycle was only called
// by a matrix whose output nobody compared, and Leave's out-of-order branch
// (removing a ref that is not on top of the path) had no test.
func TestR112infraHasCycleAnswersForBothViews(t *testing.T) {
	self := map[string]interface{}{}
	self["self"] = self
	for _, jsonView := range []bool{false, true} {
		if !hasCycle(self, jsonView) {
			t.Errorf("hasCycle(cyclic map, json=%v) = false", jsonView)
		}
		if hasCycle(map[string]interface{}{"a": 1, "b": []interface{}{"x"}}, jsonView) {
			t.Errorf("hasCycle(ordinary map, json=%v) = true", jsonView)
		}
	}
}

func TestR112infraLeaveRemovesARefThatIsNotOnTop(t *testing.T) {
	a := map[string]interface{}{"k": 1}
	b := map[string]interface{}{"k": 2}
	c := map[string]interface{}{"k": 3}
	p := New()
	ra, err := p.Enter(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Enter(b); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Enter(c); err != nil {
		t.Fatal(err)
	}
	p.Leave(ra) // the bottom of three, not the top
	if p.Depth() != 2 {
		t.Fatalf("depth after leaving the bottom ref = %d, want 2", p.Depth())
	}
	if _, err := p.Enter(a); err != nil {
		t.Fatalf("a left the path but entering it again failed: %v", err)
	}
	if _, err := p.Enter(b); err == nil {
		t.Fatal("b is still on the path: entering it again must report the cycle")
	}
}
