package kindsmatrix

import "testing"

// Encode and Decoded return an error for a value that reaches itself through
// pointers alone, on every Go release (Go 1.27's encoder would not stop).
func TestR120go127EncodeReportsAPointerLoop(t *testing.T) {
	p := new(any)
	*p = p
	if _, err := Encode(p); err == nil {
		t.Fatal("Encode(self pointer) = nil error")
	}
	if _, err := Decoded(p); err == nil {
		t.Fatal("Decoded(self pointer) = nil error")
	}
	if b, err := Encode(map[string]any{"a": []any{1, "x"}}); err != nil || string(b) != `{"a":[1,"x"]}` {
		t.Fatalf("Encode(ordinary) = %s %v", b, err)
	}
}
