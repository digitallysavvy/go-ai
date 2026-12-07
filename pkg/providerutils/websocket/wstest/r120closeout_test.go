package wstest

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
)

// The faulting sources of CancelFaults count their Cancel calls before they
// fault, and idle until ctx ends.
func TestR120closeoutFaultySourcesCountThenFault(t *testing.T) {
	var calls atomic.Int32
	fire := func() { panic("boom") }
	for _, cancel := range []func(){
		func() { faultyAudio{&calls, fire}.Cancel(nil) },
		func() { faultyText{&calls, fire}.Cancel(nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("Cancel did not fault")
				}
			}()
			cancel()
		}()
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := (faultyAudio{&calls, runtime.Goexit}).Next(ctx); err == nil {
		t.Fatal("Next returned no error after ctx ended")
	}
	if _, err := (faultyText{&calls, runtime.Goexit}).Next(ctx); err == nil {
		t.Fatal("Next returned no error after ctx ended")
	}
}
