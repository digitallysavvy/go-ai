package agent

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
)

// Go behavior for TS case 8cd235384ce8 (ruling 52, K12).
func TestTSPortCodexSmallMergeCallbacksSequentialPin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		type event struct{ Value string }
		var mu sync.Mutex
		var calls []string
		record := func(s string) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, s)
		}
		snapshot := func() []string {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(calls)
		}
		release := make(chan struct{})
		merged := mergeListener(
			mergeListener(func(_ context.Context, e event) {
				record("first start: " + e.Value)
				<-release
				record("first end")
			}, nil),
			mergeListener(func(context.Context, event) {
				record("second before throw")
				panic(errors.New("callback error"))
			}, func(_ context.Context, e event) {
				record("third: " + e.Value)
			}),
		)

		done := make(chan struct{})
		go func() {
			defer close(done)
			merged(t.Context(), event{Value: "hello"})
		}()
		synctest.Wait()
		record("after call")
		select {
		case <-done:
			t.Error("merged callback returned before the first listener settled")
		default:
		}
		if got, want := snapshot(), []string{"first start: hello", "after call"}; !slices.Equal(got, want) {
			t.Errorf("before release = %q, want %q", got, want)
		}
		close(release)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Error("merged callback did not settle")
		}
		if got, want := snapshot(), []string{"first start: hello", "after call", "first end", "second before throw", "third: hello"}; !slices.Equal(got, want) {
			t.Errorf("after release = %q, want %q", got, want)
		}
	})
}
