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

// bound is Bound; the package's own tests shorten it.
var bound = Bound

// Recv receives one value from ch. When nothing arrives within Bound it marks
// the test failed (Errorf, so it may be called from any goroutine) and returns
// ok false. A wait that is still going when the test has ended (a helper
// goroutine) ends quietly with it. A closed channel gives the zero value and
// ok false, as a plain receive does.
func Recv[T any](t testing.TB, ch <-chan T) (v T, ok bool) {
	t.Helper()
	v, ok, _ = recv(t, ch)
	return v, ok
}

// RecvOK is Recv for a test that only needs to know that the event came: it
// returns true when a value arrived or the channel was closed in time, false
// after the failure (or when the test had already ended).
func RecvOK[T any](t testing.TB, ch <-chan T) bool {
	t.Helper()
	_, _, arrived := recv(t, ch)
	return arrived
}

// Wait waits for ch to deliver or close, with the same failure rule as Recv, and
// returns whether it did in time.
func Wait(t testing.TB, ch <-chan struct{}) bool {
	t.Helper()
	_, _, arrived := recv(t, ch)
	return arrived
}

func recv[T any](t testing.TB, ch <-chan T) (v T, ok, arrived bool) {
	t.Helper()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case v, ok = <-ch:
		return v, ok, true
	case <-t.Context().Done():
		return v, false, false
	case <-timer.C:
		t.Errorf("testwait: no value within %v: the event this test waits for never came", bound)
		return v, false, false
	}
}
