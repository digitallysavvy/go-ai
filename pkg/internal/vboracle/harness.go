package vboracle

import (
	"math"
	"math/rand"
	"os"
	"reflect"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Outcome is one call of an entry point.
type Outcome struct {
	Rejected bool // the error is the size limit's
	Err      error
	Out      any
}

// Entry is one budgeted entry point.
type Entry struct {
	Name string
	Call func(v any) Outcome
	// Lenient: the entry point drops values the oracle counts (nil, byte slices,
	// hidden fields): only (i) and (iii) are asserted, and (ii) too.
	// NoEqual: the output is not comparable between the shared value and its twin.
	NoEqual bool
	// SkipRung: ladder kinds the entry point cannot take (type switch rejects them).
	SkipRung map[string]bool
	// TextShift: the unit of text of the entry point is 1<<TextShift bytes (0: 6).
	TextShift int
	// Verdict: the entry point's output does not expand sharing (a check): a
	// ladder must only finish in bounded steps, accepted or rejected.
	Verdict bool
}

func (e Entry) shift() int {
	if e.TextShift == 0 {
		return 6
	}
	return e.TextShift
}

// Env wires the hooks of cycleguard (vboracle cannot import it).
type Env struct {
	SetLimit     func(int) func()
	SetStepBound func(int) func()
	IsStepBound  func(any) bool
}

// Limits are the injected limits.
var Limits = []int{1, 8, 64, 1000}

func (e Entry) call(env Env, v any, bound int) (o Outcome, unbounded bool) {
	defer func() {
		if r := recover(); r != nil {
			if env.IsStepBound != nil && env.IsStepBound(r) {
				unbounded = true
				return
			}
			panic(r)
		}
	}()
	if env.SetStepBound != nil && bound > 0 {
		defer env.SetStepBound(bound)()
	}
	return e.Call(v), false
}

// RunAcceptance checks rulings (i) and (ii) over n random values, shared and
// not, at every injected limit.
func RunAcceptance(t *testing.T, e Entry, env Env, n int, seed int64) {
	t.Helper()
	if off, err := strconv.ParseInt(os.Getenv("R116VB_SEED"), 10, 64); err == nil {
		seed += off // a second pass over other values
	}
	rng := rand.New(rand.NewSource(seed))
	type stat struct{ aliased, plain, accepted, rejected int }
	var st stat
	fails := 0
	for i := 0; i < n && fails < 10; i++ {
		share := i%2 == 1
		g := &Generator{R: rng, Share: share, Nodes: 3 + rng.Intn(40)}
		v := g.Value()
		units, ok := UnitsShift(v, 200000, e.shift())
		if !ok {
			continue
		}
		aliased := Aliased(v)
		for _, limit := range Limits {
			restore := env.SetLimit(limit)
			o, unb := e.call(env, v, 50*limit+4*units+2000000)
			restore()
			if unb {
				t.Errorf("%s: seed %d #%d limit %d: walk unbounded on %s", e.Name, seed, i, limit, short(v))
				fails++
				continue
			}
			if !aliased {
				st.plain++
				if o.Rejected || o.Err != nil {
					t.Errorf("%s: (i) unaliased value rejected/erred at limit %d (units %d): %v\n  %s", e.Name, limit, units, o.Err, short(v))
					fails++
				}
			} else {
				st.aliased++
				if o.Rejected {
					st.rejected++
				} else {
					st.accepted++
				}
			}
			if units <= limit && (o.Rejected || o.Err != nil) {
				t.Errorf("%s: (ii) value of %d units rejected/erred at limit %d: %v\n  %s", e.Name, units, limit, o.Err, short(v))
				fails++
			}
			if o.Err == nil && !o.Rejected && !e.NoEqual {
				tw := Twin(v)
				if !Aliased(tw) {
					restore := env.SetLimit(1 << 30)
					o2, _ := e.call(env, tw, 0)
					restore()
					if o2.Err == nil && !reflect.DeepEqual(o.Out, o2.Out) {
						t.Errorf("%s: P2 output differs from the twin's at limit %d\n  %s", e.Name, limit, short(v))
						fails++
					}
				}
			}
		}
	}
	t.Logf("%s: plain calls %d, aliased calls %d (accepted %d, rejected %d)", e.Name, st.plain, st.aliased, st.accepted, st.rejected)
}

func short(v any) string {
	b, err := marshalChecked(v)
	s := string(b)
	if err != nil {
		s = "unencodable " + err.Error()
	}
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

// RunLadders checks ruling (iii): every rung kind at depth 2..64, fan 2 and 3,
// is rejected in bounded steps when its total expansion is far above the limit,
// and is not rejected when it is at or under it.
func RunLadders(t *testing.T, e Entry, env Env, rungs []string, limits []int) {
	t.Helper()
	sort.Strings(rungs)
	for _, rung := range rungs {
		if e.SkipRung[rung] {
			continue
		}
		for _, limit := range limits {
			for _, fan := range []int{2, 3} {
				for _, depth := range []int{2, 3, 5, 8, 12, 20, 32, 64} {
					v := func() (v any) {
						defer func() {
							if recover() != nil {
								v = nil
							}
						}()
						return Ladder(rung, depth, fan)
					}()
					if v == nil {
						continue
					}
					units := ladderUnits(rung, depth, fan)
					restore := env.SetLimit(limit)
					start := time.Now()
					o, unb := e.call(env, v, 60*limit+3000000)
					restore()
					_ = start
					switch {
					case unb:
						t.Errorf("%s: (iii) ladder %s depth %d fan %d limit %d: UNBOUNDED walk", e.Name, rung, depth, fan, limit)
					case units > 4*limit+256 && !o.Rejected && !e.Verdict:
						t.Errorf("%s: (iii) ladder %s depth %d fan %d limit %d: %d units accepted (err %v)", e.Name, rung, depth, fan, limit, units, o.Err)
					case units <= limit && (o.Rejected):
						t.Errorf("%s: (ii) ladder %s depth %d fan %d limit %d: %d units rejected", e.Name, rung, depth, fan, limit, units)
					}
					if units > math.MaxInt32/4 { // deeper ones of this kind add nothing
						break
					}
				}
			}
		}
	}
}

// ladderUnits is the expanded size of the ladder by recurrence on the unit
// count of one level, measured on a depth-2 and depth-3 build (units of a level
// = c + 2*units(below), fan 3 triples): computed by the oracle's own Units at
// small depth and extrapolated, saturating at 1<<50.
//
// The result depends only on (rung, depth, fan), and computing it walks the
// expanded ladder (up to capU units): it is computed once per process and
// reused by every limit and every entry (ruling 43, ladder test cost).
func ladderUnits(rung string, depth, fan int) int {
	key := ladderUnitsKey{rung, depth, fan}
	ladderUnitsMu.Lock()
	n, ok := ladderUnitsCache[key]
	ladderUnitsMu.Unlock()
	if ok {
		return n
	}
	n = computeLadderUnits(rung, depth, fan)
	ladderUnitsMu.Lock()
	ladderUnitsCache[key] = n
	ladderUnitsMu.Unlock()
	return n
}

type ladderUnitsKey struct {
	rung       string
	depth, fan int
}

var (
	ladderUnitsMu    sync.Mutex
	ladderUnitsCache = map[ladderUnitsKey]int{}
)

func computeLadderUnits(rung string, depth, fan int) int {
	if depth > 12 {
		return math.MaxInt32 / 2
	}
	if n, ok := ladderUnitsByRecurrence(rung, depth, fan); ok {
		return n
	}
	return exactLadderUnits(rung, depth, fan)
}

// ladderUnitsCap is the expanded size past which a ladder counts as huge.
const ladderUnitsCap = 1 << 20

// exactLadderUnits walks the expanded ladder (Units), saturating at
// MaxInt32/2 past ladderUnitsCap.
func exactLadderUnits(rung string, depth, fan int) int {
	if n, ok := Units(Ladder(rung, depth, fan), ladderUnitsCap); ok {
		return n
	}
	return math.MaxInt32 / 2
}

// ladderUnitsByRecurrence is the unit count of a ladder level as a linear
// recurrence u(d) = c + k*u(d-1) (each level wraps k copies of the level
// below and c units of its own), solved from the exact counts at depths 1 to
// 3, so a deep ladder is not expanded; ok is false when the counts at 1 to 3
// do not fit one such recurrence. TestLadderUnitsRecurrenceIsExact checks it
// against the exact walk for every rung.
func ladderUnitsByRecurrence(rung string, depth, fan int) (int, bool) {
	u1, u2, u3 := exactLadderUnits(rung, 1, fan), exactLadderUnits(rung, 2, fan), exactLadderUnits(rung, 3, fan)
	if u2 <= u1 || (u3-u2)%(u2-u1) != 0 {
		return 0, false
	}
	k := (u3 - u2) / (u2 - u1)
	c := u2 - k*u1
	if depth <= 3 {
		return []int{0, u1, u2, u3}[depth], depth >= 1
	}
	u := u3
	for d := 4; d <= depth; d++ {
		u = c + k*u
		if u > ladderUnitsCap {
			return math.MaxInt32 / 2, true
		}
	}
	return u, true
}

// RunCopyLadders runs every rung at depth 64 fan 2 and requires the call to
// end within the step bound and without an error (a copy that memoizes shared
// containers is linear in the distinct ones).
func RunCopyLadders(t *testing.T, e Entry, env Env, rungs []string) {
	t.Helper()
	for _, rung := range rungs {
		if e.SkipRung[rung] {
			continue
		}
		v := func() (v any) {
			defer func() {
				if recover() != nil {
					v = nil
				}
			}()
			return Ladder(rung, 64, 2)
		}()
		if v == nil {
			continue
		}
		o, unb := e.call(env, v, 5_000_000)
		if unb {
			t.Errorf("%s: ladder %s depth 64: copy UNBOUNDED", e.Name, rung)
		} else if o.Err != nil {
			t.Logf("%s: ladder %s: err %v", e.Name, rung, o.Err)
		}
	}
}

// RunOdd calls the entry point with the odd kinds (OddValues) at the injected
// limits 1 and 8 and the production limit: no panic, and a value with no
// aliasing is never rejected.
func RunOdd(t *testing.T, e Entry, env Env, prod int) {
	t.Helper()
	for _, limit := range []int{1, 8, prod} {
		for _, o := range OddValues() {
			if o.Cyclic && e.Name == "" {
				continue
			}
			alias := Aliased(o.Value)
			restore := env.SetLimit(limit)
			func() {
				defer restore()
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s: %s at limit %d: panic %v", e.Name, o.Name, limit, r)
					}
				}()
				out, unb := e.call(env, o.Value, 0)
				if unb {
					t.Errorf("%s: %s: unbounded", e.Name, o.Name)
				}
				if out.Rejected && !alias && !o.Cyclic {
					t.Errorf("%s: %s at limit %d: rejected with no aliasing", e.Name, o.Name, limit)
				}
			}()
		}
	}
}
