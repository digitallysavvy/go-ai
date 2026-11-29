package telemetry

import (
	"strings"
	"testing"
	"time"
)

// r106integSelfTwice holds itself under two keys: a walk that has only the
// depth cap and goes on past the member it cannot enter visits 2^10000
// nodes, so these probes pin the active-path tracking of cycleguard (round
// 106 audit: the round-105 probes passed with the tracking disabled).
func r106integSelfTwice() map[string]interface{} {
	m := map[string]interface{}{}
	m["a"] = m
	m["b"] = m
	return m
}

func r106integWithin(t *testing.T, name string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		// The walk cannot be stopped, and a goroutine left spinning would
		// slow every later test: end the test binary here (failure only).
		panic(name + ": did not finish on a map that holds itself twice")
	}
}

func TestR106integCycleTrackingPinned(t *testing.T) {
	_ = strings.Contains
	r106integWithin(t, "legacyMergeObjects", func() { _ = legacyMergeObjects(r106integSelfTwice(), r106integSelfTwice()) })
	r106integWithin(t, "redactBody", func() {
		_, _ = redactBody(map[string]interface{}{"providerOptions": map[string]interface{}{"gateway": map[string]interface{}{"byok": r106integSelfTwice()}}})
	})
}
