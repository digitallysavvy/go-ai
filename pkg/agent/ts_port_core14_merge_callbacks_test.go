package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

// merge-callbacks.test.ts against mergeListener (toolloop.go). Not made: the
// first TS case (callbacks run in parallel and merged resolves after the slow
// one): mergeListener runs its two callbacks one after the other.
func TestTSPortCore14_MergeCallbacks(t *testing.T) {
	type event struct{ Value string }
	ctx := context.Background()

	// TS: packages/ai/src/util/merge-callbacks.test.ts :: mergeCallbacks > should ignore rejected callbacks
	// A panic stands in for the rejection.
	t.Run("should ignore rejected callbacks", func(t *testing.T) {
		var calls []string
		merged := mergeListener(
			func(_ context.Context, e event) {
				calls = append(calls, "first before reject: "+e.Value)
				panic(errors.New("callback error"))
			},
			func(_ context.Context, e event) { calls = append(calls, "second: "+e.Value) },
		)
		assert.NotPanics(t, func() { merged(ctx, event{"hello"}) })
		assert.Equal(t, []string{"first before reject: hello", "second: hello"}, calls)
	})

	// TS: packages/ai/src/util/merge-callbacks.test.ts :: mergeCallbacks > should ignore undefined callbacks
	t.Run("should ignore undefined callbacks", func(t *testing.T) {
		var calls []string
		merged := mergeListener(nil, func(_ context.Context, e event) { calls = append(calls, e.Value) })
		merged(ctx, event{"hello"})
		assert.Equal(t, []string{"hello"}, calls)
	})
}
