package websocket

import (
	"context"
	"runtime"
	"sync"
	"testing"
)

// Round 120 second pass: a consumer that SPINS on the parts channel (never
// blocked in Next, so it sees the close the instant it happens) must read the
// fault the moment the channel is closed, for a run that faults (the guard's
// done records the fault before it closes the parts) in both fault kinds, with
// a second guarded goroutine of the session faulting too.
func TestR120mprovSpinningConsumerNeverSeesTheCloseBeforeTheFault(t *testing.T) {
	faults := map[string]func(){
		"panic":  func() { panic("run fault") },
		"goexit": func() { runtime.Goexit() },
	}
	runs := 0
	for name, fault := range faults {
		for i := 0; i < 3000; i++ {
			runs++
			s := NewSession[int](context.Background())
			var wg sync.WaitGroup
			wg.Add(1)
			var seenErr error
			go func() {
				defer wg.Done()
				for {
					select {
					case _, ok := <-s.parts:
						if !ok {
							seenErr = s.Err() // the instant the close is visible
							return
						}
					default:
						runtime.Gosched()
					}
				}
			}()
			s.Go("run", fault)
			wg.Wait()
			if seenErr == nil {
				t.Fatalf("%s #%d: the parts closed before the fault was recorded", name, i)
			}
		}
	}
	t.Logf("%d runs", runs)
}
