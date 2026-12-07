package scaledown

import "testing"

func TestScaledownTokenCount(t *testing.T) {
	v := 7.4
	if got := scaledownTokenCount(&v); got == nil || *got != 7 {
		t.Fatalf("got %v, want 7", got)
	}
}
