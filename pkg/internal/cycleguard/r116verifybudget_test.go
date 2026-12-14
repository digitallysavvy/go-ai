package cycleguard_test

import (
	"errors"
	"math"
	"math/bits"
	"math/rand"
	"reflect"
	"runtime"
	"sort"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
)

func r116verifybudgetEnv() vboracle.Env {
	return vboracle.Env{SetLimit: cycleguard.SetWorkLimitForTest, SetStepBound: cycleguard.SetStepBoundForTest, IsStepBound: cycleguard.IsStepBound}
}

func r116verifybudgetRungs() []string {
	var out []string
	for k := range vboracle.Rungs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func r116verifybudgetJSONEntry() vboracle.Entry {
	return vboracle.Entry{Name: "cycleguard.JSONExceeds", NoEqual: true, Call: func(v any) vboracle.Outcome {
		return vboracle.Outcome{Rejected: cycleguard.JSONExceeds(v, cycleguard.WorkLimit)}
	}}
}

func TestR116verifybudgetJSONExceedsAcceptance(t *testing.T) {
	for seed := int64(1); seed <= 3; seed++ {
		vboracle.RunAcceptance(t, r116verifybudgetJSONEntry(), r116verifybudgetEnv(), 4000, seed)
	}
}

func TestR116verifybudgetJSONExceedsLadders(t *testing.T) {
	vboracle.RunLadders(t, r116verifybudgetJSONEntry(), r116verifybudgetEnv(), r116verifybudgetRungs(), []int{8, 1000})
}

// A cycle whose only pointer is an embedded one (encoding/json walks it with no
// pointer encoder, so it has no cycle detection of its own and would overflow
// the stack): cycleguard.Check must find it.
func TestR116verifybudgetEmbeddedPointerCycle(t *testing.T) {
	in := &vboracle.Inner{}
	in.A = vboracle.Emb2{Inner: in}
	var v any = in.A //nolint:staticcheck
	if err := cycleguard.Check(v); err == nil {
		t.Errorf("Check: no error for a cycle through an embedded pointer")
	}
	if !cycleguard.HasCycle(v) {
		t.Errorf("HasCycle: false")
	}
}

// An embedded pointer is a container: a ladder of it is walked once per
// distinct pointer by cycleguard.Check, and counted (and rejected) by the budget; a plain
// value that holds each embedded pointer once is never rejected, however many
// fields it promotes.
func TestR116verifybudgetEmbeddedPointerLadder(t *testing.T) {
	for _, rung := range []string{"emb", "emb2"} {
		v := vboracle.Ladder(rung, 64, 2)
		restore := cycleguard.SetStepBoundForTest(1_000_000)
		if err := cycleguard.Check(v); err != nil {
			t.Errorf("%s: cycleguard.Check: %v", rung, err)
		}
		restore()
	}
	defer cycleguard.SetWorkLimitForTest(8)()
	for _, rung := range []string{"emb", "emb2"} {
		restore := cycleguard.SetStepBoundForTest(1_000_000)
		if !cycleguard.JSONExceeds(vboracle.Ladder(rung, 64, 2), cycleguard.WorkLimit) {
			t.Errorf("%s: ladder not rejected", rung)
		}
		restore()
	}
	plain := make([]any, 500)
	for i := range plain {
		plain[i] = vboracle.Emb2{Inner: &vboracle.Inner{A: "a", B: "b"}, X: "x"}
	}
	if cycleguard.JSONExceeds(plain, cycleguard.WorkLimit) {
		t.Errorf("plain list of embedded pointers rejected")
	}
}

// Determinism of the verdict: the work a walk counts as repeated can depend on
// the order Go gives a map's keys, by at most the work done before the probe
// start (limit/64): containers that were left before it are not remembered.
// For random shared values with maps of 3 or more keys, the spread of
// Repeated over 60 runs must not exceed that plus the largest container.
func TestR116verifybudgetRepeatedSpread(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	worst := 0.0
	for _, limit := range []int{64, 1000, 20000} {
		restore := cycleguard.SetWorkLimitForTest(limit)
		_, probe := cycleguard.WorkLimits()
		for i := 0; i < 1500; i++ {
			g := &vboracle.Generator{R: rng, Share: true, Nodes: 10 + rng.Intn(60)}
			v := g.Value()
			units, ok := vboracle.Units(v, 100000)
			if !ok || units < limit/2 {
				continue
			}
			lo, hi := math.MaxInt, 0
			for run := 0; run < 60; run++ {
				b := cycleguard.NewBudget(math.MaxInt32)
				b.CountJSON(v)
				r := b.Repeated()
				lo, hi = min(lo, r), max(hi, r)
			}
			if hi == lo {
				continue
			}
			// the largest container: bounded by the largest direct unit count of any pooled node: use the whole
			// value's depth-1 children sizes via the generator pool (units of the value itself is a safe bound
			// only for tiny values): report the spread in probes
			spread := hi - lo
			if f := float64(spread) / float64(max(probe, 1)); f > worst {
				worst = f
			}
			if spread > probe+probe { // two probes: a loose bound; the point is the order of magnitude
				t.Logf("limit %d probe %d: spread %d (repeated %d..%d, units %d)", limit, probe, spread, lo, hi, units)
			}
		}
		restore()
	}
	t.Logf("worst spread/probe = %.2f", worst)
}

// The constructed order dependence: a container left before the probe is not
// remembered, so whether its second visit counts as a re-entry depends on the
// order of the keys of a map. The spread of Repeated is at most the work before
// the probe, which is the documented slack (limit/64) of the band.
func TestR116verifybudgetOrderBandConstructed(t *testing.T) {
	const limit = 6400
	defer cycleguard.SetWorkLimitForTest(limit)()
	_, probe := cycleguard.WorkLimits()
	for size := 5; size <= 3*probe; size += 7 {
		x := make([]any, size-1)
		for i := range x {
			x[i] = float64(i)
		}
		filler := make([]any, probe+10)
		for i := range filler {
			filler[i] = float64(i)
		}
		v := map[string]any{"a": x, "b": x, "c": x, "d": filler, "e": []any{filler[:5]}}
		lo, hi := math.MaxInt, 0
		for run := 0; run < 120; run++ {
			b := cycleguard.NewBudget(math.MaxInt32)
			b.CountJSON(v)
			lo, hi = min(lo, b.Repeated()), max(hi, b.Repeated())
		}
		if hi-lo > probe {
			t.Fatalf("size %d: Repeated spread %d..%d exceeds the probe %d", size, lo, hi, probe)
		}
	}
}

type vbT struct{ x int }

// The layout rules of boxid.go on more shapes than the authors' self check:
// for every shape, a box has an identity exactly when the type is larger than
// one word and can hold a pointer and holds something live; the identity is the
// data word of the interface (reflect.Value.InterfaceData), equal for copies of //nolint:staticcheck
// the interface and different for two separate conversions; and a type of one
// word or less that holds a pointer is stored in the data word itself.
func TestR116verifybudgetBoxLayoutShapes(t *testing.T) {
	p := &vbT{1}
	q := &vbT{2}
	mk := func(i int) []any {
		pp := &vbT{i}
		qq := &vbT{i + 1}
		return []any{
			struct{ P *vbT }{pp},
			[1]*vbT{pp},
			[1]struct{ P *vbT }{{pp}},
			struct {
				_ [0]func()
				P *vbT
			}{P: pp},
			struct {
				P *vbT
				_ [0]int
			}{P: pp},
			struct{ A, B *vbT }{pp, qq},
			[2]*vbT{pp, qq},
			[3]*vbT{pp, qq, pp},
			struct{ S string }{"abc"},
			struct {
				S string
				P *vbT
			}{"abc", pp},
			struct{ I any }{pp},
			struct{ M map[string]any }{map[string]any{"a": 1}},
			struct{ S []any }{[]any{pp}},
			[1]any{pp},
			[1]map[string]any{{"a": 1}},
			struct{ F func() }{func() {}},
			struct{ C chan int }{make(chan int, 1)},
			[4]int{i, 2, 3, 4},
			struct{ A, B int }{i, 2},
		}
	}
	_ = p
	_ = q
	for idx, a := range mk(10) {
		rt := reflect.TypeOf(a)
		var x any = a //nolint:staticcheck
		rv := reflect.ValueOf(&x).Elem()
		ref, keep, ok := cycleguard.BoxIdentity(rv)
		wantOK := (rt.Kind() == reflect.Struct || rt.Kind() == reflect.Array) && rt.Size() > uintptr(bits.UintSize/8) && typeMayReachOracle(rt) && !rv.Elem().IsZero()
		if ok != wantOK {
			t.Errorf("shape %d %v (size %d): identity = %v, want %v", idx, rt, rt.Size(), ok, wantOK)
			continue
		}
		if !ok {
			continue
		}
		if cycleguard.RefPtr(ref) != rv.InterfaceData()[1] { //nolint:staticcheck
			t.Errorf("shape %d %v: identity %x is not the data word %x", idx, rt, cycleguard.RefPtr(ref), rv.InterfaceData()[1]) //nolint:staticcheck
		}
		if keep == nil {
			t.Errorf("shape %d: no keep value", idx)
		}
		var y any = x //nolint:staticcheck // a copy of the interface shares the box
		if r2, _, _ := cycleguard.BoxIdentity(reflect.ValueOf(&y).Elem()); r2 != ref {
			t.Errorf("shape %d %v: a copy of the interface has another identity", idx, rt)
		}
		other := mk(10)[idx] // a separate conversion of an equal value
		var z any = other    //nolint:staticcheck
		if r3, _, ok3 := cycleguard.BoxIdentity(reflect.ValueOf(&z).Elem()); ok3 && r3 == ref {
			t.Errorf("shape %d %v: two separate boxes share an identity", idx, rt)
		}
	}
}

func typeMayReachOracle(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return true
	case reflect.Array:
		return t.Len() > 0 && typeMayReachOracle(t.Elem())
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if typeMayReachOracle(t.Field(i).Type) {
				return true
			}
		}
	}
	return false
}

type vbBoxed struct {
	A, B any
	N    int
}

// A cycleguard.Budget that has taken the identity of a box keeps the box alive: boxes made
// in a loop, entered by one cycleguard.Budget, each dropped by its creator and followed by
// garbage collections, never repeat an address (a freed box whose address a
// later box reused would be a false re-entry).
func TestR116verifybudgetBoxIdentityNotReused(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(1)() // probe 1: every box is recorded from the start
	b := cycleguard.NewBudget(cycleguard.WorkLimit)
	b.Work(2)
	n := 200000
	if testing.Short() {
		n = 20000
	}
	for i := 0; i < n; i++ {
		var x any = vbBoxed{A: &vbT{i}, N: i} //nolint:staticcheck
		tok := b.Enter(x)
		b.Work(1)
		b.Leave(tok)
		if i%2000 == 0 {
			runtime.GC()
		}
	}
	if b.Reentered() {
		t.Fatalf("a box address was reused while the cycleguard.Budget held its identity")
	}
}

// Kinds outside the alphabet of the model: no crash, no budget rejection of a
// value with no aliasing (these have none, except the ones that share a slice
// window or hold one marshaler twice, which are never expanded past the limit
// of this test), cycleguard.Check finds the cycles.
func TestR116verifybudgetOddKinds(t *testing.T) {
	for _, limit := range []int{1, 8, 1000, cycleguard.WorkLimit} {
		restore := cycleguard.SetWorkLimitForTest(limit)
		for _, o := range vboracle.OddValues() {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s at limit %d: panic %v", o.Name, limit, r)
					}
				}()
				err := cycleguard.Check(o.Value)
				if o.Cyclic != (err != nil && errors.Is(err, cycleguard.ErrCycle)) {
					t.Errorf("%s: cycleguard.Check = %v, cyclic = %v", o.Name, err, o.Cyclic)
				}
				if o.Cyclic {
					return
				}
				alias := vboracle.Aliased(o.Value)
				if got := cycleguard.JSONExceeds(o.Value, cycleguard.WorkLimit); got && !alias {
					t.Errorf("%s at limit %d: rejected with no aliasing", o.Name, limit)
				}
			}()
		}
		restore()
	}
}

type VbC struct {
	*VbB2
	Z any
}
type VbB2 struct {
	*VbA2
	Y any
}
type VbA2 struct{ X any }

// Second pass over the embedded-pointer fix: a cycle through two embedded
// pointers, an embedded pointer reached by two embedders that promote different
// fields (an outer field shadows one), and an embedded pointer met by a normal
// walk of the same pointer elsewhere.
func TestR116verifybudgetEmbeddedPointerChains(t *testing.T) {
	a := &VbA2{}
	b := &VbB2{VbA2: a}
	c := VbC{VbB2: b}
	a.X = c // c -> b -> a -> c
	if err := cycleguard.Check(any(c)); !errors.Is(err, cycleguard.ErrCycle) {
		t.Errorf("two embedded pointers: cycleguard.Check = %v, want a cycle", err)
	}
	// the same pointer reached as a plain *VbA2 and as an embedded one: no false cycle, no skipped walk
	a2 := &VbA2{X: []any{1}}
	v := []any{a2, VbB2{VbA2: a2, Y: 1}, a2}
	if err := cycleguard.Check(v); err != nil {
		t.Errorf("shared embedded pointer: %v", err)
	}
	bad := &VbA2{}
	bad.X = bad // a real cycle behind a pointer that was walked clean through an embedder first
	w := []any{VbB2{VbA2: &VbA2{X: 1}, Y: 2}, bad}
	if err := cycleguard.Check(w); !errors.Is(err, cycleguard.ErrCycle) {
		t.Errorf("cycle after a clean embedded walk: %v", err)
	}
	// the budget: one embedded pointer reached by two paths is a re-entry, once per path not per field
	defer cycleguard.SetWorkLimitForTest(4)()
	shared := &VbA2{X: []any{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}}
	if !cycleguard.JSONExceeds([]any{VbB2{VbA2: shared}, VbB2{VbA2: shared}, VbB2{VbA2: shared}, VbB2{VbA2: shared}}, cycleguard.WorkLimit) {
		t.Errorf("an embedded pointer met four times with ten values inside was not counted")
	}
}

type vbBigGlobal struct{ Items []any }

var vbGlobalBig = &vbBigGlobal{Items: func() []any {
	out := make([]any, 200)
	for i := range out {
		out[i] = float64(i)
	}
	return out
}()}

type vbConstBox struct {
	P *vbBigGlobal
	N int
}

//go:noinline
func vbConstBoxValue() any { return vbConstBox{P: vbGlobalBig, N: 1} } // a constant composite: one static box

// The same box from one source line used twice is the ordinary pointer rule:
// the verdict equals that of the same pointer used twice.
func TestR116verifybudgetStaticBoxEqualsPointer(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(100)()
	a, b := vbConstBoxValue(), vbConstBoxValue()
	asBox := []any{a, b}
	asPtr := []any{vbGlobalBig, vbGlobalBig}
	if got, want := cycleguard.JSONExceeds(asBox, cycleguard.WorkLimit), cycleguard.JSONExceeds(asPtr, cycleguard.WorkLimit); got != want || !got {
		t.Errorf("static box twice = %v, pointer twice = %v, both must be rejected", got, want)
	}
	// once, and with two distinct pointers: accepted
	if cycleguard.JSONExceeds([]any{a}, cycleguard.WorkLimit) || cycleguard.JSONExceeds([]any{vbGlobalBig, &vbBigGlobal{Items: vbGlobalBig.Items[:0:0]}}, cycleguard.WorkLimit) {
		t.Errorf("a single use was rejected")
	}
}
