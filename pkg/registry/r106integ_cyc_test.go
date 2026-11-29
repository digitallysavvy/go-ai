package registry

import (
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
		t.Errorf("%s: did not finish on a map that holds itself twice", name)
	}
}

func TestR106integCycleTrackingPinned(t *testing.T) {
	r106integWithin(t, "cloneToolEntry", func() { _ = cloneToolEntry(ToolEntry{ProviderMetadata: r106integSelfTwice()}) })
}
