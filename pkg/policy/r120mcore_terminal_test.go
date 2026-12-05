package policy

// Round 120 (migration slice mcore): the policy evaluation goroutine and the
// approval boundary publish their result in the done of their guard, after the
// fault is recorded: a client or approval function that faults with a panic
// value whose text is made late is a denial, never an approval, whatever the
// value.

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r120mcSlowPanic struct{ consumerDone <-chan struct{} }

func (p r120mcSlowPanic) Error() string {
	select {
	case <-p.consumerDone:
	case <-time.After(2 * time.Second):
	}
	return "r120mcore slow panic value"
}

func r120mcValues() []panicvals.Value {
	values := []panicvals.Value{{Name: "slow"}}
	return append(values, panicvals.All()...)
}

func TestR120mcorePolicyFaultIsNeverAnApproval(t *testing.T) {
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "1", ToolName: "a"}}
	for _, pv := range r120mcValues() {
		pv := pv
		t.Run("client/"+pv.Name, func(t *testing.T) {
			t.Parallel()
			consumerDone := make(chan struct{})
			var v any = r120mcSlowPanic{consumerDone}
			if pv.Name != "slow" {
				v = pv.V
			}
			client := r117policyClient(func(context.Context, string, any) (any, error) { panic(v) })
			c := newPolicyCaller(client, "p", -1, 0)
			res, err := c.call(context.Background(), 1)
			close(consumerDone)
			if err == nil {
				t.Fatalf("a panicking client produced %v", res)
			}
			if got := OPAPolicy(client, OPAPolicyOptions{Path: "p", Timeout: -1})(args); got.Status == types.ToolApprovalStatusApproved {
				t.Fatalf("OPAPolicy approved after a panicking client: %+v", got)
			}
		})
		t.Run("approval/"+pv.Name, func(t *testing.T) {
			t.Parallel()
			consumerDone := make(chan struct{})
			var v any = r120mcSlowPanic{consumerDone}
			if pv.Name != "slow" {
				v = pv.V
			}
			f := Shadow(types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic(v) }), ShadowOptions{Enforce: true})
			got := f(args)
			close(consumerDone)
			if got.Status != types.ToolApprovalStatusDenied {
				t.Fatalf("a panicking approval function is not a denial: %+v", got)
			}
		})
	}
}
