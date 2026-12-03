package harness

import (
	"fmt"
	"math/rand"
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

// Pass 2 over the guard: generated sequences of expect (each step id once, in
// order) and deliver (any step id, any number of times, late or early). A
// waiter gets exactly the step with its own id, once, never another; a
// delivery with no matching waiter is dropped; nothing blocks.
func TestR116VerifyLifecycle3StepSinkGenerated(t *testing.T) {
	for seed := int64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		var s stepSink
		nextStep := 0
		type waiter struct {
			id string
			ch <-chan types.StepResult
		}
		var waiters []waiter
		for op := 0; op < 40; op++ {
			if rng.Intn(3) == 0 {
				id := fmt.Sprintf("c-%d", nextStep)
				waiters = append(waiters, waiter{id, s.expect(id)})
				nextStep++
			} else if nextStep > 0 {
				k := rng.Intn(nextStep)
				s.deliver(types.StepResult{StepNumber: k, Response: types.StepResponse{ID: fmt.Sprintf("c-%d", k)}})
			}
		}
		for i, w := range waiters {
			select {
			case got := <-w.ch:
				if got.Response.ID != w.id {
					t.Fatalf("seed %d: waiter %s got step %s", seed, w.id, got.Response.ID)
				}
				select {
				case extra := <-w.ch:
					t.Fatalf("seed %d: waiter %s got a second step %s", seed, w.id, extra.Response.ID)
				default:
				}
			default:
				_ = i // no delivery for this waiter: fine (it times out in the driver)
			}
		}
	}
}
