package kindsmatrix

import (
	"testing"
	"time"
)

// MustReturn runs f and fails the test, naming id, when f does not return
// within five seconds (the goroutine of a hang keeps spinning until the test
// binary exits).
func MustReturn(t *testing.T, id string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: the call did not return within 5 s (hang)", id)
	}
}
