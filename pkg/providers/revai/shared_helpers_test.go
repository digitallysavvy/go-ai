package revai

import "testing"

func TestRevaiOptionIsNil(t *testing.T) {
	var nilPtr *int
	if !revaiOptionIsNil(nilPtr) || revaiOptionIsNil("ok") {
		t.Fatal("unexpected revaiOptionIsNil result")
	}
}
