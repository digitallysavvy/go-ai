package tsfixture

import "testing"

// strSlice must not panic on a missing or non-array recorded argument (a TS
// test that calls doEmbed without values and expects a validation error).
func TestR100carryb5StrSliceTolerantOfMissingValue(t *testing.T) {
	if got := strSlice(nil); len(got) != 0 {
		t.Fatalf("strSlice(nil) = %v", got)
	}
	if got := strSlice("x"); len(got) != 0 {
		t.Fatalf("strSlice(string) = %v", got)
	}
	if got := strSlice([]interface{}{"a", 1}); len(got) != 2 || got[0] != "a" {
		t.Fatalf("strSlice = %v", got)
	}
}
