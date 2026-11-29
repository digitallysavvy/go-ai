package jsonorder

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

// r106integSliceTwice is the same for a slice: it holds itself twice.
func r106integSliceTwice() []interface{} {
	s := make([]interface{}, 2)
	s[0], s[1] = s, s
	return s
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

// r106integNamesCycle fails unless err reports the reference cycle (not the
// depth cap, which is what a walk without the active path would hit).
func r106integNamesCycle(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "reference cycle") || strings.Contains(err.Error(), "10000 levels") {
		t.Errorf("%s: err = %v, want the reference cycle named", name, err)
	}
}

func TestR106integCycleTrackingPinned(t *testing.T) {
	_ = strings.Contains
	r106integWithin(t, "ToJSONValue", func() { _ = ToJSONValue(r106integSelfTwice()) })
	r106integWithin(t, "ToJSONValueSlice", func() { _ = ToJSONValue(r106integSliceTwice()) })
	r106integWithin(t, "Hinted", func() { _, _ = Hinted{V: r106integSelfTwice()}.MarshalJSON() })
	r106integWithin(t, "HintedSlice", func() { _, _ = Hinted{V: r106integSliceTwice()}.MarshalJSON() })
	r106integWithin(t, "Plain", func() { _ = Plain(r106integSelfTwice()) })
	r106integWithin(t, "PlainSlice", func() { _ = Plain(r106integSliceTwice()) })
	r106integWithin(t, "Stringify", func() { _ = Stringify(r106integSelfTwice()) })
	r106integWithin(t, "StringifySlice", func() { _ = Stringify(r106integSliceTwice()) })
	r106integWithin(t, "StringifyFromMap", func() { _ = Stringify(FromMap(map[string]interface{}{"x": r106integSelfTwice()})) })
	r106integWithin(t, "StringifyFromMapSlice", func() { _ = Stringify(FromMap(map[string]interface{}{"x": r106integSliceTwice()})) })
	r106integWithin(t, "PlainFromMap", func() { _ = Plain(FromMap(map[string]interface{}{"x": r106integSelfTwice()})) })
	r106integWithin(t, "PlainFromMapSlice", func() { _ = Plain(FromMap(map[string]interface{}{"x": r106integSliceTwice()})) })
}
