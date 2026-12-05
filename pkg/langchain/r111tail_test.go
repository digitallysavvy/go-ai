package langchain

import "testing"

func r111tailChain(levels int, leaf string) interface{} {
	var v interface{} = leaf
	for i := 0; i < levels; i++ {
		v = map[string]interface{}{"a": v}
	}
	return v
}

// TestR111tailToolCallKeyDeepArguments: two tool calls whose arguments differ
// only below 10,000 levels have different keys (they were both "name:null",
// so one was taken for the other); a cyclic argument stays "null".
func TestR111tailToolCallKeyDeepArguments(t *testing.T) {
	for _, levels := range []int{9999, 10001} {
		a := toolCallKey("t", r111tailChain(levels, "x"), nil)
		b := toolCallKey("t", r111tailChain(levels, "y"), nil)
		if a == b || a == "t:null" || b == "t:null" {
			t.Errorf("%d levels: keys %.20q and %.20q", levels, a, b)
		}
	}
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	if got := toolCallKey("t", cyc, nil); got != "t:null" {
		t.Errorf("cycle: key = %q", got)
	}
}
