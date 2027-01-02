package workflow

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Fixed by core-13 in pkg/workflow (ruling 50): was red: TS resolveTimeoutSettings rounds a fractional total timeout
// up (100.5 ms becomes 101 ms, workflow-agent-timeout.ts), so the total
// deadline fires at 101 ms. Go passes the duration on unchanged
// (pkg/ai/timeout.go:223 context.WithTimeoutCause(ctx, *tc.Total)), so the
// call is aborted at 100.5 ms.

// Second port of the TS case packages/workflow/src/workflow-agent-timeout.test.ts :: resolveTimeoutSettings > rounds a fractional total timeout up
// (its directive is on TestV060core13WorkflowFractionalTotalRoundsUp, v060core13_fractional_total_test.go).
//
// The number shorthand (resolveTimeoutSettings(100.5)) has no Go form and is
// split off as #numeric; the object form is asserted, at the model call.
func TestTSPortWf3TimeoutSettingsFractionalTotalRoundsUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := wf3mctStart(t, context.Background(), nil, &ai.TimeoutConfig{Total: wf3tmoDur(100.5)})
		synctest.Wait()
		wf3mctAdvance(100*time.Millisecond + 500*time.Microsecond)
		if err := r.ctx(t).Err(); err != nil {
			t.Fatalf("model call aborted at 100.5 ms (%v), want the total deadline at 101 ms", err)
		}
		wf3mctAdvance(500 * time.Microsecond)
		if r.ctx(t).Err() == nil {
			t.Fatal("model call is not aborted at 101 ms")
		}
		r.wait(t)
	})
}
