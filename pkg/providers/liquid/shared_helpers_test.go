package liquid

import "testing"

func TestLiquidTokenCount(t *testing.T) {
	v := 9.8
	if got := liquidTokenCount(&v); got == nil || *got != 9 {
		t.Fatalf("got %v, want 9", got)
	}
}
