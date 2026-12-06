package cycleguard_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The budget model for cycleguard's own entry points (round 116): CountJSON,
// the pre-pass of every typed walker, and its fresh-budget form cycleguard.JSONExceeds.

func r116budgetmodelEnv() adversarial.Env {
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

func r116budgetmodelCountJSON(v any) adversarial.CallOutcome {
	b := cycleguard.NewBudget(cycleguard.WorkLimit)
	rej := b.CountJSON(v)
	return adversarial.CallOutcome{Rejected: rej}
}

func r116budgetmodelJSONExceeds(v any) adversarial.CallOutcome {
	return adversarial.CallOutcome{Rejected: cycleguard.JSONExceeds(v, cycleguard.WorkLimit)}
}

func TestR116budgetmodelCountJSON(t *testing.T) {
	cfg := r116budgetmodelConfig()
	for _, a := range []adversarial.BudgetAdapter{{
		Name:      "cycleguard.Budget.CountJSON",
		Covers:    []string{"pkg/internal/cycleguard.Budget.CountJSON", "pkg/internal/cycleguard.jsonWalk.walk"},
		Class:     adversarial.ClassMarshal,
		Weights:   adversarial.DefaultWeights,
		Positions: []adversarial.Position{{Name: "value", Call: r116budgetmodelCountJSON}},
	}, {
		Name:      "cycleguard.JSONExceeds",
		Class:     adversarial.ClassMarshal,
		Weights:   adversarial.DefaultWeights,
		Positions: []adversarial.Position{{Name: "value", Call: r116budgetmodelJSONExceeds}},
	}} {
		adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
		// cycleguard.JSONExceeds is CountJSON on a fresh budget: a sample is enough
		cfg.Exhaust, cfg.Random = nil, min(cfg.Random, 5000)
	}
}

func r116budgetmodelConfig() adversarial.ModelConfig {
	return adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostLight)
}

// The production defaults are what the doc says: 2^22 units, probe 65,536; the
// injected limit is restored by the function cycleguard.SetWorkLimitForTest returns.
func TestR116budgetmodelProductionDefaults(t *testing.T) {
	if cycleguard.WorkLimit != 1<<22 || cycleguard.BudgetProbe != 65536 {
		t.Fatalf("WorkLimit = %d, cycleguard.BudgetProbe = %d, want 4194304 and 65536", cycleguard.WorkLimit, cycleguard.BudgetProbe)
	}
	check := func(what string, wantLimit, wantProbe int) {
		t.Helper()
		if l, p := cycleguard.WorkLimits(); l != wantLimit || p != wantProbe {
			t.Fatalf("%s: cycleguard.WorkLimits() = %d, %d, want %d, %d", what, l, p, wantLimit, wantProbe)
		}
		if b := cycleguard.NewBudget(cycleguard.WorkLimit); b.Limit() != wantLimit || cycleguard.BudgetProbeOf(b) != wantProbe {
			t.Fatalf("%s: cycleguard.NewBudget(cycleguard.WorkLimit) has limit %d, probe %d, want %d, %d", what, b.Limit(), cycleguard.BudgetProbeOf(b), wantLimit, wantProbe)
		}
	}
	check("default", 1<<22, 65536)
	restore := cycleguard.SetWorkLimitForTest(6400)
	check("injected", 6400, 100)
	if b := cycleguard.NewBudget(1234); b.Limit() != 1234 {
		t.Fatalf("a budget with its own limit was changed by the hook: %d", b.Limit())
	}
	restore()
	check("restored", 1<<22, 65536)
	restore = cycleguard.SetWorkLimitForTest(1)
	check("limit 1", 1, 1)
	restore()
	check("restored again", 1<<22, 65536)
}

// Documented exemption: the output of a MarshalJSON counts one unit however
// large (the walk cannot see inside it), so a pointer whose MarshalJSON writes
// a large text, shared from many places, is not bounded by the budget.
type r116budgetmodelBig struct{ n int }

func (b *r116budgetmodelBig) MarshalJSON() ([]byte, error) {
	return json.Marshal(strings.Repeat("x", b.n))
}

func TestR116budgetmodelMarshalerOutputCountsOne(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(1000)()
	big := &r116budgetmodelBig{n: 1 << 20}
	places := make([]any, 2000)
	for i := range places {
		places[i] = big
	}
	b := cycleguard.NewBudget(cycleguard.WorkLimit)
	if b.CountJSON(places) {
		t.Fatalf("a marshaler shared from 2,000 places was rejected: its output is counted as one unit (exemption)")
	}
	if b.Total() > 2*len(places)+10 {
		t.Fatalf("the marshaler's output was counted: %d units", b.Total())
	}
}

// A container first met before the probe is remembered: two copies of a large
// container at the start of a value are a re-entry of work past the limit (the
// budget used to record identities only after the probe, so the second copy was
// "the first").
func TestR116budgetmodelContainerMetBeforeTheProbeIsRemembered(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(1000)()
	x := make([]any, 40)
	for i := range x {
		x[i] = string(make([]byte, 4096)) // 65 units each: 2,600 units
	}
	if !cycleguard.NewBudget(cycleguard.WorkLimit).CountJSON([]any{x, x}) {
		t.Error("two copies of a 2,600-unit container at a limit of 1,000 were accepted")
	}
	if cycleguard.NewBudget(cycleguard.WorkLimit).CountJSON([]any{x, append([]any(nil), x...)}) {
		t.Error("two distinct 2,600-unit containers were rejected")
	}
}
