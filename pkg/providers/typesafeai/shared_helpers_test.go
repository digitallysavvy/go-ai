package typesafeai

import "testing"

func TestTypesafeTokenCount(t *testing.T) {
	v := 11.2
	if got := typesafeTokenCount(&v); got == nil || *got != 11 {
		t.Fatalf("got %v, want 11", got)
	}
}
