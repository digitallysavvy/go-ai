package deepagents

import (
	"context"
	"testing"
	"time"
)

// A prompt whose context is already done never writes a start frame (TS: a
// pre-aborted turn settles in wireTurn). Written, the start races the abort and
// the bridge may run a turn nobody wants; that turn owes a terminal frame, and
// the next prompt would wait for it (abortedTurnGrace).
func TestPreCancelledPromptWritesNoStartAndOwesNothing(t *testing.T) {
	for i := 0; i < 100; i++ {
		conn := newR124conn(false)
		s, ch := r124session(t, conn)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		pc, err := r124prompt(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		r124done(t, pc)
		if !conn.waitFrame("abort", 5*time.Second) {
			t.Fatal("the abort was never written")
		}
		if fr := conn.got(); func() bool { _, _, starts := r124check(fr); return starts != 0 }() {
			t.Fatalf("iteration %d: frames %v: a start was written for a context that was already done", i, fr)
		}
		if ch.TurnDrain().Pending() {
			t.Fatalf("iteration %d: a terminal is owed for a turn that never started", i)
		}
	}
}
