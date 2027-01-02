package cycleguard_test

import (
	"fmt"
	"math"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// r115budgetWalk is a copy walker over map[string]any / []any: one unit of
// work per value, Enter / Leave per container. It stops when the budget is
// exceeded and reports whether it did.
func r115budgetWalk(b *cycleguard.Budget, v any) (exceeded bool) {
	exceeded, _ = r115budgetWalkCounted(b, v)
	return exceeded
}

// r115budgetWalkCounted is the walk of the product walkers (ruling 43): a
// map or slice visited cleanly is remembered (Budget.Remember) and a re-visit
// is charged from the memo (Budget.Reuse) instead of walked again. visits is
// the number of values the walk entered.
func r115budgetWalkCounted(b *cycleguard.Budget, v any) (exceeded bool, visits int) {
	var walk func(v any, depth int) bool
	walk = func(v any, depth int) bool {
		visits++
		b.Work(1)
		tok := b.Enter(v)
		defer b.Leave(tok)
		if b.Exceeded() {
			return true
		}
		switch v.(type) {
		case map[string]any, []any:
		default:
			return false
		}
		if _, ok := b.Reuse(tok, cycleguard.MemoCountJSON, depth); ok {
			return b.Exceeded()
		}
		switch x := v.(type) {
		case map[string]any:
			for _, c := range x {
				if walk(c, depth+1) {
					return true
				}
			}
		case []any:
			for _, c := range x {
				if walk(c, depth+1) {
					return true
				}
			}
		}
		b.Remember(tok, cycleguard.MemoCountJSON, depth, nil)
		return false
	}
	return walk(v, 0), visits
}

// A plain tree is never exceeded, at any size, even far past the limit.
func TestR115budgetPlainTreeNeverExceeded(t *testing.T) {
	tree := make([]any, 0, 800000)
	for i := 0; i < 800000; i++ {
		tree = append(tree, map[string]any{"k": []any{i, "s", map[string]any{"z": 1}}})
	}
	for _, limit := range []int{100, 1 << 12, cycleguard.WorkLimit} {
		b := cycleguard.NewBudget(limit)
		if r115budgetWalk(b, tree) || b.Exceeded() || b.Reentered() || b.Repeated() != 0 {
			t.Fatalf("limit %d: plain tree of %d units: exceeded %v reentered %v repeated %d", limit, b.Total(), b.Exceeded(), b.Reentered(), b.Repeated())
		}
		if b.Total() <= limit {
			t.Fatalf("limit %d: tree of %d units does not pass the limit", limit, b.Total())
		}
	}
}

// Modest sharing is never exceeded: one object referenced from 1,000 places,
// and a large tree that shares one small object.
func TestR115budgetModestSharingNeverExceeded(t *testing.T) {
	for _, c := range []int{10, 100, 1000} {
		obj := map[string]any{}
		for i := 0; i < c; i++ {
			obj[fmt.Sprintf("k%d", i)] = map[string]any{"type": "string", "n": i}
		}
		places := make([]any, 1000)
		for i := range places {
			places[i] = obj
		}
		b := cycleguard.NewBudget(cycleguard.WorkLimit)
		if r115budgetWalk(b, places) {
			t.Fatalf("%d-map object from 1,000 places: exceeded after %d units (repeated %d)", c, b.Total(), b.Repeated())
		}
		if c >= 100 && (!b.Reentered() || b.Repeated() < 500*3*c) { // below the probe (65,536 units) nothing is recorded
			t.Fatalf("%d-map object: reentered %v repeated %d: the sharing was not seen", c, b.Reentered(), b.Repeated())
		}
	}
	// a big tree with one small shared object: only the object repeats
	small := map[string]any{"a": 1}
	big := make([]any, 0, 1<<20)
	for i := 0; i < 1<<20; i++ {
		big = append(big, map[string]any{"i": i, "s": small})
	}
	b := cycleguard.NewBudget(cycleguard.WorkLimit)
	if r115budgetWalk(b, big) {
		t.Fatalf("a 1M-map tree sharing one small map was rejected after %d units", b.Total())
	}
}

// A ladder is exceeded after bounded work, whatever the number of levels, and
// the work at 2x the levels is the work at 1x (no growth with the depth).
func TestR115budgetLaddersExceededAfterBoundedWork(t *testing.T) {
	for _, l := range []string{"map", "slice"} {
		l := l
		adversarial.AssertLinearSteps(t, "Budget", l, 24, 2*cycleguard.WorkLimit, func(levels int) int {
			b := cycleguard.NewBudget(cycleguard.WorkLimit)
			var v any
			if l == "map" {
				v = adversarial.LadderMap(levels)
			} else {
				v = adversarial.LadderSlice(levels)
			}
			exceeded, visits := r115budgetWalkCounted(b, v)
			if !exceeded {
				t.Fatalf("%s ladder of %d levels not exceeded", l, levels)
			}
			// the memo bound of platform-1: the probe plus a few visits per level
			t.Logf("%s ladder of %d levels: %d values visited, %d units charged", l, levels, visits, b.Total())
			if bound := 4*cycleguard.BudgetProbe + 64*levels; visits > bound {
				t.Fatalf("%s ladder of %d levels: %d values visited, bound %d", l, levels, visits, bound)
			}
			return b.Total()
		})
	}
	for _, k := range []int{24, 30, 40, 60} {
		b := cycleguard.NewBudget(cycleguard.WorkLimit)
		if !r115budgetWalk(b, adversarial.LadderMap(k)) {
			t.Fatalf("%d levels not exceeded", k)
		}
		if b.Total() > cycleguard.WorkLimit+cycleguard.WorkLimit/8 {
			t.Fatalf("%d levels: %d units before rejection, want at most the limit + slack (%d)", k, b.Total(), cycleguard.WorkLimit+cycleguard.WorkLimit/8)
		}
	}
}

// The counters saturate: a 60-level ladder at a limit near the maximum of a
// 32-bit int neither overflows nor goes negative (satAdd over int32 is the
// isolation test of the 32-bit arithmetic; go test cannot execute 386 / arm
// on the development machine).
func TestR115budgetSaturatingAddInt32(t *testing.T) {
	const max32 = math.MaxInt32
	pts := []int{0, 1, 2, max32 / 2, max32 - 2, max32 - 1, max32}
	for _, a := range pts {
		for _, b := range pts {
			got := cycleguard.SatAdd(a, b, max32)
			want := int64(a) + int64(b)
			if want > max32 {
				want = max32
			}
			if int64(got) != want || got < 0 || got > max32 {
				t.Fatalf("cycleguard.SatAdd(%d, %d, int32 max) = %d, want %d", a, b, got, want)
			}
		}
	}
	// the cycleguard.Budget itself at counters beyond int32 range, as on a 64-bit int
	b := cycleguard.NewBudget(cycleguard.WorkLimit)
	cycleguard.SetBudgetWork(b, math.MaxInt-1)
	b.Work(1 << 30)
	if b.Total() != math.MaxInt {
		t.Fatalf("Total = %d after saturating", b.Total())
	}
}

// Repeated counts the outermost re-visit only; an unpaired container (no
// re-entry) never exceeds; a nil cycleguard.Budget is no limit.
func TestR115budgetRepeatedAndNil(t *testing.T) {
	inner := map[string]any{"x": 1}
	outer := map[string]any{"in": inner}
	b := cycleguard.NewBudget(1 << 20)
	cycleguard.SetBudgetProbe(b, 0)
	for i := 0; i < 2; i++ {
		tok := b.Enter(outer)
		b.Work(1)
		tok2 := b.Enter(inner)
		b.Work(1)
		b.Leave(tok2)
		b.Leave(tok)
	}
	// second round: outer re-entered (1 + inner 1), inner nested: not counted twice
	if got := b.Repeated(); got != 2 {
		t.Fatalf("Repeated = %d, want 2 (outermost re-visit only)", got)
	}
	var nilBudget *cycleguard.Budget
	nilBudget.Work(5)
	if nilBudget.Exceeded() || nilBudget.Total() != 0 || nilBudget.Repeated() != 0 || nilBudget.Reentered() {
		t.Fatal("nil budget must be no limit")
	}
	nilBudget.Leave(nilBudget.Enter(inner))
	if nilBudget.CountJSON(adversarial.LadderPtr(40)) {
		t.Fatal("nil budget exceeded")
	}
}

// CountJSON reports a typed ladder after bounded work and feeds the same
// pair a walker feeds.
func TestR115budgetCountJSONBoundedWork(t *testing.T) {
	for _, l := range adversarial.Ladders {
		l := l
		adversarial.AssertLinearSteps(t, "CountJSON", l.Name, 24, 2*cycleguard.WorkLimit, func(levels int) int {
			b := cycleguard.NewBudget(cycleguard.WorkLimit)
			if !b.CountJSON(l.Build(levels)) {
				t.Fatalf("%s ladder of %d levels not exceeded", l.Name, levels)
			}
			return b.Total()
		})
	}
	if cycleguard.JSONExceeds(adversarial.LadderPtr(4), cycleguard.WorkLimit) {
		t.Fatal("a 4-level ladder is not exceeded")
	}
	_ = reflect.TypeOf
}
