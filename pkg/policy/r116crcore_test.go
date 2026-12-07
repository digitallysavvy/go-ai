package policy

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
)

func r116crcoreEnv() adversarial.Env {
	return adversarial.Env{
		SetStepBound: cycleguard.SetStepBoundForTest,
		IsStepBound:  cycleguard.IsStepBound,
		SetLimit:     cycleguard.SetWorkLimitForTest,
		Track: func() func() []adversarial.BudgetView {
			stop := cycleguard.TrackBudgetsForTest()
			return func() []adversarial.BudgetView {
				var out []adversarial.BudgetView
				for _, b := range stop() {
					out = append(out, b)
				}
				return out
			}
		},
	}
}

type r116crcoreAllow struct{}

func (r116crcoreAllow) Evaluate(context.Context, string, any) (any, error) {
	return map[string]any{"type": "approved"}, nil
}

func r116crcoreCall(v any) adversarial.CallOutcome {
	c := newPolicyCaller(r116crcoreAllow{}, "p", time.Second, 0)
	_, err := c.call(context.Background(), v)
	return adversarial.CallOutcome{Err: err, Rejected: err != nil && strings.Contains(err.Error(), "too large once its shared values are expanded")}
}

// The budget model for the policy call: the size check runs before the copy.
func TestR116crcoreBudgetModelPolicyCall(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:      "policy.policyCaller.call",
		Covers:    []string{"pkg/policy.policyCaller.call"},
		Class:     adversarial.ClassMarshal,
		Weights:   adversarial.DefaultWeights,
		Positions: []adversarial.Position{{Name: "input", Call: r116crcoreCall}},
		Equal: func(x, y adversarial.CallOutcome) bool {
			return x.Rejected == y.Rejected && (x.Err == nil) == (y.Err == nil)
		},
	}
	adversarial.RunModel(t, a, r116crcoreEnv(), adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostLight)).Report(t, a.Name)
}

func TestR116crcoreSnapshotBoxedLadder(t *testing.T) {
	for _, rung := range []string{"boxN2", "arr2", "anon"} {
		v := vboracle.Ladder(rung, 40, 2)
		done := make(chan struct{})
		go func() { defer close(done); _, _ = snapshotPolicyInput(v) }()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: snapshotPolicyInput did not finish", rung)
		}
	}
}
