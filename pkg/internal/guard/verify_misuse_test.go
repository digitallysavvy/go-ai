package guard

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func panicText(fn func()) (text string) {
	defer func() { text = fmt.Sprint(recover()) }()
	fn()
	return ""
}

// TestGuardVerifyWorkerMisuse: the likely wrong uses of Worker fail loudly with
// a message that names the fix, or are harmless; a copy is caught by go vet.
func TestGuardVerifyWorkerMisuse(t *testing.T) {
	var nilW *Worker
	var zero Worker
	for name, fn := range map[string]func(){
		"nil Do":       func() { _ = nilW.Do(func() {}) },
		"zero Do":      func() { _ = zero.Do(func() {}) },
		"zero DoCtx":   func() { _ = zero.DoCtx(nil, func() {}) },        //nolint:staticcheck // intentionally testing nil context misuse
		"zero DoUntil": func() { _ = zero.DoUntil(nil, nil, func() {}) }, //nolint:staticcheck // intentionally testing nil context misuse
	} {
		if got := panicText(fn); !strings.Contains(got, "NewWorker") {
			t.Errorf("%s: panic text %q does not name NewWorker", name, got)
		}
	}
	// Close of a nil / zero Worker (a deferred Close of a worker that was never made) is a no-op
	if got := panicText(func() { nilW.Close(); zero.Close() }); got != "<nil>" {
		t.Errorf("Close of nil / zero Worker panics: %s", got)
	}
	// go vet's copylocks check fires on a struct holding a type with Lock / Unlock
	// methods: Worker must hold one, so "w2 := *w" is a vet error
	typ := reflect.TypeOf(Worker{})
	found := false
	for i := 0; i < typ.NumField(); i++ {
		pt := reflect.PointerTo(typ.Field(i).Type)
		if _, ok := pt.MethodByName("Lock"); ok {
			if _, ok := pt.MethodByName("Unlock"); ok {
				found = true
			}
		}
	}
	if !found {
		t.Error("Worker can be copied by value without a vet error (the copy shares the core; the original's collection closes it under the copy)")
	}
}

// TestGuardVerifyWorkerKeptAliveByDo: a Worker whose only reference is the
// receiver of a running Do is not collected (and so not Closed) under it.
func TestGuardVerifyWorkerKeptAliveByDo(t *testing.T) {
	w := NewWorker("w", nil)
	c := w.c
	closedMid := true
	f := w.Do(func() { // w is not used again after this call
		for i := 0; i < 40 && !c.closed(); i++ {
			runtime.GC()
			runtime.Gosched()
		}
		closedMid = c.closed()
	})
	if f != nil {
		t.Fatal(f)
	}
	if closedMid {
		t.Fatal("the Worker was collected and closed while its Do was running")
	}
}
