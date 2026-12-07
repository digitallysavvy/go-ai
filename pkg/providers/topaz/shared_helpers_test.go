package topaz

import "testing"

func TestTopazOptionIsNil(t *testing.T) {
	var nilPtr *int
	if !topazOptionIsNil(nilPtr) || topazOptionIsNil("ok") {
		t.Fatal("unexpected topazOptionIsNil result")
	}
}
