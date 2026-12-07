package agent

import (
	"testing"
	"time"
)

type r110corefixP *r110corefixP

// A runtime context that is a pointer holding itself hung the telemetry
// context filter (a loop with no bound).
func TestR110corefixTelemetryContextMapSelfPointerEnds(t *testing.T) {
	var p r110corefixP
	p = &p
	var q any
	q = &q
	include := map[string]bool{"a": true}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if got := telemetryContextMap(include, p); len(got) != 0 {
			t.Errorf("self pointer gave %v", got)
		}
		if got := telemetryContextMap(include, q); len(got) != 0 {
			t.Errorf("self interface gave %v", got)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("telemetryContextMap did not return within 5 s (hang)")
	}
}

func TestR110corefixTelemetryContextMapOrdinary(t *testing.T) {
	m := map[string]any{"a": 1, "b": 2}
	for _, v := range []any{m, &m} {
		got := telemetryContextMap(map[string]bool{"a": true}, v)
		if len(got) != 1 || got["a"] != 1 {
			t.Errorf("%T: got %v", v, got)
		}
	}
	pp := &m
	if got := telemetryContextMap(map[string]bool{"b": true}, &pp); got["b"] != 2 {
		t.Errorf("pointer to pointer: got %v", got)
	}
}
