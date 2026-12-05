package codemode

import "testing"

// A host tool output that repeats shared containers (a Go-built ladder: 2^40
// paths) is refused with a serialization error; before, the conversion and the
// encoding walked every path.
func TestR116crharnessMarshalRefusesRepeatedContainers(t *testing.T) {
	var v interface{} = map[string]interface{}{"leaf": "x"}
	for i := 0; i < 40; i++ {
		v = map[string]interface{}{"a": v, "b": v}
	}
	if _, err := marshalJSCompatible(v); err == nil {
		t.Fatal("a ladder of shared containers was encoded")
	}
	// a plain tree of the same depth without sharing is unaffected
	plain := interface{}(map[string]interface{}{"leaf": "x"})
	for i := 0; i < 40; i++ {
		plain = map[string]interface{}{"a": plain}
	}
	if _, err := marshalJSCompatible(plain); err != nil {
		t.Fatal(err)
	}
}
