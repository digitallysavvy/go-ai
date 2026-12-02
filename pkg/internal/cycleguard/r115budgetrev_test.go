package cycleguard

import (
	"encoding/json"
	"strings"
	"testing"
)

// Round 115 review: positions of the CountJSON pre-pass the owner's matrix lacks,
// and the shapes of the Budget the owner's tests do not build.

// A pointer-receiver MarshalText: encoding/json writes every addressable value
// of the type as one string (a slice element is addressable), so a ladder
// behind such values writes nothing exponential.
type r115budgetrevText struct{ Kids []r115budgetrevText }

func (*r115budgetrevText) MarshalText() ([]byte, error) { return []byte("x"), nil }

func r115budgetrevTextLadder(k int) []r115budgetrevText {
	below := []r115budgetrevText{{}}
	for i := 0; i < k; i++ {
		below = []r115budgetrevText{{Kids: below}, {Kids: below}}
	}
	return below
}

func TestR115budgetrevJSONAgreementExtraPositions(t *testing.T) {
	cases := []struct {
		name string
		mk   func(k int) any
	}{
		{"pointer-receiver MarshalText on slice elements", func(k int) any { return r115budgetrevTextLadder(k) }},
	}
	for _, c := range cases {
		small, _ := json.Marshal(c.mk(4))
		big, err := json.Marshal(c.mk(20))
		if err != nil {
			t.Fatal(err)
		}
		grows := len(big) > 8*len(small)
		if got := JSONExceeds(c.mk(40), 100); got != grows {
			t.Errorf("%s: json grows 2^k = %v (%d -> %d bytes), pre-pass exceeded = %v", c.name, grows, len(small), len(big), got)
		}
	}
}

// Text is work too: a value whose containers are shared and whose strings are
// large is rejected by the bytes it would write, not only by the count of values.
type r115budgetrevPad struct {
	A, B *r115budgetrevPad
	Pad  string
	Raw  json.RawMessage
}

func TestR115budgetrevJSONCountsBytes(t *testing.T) {
	pad := strings.Repeat("x", 1<<20)
	raw := json.RawMessage(`"` + pad + `"`)
	for _, c := range []struct {
		name string
		leaf r115budgetrevPad
	}{{"string field", r115budgetrevPad{Pad: pad}}, {"RawMessage field", r115budgetrevPad{Raw: raw}}} {
		n := &c.leaf
		if b := NewBudget(WorkLimit); !b.CountJSON(n) && b.Total() < 16384 {
			t.Errorf("%s: a value of 1 MiB counted %d units, want at least 16384 (one unit per 64 bytes)", c.name, b.Total())
		}
		for i := 0; i < 40; i++ {
			n = &r115budgetrevPad{A: n, B: n, Pad: c.leaf.Pad, Raw: c.leaf.Raw}
		}
		b := NewBudget(WorkLimit)
		if !b.CountJSON(n) {
			t.Fatalf("%s: a 40-level ladder of 1 MiB values was not rejected", c.name)
		}
		// at 256 MiB of text (4M units of 64 bytes) the walk must stop
		if b.Total() < WorkLimit {
			t.Errorf("%s: stopped after %d units: the text written by then is far above 256 MiB", c.name, b.Total())
		}
	}
}

// One backing array, one data pointer, a different length for every window:
// the list holds a[:i] for every i. The windows overlap (the same elements are
// written n times) but every (pointer, length) pair is new.
func TestR115budgetrevPrefixWindowsAreShared(t *testing.T) {
	const n = 4000 // n*n/2 = 8M values, above the budget
	a := make([]any, n)
	for i := range a {
		a[i] = "v"
	}
	top := make([]any, 0, n)
	for i := 1; i < n; i++ {
		top = append(top, a[:i])
	}
	b := NewBudget(WorkLimit)
	walkAny(b, top)
	if !b.Exceeded() {
		t.Fatalf("prefix windows of one array, %d values, were accepted: Total %d, Repeated %d", n*n/2, b.Total(), b.Repeated())
	}
}

func walkAny(b *Budget, v any) {
	b.Work(1)
	switch x := v.(type) {
	case []any:
		tok := b.Enter(x)
		defer b.Leave(tok)
		for _, e := range x {
			if b.Exceeded() {
				return
			}
			walkAny(b, e)
		}
	case map[string]any:
		tok := b.Enter(x)
		defer b.Leave(tok)
		for _, e := range x {
			if b.Exceeded() {
				return
			}
			walkAny(b, e)
		}
	}
}

// Polynomial sharing three levels deep (fan 40: 64,000 copies of a ten-value
// object, 700,000 values) is below the budget and is accepted.
func TestR115budgetrevPolynomialSharingAccepted(t *testing.T) {
	l0 := map[string]any{}
	for i := 0; i < 10; i++ {
		l0[string(rune('a'+i))] = "v"
	}
	var cur any = l0
	for l := 0; l < 3; l++ {
		s := make([]any, 40)
		for i := range s {
			s[i] = cur
		}
		cur = s
	}
	b := NewBudget(WorkLimit)
	walkAny(b, cur)
	if b.Exceeded() {
		t.Fatalf("3 levels x fan 40 (Total %d, Repeated %d) rejected", b.Total(), b.Repeated())
	}
}

// Identity: distinct values that share an address are not a re-entry unless
// they are the same container (address and type); equal containers at
// different addresses are not a re-entry.
type r115budgetrevFirst struct{ N int }
type r115budgetrevWhole struct {
	F r115budgetrevFirst // at offset 0: &whole and &whole.F are one address
	A [2]int
}

func TestR115budgetrevIdentity(t *testing.T) {
	w := &r115budgetrevWhole{}
	a1 := []any{1, 2, 3}
	a2 := []any{1, 2, 3}
	arr := [2]*int{}
	for name, c := range map[string]struct {
		first, second any
		revisit       bool
	}{
		"struct and its first field":        {w, &w.F, false},
		"struct and its array field":        {w, &w.A, false},
		"array pointer and its element":     {&arr, &arr[0], false},
		"equal slices, other addresses":     {a1, a2, false},
		"equal maps, other addresses":       {map[string]any{"a": 1}, map[string]any{"a": 1}, false},
		"slice and its prefix":              {a1, a1[:2], true}, // same first element: overlap
		"slice and its tail":                {a1, a1[1:], false},
		"same slice":                        {a1, a1, true},
		"same pointer":                      {w, w, true},
		"slice and a slice of another type": {a1, []interface{ M() }(nil), false},
	} {
		b := NewBudget(1)
		b.Work(10) // past the probe: identities are recorded
		t1 := b.Enter(c.first)
		b.Leave(t1)
		t2 := b.Enter(c.second)
		b.Leave(t2)
		if t2.revisit != c.revisit {
			t.Errorf("%s: revisit = %v, want %v", name, t2.revisit, c.revisit)
		}
	}
}

type r115budgetrevGen[T any] struct {
	A, B *r115budgetrevGen[T]
	V    T
}

type r115budgetrevEmbCycle struct {
	*r115budgetrevEmbCycle
	V int
}

type r115budgetrevIface struct {
	X any
	Y any
}

func TestR115budgetrevJSONAgreementMorePositions(t *testing.T) {
	gen := func(k int) any {
		n := &r115budgetrevGen[string]{V: "v"}
		for i := 0; i < k; i++ {
			n = &r115budgetrevGen[string]{A: n, B: n, V: "v"}
		}
		return n
	}
	viaIface := func(k int) any { // interface fields holding pointers to one shared struct
		n := &r115budgetrevIface{}
		for i := 0; i < k; i++ {
			n = &r115budgetrevIface{X: n, Y: n}
		}
		return n
	}
	sliceOfIface := func(k int) any { // []any{*ptr, *ptr}
		var n any = &r115budgetrevGen[int]{}
		for i := 0; i < k; i++ {
			n = []any{n, n}
		}
		return n
	}
	for name, mk := range map[string]func(int) any{"generic": gen, "interface fields": viaIface, "slice of interfaces": sliceOfIface} {
		small, _ := json.Marshal(mk(4))
		big, err := json.Marshal(mk(16))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !(len(big) > 8*len(small)) || !JSONExceeds(mk(40), 100) {
			t.Errorf("%s: json grows %d -> %d, pre-pass exceeded %v", name, len(small), len(big), JSONExceeds(mk(40), 100))
		}
	}
	// an embedded pointer that points at its own struct is an error for json
	// and a count of 1 (not a hang, not an exceed) for the pre-pass
	c := &r115budgetrevEmbCycle{V: 1}
	c.r115budgetrevEmbCycle = c
	if _, err := json.Marshal(c); err == nil {
		t.Log("json accepted the embedded pointer cycle")
	}
	if JSONExceeds(c, 100) {
		t.Error("embedded pointer cycle reported as exponential output")
	}
}
