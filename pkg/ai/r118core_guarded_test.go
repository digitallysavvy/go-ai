package ai

// Round 118 core: the contract of guard.Go as the SDK sites use it, over every way fn can end and
// every kind of panic value. done runs exactly once, on the new goroutine,
// with nil only when fn returned; the message names what, and a panic value whose own methods panic does not stop done.

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r118gPanicStringer struct{}

func (r118gPanicStringer) String() string { panic("String panics") }

type r118gPanicError struct{}

func (r118gPanicError) Error() string { panic("Error panics") }

type r118gGoexitError struct{}

func (r118gGoexitError) Error() string { runtime.Goexit(); return "" }

func TestR118coreGoGuardedContract(t *testing.T) {
	kinds := map[string]func(){
		"return":            func() {},
		"panic-error":       func() { panic(errors.New("e")) },
		"panic-string":      func() { panic("s") },
		"panic-nil":         func() { panic(nil) },
		"panic-int":         func() { panic(42) },
		"panic-stringer":    func() { panic(r118gPanicStringer{}) },
		"panic-error-value": func() { panic(r118gPanicError{}) },
		"panic-goexit-err":  func() { panic(r118gGoexitError{}) },
		"panic-error-ptr":   func() { var e *r118gPanicError; panic(e) },
		"goexit":            func() { runtime.Goexit() },
		"goexit-in-defer":   func() { defer runtime.Goexit(); panic("then goexit") },
		"nested-recover":    func() { defer func() { _ = recover() }(); panic("inner") },
	}
	for name, fn := range kinds {
		name, fn := name, fn
		t.Run(name, func(t *testing.T) {
			snap := gosnap.Take()
			var calls atomic.Int32
			got := make(chan error, 2)
			guard.Go("thing", fn, func(f *guard.Fault) {
				calls.Add(1)
				got <- faultErr(f)
			})
			var err error
			select {
			case err = <-got:
			case <-time.After(20 * time.Second):
				t.Fatal("done was never called")
			}
			snap.Settled(t)
			if n := calls.Load(); n != 1 {
				t.Fatalf("done called %d times", n)
			}
			if name == "return" || name == "nested-recover" {
				if err != nil {
					t.Fatalf("returned normally but err = %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("fn did not return normally but err is nil")
			}
			if !strings.HasPrefix(err.Error(), "thing ") {
				t.Errorf("message %q does not name what", err.Error())
			}
		})
	}
}

// A guarded Next read (the stream reader) gives exactly one result for every
// way Next can end, including a panic value whose own text ends the goroutine.
func TestR118coreReadStreamNextSendsOneResult(t *testing.T) {
	kinds := map[string]func() (*provider.StreamChunk, error){
		"return-chunk":     func() (*provider.StreamChunk, error) { return &provider.StreamChunk{}, nil },
		"return-error":     func() (*provider.StreamChunk, error) { return nil, errors.New("e") },
		"panic-string":     func() (*provider.StreamChunk, error) { panic("s") },
		"panic-nil":        func() (*provider.StreamChunk, error) { panic(nil) },
		"panic-stringer":   func() (*provider.StreamChunk, error) { panic(r118gPanicStringer{}) },
		"panic-goexit-err": func() (*provider.StreamChunk, error) { panic(r118gGoexitError{}) },
		"goexit":           func() (*provider.StreamChunk, error) { runtime.Goexit(); return nil, nil },
	}
	for name, next := range kinds {
		name, next := name, next
		t.Run(name, func(t *testing.T) {
			snap := gosnap.Take()
			rd := &streamNextReader{stream: r118nextStream{next}, w: guard.NewWorker("stream Next", nil)}
			rd.call = rd.next
			defer rd.w.Close()
			got := make(chan bool, 1)
			go func() {
				r, f := rd.read(context.Background(), nil)
				got <- f != nil || r.err != nil
			}()
			select {
			case failed := <-got:
				if failing := name != "return-chunk"; failing != failed {
					t.Fatalf("failed = %v for %s", failed, name)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("no result")
			}
			rd.w.Close()
			snap.Settled(t)
		})
	}
}

type r118nextStream struct {
	next func() (*provider.StreamChunk, error)
}

func (s r118nextStream) Next() (*provider.StreamChunk, error) { return s.next() }
func (s r118nextStream) Err() error                           { return nil }
func (s r118nextStream) Close() error                         { return nil }
