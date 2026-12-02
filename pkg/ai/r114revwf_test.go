package ai

import (
	"runtime"
	"testing"
	"time"
)

// r114waitPipeParked returns once a pipe goroutine is parked in the demand
// wait (the output has no reader, so the part the provider returned is held
// back). The scheduler state is observed, not guessed; 30 s is a hang net.
func r114waitPipeParked(t *testing.T, d *streamDemand) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for d.waiting.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the pipe never parked in the demand wait")
		}
		runtime.Gosched()
	}
}

// r114waitAudioCancelled waits for the pipe's failure path to cancel the
// caller's audio stream (it runs after the result promises are rejected).
func r114waitAudioCancelled(t *testing.T, audio *mockChanAudioStream) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second) // hang net
	for {
		if cancelled, _ := audio.wasCancelled(); cancelled {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("expected the audio stream to be cancelled after the mid-send cancellation")
		}
		runtime.Gosched()
	}
}
