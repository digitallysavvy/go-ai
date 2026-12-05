package ordered

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// Round 120 closeout: the worker goroutines run under guard.Go. A panic in a call
// reaches the caller's goroutine as the very value the call panicked with (the
// first one wins), after every worker returned and with no further index
// started; a runtime.Goexit in a call ends the caller's goroutine the same way.
func TestR120closeoutRunReRaisesThePanicValue(t *testing.T) {
	want := errors.New("tool panicked")
	for _, limit := range []int{0, 2, 4} {
		var started atomic.Int32
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			Run(context.Background(), 8, limit, func(i int) error {
				started.Add(1)
				if i == 2 {
					panic(want)
				}
				return nil
			})
		}()
		if recovered != want { //nolint:errorlint // identity is the claim
			t.Fatalf("limit %d: recovered %v, want the panic value itself", limit, recovered)
		}
	}
}

func TestR120closeoutRunGoexitEndsTheCaller(t *testing.T) {
	ended := make(chan struct{})
	returned := make(chan struct{})
	go func() {
		defer close(ended)
		Run(context.Background(), 4, 4, func(i int) error {
			if i == 1 {
				runtime.Goexit()
			}
			return nil
		})
		close(returned)
	}()
	select {
	case <-ended:
	case <-time.After(60 * time.Second): // failure net only
		t.Fatal("HANG: Run never returned or ended the caller")
	}
	select {
	case <-returned:
		t.Fatal("Run returned as if every call had finished")
	default:
	}
}
