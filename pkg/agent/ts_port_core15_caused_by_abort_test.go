package agent

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/ai/src/util/is-caused-by-abort.test.ts (ai@7.0.187).
//
// The TS helper isCausedByAbort is used in one place, ToolLoopAgent.generate:
// when generate throws, onError is called unless isCausedByAbort(error) or the
// abortSignal is aborted. Go has no separate helper: the same decision is
// inline in ToolLoopAgent.Generate (toolloop.go: ErrorHandler is skipped for
// errors.Is(err, context.Canceled / DeadlineExceeded)). The cases therefore run
// through Generate with a model that fails with the TS input error and assert
// whether ErrorHandler was called: "returns true" is "ErrorHandler not called",
// "returns false" is "ErrorHandler called once".
//
// Input mapping: TS DOMException AbortError is context.Canceled and TimeoutError
// is context.DeadlineExceeded; `new Error('wrapped', {cause})` is
// fmt.Errorf("wrapped: %w", err). The calling context stays live (TS abortSignal
// is not aborted) so only the error decides.

func tsPC15WrapAbort(err error, times int) error {
	for i := 0; i < times; i++ {
		err = fmt.Errorf("wrapped: %w", err)
	}
	return err
}

// tsPC15ErrorHandlerCalls runs Generate with a model that fails with err and
// returns how many times the agent's ErrorHandler was called.
func tsPC15ErrorHandlerCalls(t *testing.T, err error) int {
	t.Helper()
	calls := 0
	zero := 0
	a := NewToolLoopAgent(AgentConfig{
		Model: &testutil.MockLanguageModel{
			DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				return nil, err
			},
		},
		MaxRetries:   &zero,
		ErrorHandler: func(ctx context.Context, e error) { calls++ },
	})
	if _, got := a.Generate(context.Background(), AgentGenerateOptions{Prompt: "Hello"}); got == nil {
		t.Fatalf("Generate did not fail")
	}
	return calls
}

func TestTSPortCore15_IsCausedByAbort(t *testing.T) {
	// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return true for an abort error
	t.Run("should return true for an abort error", func(t *testing.T) {
		if n := tsPC15ErrorHandlerCalls(t, context.Canceled); n != 0 {
			t.Errorf("ErrorHandler called %d times, want 0", n)
		}
	})
	// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return true for a timeout error
	t.Run("should return true for a timeout error", func(t *testing.T) {
		if n := tsPC15ErrorHandlerCalls(t, context.DeadlineExceeded); n != 0 {
			t.Errorf("ErrorHandler called %d times, want 0", n)
		}
	})
	// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return true for an abort error wrapped as the cause
	t.Run("should return true for an abort error wrapped as the cause", func(t *testing.T) {
		if n := tsPC15ErrorHandlerCalls(t, tsPC15WrapAbort(context.Canceled, 1)); n != 0 {
			t.Errorf("ErrorHandler called %d times, want 0", n)
		}
	})
	// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return true for a timeout error wrapped as the cause
	t.Run("should return true for a timeout error wrapped as the cause", func(t *testing.T) {
		if n := tsPC15ErrorHandlerCalls(t, tsPC15WrapAbort(context.DeadlineExceeded, 1)); n != 0 {
			t.Errorf("ErrorHandler called %d times, want 0", n)
		}
	})
	// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return true for an abort error nested 4 causes deep
	t.Run("should return true for an abort error nested 4 causes deep", func(t *testing.T) {
		if n := tsPC15ErrorHandlerCalls(t, tsPC15WrapAbort(context.Canceled, 4)); n != 0 {
			t.Errorf("ErrorHandler called %d times, want 0", n)
		}
	})
	// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return false for a regular error
	t.Run("should return false for a regular error", func(t *testing.T) {
		if n := tsPC15ErrorHandlerCalls(t, errors.New("failed")); n != 1 {
			t.Errorf("ErrorHandler called %d times, want 1", n)
		}
	})
	// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return false for a regular error with a non-error cause
	t.Run("should return false for a regular error with a non-error cause", func(t *testing.T) {
		// TS cause is the string 'reason'. A Go error cannot carry a non-error
		// cause in its chain; the nearest input is an error whose text embeds
		// the reason without wrapping it (fmt %v).
		if n := tsPC15ErrorHandlerCalls(t, fmt.Errorf("failed: %v", "reason")); n != 1 {
			t.Errorf("ErrorHandler called %d times, want 1", n)
		}
	})
}
