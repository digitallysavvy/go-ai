package codemode

import "testing"

func TestR105cycSelfWrappedInterruptReadsNil(t *testing.T) {
	m := map[string]interface{}{"type": "json"}
	m["value"] = m
	if got := GetCodeModeInterrupt(m); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
}

func TestR105cycOrderedExampleCutsTheCycle(t *testing.T) {
	in := map[string]interface{}{"a": 1.0}
	in["self"] = in
	if got := jsOrderedExample(in); got == nil {
		t.Fatal("nil example")
	}
}
