package guard

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// TestGuardNoFaultKillsTheProcess runs one cell per fault kind and place in a
// child process of its own, with nothing above the guard that could recover: a
// fault that escaped would end the child (reported as a killed process). Each
// cell also asserts the fault was routed once, and the child's goroutine leak
// check (gosnap) runs after it.
func TestGuardNoFaultKillsTheProcess(t *testing.T) {
	var cells []faultcell.Cell
	add := func(name string, run func(t *testing.T)) {
		cells = append(cells, faultcell.Cell{Name: name, Run: run})
	}
	for k := fk(1); k < fkCount; k++ {
		k := k
		add("go-body/"+k.String(), func(t *testing.T) {
			f, _ := goDone("s", func() { fire(k) })
			if msg := matches(f, k, "s"); msg != "" {
				t.Fatal(msg)
			}
		})
		add("go-done/"+k.String(), func(t *testing.T) {
			rel := make(chan struct{})
			Go("s", func() {}, func(*Fault) { close(rel); fire(k) })
			<-rel
		})
		add("go-body-and-done/"+k.String(), func(t *testing.T) {
			rel := make(chan *Fault, 1)
			Go("s", func() { fire(k) }, func(f *Fault) { rel <- f; fire(k) })
			if msg := matches(<-rel, k, "s"); msg != "" {
				t.Fatal(msg)
			}
		})
		add("call/"+k.String(), func(t *testing.T) {
			rel := make(chan *Fault, 1)
			var inner *Fault
			Go("host", func() { inner = Call(context.Background(), "c", func() { fire(k) }) }, func(f *Fault) { rel <- f })
			host := <-rel
			if k.goexits() {
				if inner != nil {
					t.Fatalf("Call returned after a Goexit: %v", inner)
				}
				if msg := matches(host, k, "host"); msg != "" {
					t.Fatal(msg)
				}
				return
			}
			if msg := matches(inner, k, "c"); msg != "" || host != nil {
				t.Fatalf("%s host=%v", msg, host)
			}
		})
		add("call-isolated/"+k.String(), func(t *testing.T) {
			if msg := matches(CallIsolated(context.Background(), "c", func() { fire(k) }), k, "c"); msg != "" {
				t.Fatal(msg)
			}
		})
		add("call-isolated-late/"+k.String(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			started, gate, fin := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() { <-started; cancel() }()
			f := CallIsolated(ctx, "c", func() { defer close(fin); close(started); <-gate; fire(k) })
			if f == nil || f.Kind != Canceled {
				t.Fatalf("%v", f)
			}
			close(gate)
			<-fin
		})
		add("worker-fn/"+k.String(), func(t *testing.T) {
			w := NewWorker("w", nil)
			defer w.Close()
			if msg := matches(w.Do(func() { fire(k) }), k, "w"); msg != "" {
				t.Fatal(msg)
			}
			if w.Do(func() {}) != nil {
				t.Fatal("next Do faulted")
			}
		})
		add("worker-report/"+k.String(), func(t *testing.T) {
			w := NewWorker("w", func(*Fault) { fire(k) })
			defer w.Close()
			for _, bf := range []fk{fkPanicErr, fkGoexit} {
				if msg := matches(w.Do(func() { fire(bf) }), bf, "w"); msg != "" {
					t.Fatal(msg)
				}
			}
		})
	}
	faultcell.RunAll(t, cells)
}
