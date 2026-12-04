package adversarial

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// The clone model (round 117): the properties every clone, merge or check with
// a shared memo (cycleguard.Copies / CopyOf / PairOf, or a Done memo) must hold
// over recipes. The budget model (budget_model.go) is for the walkers that
// WRITE one copy per path and may reject; a clone does not reject: the
// documented rule is "sharing-preserving memo, linear, never reject". For every
// recipe r an entry point (CloneAdapter) is called on Shared(r) and, for small
// values, on Unshared(r):
//
//	C1  no error, no panic, and it ends: the call runs under a watchdog (a clone
//	    without a memo takes 2^depth on a ladder; the watchdog is a hang detector,
//	    not a time assertion)
//	C2  the result of Shared(r) equals the result of Unshared(r) (Equal)
//	C3  the sharing shape is kept: containers (maps, slice backing arrays, pointers) the
//	    input reaches by several paths are ONE container in the output, and distinct
//	    ones stay distinct (a parallel walk of input and output through a bijection of
//	    identities; where the output has another kind, the walk stops there)
//	C4  the caller's value is unchanged (reflect.DeepEqual with a fresh Shared(r))
//	C5  the output holds no container of the input (a clone is deep) unless MayAlias
//
// Ladders (depth 2..64, fan 2, 3) are C1 and C3 only (their unshared form does
// not fit in memory).

// CloneAdapter registers one clone / merge entry point with the clone model.
// registrylint reads Name and Covers (string literals) from the source.
type CloneAdapter struct {
	Name   string
	Covers []string // walkers keys this adapter exercises ("pkg/ai.cloneUIValue")
	Class  Class
	// Call is the entry point on one value (a merge takes the value twice).
	Call func(v any) (any, error)
	// Equal compares the results on Shared(r) and Unshared(r); nil: DeepEqual.
	Equal func(a, b any) bool
	// MayAlias: the entry point may return containers of its input (a typed
	// value it does not copy); C5 is not checked.
	MayAlias bool
	// NoShape: the output does not keep identities by design (a flattening
	// writer); C3 is not checked. A reason is required in the adapter's comment.
	NoShape bool
	// Kinds, Skip, MaxStr: as in BudgetAdapter.
	Kinds  []RK
	Skip   func(r *Recipe) bool
	MaxStr int
	// MaxDepth: the deepest ladder (0: 64). A clone that recurses on the Go stack
	// per level has a smaller bound from the recursion cap of the walker.
	MaxDepth int
	// Hang: the watchdog of one call (0: 20 s).
	Hang time.Duration
}

// CloneConfig sizes a clone model run.
//
// The memo of a clone starts after copiesAfter visits (cycleguard.Copies: the
// copy of an ordinary value allocates no memo), so the sharing shape is kept
// exactly only by a memo that is on from the first container. SetAfter installs
// the injected start; the model runs every recipe at After = 0 (C3 exact: shared
// stays shared, distinct stays distinct) and at the other values of Afters, where
// the shape may be only partly kept: C1, C2, C4 and the half of C3 that holds at
// every start (distinct containers of the input stay distinct in the output) are
// checked, and the ladders still have to end.
type CloneConfig struct {
	SetAfter    func(n int) func()
	Afters      []int
	Exhaust     []ExhaustSpec
	Random      int
	RandomNodes int
	Seed        int64
	Ladders     bool
	NoKinds     []RK
}

// StandardCloneConfig is the space of the clone model: the budget model's
// exhaustive passes and 5,000 random recipes (1,500 under -race), the ladders.
func StandardCloneConfig(c Class, noKinds ...RK) CloneConfig {
	b := StandardConfig(c, CostMedium, noKinds...)
	cfg := CloneConfig{Afters: []int{0, 3, 40}, Exhaust: b.Exhaust, Random: 5000, RandomNodes: 40, Seed: 117, Ladders: true, NoKinds: noKinds}
	if RaceEnabled {
		cfg.Random = 1500
	}
	return cfg
}

// CloneStats is the result of RunCloneModel.
type CloneStats struct {
	Recipes, Calls int
	Failures       map[string][]string
	Elapsed        time.Duration
}

// Report fails t for every property failure.
func (st *CloneStats) Report(t *testing.T, name string) {
	t.Helper()
	t.Logf("%s: %d recipes, %d calls, %v", name, st.Recipes, st.Calls, st.Elapsed.Round(time.Millisecond))
	var props []string
	for p := range st.Failures {
		props = append(props, p)
	}
	sort.Strings(props)
	for _, p := range props {
		fs := st.Failures[p]
		sort.Slice(fs, func(i, j int) bool { return len(fs[i]) < len(fs[j]) })
		shown := fs
		if len(shown) > 3 {
			shown = shown[:3]
		}
		t.Errorf("%s: %d failures of %s; smallest:\n  %s", name, len(fs), p, strings.Join(shown, "\n  "))
	}
}

// cloneCall runs call under the watchdog and recovers a panic.
func cloneCall(a CloneAdapter, v any) (out any, hung bool, panicked any, err error) {
	type res struct {
		out any
		err error
		pan any
	}
	ch := make(chan res, 1)
	go func() {
		var r res
		defer func() {
			if p := recover(); p != nil {
				r.pan = p
			}
			ch <- r
		}()
		r.out, r.err = a.Call(v)
	}()
	d := a.Hang
	if d == 0 {
		d = 20 * time.Second
	}
	tm := time.NewTimer(d)
	defer tm.Stop()
	select {
	case r := <-ch:
		return r.out, false, r.pan, r.err
	case <-tm.C:
		return nil, true, nil, nil
	}
}

// RunCloneModel runs the clone model for one adapter.
func RunCloneModel(t *testing.T, a CloneAdapter, cfg CloneConfig) *CloneStats {
	t.Helper()
	st := &CloneStats{Failures: map[string][]string{}}
	start := time.Now()
	hungOnce := false
	fail := func(p string, r *Recipe, msg string) {
		st.Failures[p] = append(st.Failures[p], fmt.Sprintf("%s: recipe %s", msg, clip(r.String())))
	}
	var after int
	check := func(r *Recipe, ladder bool) {
		if hungOnce {
			return
		}
		if !Accepts(a.Class, r) || (a.Skip != nil && a.Skip(r)) || hasKind(r, cfg.NoKinds) || (a.Kinds != nil && OnlyKinds(a.Kinds...)(r)) {
			return
		}
		st.Recipes++
		st.Calls++
		sh := Shared(r)
		out, hung, pan, err := cloneCall(a, sh)
		switch {
		case hung:
			hungOnce = true // the goroutine still runs: stop calling this entry point
			fail("C1-hang", r, "the call did not end within the watchdog (no memo?)")
			return
		case pan != nil:
			fail("C1-panic", r, fmt.Sprint("panic: ", pan))
			return
		case err != nil:
			fail("C1-error", r, "error: "+err.Error())
			return
		}
		if !a.NoShape {
			if msg := cloneShape(sh, out, !a.MayAlias, after == 0); msg != "" {
				fail("C3-shape", r, msg)
			}
		}
		if U := Units(r, DefaultWeights); !ladder && U <= UnsharedCap {
			if !reflect.DeepEqual(sh, Shared(r)) {
				fail("C4-mutation", r, "the caller's value changed")
			}
			st.Calls++
			uo, _, upan, uerr := cloneCall(a, Unshared(r))
			if upan != nil || uerr != nil {
				fail("C2-unshared", r, fmt.Sprint("the unshared value failed: ", uerr, upan))
				return
			}
			eq := a.Equal
			if eq == nil {
				eq = reflect.DeepEqual
			}
			if !eq(out, uo) {
				fail("C2-equal", r, fmt.Sprintf("shared and unshared results differ:\n      shared:   %s\n      unshared: %s", short(out), short(uo)))
			}
		}
	}
	afters := cfg.Afters
	if len(afters) == 0 || cfg.SetAfter == nil {
		afters = []int{0}
	}
	for _, af := range afters {
		after = af
		if cfg.SetAfter != nil {
			restore := cfg.SetAfter(af)
			defer restore()
		}
		if hungOnce {
			break
		}
		runCloneSpace(t, a, cfg, check, &hungOnce, af == afters[0])
	}
	st.Elapsed = time.Since(start)
	return st
}

func runCloneSpace(t *testing.T, a CloneAdapter, cfg CloneConfig, check func(r *Recipe, ladder bool), hungOnce *bool, first bool) {
	for _, ex := range cfg.Exhaust {
		var cs, ls []RK
		for _, k := range ex.Cont {
			if !slicesContainsRK(cfg.NoKinds, k) && KindClass(k) <= a.Class && (a.Kinds == nil || slicesContainsRK(a.Kinds, k)) {
				cs = append(cs, k)
			}
		}
		for _, k := range ex.Leaf {
			if KindClass(k) <= a.Class && (a.Kinds == nil || slicesContainsRK(a.Kinds, k)) {
				ls = append(ls, k)
			}
		}
		Exhaustive(ex.N, cs, ls, 3, func(r *Recipe) bool { check(r, false); return !*hungOnce })
	}
	if cfg.Random > 0 {
		rng := rand.New(rand.NewSource(cfg.Seed))
		for i := 0; i < cfg.Random && !*hungOnce; i++ {
			check(RandomRecipe(rng, cfg.RandomNodes, a.Class, a.Kinds, a.MaxStr, DefaultWeights), false)
		}
	}
	seeds := SeedRecipes()
	var names []string
	for n := range seeds {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		check(seeds[n], false)
	}
	if cfg.Ladders {
		maxd := a.MaxDepth
		if maxd == 0 {
			maxd = 64
		}
		for _, k := range LadderKinds(a.Class, a.Kinds) {
			if slicesContainsRK(cfg.NoKinds, k) {
				continue
			}
			for _, fan := range []int{2, 3} {
				for _, d := range []int{2, 3, 4, 5, 8, 16, 31, 64} {
					if d <= maxd {
						check(Ladder(k, d, fan), true)
					}
				}
			}
		}
	}
}

// cloneShape reports the first difference between the sharing shape of in and
// out ("" = equal): a parallel walk, once per container of the input.
func cloneShape(in, out any, deep, exact bool) string {
	w := &shapeWalk{exact: exact, fwd: map[shapeKey]shapeKey{}, back: map[shapeKey]shapeKey{}, in: map[shapeKey]bool{}, deep: deep}
	// the identities of the input
	w.collect(reflect.ValueOf(in))
	return w.walk(reflect.ValueOf(in), reflect.ValueOf(out))
}

type shapeWalk struct {
	fwd, back map[shapeKey]shapeKey // input identity <-> output identity
	in        map[shapeKey]bool     // every container identity of the input
	seen      map[shapeKey]bool
	pairs     map[[2]uintptr]bool // boxes (struct or array values held by an interface) already walked, by data word
	deep      bool
	exact     bool // shared stays shared (the memo is on from the first container)
}

// boxWord is the data word of an interface value holding a struct or array.
func boxWord(v reflect.Value) (uintptr, bool) {
	if v.Kind() != reflect.Interface || v.IsNil() {
		return 0, false
	}
	if k := v.Elem().Kind(); k != reflect.Struct && k != reflect.Array {
		return 0, false
	}
	x := v.Interface()
	return uintptr((*[2]unsafe.Pointer)(unsafe.Pointer(&x))[1]), true
}

// shapeKey is the identity of a container: the address, and the length of a
// slice (the windows of one array are distinct containers; the memo keys them so).
type shapeKey struct{ p, n uintptr }

func shapeID(v reflect.Value) (shapeKey, bool) {
	switch v.Kind() {
	case reflect.Map, reflect.Pointer:
		// an empty map has nothing a ladder could hide in: the memo does not record it
		if v.IsNil() || (v.Kind() == reflect.Map && v.Len() == 0) || (v.Kind() == reflect.Pointer && v.Type().Elem().Size() == 0) {
			return shapeKey{}, false
		}
		return shapeKey{p: v.Pointer()}, true
	case reflect.Slice:
		if v.Len() == 0 || v.Type().Elem().Size() == 0 { // an empty slice holds nothing a ladder could hide in
			return shapeKey{}, false
		}
		return shapeKey{v.Pointer(), uintptr(v.Len())}, true
	}
	return shapeKey{}, false
}

func (w *shapeWalk) children(v reflect.Value) []reflect.Value {
	var out []reflect.Value
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			out = append(out, v.Elem())
		}
	case reflect.Pointer:
		if !v.IsNil() {
			out = append(out, v.Elem())
		}
	case reflect.Map:
		for _, k := range sortedKeys(v) {
			out = append(out, v.MapIndex(k))
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			out = append(out, v.Index(i))
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				out = append(out, v.Field(i))
			}
		}
	}
	return out
}

func sortedKeys(v reflect.Value) []reflect.Value {
	ks := v.MapKeys()
	sort.Slice(ks, func(i, j int) bool { return fmt.Sprint(ks[i].Interface()) < fmt.Sprint(ks[j].Interface()) })
	return ks
}

func (w *shapeWalk) collect(v reflect.Value) {
	if w.seen == nil {
		w.seen = map[shapeKey]bool{}
	}
	if b, ok := boxWord(v); ok {
		if w.seen[shapeKey{b | 1, 0}] { // a data word is never odd-aligned: 1 marks "box"
			return
		}
		w.seen[shapeKey{b | 1, 0}] = true
	}
	if id, ok := shapeID(v); ok {
		if w.seen[id] {
			return
		}
		w.seen[id] = true
		w.in[id] = true
	}
	for _, c := range w.children(v) {
		w.collect(c)
	}
	if v.Kind() == reflect.Interface && !v.IsNil() {
		return
	}
}

func (w *shapeWalk) walk(in, out reflect.Value) string {
	if ib, ok := boxWord(in); ok {
		if ob, ok := boxWord(out); ok {
			if w.pairs == nil {
				w.pairs = map[[2]uintptr]bool{}
			}
			if w.pairs[[2]uintptr{ib, ob}] {
				return ""
			}
			w.pairs[[2]uintptr{ib, ob}] = true
		}
	}
	if in.Kind() == reflect.Interface && !in.IsNil() { // an interface holds a non-interface: one step
		in = in.Elem()
	}
	if out.Kind() == reflect.Interface && !out.IsNil() {
		out = out.Elem()
	}
	if !in.IsValid() || !out.IsValid() {
		return ""
	}
	if id, ok := shapeID(in); ok {
		oid, ook := shapeID(out)
		if !ook || in.Kind() != out.Kind() {
			return "" // another kind in the output: the walk stops here
		}
		if w.in[oid] {
			if w.deep {
				return fmt.Sprintf("the output holds a container of the input (%v at %#x)", out.Kind(), oid)
			}
			return "" // passed through (MayAlias): not a copy, nothing to compare
		}
		if f, seen := w.fwd[id]; seen {
			if f != oid && w.exact {
				return fmt.Sprintf("a container the input reaches by several paths was copied to different containers (%v)", in.Kind())
			}
			return ""
		}
		if b, seen := w.back[oid]; seen && b != id {
			return fmt.Sprintf("two distinct containers of the input were merged into one (%v)", in.Kind())
		}
		w.fwd[id], w.back[oid] = oid, id
	}
	if in.Kind() != out.Kind() {
		return ""
	}
	switch in.Kind() {
	case reflect.Pointer:
		return w.walk(in.Elem(), out.Elem())
	case reflect.Map:
		for _, k := range sortedKeys(in) {
			ov := out.MapIndex(k)
			if !ov.IsValid() {
				continue
			}
			if m := w.walk(in.MapIndex(k), ov); m != "" {
				return m
			}
		}
	case reflect.Slice, reflect.Array:
		n := min(in.Len(), out.Len())
		for i := 0; i < n; i++ {
			if m := w.walk(in.Index(i), out.Index(i)); m != "" {
				return m
			}
		}
	case reflect.Struct:
		if in.Type() != out.Type() {
			return ""
		}
		for i := 0; i < in.NumField(); i++ {
			if in.Type().Field(i).IsExported() {
				if m := w.walk(in.Field(i), out.Field(i)); m != "" {
					return m
				}
			}
		}
	}
	return ""
}
