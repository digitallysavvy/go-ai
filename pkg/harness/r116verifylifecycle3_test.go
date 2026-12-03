package harness

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Verifier (round 116, verify-sweep-lifecycle3), CR-7: a step result that
// arrives after its waiter gave up (stepResultTimeout) must not be handed to
// the NEXT step's waiter: that step would report the previous step's text,
// tool calls and usage.
func TestR116VerifyLifecycle3StepSinkLateStepGoesToTheWrongStep(t *testing.T) {
	stepOf := func(n int) types.StepResult {
		return types.StepResult{StepNumber: n, Text: "step", Response: types.StepResponse{ID: "call-" + string(rune('0'+n))}}
	}
	var s stepSink
	_ = s.expect("call-0") // step 0 times out: its waiter is abandoned
	next := s.expect("call-1")
	s.deliver(stepOf(0)) // the late step 0 arrives while step 1 waits
	select {
	case got := <-next:
		t.Fatalf("step 1's waiter received step %d (a stale step)", got.StepNumber)
	default:
	}
	s.deliver(stepOf(1))
	select {
	case got := <-next:
		if got.StepNumber != 1 {
			t.Fatalf("step 1's waiter received step %d", got.StepNumber)
		}
	case <-time.After(time.Second):
		t.Fatal("step 1 never delivered after the stale step was dropped")
	}
}
