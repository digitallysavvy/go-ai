package main

import "testing"

func TestR111infraEmptyRangeFails(t *testing.T) {
	if requireRange(0, "a", "b") == nil {
		t.Fatal("an empty range passed")
	}
	if requireRange(1, "a", "b") != nil {
		t.Fatal("a range with a commit failed")
	}
}
