package cycleguard

import (
	"math"
	"reflect"
	"testing"
)

// Work ignores a non-positive count: a negative count must not lower the total.
// Kills budget.go Budget.Work `n <= 0` -> `n <= -1`.
func TestR116mutWorkIgnoresNegative(t *testing.T) {
	b := NewBudget(100)
	b.Work(10)
	b.Work(-5)
	b.Work(0)
	if b.Total() != 10 {
		t.Fatalf("total %d", b.Total())
	}
	b.WorkBytes(-1000)
	if b.Total() != 10 {
		t.Fatalf("total after negative bytes %d", b.Total())
	}
}

// Identities are recorded from the probe on (work >= probe), by Enter and by
// EnterValue alike, and a nil budget is a no-op for both.
// Kills budget.go Budget.Enter / Budget.EnterValue guard, `||` and `<` mutants.
func TestR116mutEnterProbeBoundary(t *testing.T) {
	enter := map[string]func(b *Budget, m map[string]any) BudgetToken{
		"Enter":      func(b *Budget, m map[string]any) BudgetToken { return b.Enter(m) },
		"EnterValue": func(b *Budget, m map[string]any) BudgetToken { return b.EnterValue(reflect.ValueOf(m)) },
	}
	for name, f := range enter {
		m := map[string]any{"a": 1}
		// One unit below the probe: nothing is recorded, so no re-entry.
		below := NewBudget(WorkLimit)
		below.Work(budgetProbe - 1)
		f(below, m)
		f(below, m)
		if below.Reentered() {
			t.Errorf("%s: recorded below the probe", name)
		}
		// At the probe: recorded, the second entry is a re-entry.
		at := NewBudget(WorkLimit)
		at.Work(budgetProbe)
		first := f(at, m)
		second := f(at, m)
		if first.revisit || !second.revisit || !at.Reentered() {
			t.Errorf("%s: at the probe first=%v second=%v reentered=%v", name, first, second, at.Reentered())
		}
		// A budget whose limit is below the probe starts at its limit.
		small := NewBudget(10)
		small.Work(10)
		f(small, m)
		if !f(small, m).revisit {
			t.Errorf("%s: small limit did not record at its limit", name)
		}
		var none *Budget
		if tok := f(none, m); tok.revisit {
			t.Errorf("%s: nil budget", name)
		}
	}
	var none *Budget
	none.Leave(BudgetToken{revisit: true}) // no-op, no panic
}

// The repeated work is the work inside outermost re-entered containers: nested
// re-entries do not close it early, and it is readable while open.
// Kills budget.go Budget.Leave `b.open == 0` -> `!= 0` and Repeated `b.open > 0`.
func TestR116mutRepeatedWorkNesting(t *testing.T) {
	b := NewBudget(1000)
	b.Work(1000)
	m := map[string]any{"a": 1}
	b.Enter(m) // recorded
	outer := b.Enter(m)
	b.Work(10)
	inner := b.Enter(m)
	b.Work(5)
	if got := b.Repeated(); got != 15 {
		t.Fatalf("open: repeated %d, want 15", got)
	}
	b.Leave(inner)
	b.Work(7)
	if got := b.Repeated(); got != 22 {
		t.Fatalf("after the inner leave: repeated %d, want 22", got)
	}
	b.Leave(outer)
	b.Work(100)
	if got := b.Repeated(); got != 22 {
		t.Fatalf("closed: repeated %d, want 22", got)
	}
	// A second, separate re-entry adds its own work.
	again := b.Enter(m)
	b.Work(3)
	b.Leave(again)
	if got := b.Repeated(); got != 25 {
		t.Fatalf("second re-entry: repeated %d, want 25", got)
	}
}

// Exceeded needs work strictly above the limit inside re-entered containers.
// Kills budget.go Budget.Exceeded `>` -> `>=`.
func TestR116mutExceededIsStrict(t *testing.T) {
	for _, extra := range []struct {
		work int
		want bool
	}{{99, false}, {100, false}, {101, true}} {
		b := NewBudget(100)
		b.Work(100)
		m := map[string]any{"a": 1}
		b.Enter(m)
		tok := b.Enter(m)
		b.Work(extra.work)
		if got := b.Exceeded(); got != extra.want {
			t.Errorf("work %d: exceeded %v, want %v", extra.work, got, extra.want)
		}
		b.Leave(tok)
	}
	// No re-entry: never exceeded, at any size.
	b := NewBudget(100)
	b.Work(math.MaxInt)
	b.Work(1)
	if b.Exceeded() || b.Total() != math.MaxInt {
		t.Errorf("plain tree: exceeded %v total %d", b.Exceeded(), b.Total())
	}
}

type r116mutJSONV struct{ Big map[string]int }

func (r116mutJSONV) MarshalJSON() ([]byte, error) { return []byte("1"), nil }

type r116mutTextV struct{ Big map[string]int }

func (r116mutTextV) MarshalText() ([]byte, error) { return []byte("t"), nil }

type r116mutJSONP struct{ Big map[string]int }

func (*r116mutJSONP) MarshalJSON() ([]byte, error) { return []byte("1"), nil }

type r116mutTextP struct{ Big map[string]int }

func (*r116mutTextP) MarshalText() ([]byte, error) { return []byte("t"), nil }

func r116mutBig() map[string]int {
	m := map[string]int{}
	for i := 0; i < 500; i++ {
		m[string(rune('A'+i%26))+string(rune('a'+i/26))] = i
	}
	return m
}

func r116mutCount(v any) int {
	b := NewBudget(WorkLimit)
	b.CountJSON(v)
	return b.Total()
}

// CountJSON counts what encoding/json writes: a marshaler (by value, or by
// pointer when the value is addressable) is one unit and its fields are not
// walked; a pointer-receiver marshaler on a non-addressable value is not
// called by encoding/json, so the walk goes into its fields.
// Kills jsonwalk.go jsonWalk.walk marshaler `||` / `&&` mutants.
func TestR116mutCountJSONMarshalers(t *testing.T) {
	big := r116mutBig()
	for name, v := range map[string]any{
		"json value":                  r116mutJSONV{big},
		"text value":                  r116mutTextV{big},
		"json pointer":                &r116mutJSONP{big},
		"text pointer":                &r116mutTextP{big},
		"json in slice (addressable)": []r116mutJSONP{{big}},
		"text in slice (addressable)": []r116mutTextP{{big}},
	} {
		got := r116mutCount(v)
		limit := 4 // slice + element + pointer
		if got > limit {
			t.Errorf("%s: %d units, a marshaler counts 1", name, got)
		}
	}
	for name, v := range map[string]any{"json pointer receiver, not addressable": r116mutJSONP{big}, "text pointer receiver, not addressable": r116mutTextP{big}} {
		if got := r116mutCount(v); got < len(big) {
			t.Errorf("%s: %d units, encoding/json walks the fields", name, got)
		}
	}
}

// The unit counts of the plain kinds: nil, empty and nil pointers cost one
// unit; text is one unit per 64 bytes (a []byte and a string alike, a map key
// too); other slices one unit per element.
// Kills jsonwalk.go jsonWalk.walk validity, nil / empty, []byte and map-key
// mutants.
func TestR116mutCountJSONUnits(t *testing.T) {
	var nilPtr *int
	var nilMap map[string]int
	long := string(make([]byte, 6400))
	for name, c := range map[string]struct {
		v    any
		want int
	}{
		"nil":          {nil, 1},
		"nil pointer":  {nilPtr, 1},
		"nil map":      {nilMap, 1},
		"empty map":    {map[string]int{}, 1},
		"empty slice":  {[]int{}, 1},
		"bytes":        {make([]byte, 1000), 1 + 1000>>6},
		"string":       {long, 1 + 100},
		"ints":         {make([]int, 100), 1 + 100},
		"map long key": {map[string]int{long: 1}, 1 + 100 + 1},
	} {
		if got := r116mutCount(c.v); got != c.want {
			t.Errorf("%s: %d units, want %d", name, got, c.want)
		}
	}
}

// An empty container reached twice is not a re-entry: nothing is written
// inside it.
// Kills jsonwalk.go jsonWalk.walk `rv.Len() == 0` -> `== -1`.
func TestR116mutCountJSONEmptyContainerIsNotReentry(t *testing.T) {
	m := map[string]any{}
	s := []any{}
	b := NewBudget(WorkLimit)
	b.Work(budgetProbe)
	b.CountJSON([]any{m, m, s, s})
	if b.Reentered() {
		t.Fatal("an empty container counted as re-entered")
	}
	// A non-empty one is.
	b = NewBudget(WorkLimit)
	b.Work(budgetProbe)
	full := map[string]any{"a": 1}
	b.CountJSON([]any{full, full})
	if !b.Reentered() {
		t.Fatal("a shared non-empty map was not seen as re-entered")
	}
}
