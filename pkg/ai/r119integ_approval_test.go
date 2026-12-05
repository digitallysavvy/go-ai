package ai

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 119 integration: the approval boundary (guard.CallIsolated, core C2) recovers an approval
// function's panic on a goroutine the SDK starts and builds the denial reason
// from the panic value. A value whose Error / String calls runtime.Goexit used
// to end that goroutine inside the deferred recover, before its send: the
// waiter hung until ctx (for ever with a background ctx). Every kind of
// hostile panic value must give a denial, with no ctx needed.
func TestR119integApprovalPanicValueText(t *testing.T) {
	for _, pv := range panicvals.All() {
		t.Run(pv.Name, func(t *testing.T) {
			type res struct {
				r   types.ToolApprovalResult
				err error
			}
			got := make(chan res, 1)
			go func() {
				var out types.ToolApprovalResult
				r, err := out, error(nil)
				if f := guard.CallIsolated(context.Background(), approvalWhat, func() { panic(pv.V) }, nil); f != nil {
					r, err = approvalFaultOutcome("probe", f)
				}
				got <- res{r, err}
			}()
			select {
			case g := <-got:
				if g.err != nil || g.r.Status != types.ToolApprovalStatusDenied || g.r.Reason == nil {
					t.Fatalf("want a denial with a reason, got %+v err=%v", g.r, g.err)
				}
			case <-time.After(30 * time.Second): // failure net only
				t.Fatal("no result for a panic value whose text method misbehaves (the recovering goroutine ended)")
			}
		})
	}
}
