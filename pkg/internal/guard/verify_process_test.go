package guard

import (
	"context"
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// TestGuardVerifyProcessCells: process-kill cells the package's own matrix does
// not have: a fault inside a fault path (late, nested Worker call, report of a
// nested call, done after a body that Goexits in a defer, a panic inside a
// deferred function of the body).
func TestGuardVerifyProcessCells(t *testing.T) {
	var cells []faultcell.Cell
	add := func(name string, run func(t *testing.T)) { cells = append(cells, faultcell.Cell{Name: name, Run: run}) }
	for k := fk(1); k < fkCount; k++ {
		k := k
		add("late-faults/"+k.String(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			started, gate, fin := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() { <-started; cancel() }()
			f := CallIsolated(ctx, "c", func() { close(started); <-gate; panic("x") }, func(*Fault) { defer close(fin); fire(k) })
			if f == nil || f.Kind != Canceled {
				t.Fatal(f)
			}
			close(gate)
			<-fin
		})
		add("late-faults-arrival/"+k.String(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			fin := make(chan struct{})
			f := CallIsolated(ctx, "c", func() { cancel(); panic("x") }, func(*Fault) { defer close(fin); fire(k) })
			if f == nil || f.Kind != Canceled {
				t.Fatal(f)
			}
			<-fin
		})
		add("worker-nested-and-report/"+k.String(), func(t *testing.T) {
			var w *Worker
			w = NewWorker("w", func(*Fault) { fire(k) })
			defer w.Close()
			f := w.Do(func() { _ = w.Do(func() { _ = w.Do(func() { runtime.Goexit() }) }) })
			if f == nil {
				t.Fatal("no fault from a nested Goexit")
			}
			if w.Do(func() {}) != nil {
				t.Fatal("worker unusable")
			}
		})
		add("go-defer-shapes/"+k.String(), func(t *testing.T) {
			fin := make(chan *Fault, 1)
			Go("s", func() {
				defer func() { fire(k) }()
				panic("first")
			}, func(f *Fault) { fin <- f })
			if f := <-fin; f == nil {
				t.Fatal("lost")
			}
		})
	}
	faultcell.RunAll(t, cells)
}
