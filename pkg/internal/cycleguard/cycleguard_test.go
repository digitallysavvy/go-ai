package cycleguard

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestEnterDetectsCycleAndSharing(t *testing.T) {
	p := New()
	m := map[string]interface{}{"a": 1}
	m["self"] = m
	ref, err := p.Enter(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Enter(m); !errors.Is(err, ErrCycle) {
		t.Fatalf("second Enter on the path = %v, want ErrCycle", err)
	}
	p.Leave(ref)
	// Left again: a value shared twice (not a cycle) enters twice.
	ref, err = p.Enter(m)
	if err != nil {
		t.Fatalf("Enter after Leave = %v", err)
	}
	p.Leave(ref)
}

func TestEnterSubSliceIsNotACycle(t *testing.T) {
	p := New()
	s := []interface{}{1, 2, 3}
	ref, err := p.Enter(s)
	if err != nil {
		t.Fatal(err)
	}
	inner, err := p.Enter(s[:2])
	if err != nil {
		t.Fatalf("a shorter view of the same array reported %v", err)
	}
	p.Leave(inner)
	p.Leave(ref)
}

func TestEnterPointerCycleAndDepth(t *testing.T) {
	type node struct{ next *node }
	n := &node{}
	n.next = n
	p := New()
	ref, err := p.Enter(n)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Enter(n); !errors.Is(err, ErrCycle) {
		t.Fatalf("pointer cycle = %v", err)
	}
	p.Leave(ref)

	p = New()
	var last error
	alive := make([]map[string]interface{}, 0, MaxDepth+2) // the path keeps its containers alive in a real walk
	for i := 0; i <= MaxDepth+1; i++ {
		alive = append(alive, map[string]interface{}{"i": i})
		if _, last = p.Enter(alive[i]); last != nil {
			break
		}
	}
	if !errors.Is(last, ErrTooDeep) {
		t.Fatalf("depth cap = %v", last)
	}
}

func TestEnterIgnoresScalarsAndEmpty(t *testing.T) {
	p := New()
	for _, v := range []interface{}{nil, 1, "x", map[string]interface{}{}, []interface{}{}, (*int)(nil)} {
		ref, err := p.Enter(v)
		if err != nil {
			t.Fatalf("%#v: %v", v, err)
		}
		p.Leave(ref)
	}
	if p.Depth() != 0 {
		t.Fatalf("depth %d", p.Depth())
	}
}

func TestHasCycle(t *testing.T) {
	m := map[string]interface{}{}
	m["a"] = []interface{}{m}
	if !HasCycle(m) {
		t.Fatal("self-referencing map not reported")
	}
	shared := map[string]interface{}{"x": 1}
	if HasCycle(map[string]interface{}{"a": shared, "b": shared, "c": []interface{}{shared}}) {
		t.Fatal("a value shared without a cycle reported as a cycle")
	}
	type node struct{ Next *node }
	n := &node{}
	n.Next = n
	if !HasCycle(n) {
		t.Fatal("pointer cycle not reported")
	}
	if HasCycle(nil) || HasCycle("x") {
		t.Fatal("scalar reported")
	}
}

func TestSprint(t *testing.T) {
	m := map[string]interface{}{"a": 1}
	if got := Sprint(m); got != "map[a:1]" {
		t.Fatalf("Sprint(map) = %q", got)
	}
	m["self"] = m
	if got := Sprint(m); got != "[circular map[string]interface {}]" {
		t.Fatalf("Sprint(cyclic map) = %q", got)
	}
}

type r105cycStringer struct{ A int }

func (s r105cycStringer) String() string { return "stringer" }

type r105cycErr struct{ Self *r105cycErr }

func (e *r105cycErr) Error() string { return "boom" }

type r105cycTyped struct {
	A    int
	Next *r105cycTyped
	M    map[string]interface{}
	priv map[string]interface{}
}

func TestSprintMatchesFmtForAcyclicValues(t *testing.T) {
	shared := map[string]interface{}{"x": 1}
	var nilPtr *int
	var nilErr error
	var typedNilErr error = (*r105cycErr)(nil)
	one := 1
	values := []interface{}{
		nil, 1, "s", 2.5, true,
		map[string]interface{}{"a": 1, "b": []interface{}{1, "x", nil}, "c": shared, "d": shared},
		[]interface{}{shared, shared},
		[]string{"a", "b"},
		&one, nilPtr, nilErr, typedNilErr,
		r105cycStringer{A: 1}, &r105cycStringer{A: 2},
		errors.New("plain"),
		r105cycTyped{A: 1, M: map[string]interface{}{"k": 1}, priv: map[string]interface{}{"p": 2}},
		&r105cycTyped{A: 3},
		[]interface{}{map[string]interface{}{"n": map[string]interface{}{"m": []int{1, 2}}}},
	}
	for i, v := range values {
		if got, want := Sprint(v), fmt.Sprint(v); got != want {
			t.Errorf("value %d: Sprint = %q, fmt.Sprint = %q", i, got, want)
		}
	}
}

func TestSprintErrorWithPointerCycleIsStillItsMessage(t *testing.T) {
	e := &r105cycErr{}
	e.Self = e
	if got := Sprint(e); got != "boom" {
		t.Fatalf("Sprint(error with a self pointer) = %q, want the Error text", got)
	}
}

func TestSprintCyclesInUnexportedFields(t *testing.T) {
	v := r105cycTyped{priv: map[string]interface{}{}}
	v.priv["self"] = v.priv
	if got := Sprint(v); got == "" || got[0] != '[' {
		t.Fatalf("Sprint(cycle in an unexported field) = %q, want the circular marker", got)
	}
}

func TestHasCycleFollowsTheJSONView(t *testing.T) {
	type holder struct {
		Back *holder `json:"-"`
		priv map[string]interface{}
		Ok   int
	}
	h := &holder{}
	h.Back = h
	h.priv = map[string]interface{}{}
	h.priv["self"] = h.priv
	if HasCycle(h) {
		t.Fatal("a cycle through a skipped field is not one for encoding/json")
	}
	e := &r105cycErr{}
	e.Self = e
	// error value with an exported cycle but a marshaler leaf would be skipped; a plain cycle is found
	n := &r105cycTyped{}
	n.Next = n
	if !HasCycle(n) {
		t.Fatal("exported pointer cycle not found")
	}
}

func TestMultiBranchCycleTerminatesFast(t *testing.T) {
	m := map[string]interface{}{}
	for i := 0; i < 8; i++ {
		m[fmt.Sprint("k", i)] = m
	}
	start := time.Now()
	if !HasCycle(m) {
		t.Fatal("not found")
	}
	p := New()
	var walk func(v interface{}) error
	walk = func(v interface{}) error {
		ref, err := p.Enter(v)
		if err != nil {
			return err
		}
		defer p.Leave(ref)
		if mm, ok := v.(map[string]interface{}); ok {
			for _, c := range mm {
				if err := walk(c); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(m); !errors.Is(err, ErrCycle) {
		t.Fatalf("walk = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
}
