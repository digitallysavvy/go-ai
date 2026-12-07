package telemetry

import (
	"fmt"
	"testing"
	"time"
)

// r109integSelfPtr is a named pointer type that points to itself: a value of
// it dereferences forever (TH-A-3 shape).
type r109integSelfPtr *r109integSelfPtr

// A self-referencing named pointer as a runtime-context value is not an
// object (round-109 integrator): runtimeContextObject dereferenced it
// without a bound and never returned. An ordinary pointer to a struct still
// flattens by its JSON fields (differential).
func TestR109integRuntimeContextSelfPointerEnds(t *testing.T) {
	var p r109integSelfPtr
	p = &p
	done := make(chan bool, 1)
	go func() {
		_, _, ok := runtimeContextObject(p)
		done <- ok
	}()
	select {
	case ok := <-done:
		if ok {
			t.Errorf("a self pointer was read as an object")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("runtimeContextObject did not return on a self-referencing pointer (hang)")
	}

	type s struct {
		A int `json:"a"`
	}
	v := &s{A: 1}
	pv := &v
	keys, get, ok := runtimeContextObject(&pv)
	if !ok || len(keys) != 1 || keys[0] != "a" || fmt.Sprint(get("a")) != "1" {
		t.Errorf("pointer chain to a struct: keys %v ok %v", keys, ok)
	}
}
