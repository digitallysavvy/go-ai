package harness

import (
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep-lifecycle3: stepSink (waiting). One waiter at a time, set by
// completeStep before it pushes finish-step and cleared by the delivery.
func TestR116SweepLifecycle3StepSink(t *testing.T) {
	recv := func(ch <-chan types.StepResult) (types.StepResult, bool) {
		select {
		case s := <-ch:
			return s, true
		case <-time.After(3 * time.Second):
			return types.StepResult{}, false
		}
	}
	t.Run("deliver-without-waiter-neither-blocks-nor-panics", func(t *testing.T) {
		var s stepSink
		s.deliver(types.StepResult{StepNumber: 1})
		s.deliver(types.StepResult{StepNumber: 2})
		if s.waiting != nil {
			t.Fatal("a waiter appeared")
		}
	})
	t.Run("one-delivery-per-waiter-and-the-waiter-is-cleared", func(t *testing.T) {
		var s stepSink
		ch := s.expect("")
		s.deliver(types.StepResult{StepNumber: 1})
		s.deliver(types.StepResult{StepNumber: 2}) // no waiter: dropped, must not block on the full channel
		got, ok := recv(ch)
		if !ok || got.StepNumber != 1 {
			t.Fatalf("got %+v %v", got, ok)
		}
		if s.waiting != nil {
			t.Fatal("waiter not cleared by the delivery")
		}
		select {
		case extra := <-ch:
			t.Fatalf("second delivery reached the same waiter: %+v", extra)
		default:
		}
	})
	t.Run("a new expect replaces an abandoned waiter (step timed out)", func(t *testing.T) {
		var s stepSink
		abandoned := s.expect("")
		next := s.expect("")
		s.deliver(types.StepResult{StepNumber: 5})
		if got, ok := recv(next); !ok || got.StepNumber != 5 {
			t.Fatalf("next waiter got %+v %v", got, ok)
		}
		select {
		case <-abandoned:
			t.Fatal("abandoned waiter received a step")
		default:
		}
	})
	t.Run("concurrent-expect-and-deliver", func(t *testing.T) {
		var s stepSink
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				for j := 0; j < 500; j++ {
					ch := s.expect("")
					select {
					case <-ch:
					default:
					}
				}
			}()
			go func(i int) {
				defer wg.Done()
				for j := 0; j < 500; j++ {
					s.deliver(types.StepResult{StepNumber: i})
				}
			}(i)
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("blocked")
		}
	})
}
