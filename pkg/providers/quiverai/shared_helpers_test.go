package quiverai

import "testing"

func TestQuiverOptionIsNil(t *testing.T) {
	var nilPtr *int
	if !quiverOptionIsNil(nilPtr) || quiverOptionIsNil("ok") {
		t.Fatal("unexpected quiverOptionIsNil result")
	}
}
