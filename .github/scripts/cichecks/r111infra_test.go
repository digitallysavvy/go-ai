package main

import "testing"

// Vacuity (R111): an empty commit range is an error, not "nothing removed".
func TestR111infraEmptyRangeFails(t *testing.T) {
	if requireRange(0, "a", "b") == nil {
		t.Fatal("an empty range passed")
	}
	if err := requireRange(3, "a", "b"); err != nil {
		t.Fatal(err)
	}
	if code, err := runAppendOnly([]string{"HEAD", "HEAD"}); err == nil || code != 2 {
		t.Fatalf("appendonly on base == head: code %d, err %v", code, err)
	}
}
