package telemetry

import (
	"reflect"
	"testing"
	"time"
)

type r110coreSelfPtr *r110coreSelfPtr

func r110coreSelf() r110coreSelfPtr {
	var p r110coreSelfPtr
	p = &p
	return p
}

// r110coreEnds fails the test when fn does not return within a second.
func r110coreEnds(t *testing.T, name string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Errorf("%s did not return for a self-referencing named pointer", name)
	}
}

func TestR110coreSelfPointerValuesEnd(t *testing.T) {
	p := r110coreSelf()
	r110coreEnds(t, "includedContext", func() { includedContext(p, map[string]bool{"a": true}) })
	r110coreEnds(t, "derefValue", func() { derefValue(reflect.ValueOf(p)) })
}
