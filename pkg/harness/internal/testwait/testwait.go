// Package testwait is test support: a receive from a channel that fails the
// test with a message after a bound, instead of waiting for ever. A test that
// waits for an event its own code may have missed (a listener registered after
// the event, a lost wake-up) must end with a message, not hang the CI job until
// its limit. The bound is a failure net only; nothing waits for it in a
// passing test.
package testwait

import (
	"testing"
	"time"
)

// Bound is how long Recv waits before it fails the test.
const Bound = 2 * time.Minute

// Recv receives one value from ch. When nothing arrives within Bound it marks
// the test failed (Errorf, so it may be called from any goroutine) and returns
// ok false. A wait that is still going when the test has ended (a helper
// goroutine) ends quietly with it.
func Recv[T any](t testing.TB, ch <-chan T) (v T, ok bool) {
	t.Helper()
	select {
	case v, ok = <-ch:
		return v, ok
	case <-t.Context().Done():
		return v, false
	case <-time.After(Bound):
		t.Errorf("testwait: no value within %v: the event this test waits for never came", Bound)
		return v, false
	}
}
