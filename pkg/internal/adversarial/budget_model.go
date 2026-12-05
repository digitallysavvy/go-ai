package adversarial

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The model of the budget (round 116): the properties every budgeted entry
// point must hold over recipes, at small injected limits. An entry point is an
// Adapter; RunModel checks, for every recipe, limit and plant position:
//
//	P1  Unshared(r) is never rejected, at any limit and size
//	P2  when Shared(r) is accepted, its result equals the result of Unshared(r)
//	P3  the band: MustAccept(r) => accepted; MustReject(r, C) => rejected; the
//	    answer in between is deterministic
//	P4  a rejection is bounded: Repeated <= C2*limit + PathFan(r); Enter / Leave
//	    are balanced (no open re-visit) on every return, error paths included
//	P5  the ladders (depth 2..64, fan 2, 3, every container kind as rung) are P3
//	    and P4 on Ladder recipes
//	P6  the caller's Shared(r) value is unchanged by the call

// BudgetView is what the model reads of a Budget.
type BudgetView interface {
	Total() int
	Repeated() int
	OpenDepth() int
}

// Env connects the model to cycleguard (the adversarial package cannot import
// it: cycleguard's tests import this package).
type Env struct {
	// SetLimit installs the injected limit (probe start scaled with it) and
	// returns the restore function.
	SetLimit func(limit int) func()
	// Track records the Budgets created until the returned function is called.
	Track func() func() []BudgetView
	// SetStepBound installs the test step bound (a walk that passes it panics)
	// and returns the restore function; IsStepBound recognises the panic. Both
	// nil: no bound (a walk that never ends hangs the test).
	SetStepBound func(bound int) func()
	IsStepBound  func(recovered any) bool
}

// ErrUnbounded is the outcome of a call that passed the step bound of the
// model: the walk did not end in bounded work.
var ErrUnbounded = fmt.Errorf("the walk passed the step bound of the model")

// stepBound is the number of steps a walk may take at a limit before the model
// calls it unbounded: far above anything a value of at most UnsharedCap units
// costs, far below the expansion of a ladder.
func stepBound(limit int) int { return 4*UnsharedCap + 200*limit + 200000 }

// CallOutcome is one call of an entry point.
type CallOutcome struct {
	Out      any
	Err      error
	Rejected bool // the error is the budget's (a rejection)
}

// Position is one place of the entry point's input that can hold a value.
type Position struct {
	Name string
	Call func(v any) CallOutcome
	// SkipProps: properties that do not apply here, each with the reason the
	// entry point does not read the position (P3-reject: it neither encodes nor
	// copies a value planted here; a test must hold that reason true).
	SkipProps map[string]string
}

// BudgetAdapter registers one budgeted entry point with the model. A lint
// (registrylint) fails when a budgeted walkers.tsv row is covered by no adapter.
type BudgetAdapter struct {
	Name    string   // "ai.canonicalJSON"
	Covers  []string // walkers.tsv keys this adapter exercises
	Class   Class
	Weights Weights
	// Ordered: the entry point walks maps in key order (index order for the
	// keys of a recipe); false: in Go's random order (the spec then uses the
	// smaller of the two extreme orders, and the band is not held where they differ).
	Ordered   bool
	Positions []Position
	// Equal compares two accepted outcomes (P2); nil: reflect.DeepEqual of Out.
	Equal func(a, b CallOutcome) bool
	// NoExpansion: the entry point's output does not expand shared containers
	// (a verdict): P2 compares only the verdict.
	// Kinds: the kinds the entry point takes (nil: every kind of its Class);
	// RkRef is always allowed, RkWindow needs RkBacking and RkWindow listed.
	Kinds []RK
	// MaxStr: the longest string, raw message or byte slice generated (0: 4,096).
	MaxStr int
	// Skip: recipes the entry point cannot take (beyond Class and Kinds).
	Skip func(r *Recipe) bool
	// Units: the work the entry point's budgets record for an unshared value
	// must be Units(r, Weights) + Extra(r) (nil Extra: exactly Units). Nil
	// UnitsOff: checked.
	Extra    func(r *Recipe) int
	UnitsOff bool
	// UnitsPer (round 117): an entry point that runs several budgeted passes
	// over the value (a JSON pre-pass, then a cleaner, then an encoder) checks
	// the work each pass records itself: it gets the totals of the Budgets in
	// creation order for an unshared value of Units U and returns the failure
	// text ("" = holds). It replaces the sum check above.
	UnitsPer func(r *Recipe, w Weights, U int, totals []int) string
	// UnitsAtMost: the entry point may count less than Units (it drops or skips
	// values the JSON form writes: a nil, a byte slice) but never more.
	UnitsAtMost bool
	// RejectAlso: an outcome that counts as a rejection without the budget's
	// error (the config sanitizer drops a value nested past its depth bound).
	RejectAlso func(o CallOutcome) bool
}

// ModelConfig sizes a run.
type ModelConfig struct {
	Limits      []int
	Exhaust     []ExhaustSpec
	Random      int
	RandomNodes int
	Seed        int64
	Ladders     bool
	C, C2       int
	MaxPrint    int
	// NoKinds: kinds left out of the alphabet (a documented gap, see the report).
	NoKinds []RK
}

// ExhaustSpec is one bounded-exhaustive pass: every recipe of N nodes over
// the container kinds Cont and the leaf kinds Leaf.
type ExhaustSpec struct {
	N          int
	Cont, Leaf []RK
}

// DefaultLimits are the injected limits.
var DefaultLimits = []int{1, 8, 64, 1000}

// Failure is one property failure with the smallest recipe found.
type Failure struct {
	Prop   string
	Entry  string
	Pos    string
	Limit  int
	Recipe string
	Msg    string
}

func (f Failure) String() string {
	return fmt.Sprintf("%s [%s @ %s, limit %d]: %s\n    recipe: %s", f.Prop, f.Entry, f.Pos, f.Limit, f.Msg, f.Recipe)
}

// ModelStats is the result of a run.
type ModelStats struct {
	Recipes  int
	Calls    int
	Failures map[string][]Failure // by property
	// FailPos counts the failures of each property at each plant position.
	FailPos map[string]map[string]int
	Elapsed time.Duration
	// The band, measured. MaxAcceptedExcess: the most an accepted value's
	// SharedUnits was above the limit, in units of (probe + largest node).
	// MaxRejectedDeficit: the most a rejected value's SharedUnits was below the
	// limit, same unit. MaxOvershoot: the most Repeated was past the limit at a
	// rejection, in unwinding paths (P4).
	MaxAcceptedExcess  float64
	MaxRejectedDeficit float64
	MaxOvershoot       float64
	// the recipes behind the band measurements
	MinRejectedRecipe, MaxAcceptedRecipe string
}

type model struct {
	a   BudgetAdapter
	env Env
	cfg ModelConfig
	st  *ModelStats
	// the spec of the recipe being run (it does not depend on the limit)
	last *Recipe
	spec specInfo
	// stop ends the run once a walk that does not end has been seen this many
	// times (each costs the whole step bound: a mutant that breaks every shared
	// container would otherwise take hours to report)
	stop bool
}

// specInfo is the spec of one recipe under the adapter's weights.
type specInfo struct {
	U, S, smin, smax, maxNode, pathFan, budgeted int
	hasRef                                       bool
}

func (m *model) info(r *Recipe) specInfo {
	if m.last == r {
		return m.spec
	}
	w := m.a.Weights
	in := specInfo{U: Units(r, w), S: SharedUnits(r, w), hasRef: HasRef(r), maxNode: MaxNode(r, w), pathFan: PathFan(r, w)}
	in.smin, in.smax = in.S, in.S
	if !m.a.Ordered {
		in.smin, in.smax = SharedRange(r, w)
		in.S = in.smin
	}
	if w.GenericMemo {
		in.budgeted = BudgetedUnits(r, w)
	}
	m.last, m.spec = r, in
	return in
}

func (m *model) call(pos Position, v any, limit int) (o CallOutcome, views []BudgetView) {
	stop := m.env.Track()
	if m.env.SetStepBound != nil {
		defer m.env.SetStepBound(stepBound(limit))()
	}
	defer func() {
		if r := recover(); r != nil {
			if m.env.IsStepBound == nil || !m.env.IsStepBound(r) {
				panic(r)
			}
			o, views = CallOutcome{Err: ErrUnbounded}, stop()
		}
	}()
	o = pos.Call(v)
	return o, stop()
}

type propFail struct{ prop, msg string }

// check runs every property for one recipe, limit and position.
func (m *model) check(r *Recipe, limit int, pos Position, ladder bool) []propFail {
	var out []propFail
	fail := func(p, msg string) { out = append(out, propFail{p, msg}) }
	a, w := m.a, m.a.Weights
	in := m.info(r)
	U, S, hasRef, smin, smax := in.U, in.S, in.hasRef, in.smin, in.smax
	maxNode, pathFan := in.maxNode, in.pathFan
	restore := m.env.SetLimit(limit)
	defer restore()
	sh := Shared(r)
	o, views := m.call(pos, sh, limit)
	m.st.Calls++
	if o.Err == ErrUnbounded {
		fail("P4-unbounded", "the walk did not end within the step bound (an expansion the walk does not see as shared)")
		return out
	}
	for _, v := range views {
		if v.OpenDepth() != 0 {
			fail("P4-balance", fmt.Sprintf("a Budget has %d re-visits open after the call (Enter / Leave unbalanced)", v.OpenDepth()))
		}
	}
	if o.Err != nil && !o.Rejected {
		fail("P0-error", fmt.Sprintf("unexpected error: %v", o.Err))
	}
	if !reflect.DeepEqual(sh, Shared(r)) {
		fail("P6", "the caller's value changed")
	}
	// the unshared value does not depend on the limit: it is run at the smallest
	// limit (the hardest for P1) and the largest
	if U <= UnsharedCap && !ladder && (limit == m.cfg.Limits[0] || limit == m.cfg.Limits[len(m.cfg.Limits)-1]) {
		ou, uviews := m.call(pos, Unshared(r), limit)
		m.st.Calls++
		for _, v := range uviews {
			if v.OpenDepth() != 0 {
				fail("P4-balance", fmt.Sprintf("unshared: a Budget has %d re-visits open", v.OpenDepth()))
			}
		}
		// P0: the weights are the documented ones (an unshared value is counted exactly)
		if !a.UnitsOff && !ou.Rejected && ou.Err == nil {
			want := U
			if w.GenericMemo {
				want = in.budgeted
			}
			if a.Extra != nil {
				want += a.Extra(r)
			}
			got := 0
			for _, v := range uviews {
				got += v.Total()
			}
			if a.UnitsPer != nil {
				var gots []int
				for _, v := range uviews {
					gots = append(gots, v.Total())
				}
				if msg := a.UnitsPer(r, w, U, gots); msg != "" {
					fail("P0-units", msg)
				}
			} else if got > want || (got != want && !a.UnitsAtMost) {
				fail("P0-units", fmt.Sprintf("the budgets recorded %d units for a value of %d (Units=%d, extra %d)", got, want, U, want-U))
			}
		}
		switch {
		case ou.Rejected:
			fail("P1", fmt.Sprintf("the unshared value was rejected: %v", ou.Err))
		case ou.Err != nil:
			fail("P0-error", fmt.Sprintf("unshared: unexpected error: %v", ou.Err))
		case o.Err == nil:
			eq := a.Equal
			if eq == nil {
				eq = func(x, y CallOutcome) bool { return reflect.DeepEqual(x.Out, y.Out) }
			}
			if !eq(o, ou) {
				fail("P2", fmt.Sprintf("shared and unshared results differ:\n      shared:   %s\n      unshared: %s", short(o.Out), short(ou.Out)))
			}
		}
	}
	// P3
	mustReject := S > m.cfg.C*limit+Probe(limit)+maxNode
	if hasRef {
		if (!hasRef || U <= limit) && o.Rejected {
			fail("P3-accept", fmt.Sprintf("rejected, but Units=%d <= limit (SharedUnits=%d): %v", U, S, o.Err))
		}
		rejected := o.Rejected || (a.RejectAlso != nil && a.RejectAlso(o))
		if mustReject && !rejected && o.Err == nil {
			fail("P3-reject", fmt.Sprintf("accepted, but SharedUnits=%d > %d*limit+probe+maxnode (Units=%d)", S, m.cfg.C, U))
		}
		inBand := U > limit && !mustReject
		if inBand && (a.Ordered || (smin == smax && !wideMaps(r))) {
			for i := 0; i < 2; i++ {
				o2, _ := m.call(pos, Shared(r), limit)
				if o2.Rejected != o.Rejected {
					fail("P3-determinism", fmt.Sprintf("the same recipe was rejected=%v, then rejected=%v (Units=%d SharedUnits=%d)", o.Rejected, o2.Rejected, U, S))
					break
				}
			}
		}
	}
	// band measurements (in units of the slack: probe + largest node)
	if hasRef && U > limit && !pos.skip("P3-reject") {
		slack := float64(Probe(limit) + maxNode)
		rejected := o.Rejected || (a.RejectAlso != nil && a.RejectAlso(o))
		switch {
		case rejected:
			if d := float64(limit-smax) / slack; d > m.st.MaxRejectedDeficit || m.st.MinRejectedRecipe == "" {
				m.st.MaxRejectedDeficit = d
				m.st.MinRejectedRecipe = fmt.Sprintf("limit %d S=%d..%d U=%d (impl: %s) %s", limit, smin, smax, U, viewSummary(views), clip(r.String()))
			}
		case o.Err == nil:
			if d := float64(smin-limit) / slack; d > m.st.MaxAcceptedExcess || m.st.MaxAcceptedRecipe == "" {
				m.st.MaxAcceptedExcess = d
				m.st.MaxAcceptedRecipe = fmt.Sprintf("limit %d S=%d..%d U=%d (impl: %s) %s", limit, smin, smax, U, viewSummary(views), clip(r.String()))
			}
		}
	}
	if o.Rejected {
		for _, v := range views {
			if ov := float64(v.Repeated()-limit) / float64(pathFan); ov > m.st.MaxOvershoot {
				m.st.MaxOvershoot = ov
			}
			if bound := m.cfg.C2*limit + pathFan; v.Repeated() > bound {
				fail("P4-bound", fmt.Sprintf("Repeated=%d at rejection, bound %d*%d+%d (the unwinding path)", v.Repeated(), m.cfg.C2, limit, pathFan))
			}
		}
	}
	if len(pos.SkipProps) > 0 {
		keep := out[:0]
		for _, f := range out {
			if _, skip := pos.SkipProps[f.prop]; !skip {
				keep = append(keep, f)
			}
		}
		out = keep
	}
	return out
}

func short(v any) string {
	var s string
	switch x := v.(type) {
	case []byte:
		s = string(x)
	case string:
		s = x
	default:
		b, err := json.Marshal(v)
		if err != nil {
			b = []byte(reflect.TypeOf(v).String())
		}
		s = string(b)
	}
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

func (m *model) record(r *Recipe, limit int, pos Position, ladder bool, fails []propFail) {
	seen := map[string]bool{}
	for _, f := range fails {
		if seen[f.prop] {
			continue
		}
		seen[f.prop] = true
		if m.st.FailPos[f.prop] == nil {
			m.st.FailPos[f.prop] = map[string]int{}
		}
		m.st.FailPos[f.prop][pos.Name]++
		if f.prop == "P4-unbounded" && len(m.st.Failures[f.prop]) >= 300 {
			m.stop = true
		}
		if len(m.st.Failures[f.prop]) >= m.cfg.MaxPrint+5 {
			m.st.Failures[f.prop] = append(m.st.Failures[f.prop], Failure{}) // count only
			continue
		}
		small := m.minimise(r, limit, pos, ladder, f.prop)
		var msg string
		for _, g := range m.check(small, limit, pos, ladder) {
			if g.prop == f.prop {
				msg = g.msg
			}
		}
		if msg == "" { // a failure that does not repeat (map order): keep the recipe it happened on
			small, msg = r, f.msg+" (did not repeat on the minimised recipe: the original is shown)"
		}
		m.st.Failures[f.prop] = append(m.st.Failures[f.prop], Failure{Prop: f.prop, Entry: m.a.Name, Pos: pos.Name, Limit: limit, Recipe: clip(small.String()), Msg: msg})
	}
}

// minimise greedily shrinks r while property prop still fails.
func (m *model) minimise(r *Recipe, limit int, pos Position, ladder bool, prop string) *Recipe {
	fails := func(c *Recipe) (bad bool) {
		defer func() {
			if recover() != nil {
				bad = false
			}
		}()
		for _, f := range m.check(c, limit, pos, ladder) {
			if f.prop == prop {
				return true
			}
		}
		return false
	}
	cur := r
	for round := 0; round < 200; round++ {
		improved := false
		for _, c := range shrinks(cur) {
			if fails(c) {
				cur, improved = c, true
				break
			}
		}
		if !improved {
			break
		}
	}
	return cur
}

// shrinks lists the recipes one step smaller than r.
func shrinks(r *Recipe) []*Recipe {
	var out []*Recipe
	n := r.Size()
	for i := n - 1; i >= 1; i-- {
		// remove node i from its parent, replace it by Null, hoist its first kid
		for mode := 0; mode < 3; mode++ {
			c := r.Fork()
			nodes := c.nodes
			target := nodes[i]
			done := false
			for _, p := range nodes {
				for j, k := range p.Kids {
					if k != target {
						continue
					}
					switch mode {
					case 0:
						p.Kids = append(append([]*RNode{}, p.Kids[:j]...), p.Kids[j+1:]...)
						done = true
					case 1:
						p.Kids[j] = &RNode{K: RkNull}
						done = len(target.Kids) > 0 || target.K != RkNull
					case 2:
						if len(target.Kids) > 0 {
							p.Kids[j] = target.Kids[0]
							done = true
						}
					}
				}
			}
			if done {
				out = append(out, c.Index())
			}
		}
	}
	// shorten strings
	for i, nd := range r.nodes {
		if (nd.K == RkStr || nd.K == RkRaw || nd.K == RkBytes) && nd.N > 0 {
			c := r.Fork()
			c.nodes[i].N = 0
			out = append(out, c)
		}
	}
	return out
}

// RunModel runs the model for one adapter.
func RunModel(t *testing.T, a BudgetAdapter, env Env, cfg ModelConfig) *ModelStats {
	t.Helper()
	if len(cfg.Limits) == 0 {
		cfg.Limits = DefaultLimits
	}
	if cfg.MaxPrint == 0 {
		cfg.MaxPrint = 3
	}
	m := &model{a: a, env: env, cfg: cfg, st: &ModelStats{Failures: map[string][]Failure{}, FailPos: map[string]map[string]int{}}}
	start := time.Now()
	seq := 0
	var slow time.Duration
	if ms, err := strconv.Atoi(os.Getenv("R116_SLOW_MS")); err == nil {
		slow = time.Duration(ms) * time.Millisecond
	}
	run := func(r *Recipe, ladder bool) {
		if m.stop {
			return
		}
		if !Accepts(a.Class, r) || (a.Skip != nil && a.Skip(r)) || hasKind(r, cfg.NoKinds) || (a.Kinds != nil && OnlyKinds(a.Kinds...)(r)) {
			return
		}
		m.st.Recipes++
		seq++
		if slow > 0 { // development: name the recipes that take long
			t0 := time.Now()
			defer func() {
				if d := time.Since(t0); d > slow {
					t.Logf("slow recipe (%v): %s", d.Round(time.Millisecond), clip(r.String()))
				}
			}()
		}
		for pi, pos := range a.Positions {
			// an entry point with many positions runs each recipe at one of them,
			// in turn (ladders: at all): every position sees a 1/len(positions)
			// sample of the space
			if k := len(a.Positions); k > 3 && !ladder && (seq+pi)%k != 0 {
				continue
			}
			for _, l := range cfg.Limits {
				if fs := m.check(r, l, pos, ladder); len(fs) > 0 {
					m.record(r, l, pos, ladder, fs)
				}
			}
		}
	}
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
		Exhaustive(ex.N, cs, ls, 3, func(r *Recipe) bool { run(r, false); return true })
	}
	if cfg.Random > 0 {
		rng := rand.New(rand.NewSource(cfg.Seed))
		for i := 0; i < cfg.Random; i++ {
			run(RandomRecipe(rng, cfg.RandomNodes, a.Class, a.Kinds, a.MaxStr, a.Weights), false)
		}
	}
	names := make([]string, 0, 8)
	seeds := SeedRecipes()
	for name := range seeds {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		run(seeds[name], false)
	}
	if cfg.Ladders {
		for _, k := range LadderKinds(a.Class, a.Kinds) {
			if slicesContainsRK(cfg.NoKinds, k) {
				continue
			}
			for _, fan := range []int{2, 3} {
				for _, d := range []int{2, 3, 4, 5, 8, 16, 31, 64} {
					run(Ladder(k, d, fan), true)
				}
			}
		}
	}
	m.st.Elapsed = time.Since(start)
	return m.st
}

// Report logs the stats and fails t for every property failure.
func (st *ModelStats) Report(t *testing.T, name string) {
	t.Helper()
	t.Logf("%s: %d recipes, %d calls, %v; band (units of probe+maxnode): accepted up to %.2f over the limit, rejected down to %.2f under it; Repeated past the limit at a rejection: %.2f unwinding paths",
		name, st.Recipes, st.Calls, st.Elapsed.Round(time.Millisecond), st.MaxAcceptedExcess, st.MaxRejectedDeficit, st.MaxOvershoot)
	t.Logf("%s: max accepted: %s\n    min rejected: %s", name, st.MaxAcceptedRecipe, st.MinRejectedRecipe)
	var props []string
	for p := range st.Failures {
		props = append(props, p)
	}
	sort.Strings(props)
	for _, p := range props {
		fs := st.Failures[p]
		var b strings.Builder
		shown := 0
		for _, f := range fs {
			if f.Prop == "" {
				continue
			}
			if shown < 3 {
				b.WriteString("\n  " + f.String())
				shown++
			}
		}
		var where []string
		for pos, n := range st.FailPos[p] {
			where = append(where, fmt.Sprintf("%s (%d)", pos, n))
		}
		sort.Strings(where)
		t.Errorf("%s: %d failures of %s at %d positions: %s; smallest:%s", name, len(fs), p, len(where), strings.Join(where, ", "), b.String())
	}
}

func slicesContainsRK(s []RK, k RK) bool {
	for _, x := range s {
		if x == k {
			return true
		}
	}
	return false
}

func hasKind(r *Recipe, ks []RK) bool {
	for _, n := range r.nodes {
		if slicesContainsRK(ks, n.K) {
			return true
		}
	}
	return false
}

// Cost is how expensive one call of an entry point is: the exhaustive part of
// the space shrinks with it (the random part is 20,000 recipes for every entry
// point, 3,000 under -race).
type Cost int

// Costs: Light is a pre-pass over a value (microseconds), Medium a copy,
// Heavy a canonical writer, a sanitizer or a validator.
const (
	CostLight Cost = iota
	CostMedium
	CostHeavy
)

// StandardConfig is the space of the round-116 model for entry points of
// class c and cost: exhaustive passes over small recipes (Light: every recipe
// of 4 nodes over the middle alphabet and of 5 nodes over the core one;
// Medium: 4 nodes over the middle alphabet with five leaf kinds; Heavy: 3 nodes over the middle alphabet and 4 over the
// core), 20,000 random recipes up to 40 nodes (fixed seed), the P5 ladders.
// Under -race the random sample is 3,000 (Light), 1,500 (Medium) or 700 (Heavy)
// recipes and the exhaustive sizes are one less.
func StandardConfig(c Class, cost Cost, noKinds ...RK) ModelConfig {
	cfg := ModelConfig{C: 1, C2: 1, Random: 20000, RandomNodes: 40, Seed: 116, Ladders: true, NoKinds: noKinds}
	mid := ExhaustSpec{N: 4,
		Cont: []RK{RkMap, RkSlice, RkPtr, RkTSlice, RkEmbed, RkMapInt, RkBacking},
		Leaf: []RK{RkStr, RkNull, RkZeroPtr, RkEmptySlice, RkMarshalP, RkRaw, RkBytes, RkNumber, RkZeroSlice}}
	core := ExhaustSpec{N: 5, Cont: []RK{RkMap, RkSlice, RkBacking}, Leaf: []RK{RkStr, RkNull, RkZeroPtr}}
	// the boxed values (identity of boxed values, round 116): every box container over a
	// small alphabet, with the boxes that must have no identity as leaves
	boxes := ExhaustSpec{N: 4,
		Cont: []RK{RkSlice, RkBox, RkArr, RkEmbedPtr, RkBoxMaps, RkBoxPtrs, RkBoxNE, RkBoxSmall},
		Leaf: []RK{RkStr, RkNull, RkBoxNil, RkBoxFree, RkBoxZero}}
	switch cost {
	case CostLight:
		cfg.Exhaust = []ExhaustSpec{mid, core, boxes}
	case CostMedium:
		mid.Leaf = []RK{RkStr, RkNull, RkZeroPtr, RkEmptySlice, RkMarshalP}
		boxes.N = 3
		cfg.Exhaust = []ExhaustSpec{mid, boxes}
	default:
		mid.N, core.N, boxes.N = mid.N-1, core.N-1, 3
		cfg.Exhaust = []ExhaustSpec{mid, core, boxes}
	}
	if RaceEnabled {
		cfg.Random = map[Cost]int{CostLight: 3000, CostMedium: 1500, CostHeavy: 700}[cost]
		for i := range cfg.Exhaust {
			cfg.Exhaust[i].N--
		}
	}
	if os.Getenv("R116_QUICK") != "" { // development: a sample of the space
		cfg.Random = 2000
		cfg.Exhaust = []ExhaustSpec{{N: 3, Cont: mid.Cont, Leaf: mid.Leaf}}
	}
	return cfg
}

// OnlyKinds returns a Skip function that keeps the recipes made of the given
// kinds (and RkRef, which has no kind of its own).
func OnlyKinds(ks ...RK) func(*Recipe) bool {
	return func(r *Recipe) bool {
		for _, n := range r.nodes {
			if n.K != RkRef && !slicesContainsRK(ks, n.K) {
				return true
			}
		}
		return false
	}
}

func clip(s string) string {
	if len(s) > 700 {
		return s[:700] + "..."
	}
	return s
}

func (p Position) skip(prop string) bool { _, ok := p.SkipProps[prop]; return ok }

// NoLongStrings skips the recipes that hold a string of 4,096 bytes.
func NoLongStrings(r *Recipe) bool {
	for _, n := range r.nodes {
		if n.K == RkStr && StrLens[n.N] >= 4096 {
			return true
		}
	}
	return false
}

// AllOf combines Skip functions: a recipe is skipped when any of them skips it.
func AllOf(fs ...func(*Recipe) bool) func(*Recipe) bool {
	return func(r *Recipe) bool {
		for _, f := range fs {
			if f(r) {
				return true
			}
		}
		return false
	}
}

// wideMaps reports whether a map of the recipe has three entries or more: the
// order Go walks them in has more than the two orders (in order, reversed) the
// spec tries, so the verdict between the bounds may differ from run to run.
func wideMaps(r *Recipe) bool {
	for _, n := range r.nodes {
		if (n.K == RkMap || n.K == RkTMap || n.K == RkMapInt) && len(n.Kids) >= 3 {
			return true
		}
	}
	return false
}

func viewSummary(vs []BudgetView) string {
	var parts []string
	for _, v := range vs {
		parts = append(parts, fmt.Sprintf("repeated %d of %d", v.Repeated(), v.Total()))
	}
	return strings.Join(parts, ", ")
}
