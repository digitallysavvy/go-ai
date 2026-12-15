// Package guard is a stub of pkg/internal/guard with the same API shape.
package guard

import "context"

type Fault struct{ What string }

func Go(what string, body func(), done func(*Fault)) {
	go func() {
		defer func() { _ = recover(); done(nil) }()
		body()
	}()
}

func Call(what string, fn func()) (f *Fault) {
	defer func() { _ = recover() }()
	fn()
	return nil
}

func CallIsolated(ctx context.Context, what string, fn func(), late func(*Fault)) *Fault {
	ch := make(chan struct{})
	go func() { defer close(ch); fn() }()
	<-ch
	return nil
}

type Worker struct{}

func NewWorker(what string, report func(*Fault)) *Worker { return &Worker{} }
func (w *Worker) Do(fn func()) *Fault                    { fn(); return nil }
