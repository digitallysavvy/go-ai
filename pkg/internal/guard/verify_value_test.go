package guard

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"testing"
)

type uncomparable struct{ s []int }

type comparableKey struct{ a, b int }

// TestGuardVerifyFaultValue: Value is the object passed to panic on every
// path that makes a Panic fault, nil for Goexit and Canceled; ValueIs is
// identity, never panics, and Error() keeps its text.
func TestGuardVerifyFaultValue(t *testing.T) {
	boom := errors.New("boom")
	values := []any{boom, http.ErrAbortHandler, "text", 42, comparableKey{1, 2}, &uncomparable{}, uncomparable{s: []int{1}}}
	for _, v := range values {
		check := func(path string, f *Fault) {
			t.Helper()
			if f == nil || f.Kind != Panic {
				t.Fatalf("%s: %v", path, f)
			}
			if !f.ValueIs(v) {
				if _, bad := v.(uncomparable); !bad {
					t.Errorf("%s: ValueIs(%#v) false for value %#v", path, v, f.Value)
				}
			}
		}
		check("Call", Call("x", func() { panic(v) }))
		check("CallIsolated", CallIsolated(context.Background(), "x", func() { panic(v) }, nil))
		w := NewWorker("w", nil)
		check("Worker.Do", w.Do(func() { panic(v) }))
		w.Close()
		got := make(chan *Fault, 1)
		Go("x", func() { panic(v) }, func(f *Fault) { got <- f })
		check("Go", <-got)
		// a late fault of an abandoned CallIsolated
		ctx, cancel := context.WithCancel(context.Background())
		started, gate := make(chan struct{}), make(chan struct{})
		late := make(chan *Fault, 1)
		go func() { <-started; cancel() }()
		_ = CallIsolated(ctx, "x", func() { close(started); <-gate; panic(v) }, func(f *Fault) { late <- f })
		close(gate)
		check("late", <-late)
		// the nested (inline) Worker call
		w2 := NewWorker("w", nil)
		var inner *Fault
		_ = w2.Do(func() { inner = w2.Do(func() { panic(v) }) })
		check("nested", inner)
		w2.Close()
	}
	// panic(nil) is the runtime's PanicNilError; Goexit and Canceled hold no value
	f := Call("x", func() { panic(nil) })
	if f == nil || !errors.As(error(f), new(*Fault)) {
		t.Fatal(f)
	}
	if v, ok := f.Value.(*runtime.PanicNilError); !ok || v == nil {
		t.Fatalf("panic(nil): Value %T", f.Value)
	}
	if g := CallIsolated(nil, "x", func() { runtime.Goexit() }, nil); g == nil || g.Kind != Goexit || g.Value != nil || g.ValueIs(nil) { //nolint:staticcheck // intentionally testing nil context handling
		t.Fatalf("goexit: %v", g)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if c := CallIsolated(ctx, "x", func() {}, nil); c == nil || c.Value != nil || c.ValueIs(nil) {
		t.Fatalf("canceled: %v", c)
	}
	var nilFault *Fault
	if nilFault.ValueIs(nil) || nilFault.ValueIs(1) {
		t.Fatal("nil fault")
	}
	// identity, not equality of text: a different error with the same text is not it
	if g := Call("x", func() { panic(errors.New("boom")) }); g.ValueIs(boom) {
		t.Fatal("ValueIs compared text")
	}
	// the uncomparable pair that panics under ==
	a := Call("x", func() { panic(uncomparable{s: []int{1}}) })
	if a.ValueIs(uncomparable{s: []int{1}}) {
		t.Fatal("uncomparable values are never the same")
	}
	// ValueIs allocates nothing
	if n := testing.AllocsPerRun(100, func() { _ = a.ValueIs(http.ErrAbortHandler) }); n != 0 {
		t.Fatalf("ValueIs allocates %v", n)
	}
	// Error text unchanged
	if got := Call("x", func() { panic("t") }).Error(); got != "x panicked: t" {
		t.Fatalf("Error text %q", got)
	}
	if got := Call("x", func() { panic(http.ErrAbortHandler) }); !got.ValueIs(http.ErrAbortHandler) {
		t.Fatal("ErrAbortHandler")
	}
}
