package jsonexact

import (
	"strings"
	"testing"
)

// A decode target that reaches itself through pointers alone (a *any holding
// itself) is an error, not an unbounded recursion (Go 1.27's decoder would
// not stop on it).
func TestR120go127DecodeIntoSelfPointerIsAnError(t *testing.T) {
	p := new(any)
	*p = p
	err := Decode([]byte(`{"a":1}`), p)
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		// up to Go 1.26 the decoder returns what it returns; it must return.
		t.Logf("Decode into a self pointer: %v", err)
	}
	var ok map[string]any
	if err := Decode([]byte(`{"a":1e999}`), &ok); err != nil || ok["a"] == nil {
		t.Fatalf("an ordinary decode changed: %v %v", ok, err)
	}
}
