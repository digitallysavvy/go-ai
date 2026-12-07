package agent

import (
	"context"
	"testing"
)

// Round 120: the merged listeners run through guard.Call: a panicking listener
// neither stops the other one nor reaches the caller (TS mergeCallbacks,
// Promise.allSettled).
func TestR120mcoreMergeListenerPanicDoesNotStopTheOther(t *testing.T) {
	ran := 0
	merged := mergeListener(
		func(context.Context, string) { panic("first listener") },
		func(context.Context, string) { ran++ },
	)
	merged(context.Background(), "event")
	if ran != 1 {
		t.Fatalf("the second listener ran %d times", ran)
	}
}
