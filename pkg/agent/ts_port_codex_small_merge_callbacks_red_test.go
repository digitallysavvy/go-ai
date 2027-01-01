//go:build tsportred

package agent

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
)

// TS: packages/ai/src/util/merge-callbacks.test.ts :: mergeCallbacks > should invoke callbacks in parallel, wait for them to settle, and continue after errors
func TestTSPortCodexSmallMergeCallbacksWaitsForAll(t *testing.T) {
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
		firstStarted := make(chan struct{})
		secondStarted := make(chan struct{})
		release := make(chan struct{})
		merged := mergeListener(
			mergeListener(func(_ context.Context, e event) {
				record("first start: " + e.Value)
				close(firstStarted)
				<-release
				record("first end")
			}, nil),
			mergeListener(func(context.Context, event) {
				<-firstStarted
				record("second before throw")
				close(secondStarted)
				panic(errors.New("callback error"))
			}, func(_ context.Context, e event) {
				<-secondStarted
				record("third: " + e.Value)
			}),
		)

		done := make(chan struct{})
		go func() { defer close(done); merged(t.Context(), event{Value: "hello"}) }()
		synctest.Wait()
		record("after call")
		select {
		case <-done:
			t.Error("merged callback returned before the first listener settled")
		default:
		}
		if got, want := snapshot(), []string{"first start: hello", "second before throw", "third: hello", "after call"}; !slices.Equal(got, want) {
			t.Errorf("before release = %q, want %q", got, want)
		}
		close(release)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Error("merged callback did not settle")
		}
		if got, want := snapshot(), []string{"first start: hello", "second before throw", "third: hello", "after call", "first end"}; !slices.Equal(got, want) {
			t.Errorf("after release = %q, want %q", got, want)
		}
	})
}
