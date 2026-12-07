package subquadratic

import "testing"

func TestSubquadraticTokenCount(t *testing.T) {
	v := 5.9
	if got := tokenCount(&v); got == nil || *got != 5 {
		t.Fatalf("got %v, want 5", got)
	}
}
