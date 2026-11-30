package providerutils

import (
	"testing"
	"time"
)

type r108provP *r108provP

// A pointer type that points at itself neither hangs nor panics: the value
// is left as it is, and encoding reports what it cannot encode.
func TestR108provNormalizeOptionsJSONSelfPointer(t *testing.T) {
	var p r108provP
	p = &p
	done := make(chan struct{})
	go func() {
		defer close(done)
		got := NormalizeOptionsJSON(map[string]interface{}{"a": p, "b": 1})
		if got == nil {
			t.Error("got nil")
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("NormalizeOptionsJSON hangs on a self-referencing pointer type")
	}
}
