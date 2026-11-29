package codemode

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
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
		// The walk cannot be stopped, and a goroutine left spinning would
		// slow every later test: end the test binary here (failure only).
		panic(name + ": did not finish on a map that holds itself twice")
	}
}

func TestR106integCycleTrackingPinned(t *testing.T) {
	r106integWithin(t, "jsOrderedExample", func() { jsOrderedExample(r106integSelfTwice()) })
	r106integWithin(t, "jsOrderedExampleSlice", func() { jsOrderedExample(r106integSliceTwice()) })
	r106integWithin(t, "renderToolExampleCall", func() {
		renderToolExampleCall("t", types.Tool{Name: "t", InputExamples: []types.ToolInputExample{{Input: r106integSelfTwice()}}})
	})
	r106integWithin(t, "GetCodeModeInterrupt", func() {
		m := r106integSelfTwice()
		m["type"] = "json"
		m["value"] = m
		GetCodeModeInterrupt(m)
	})
}
