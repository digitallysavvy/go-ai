package telemetry

import "testing"

func TestR105cycRedactByokRedactsTheCyclicMember(t *testing.T) {
	in := map[string]interface{}{"key": "secret"}
	in["self"] = in
	out := redactByokValue(in).(map[string]interface{})
	if out["key"] != redactedToolValue {
		t.Fatalf("leaf = %v", out["key"])
	}
	if out["self"] != redactedToolValue {
		t.Fatalf("the repeated member is not redacted: %v", out["self"])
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
