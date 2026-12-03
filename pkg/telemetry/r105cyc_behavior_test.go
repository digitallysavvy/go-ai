package telemetry

import "testing"

func TestR105cycRedactByokRedactsTheCyclicMember(t *testing.T) {
	in := map[string]interface{}{"key": "secret"}
	in["self"] = in
	// r116 redact-normal: a value that contains itself has no JSON view, so it
	// is replaced whole (fail closed) instead of member by member.
	if out := redactByokValue(in); out != redactedToolValue {
		t.Fatalf("cyclic value not replaced: %v", out)
	}
	shared := map[string]interface{}{"k": "v"}
	two := redactByokValue(map[string]interface{}{"a": shared, "b": shared}).(map[string]interface{})
	if two["a"].(map[string]interface{})["k"] != redactedToolValue || two["b"].(map[string]interface{})["k"] != redactedToolValue {
		t.Fatal("shared value not redacted twice")
	}
}

func TestR105cycRuntimeContextLeavesOutTheCycle(t *testing.T) {
	in := map[string]interface{}{"n": 1.0}
	in["self"] = in
	a := &runtimeContextAccumulator{index: map[string]int{}}
	a.add("ctx", in)
	if len(a.attrs) == 0 {
		t.Fatal("no attribute kept for the finite part")
	}
}
