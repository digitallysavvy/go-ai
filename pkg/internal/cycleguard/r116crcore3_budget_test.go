package cycleguard

import (
	"reflect"
	"testing"
)

func r116c3panics(f func()) (stepBound bool) {
	defer func() {
		if r := recover(); r != nil {
			stepBound = IsStepBound(r)
			if !stepBound {
				panic(r)
			}
		}
	}()
	f()
	return false
}

// Budget.Work:7 / :10 / :12: under the test step bound the budget panics once
// its work is MORE than the bound (not at it), and not at all without a bound.
func TestR116crcore3BudgetStepBound(t *testing.T) {
	func() {
		defer SetStepBoundForTest(1)()
		b := NewBudget(100)
		if r116c3panics(func() { b.Work(1) }) {
			t.Error("work == bound tripped")
		}
		if !r116c3panics(func() { b.Work(1) }) {
			t.Error("work > bound did not trip")
		}
	}()
	func() {
		defer SetStepBoundForTest(5)()
		b := NewBudget(100)
		if r116c3panics(func() { b.Work(5) }) {
			t.Error("work == bound tripped")
		}
		if !r116c3panics(func() { b.Work(1) }) {
			t.Error("work > bound did not trip")
		}
	}()
	b := NewBudget(100)
	if r116c3panics(func() { b.Work(1 << 20) }) {
		t.Error("a budget without a bound tripped")
	}
}

type r116c3big struct {
	P    *int
	A, B int
}

// Budget.EnterValue:3 / :5 / :8 / :9: a value of interface kind is entered for
// what it holds: a pointer, map or slice by itself, a struct or array as a box
// (the same box met again is a re-entry), and a nil interface is nothing.
func TestR116crcore3EnterValueInterfaces(t *testing.T) {
	x := 1
	var ptr, strukt, arr, mp, sl, nilIface any = &x, r116c3big{&x, x, x + 1}, [3]*int{&x, &x, &x}, map[string]int{"a": 1}, []int{1, 2}, nil
	for name, v := range map[string]*any{"pointer": &ptr, "struct": &strukt, "array": &arr, "map": &mp, "slice": &sl} {
		b := NewBudget(4)
		b.Work(10) // past the probe: a re-entry is counted from here
		rv := reflect.ValueOf(v).Elem()
		first := b.EnterValue(rv)
		second := b.EnterValue(rv)
		if first.revisit || !second.revisit {
			t.Errorf("%s: first revisit=%v second revisit=%v, want false / true", name, first.revisit, second.revisit)
		}
		b.Leave(second)
		b.Leave(first)
		if !b.Reentered() {
			t.Errorf("%s: no re-entry recorded", name)
		}
	}
	b := NewBudget(4)
	b.Work(10)
	tok := b.EnterValue(reflect.ValueOf(&nilIface).Elem())
	if tok != (BudgetToken{}) {
		t.Errorf("a nil interface gave %+v", tok)
	}
}

// Budget.Leave:3 / :4 / :5 / :6 / :8: a container entered and left before the
// probe is forgotten (entering it again after the probe is not a re-entry); one
// that is still open, or closed only at the probe or later, is remembered.
func TestR116crcore3BudgetLeaveBeforeProbe(t *testing.T) {
	x, y := 1, 2
	rx, ry := reflect.ValueOf(&x), reflect.ValueOf(&y)
	b := NewBudget(100) // probe 100
	tok := b.EnterValue(rx)
	b.Leave(tok)
	b.Work(200)
	if again := b.EnterValue(rx); again.revisit || b.Reentered() {
		t.Error("a container left before the probe counted as met again")
	}

	// closed exactly at the probe: remembered
	b = NewBudget(100)
	tok = b.EnterValue(rx)
	b.Work(100)
	b.Leave(tok)
	if again := b.EnterValue(rx); !again.revisit {
		t.Error("a container closed at the probe was forgotten")
	}

	// nested: the outer one open past the probe is remembered, the inner one left before is not
	b = NewBudget(100)
	outer := b.EnterValue(rx)
	inner := b.EnterValue(ry)
	b.Leave(inner)
	b.Work(200)
	if again := b.EnterValue(ry); again.revisit {
		t.Error("the inner container, left before the probe, counted as met again")
	}
	if again := b.EnterValue(rx); !again.revisit {
		t.Error("the outer container, still open, was forgotten")
	}
	b.Leave(outer)
}
