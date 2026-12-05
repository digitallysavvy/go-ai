package adversarial

import "math"

// The spec of the budget (round 116), written on the recipe and nothing else
// (no reflection on a built value). The documented rule (cycleguard.Budget): a
// value is one unit, text adds one unit per 2^TextShift bytes; a walk is
// rejected when it has entered a container twice and has done more than the
// limit of work inside containers it entered a second or later time.
//
// The functions are pure over the recipe:
//
//	Units(r, w)       the units of the fully expanded value (what its JSON
//	                  would be, one copy per path), saturating
//	SharedUnits(r, w) the units written inside containers entered a second or
//	                  later time (the outermost such container only)
//	HasRef(r)         whether anything is shared at all
//
// and the band the implementation is held to (see Band):
//
//	MustAccept(r, w, limit)  !HasRef(r) || Units(r, w) <= limit
//	MustReject(r, w, limit)  SharedUnits(r, w) > C * limit
//
// What counts as "a container": a non-empty map or slice, a non-nil pointer to
// a value with size, and a struct or array value held by an interface (the
// boxed value: two interfaces copied from one hold the same box) that has an
// identity (cycleguard/boxid.go): more than one machine word, a type that can
// hold a pointer, map, slice or interface, and something live in it (a zero
// value or a constant is one shared read-only box: not a container). A
// zero-size pointer or slice is not one (all
// of them share an address), and a window is identified by its backing array
// and its first element only (a[:1] and a[:2] are one container, a[1:2] is
// another: the overlap that starts elsewhere is the documented non-detection).
//
// Exemption (accepted residual, tested in the model): the output of a custom
// MarshalJSON / MarshalText is its own: it counts one unit however large, so a
// marshaler that returns a large text from many places is bounded by neither
// the walk nor this spec. The alphabet's marshalers return constant small text.

// Weights are the weights of one entry point class.
type Weights struct {
	// TextShift: a string, map key or byte slice of n bytes adds n>>TextShift
	// units (6: 64 bytes; 4 for the config sanitizer); 0: text is not counted.
	TextShift int
	// RawDecoded: a json.RawMessage is also counted as the value it decodes to
	// (the canonical writers decode and write it).
	RawDecoded bool
	// GenericMemo: the entry point memoizes the generic containers it meets at
	// its own level (map[string]any, []any: a pure check, linear in the
	// distinct ones) and budgets only the typed values it hands to encoding/json
	// (their pre-pass, CountJSON). A re-met generic container costs nothing.
	GenericMemo bool
	// NilFree: a nil element of a map or slice (an untyped or typed nil) costs
	// nothing: the entry point does not walk it (the config sanitizer; a nil
	// field of a struct is walked and costs a unit).
	NilFree bool
	// PtrFused: a pointer and the struct it points to are one unit (the
	// sanitizer dereferences in the same call that counts the value).
	PtrFused bool
	// EmbedLast: a struct is walked with its embedded struct's fields after its
	// own (the config sanitizer's order), not in field order (encoding/json's).
	EmbedLast bool
}

// DefaultWeights is the documented weight: a value 1, text 1 per 64 bytes.
var DefaultWeights = Weights{TextShift: 6}

const unitsSat = math.MaxInt / 4

func sat(a, b int) int {
	if a >= unitsSat-b {
		return unitsSat
	}
	return a + b
}

func (w Weights) text(n int) int {
	if w.TextShift == 0 {
		return 0
	}
	return n >> w.TextShift
}

// genericKind is a kind the memoizing entry points walk themselves.
func genericKind(k RK) bool {
	switch k {
	case RkMap, RkSlice, RkBacking, RkWindow, RkStr, RkFloat, RkBool, RkNull, RkNilMap, RkEmptyMap, RkNilSlice, RkEmptySlice:
		return true
	}
	return false
}

type spec struct {
	r       *Recipe
	w       Weights
	memo    map[int]int
	rewalk  map[int]int
	entered map[[2]int]bool
	walked  map[int]bool
	shared  int
	rev     bool            // visit the entries of maps in reverse order
	memo2   map[[2]int]bool // generic containers met at the entry point's own level (GenericMemo)
}

func newSpec(r *Recipe, w Weights) *spec {
	return &spec{r: r, w: w, memo: map[int]int{}, rewalk: map[int]int{}, entered: map[[2]int]bool{}, walked: map[int]bool{}}
}

func (s *spec) resolve(n *RNode) *RNode {
	if n.K == RkRef {
		return s.r.nodes[n.Ref]
	}
	return n
}

// kids of n as the walk sees them (a window: the elements of its backing).
func (s *spec) kids(n *RNode) []*RNode {
	if n.K == RkWindow {
		back := s.r.nodes[n.Ref]
		hi := min(n.Hi, len(back.Kids))
		lo := min(n.Lo, hi)
		return back.Kids[lo:hi]
	}
	return n.Kids
}

// kidAt is the units of the i-th field of a struct kind (a missing kid is nil: 1).
func (s *spec) kidAt(n *RNode, i int) int {
	if i < len(n.Kids) {
		return s.units(n.Kids[i])
	}
	return 1
}

func (s *spec) units(n *RNode) int {
	n = s.resolve(n)
	if n.K != RkWindow {
		if u, ok := s.memo[n.ID]; ok {
			return u
		}
	}
	u := s.compute(n)
	if n.K != RkWindow {
		s.memo[n.ID] = u
	}
	return u
}

func (s *spec) compute(n *RNode) int {
	w := s.w
	sum := func(extra func(i int) int) int {
		t := 1
		for i, k := range s.kids(n) {
			if extra != nil {
				t = sat(t, extra(i))
			}
			if !s.nilElem(k) {
				t = sat(t, s.units(k))
			}
		}
		return t
	}
	switch n.K {
	case RkMap:
		kt := w.text(KeyLens[n.N])
		return sum(func(int) int { return kt })
	case RkSlice, RkTSlice, RkBacking, RkWindow, RkMapInt, RkTMap:
		return sum(nil)
	case RkPtr:
		return sat(sat(s.ptrUnits(), s.kidAt(n, 0)), sat(s.kidAt(n, 1), s.kidAt(n, 2)))
	case RkEmbed:
		return sat(sat(s.ptrUnits(), s.kidAt(n, 0)), s.kidAt(n, 1))
	case RkEmbedPtr:
		return sat(sat(1, s.kidAt(n, 0)), s.kidAt(n, 1))
	case RkHidden:
		return sat(1, s.kidAt(n, 1))
	case RkBox:
		return sat(1, s.kidAt(n, 0))
	case RkBoxMaps:
		return sat(sat(3, s.mapElem(n, 0)), s.mapElem(n, 1))
	case RkBoxSmall:
		return sat(sat(1, s.ptrUnits()-1), s.kidAt(n, 0))
	case RkBoxPtrs:
		return sat(sat(sat(1, 2*(s.ptrUnits()-1)), s.kidAt(n, 0)), s.kidAt(n, 1))
	case RkBoxNE:
		return sat(sat(1, s.neUnits(n, 0)), s.neUnits(n, 1))
	case RkBoxFree:
		return BoxFreeSizes[n.N].Units
	case RkBoxNil:
		return 5
	case RkBoxZero:
		if n.N == 2 {
			return 3 // the struct, the pointer, the zero-size struct behind it
		}
		return 1
	case RkArr:
		t := 1
		for i := 0; i < 3; i++ {
			t = sat(t, sat(1, s.kidAt(n, i)))
		}
		return t
	case RkZeroPtr:
		return 2
	case RkZeroSlice, RkMarshalPSlice:
		return 1 + n.N
	case RkMarshalPNA:
		return 2
	case RkRaw:
		u := 1 + w.text(StrLens[n.N]+2)
		if w.RawDecoded {
			u += 1 + w.text(StrLens[n.N])
		}
		return u
	case RkBytes, RkStr:
		return 1 + w.text(StrLens[n.N])
	}
	return 1 // nil / empty containers, marshalers, numbers, bools, null
}

// mapElem is the units of the i-th kid of n held as a map value (NilFree skips a nil).
func (s *spec) mapElem(n *RNode, i int) int {
	if i >= len(n.Kids) {
		if s.w.NilFree {
			return 0
		}
		return 1
	}
	if s.nilElem(n.Kids[i]) {
		return 0
	}
	return s.units(n.Kids[i])
}

// neUnits is the units of the i-th field of a RkBoxNE: a kid that is a RkBoxNE
// is held as it is (the same box in an iface), any other is wrapped in a
// struct of one field.
func (s *spec) neUnits(n *RNode, i int) int {
	if i < len(n.Kids) && s.resolve(n.Kids[i]).K == RkBoxNE {
		return s.units(n.Kids[i])
	}
	return sat(1, s.kidAt(n, i))
}

// nilKid reports whether the i-th kid of n is a nil interface in the value
// built (a missing kid, or RkNull).
func (s *spec) nilKid(n *RNode, i int) bool {
	return i >= len(n.Kids) || s.resolve(n.Kids[i]).K == RkNull
}

func (s *spec) ptrUnits() int {
	if s.w.PtrFused {
		return 1
	}
	return 2
}

// nilElem reports whether k, an element of a map or slice, is a nil the entry
// point skips without walking it (NilFree).
func (s *spec) nilElem(k *RNode) bool {
	if !s.w.NilFree {
		return false
	}
	switch s.resolve(k).K {
	case RkNull, RkNilMap, RkNilSlice, RkNilPtr:
		return true
	}
	return false
}

// container reports whether the walk enters n as a container, and its identity
// (the node, or the backing array and first element of a window).
func (s *spec) container(n *RNode) ([2]int, bool) {
	switch n.K {
	case RkMap, RkSlice, RkTSlice, RkTMap, RkBacking, RkMapInt:
		if len(n.Kids) == 0 {
			return [2]int{}, false
		}
		return [2]int{n.ID, 0}, true
	case RkPtr, RkEmbed:
		return [2]int{n.ID, 0}, true
	case RkBox, RkArr, RkEmbedPtr, RkHidden, RkBoxMaps, RkBoxPtrs, RkBoxNE:
		// A struct or array value held in an interface is one boxed value the
		// interface words share: met from two places it is met twice (identity of
		// boxed values). One with nothing live in it (every pointer, map, slice
		// and interface field nil) is a constant or zero value shared by the
		// compiler: not a container.
		return [2]int{n.ID, 0}, s.boxLive(n)
	case RkBoxSmall:
		// pointer-shaped: stored in the interface word, which is the pointer P
		// itself: a container whatever the rule says of boxes
		return [2]int{n.ID, 0}, true
	case RkMarshalPSlice:
		return [2]int{n.ID, 0}, n.N > 0
	case RkWindow:
		ks := s.kids(n)
		if len(ks) == 0 {
			return [2]int{}, false
		}
		return [2]int{n.Ref, min(n.Lo, len(s.r.nodes[n.Ref].Kids))}, true
	}
	return [2]int{}, false
}

// boxLive: something in the boxed value n is a non-nil pointer, map, slice or
// interface (the rule (f) of boxid.go).
func (s *spec) boxLive(n *RNode) bool {
	switch n.K {
	case RkBox:
		return !s.nilKid(n, 0)
	case RkArr:
		return !s.nilKid(n, 0) || !s.nilKid(n, 1) || !s.nilKid(n, 2)
	case RkHidden:
		return !s.nilKid(n, 0) || !s.nilKid(n, 1)
	}
	return true // the others hold a pointer, a map or an interface that is never nil
}

// walked children: the fields JSON writes (a hidden field is not one).
func (s *spec) walkKids(n *RNode) []*RNode {
	if n.K == RkHidden {
		if len(n.Kids) > 1 {
			return n.Kids[1:2]
		}
		return nil
	}
	ks := s.kids(n)
	if (s.rev && (n.K == RkMap || n.K == RkTMap || n.K == RkMapInt)) || (s.w.EmbedLast && n.K == RkEmbed) {
		out := make([]*RNode, len(ks))
		for i, k := range ks {
			out[len(ks)-1-i] = k
		}
		return out
	}
	return ks
}

func (s *spec) walk(n *RNode, typed bool) {
	n = s.resolve(n)
	if id, ok := s.container(n); ok {
		if s.w.GenericMemo && !typed && genericKind(n.K) {
			if s.memo2 == nil {
				s.memo2 = map[[2]int]bool{}
			}
			if s.memo2[id] {
				return
			}
			s.memo2[id] = true
			for _, k := range s.walkKids(n) {
				s.walk(k, false)
			}
			return
		}
		if s.entered[id] {
			s.shared = sat(s.shared, s.reentryUnits(n))
			return
		}
		s.entered[id] = true
		for _, k := range s.walkKids(n) {
			s.walk(k, true)
		}
		return
	}
	if s.walked[n.ID] {
		s.shared = sat(s.shared, s.rewalkUnits(n))
		return
	}
	s.walked[n.ID] = true
	for _, k := range s.walkKids(n) {
		s.walk(k, typed || !genericKind(n.K))
	}
}

// reentryUnits is the work done inside the container n when it is entered
// again: its units less the ones a walk counts before it takes the identity.
// For the pointer-shaped RkBoxSmall that is the struct and the pointer it
// holds (the identity is the pointer, taken after both were counted); the other
// containers are measured by their whole units (the band's slack covers the one
// unit of a pointer).
func (s *spec) reentryUnits(n *RNode) int {
	n = s.resolve(n)
	u := s.units(n)
	if n.K == RkBoxSmall {
		return max(0, u-2)
	}
	return u
}

// rewalkUnits is the units of the outermost containers a second walk of the
// value node n (a struct, an array, a box) enters again.
func (s *spec) rewalkUnits(n *RNode) int {
	if u, ok := s.rewalk[n.ID]; ok {
		return u
	}
	t := 0
	for _, k := range s.walkKids(n) {
		k = s.resolve(k)
		if _, ok := s.container(k); ok {
			t = sat(t, s.reentryUnits(k))
		} else {
			t = sat(t, s.rewalkUnits(k))
		}
	}
	s.rewalk[n.ID] = t
	return t
}

// Units is the units of the fully expanded value.
func Units(r *Recipe, w Weights) int { return newSpec(r, w).units(r.Root) }

// SharedUnits is the units written inside containers entered a second or later
// time.
func SharedUnits(r *Recipe, w Weights) int {
	s := newSpec(r, w)
	s.walk(r.Root, !w.GenericMemo)
	return s.shared
}

// SharedRange is SharedUnits for the two orders a Go map can be walked in (the
// entries in order, and reversed): which of two copies of a container is "the
// first" depends on the order, so an entry point that walks maps in Go's random
// order has a range, not a number. min == max when the order does not matter.
func SharedRange(r *Recipe, w Weights) (lo, hi int) {
	a := newSpec(r, w)
	a.walk(r.Root, !w.GenericMemo)
	b := newSpec(r, w)
	b.rev = true
	b.walk(r.Root, !w.GenericMemo)
	return min(a.shared, b.shared), max(a.shared, b.shared)
}

// BudgetedUnits is, for a GenericMemo entry point, the work its budget records
// for an unshared value (the expansion is walked: nothing is memoized): the
// units of every typed value handed to the pre-pass; generic containers cost
// nothing.
func BudgetedUnits(r *Recipe, w Weights) int {
	s := newSpec(r, w)
	memo := map[int]int{}
	var visit func(n *RNode) int
	visit = func(n *RNode) int {
		n = s.resolve(n)
		if !genericKind(n.K) {
			if n.K == RkNumber {
				return 0
			}
			return s.units(n)
		}
		if n.K != RkWindow {
			if v, ok := memo[n.ID]; ok {
				return v
			}
		}
		t := 0
		for _, k := range s.walkKids(n) {
			t = sat(t, visit(k))
		}
		if n.K != RkWindow {
			memo[n.ID] = t
		}
		return t
	}
	return visit(r.Root)
}

// MaxNode is the largest single node: the work one node does before the walk
// looks at the budget again (its own value, its fields, its text).
func MaxNode(r *Recipe, w Weights) int {
	m := 0
	for _, n := range r.nodes {
		m = max(m, nodeSize(n, w))
	}
	return m
}

// nodeSize is the work one node does before the walk looks at the budget again.
func nodeSize(n *RNode, w Weights) int {
	kt := 0
	if n.K == RkMap {
		kt = w.text(KeyLens[n.N])
	}
	s := 3 + len(n.Kids)*(1+kt)
	switch n.K {
	case RkStr, RkRaw, RkBytes:
		s += 2 + 2*w.text(StrLens[n.N]+2)
	case RkZeroSlice, RkMarshalPSlice:
		s += n.N
	case RkBoxFree:
		s += BoxFreeSizes[n.N].Units
	case RkBoxNil:
		s += 5
	}
	return s
}

// PathFan is the most work a walk that has gone over the budget can still do
// while it unwinds through the nodes of one path (a walker that stops at the
// first Exceeded returns at once; one that finishes its loops calls the
// remaining children of every open node, one unit each): the largest sum of
// nodeSize along a path of the expanded recipe.
func PathFan(r *Recipe, w Weights) int {
	s := newSpec(r, w)
	memo := map[int]int{}
	var f func(n *RNode) int
	f = func(n *RNode) int {
		n = s.resolve(n)
		if v, ok := memo[n.ID]; ok {
			return v
		}
		best := 0
		for _, k := range s.kids(n) {
			best = max(best, f(k))
		}
		v := sat(nodeSize(n, w), best)
		memo[n.ID] = v
		return v
	}
	return f(r.Root)
}

// MustAccept: the documented rule says a value without sharing, or whose whole
// expansion is within the limit, is never rejected.
func MustAccept(r *Recipe, w Weights, limit int) bool {
	return !HasRef(r) || Units(r, w) <= limit
}

// Probe is the probe start of a limit (cycleguard: limit/64, at least 1).
func Probe(limit int) int { return max(1, limit>>6) }

// MustReject: the work inside the containers entered again is more than C
// times the limit, plus what the mechanism cannot see: the work before the
// probe (a re-entry there is not counted) and the largest single node (the
// budget is read between nodes).
func MustReject(r *Recipe, w Weights, limit, c int) bool {
	return SharedUnits(r, w) > c*limit+Probe(limit)+MaxNode(r, w)
}
