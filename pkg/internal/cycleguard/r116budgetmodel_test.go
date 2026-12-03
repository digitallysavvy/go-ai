package cycleguard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// The budget model for cycleguard's own entry points (round 116): CountJSON,
// the pre-pass of every typed walker, and its fresh-budget form JSONExceeds.

func r116budgetmodelEnv() adversarial.Env {
	return adversarial.Env{
		SetLimit: SetWorkLimitForTest,
		Track: func() func() []adversarial.BudgetView {
			stop := TrackBudgetsForTest()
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
	b := NewBudget(WorkLimit)
	rej := b.CountJSON(v)
	return adversarial.CallOutcome{Rejected: rej}
}

func r116budgetmodelJSONExceeds(v any) adversarial.CallOutcome {
	return adversarial.CallOutcome{Rejected: JSONExceeds(v, WorkLimit)}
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
		// JSONExceeds is CountJSON on a fresh budget: a sample is enough
		cfg.Exhaust, cfg.Random = nil, min(cfg.Random, 5000)
	}
}

func r116budgetmodelConfig() adversarial.ModelConfig {
	return adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostLight)
}

// The production defaults are what the doc says: 2^22 units, probe 65,536; the
// injected limit is restored by the function SetWorkLimitForTest returns.
func TestR116budgetmodelProductionDefaults(t *testing.T) {
	if WorkLimit != 1<<22 || budgetProbe != 65536 {
		t.Fatalf("WorkLimit = %d, budgetProbe = %d, want 4194304 and 65536", WorkLimit, budgetProbe)
	}
	check := func(what string, wantLimit, wantProbe int) {
		t.Helper()
		if l, p := WorkLimits(); l != wantLimit || p != wantProbe {
			t.Fatalf("%s: WorkLimits() = %d, %d, want %d, %d", what, l, p, wantLimit, wantProbe)
		}
		if b := NewBudget(WorkLimit); b.Limit() != wantLimit || b.probe != wantProbe {
			t.Fatalf("%s: NewBudget(WorkLimit) has limit %d, probe %d, want %d, %d", what, b.Limit(), b.probe, wantLimit, wantProbe)
		}
	}
	check("default", 1<<22, 65536)
	restore := SetWorkLimitForTest(6400)
	check("injected", 6400, 100)
	if b := NewBudget(1234); b.Limit() != 1234 {
		t.Fatalf("a budget with its own limit was changed by the hook: %d", b.Limit())
	}
	restore()
	check("restored", 1<<22, 65536)
	restore = SetWorkLimitForTest(1)
	check("limit 1", 1, 1)
	restore()
	check("restored again", 1<<22, 65536)
}

// A struct or array VALUE held by an interface is one box the interface words
// share: "level k = [3]any{below, below, below}" holds the box below three
// times, with no map, slice or pointer for the budget to see twice. The rule
// ("a value that meets a container twice and repeats more than the limit inside
// it") says it is shared; the walks have no address to tell and accept it. This
// test records that (the model leaves boxed kinds out of its P3 and ladders for
// that reason): it fails the day the mechanism sees boxes, and then the
// BoxedShared weight of the model becomes the default.
func TestR116budgetmodelBoxedValuesGap(t *testing.T) {
	defer SetWorkLimitForTest(1000)()
	for _, k := range []adversarial.RK{adversarial.RkEmbedPtr, adversarial.RkBox, adversarial.RkArr} {
		fan := map[adversarial.RK]int{adversarial.RkEmbedPtr: 2, adversarial.RkBox: 1, adversarial.RkArr: 3}[k]
		if fan < 2 {
			continue
		}
		depth := map[int]int{2: 16, 3: 10}[fan] // 2^16 or 3^10 values: small enough to walk
		r := adversarial.Ladder(k, depth, fan)
		w := adversarial.Weights{TextShift: 6, BoxedShared: true}
		if s := adversarial.SharedUnits(r, w); s <= 4*1000 {
			t.Fatalf("%v: the rule's SharedUnits = %d, expected a ladder past the limit", k, s)
		}
		b := NewBudget(WorkLimit)
		if b.CountJSON(adversarial.Shared(r)) {
			t.Errorf("%v: the budget now rejects a ladder of boxed values: remove the gap (model: BoxedShared by default, boxed ladders in P5)", k)
		}
	}
}

// Documented exemption: the output of a MarshalJSON counts one unit however
// large (the walk cannot see inside it), so a pointer whose MarshalJSON writes
// a large text, shared from many places, is not bounded by the budget.
type r116budgetmodelBig struct{ n int }

func (b *r116budgetmodelBig) MarshalJSON() ([]byte, error) {
	return json.Marshal(strings.Repeat("x", b.n))
}

func TestR116budgetmodelMarshalerOutputCountsOne(t *testing.T) {
	defer SetWorkLimitForTest(1000)()
	big := &r116budgetmodelBig{n: 1 << 20}
	places := make([]any, 2000)
	for i := range places {
		places[i] = big
	}
	b := NewBudget(WorkLimit)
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
	defer SetWorkLimitForTest(1000)()
	x := make([]any, 40)
	for i := range x {
		x[i] = string(make([]byte, 4096)) // 65 units each: 2,600 units
	}
	if !NewBudget(WorkLimit).CountJSON([]any{x, x}) {
		t.Error("two copies of a 2,600-unit container at a limit of 1,000 were accepted")
	}
	if NewBudget(WorkLimit).CountJSON([]any{x, append([]any(nil), x...)}) {
		t.Error("two distinct 2,600-unit containers were rejected")
	}
}
