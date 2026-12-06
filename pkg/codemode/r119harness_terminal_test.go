package codemode

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"runtime"
	"testing"
	"time"
)

// Class "a faulted run publishes a clean end" (round 119): a host tool that
// panics or ends its goroutine after doing its work is a failure for the caller
// of raceAgainstAbort, whether the caller already waits (the tool is released
// after the wait began) or arrives late (the tool is done before the wait).
func TestR119harnessRaceAgainstAbortFaultIsNeverSuccess(t *testing.T) {
	faults := map[string]func(){
		"panic":  func() { panic("r119") },
		"nil":    func() { panic(nil) },
		"goexit": func() { runtime.Goexit() },
	}
	for name, f := range faults {
		for _, late := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				release := make(chan struct{})
				started := make(chan struct{})
				fn := func() (string, error) {
					close(started)
					testwait.Recv(t, release)
					defer f() // the fault comes after the work, with a value ready
					return "result", nil
				}
				res := make(chan error, 1)
				run := func() {
					v, err := raceAgainstAbort(context.Background(), fn)
					if err == nil {
						res <- nil
						return
					}
					if v != "" {
						res <- context.DeadlineExceeded // a value with an error: never a half result
						return
					}
					res <- err
				}
				if late {
					close(release)
					go run()
				} else {
					go run()
					testwait.Wait(t, started)
					close(release)
				}
				select {
				case err := <-res:
					if err == nil {
						t.Fatal("a faulted host tool looked successful")
					}
					if err == context.DeadlineExceeded {
						t.Fatal("a faulted host tool returned a value")
					}
				case <-time.After(30 * time.Second): // failure net only
					t.Fatal("HANG")
				}
			})
		}
	}
}
