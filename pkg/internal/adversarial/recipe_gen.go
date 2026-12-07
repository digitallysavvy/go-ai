package adversarial

import "math/rand"

// Constructors.

// RN is a node of kind k with kids.
func RN(k RK, kids ...*RNode) *RNode { return &RNode{K: k, Kids: kids} }

// RNN is RN with the kind parameter n.
func RNN(k RK, n int, kids ...*RNode) *RNode { return &RNode{K: k, N: n, Kids: kids} }

// RRef is a REF to t.
func RRef(t *RNode) *RNode { return &RNode{K: RkRef, Target: t} }

// RWin is the window [lo:hi] of the backing t (capped: [lo:hi:hi]).
func RWin(t *RNode, lo, hi int, capped bool) *RNode {
	n := &RNode{K: RkWindow, Target: t, Lo: lo, Hi: hi}
	if capped {
		n.N = 1
	}
	return n
}

// NewRecipe indexes a tree.
func NewRecipe(root *RNode) *Recipe { return (&Recipe{Root: root}).Index() }

// maxArity is the most kids a kind takes (kids a kind has no field for are
// ignored by its builder, so a recipe never has more).
func maxArity(k RK, many int) int {
	switch k {
	case RkPtr, RkArr:
		return 3
	case RkEmbed, RkEmbedPtr, RkHidden, RkBoxMaps, RkBoxPtrs, RkBoxNE:
		return 2
	case RkBox, RkBoxSmall:
		return 1
	case RkMap, RkSlice, RkTSlice, RkTMap, RkMapInt, RkBacking:
		return many
	}
	return 0
}

// IsContainerKind reports whether k takes kids.
func IsContainerKind(k RK) bool { return maxArity(k, 1) > 0 }

// Kinds of the class (every kind except RkRef, RkWindow, which are made
// from other nodes).
func kindsOf(c Class, allowed []RK) (conts, leaves []RK) {
	for k := RK(0); k < rkCount; k++ {
		if k == RkRef || k == RkWindow || KindClass(k) > c || (allowed != nil && !slicesContainsRK(allowed, k)) {
			continue
		}
		if IsContainerKind(k) {
			conts = append(conts, k)
		} else {
			leaves = append(leaves, k)
		}
	}
	return
}

// UnsharedCap is the expanded size (Units) above which a generated recipe is
// not built unshared (and so not generated at all by the random generator).
const UnsharedCap = 12000

// leafParams returns the parameter choices of a leaf kind.
func leafParams(k RK) []int {
	switch k {
	case RkStr, RkRaw, RkBytes:
		return []int{0, 1, 2, 3, 4, 5}
	case RkZeroSlice, RkMarshalPSlice:
		return []int{1, 3}
	case RkBoxZero:
		return []int{0, 1, 2}
	case RkBoxFree:
		return []int{0, 1, 2, 3, 4, 5, 6}
	}
	return []int{0}
}

// RandomRecipe returns a recipe of at most maxNodes nodes from the kinds of
// class c: about a third of the leaves are REFs or windows of finished nodes.
// Recipes that expand past UnsharedCap are drawn again.
func RandomRecipe(rng *rand.Rand, maxNodes int, c Class, allowed []RK, maxStr int, w Weights) *Recipe {
	conts, leaves := kindsOf(c, allowed)
	strClass := func() int { // a length class of a string, at most maxStr bytes
		for {
			if n := rng.Intn(len(StrLens)); maxStr == 0 || StrLens[n] <= maxStr {
				return n
			}
		}
	}
	for try := 0; ; try++ {
		var all []*RNode
		anc := map[*RNode]bool{}
		heavyOK := allowed == nil || slicesContainsRK(allowed, RkStr)
		var gen func(depth int) *RNode
		gen = func(depth int) *RNode {
			room := maxNodes - len(all)
			n := &RNode{}
			all = append(all, n)
			if room > 1 && depth < 12 && (depth == 0 || rng.Intn(100) < 55-depth*3) {
				n.K = conts[rng.Intn(len(conts))]
				if n.K == RkMap {
					n.N = rng.Intn(len(KeyLens))
				}
				anc[n] = true
				many := 5
				if rng.Intn(10) == 0 {
					many = 70 // a wide container: the mass that sharing repeats
				}
				want := rng.Intn(maxArity(n.K, many) + 1)
				heavy := heavyOK && many > 5 && rng.Intn(2) == 0 // a wide container of long strings: mass for sharing to repeat
				for i := 0; i < want && len(all) < maxNodes; i++ {
					if heavy {
						all = append(all, nil)
						k := &RNode{K: RkStr, N: strClass()}
						all[len(all)-1] = k
						n.Kids = append(n.Kids, k)
						continue
					}
					n.Kids = append(n.Kids, gen(depth+1))
				}
				delete(anc, n)
				return n
			}
			// a leaf: a REF, a window, or a leaf kind
			var cands, backs []*RNode
			for _, o := range all[:len(all)-1] {
				if anc[o] || o.K == RkRef || o.K == RkWindow {
					continue
				}
				cands = append(cands, o)
				if o.K == RkBacking {
					backs = append(backs, o)
				}
			}
			switch p := rng.Intn(100); {
			case p < 45 && len(cands) > 0:
				n.K, n.Target = RkRef, cands[rng.Intn(len(cands))]
			case p < 58 && len(backs) > 0 && (allowed == nil || slicesContainsRK(allowed, RkWindow)):
				n.K, n.Target = RkWindow, backs[rng.Intn(len(backs))]
				n.Lo = rng.Intn(3)
				n.Hi = n.Lo + 1 + rng.Intn(max(1, len(n.Target.Kids)))
				n.N = rng.Intn(2)
			default:
				n.K = leaves[rng.Intn(len(leaves))]
				ps := leafParams(n.K)
				n.N = ps[rng.Intn(len(ps))]
				if n.K == RkStr || n.K == RkRaw || n.K == RkBytes {
					n.N = strClass()
				}
			}
			return n
		}
		root := gen(0)
		r := NewRecipe(root)
		if Units(r, w) <= UnsharedCap || try > 50 {
			if Units(r, w) <= UnsharedCap {
				return r
			}
		}
	}
}

// Ladder is the P5 ladder: depth rungs of kind k, every rung holding the rung
// below fan times (the first kid is the rung below, the others REF it), the
// bottom rung holding a string. The expansion is fan^depth.
//
// Rungs that are boxed values are ladders like any other: the walks see the
// box (identity of boxed values, cycleguard/boxid.go); a run that does not is
// stopped by the model's step bound.
func Ladder(k RK, depth, fan int) *Recipe {
	fan = min(fan, maxArity(k, fan))
	bottom := RNN(RkStr, 1)
	cur := bottom
	for i := 0; i < depth; i++ {
		kids := []*RNode{cur}
		for j := 1; j < fan; j++ {
			kids = append(kids, RRef(cur))
		}
		cur = RN(k, kids...)
	}
	return NewRecipe(cur)
}

// LadderKinds are the container kinds that can be a rung (two or more kids).
func LadderKinds(c Class, allowed []RK) []RK {
	var out []RK
	conts, _ := kindsOf(c, allowed)
	for _, k := range conts {
		if maxArity(k, 3) >= 2 {
			out = append(out, k)
		}
	}
	return out
}

// Exhaustive calls fn with every recipe of exactly n nodes whose container
// nodes come from conts and whose leaves come from leaves (with every
// parameter choice), REFs to every earlier node that is not an ancestor, and
// windows of every backing (a small set of windows). It stops when fn returns
// false. Recipes the class cannot take are not generated (the alphabets are
// chosen by the caller from kindsOf).
func Exhaustive(n int, conts, leaves []RK, maxKids int, fn func(*Recipe) bool) {
	for _, shape := range shapes(n, maxKids) {
		if !enumShape(shape, conts, leaves, fn) {
			return
		}
	}
}

// shape is the number of kids of each node in preorder.
type shape []int

func shapes(n, maxKids int) []shape {
	// forests(m, k): the ways to lay out k subtrees with m nodes in total
	var trees func(m int) []shape
	var forests func(m, k int) []shape
	trees = func(m int) []shape {
		var out []shape
		if m == 1 {
			return []shape{{0}}
		}
		for k := 1; k <= maxKids && k <= m-1; k++ {
			for _, f := range forests(m-1, k) {
				out = append(out, append(shape{k}, f...))
			}
		}
		return out
	}
	forests = func(m, k int) []shape {
		if k == 0 {
			if m == 0 {
				return []shape{{}}
			}
			return nil
		}
		var out []shape
		for first := 1; first <= m-(k-1); first++ {
			for _, t := range trees(first) {
				for _, rest := range forests(m-first, k-1) {
					out = append(out, append(append(shape{}, t...), rest...))
				}
			}
		}
		return out
	}
	return trees(n)
}

type slot struct {
	k          RK
	n, lo, hi  int
	ref        int // preorder index of the target, -1: none
	capped     bool
	isRef, win bool
}

func enumShape(sh shape, conts, leaves []RK, fn func(*Recipe) bool) bool {
	n := len(sh)
	// parent and ancestors of each node
	parent := make([]int, n)
	{
		var stack []int // open nodes: index and kids left
		left := map[int]int{}
		for i := 0; i < n; i++ {
			if len(stack) > 0 {
				parent[i] = stack[len(stack)-1]
				left[parent[i]]--
				if left[parent[i]] == 0 {
					stack = stack[:len(stack)-1]
				}
			} else {
				parent[i] = -1
			}
			if sh[i] > 0 {
				left[i] = sh[i]
				stack = append(stack, i)
			}
		}
	}
	isAnc := func(a, i int) bool {
		for p := parent[i]; p >= 0; p = parent[p] {
			if p == a {
				return true
			}
		}
		return false
	}
	// options per node
	opts := make([][]slot, n)
	for i := 0; i < n; i++ {
		if sh[i] > 0 {
			for _, k := range conts {
				if maxArity(k, 3) >= sh[i] {
					s := slot{k: k, ref: -1}
					if k == RkMap {
						for kn := 0; kn < 2; kn++ { // key class 2 and 65
							s.n = kn * 3
							opts[i] = append(opts[i], s)
						}
						continue
					}
					opts[i] = append(opts[i], s)
				}
			}
			continue
		}
		for _, k := range leaves {
			for _, p := range exhaustParams(k) {
				opts[i] = append(opts[i], slot{k: k, n: p, ref: -1})
			}
		}
		for j := 0; j < i; j++ {
			if isAnc(j, i) {
				continue
			}
			opts[i] = append(opts[i], slot{k: RkRef, ref: j, isRef: true})
			opts[i] = append(opts[i], slot{k: RkWindow, ref: j, lo: 0, hi: 1, win: true},
				slot{k: RkWindow, ref: j, lo: 0, hi: 2, win: true},
				slot{k: RkWindow, ref: j, lo: 1, hi: 2, win: true},
				slot{k: RkWindow, ref: j, lo: 0, hi: 1, win: true, capped: true})
		}
	}
	for _, o := range opts {
		if len(o) == 0 {
			return true
		}
	}
	pick := make([]int, n)
	for {
		// build and emit when valid
		nodes := make([]*RNode, n)
		valid := true
		for i := 0; i < n && valid; i++ {
			s := opts[i][pick[i]]
			nd := &RNode{K: s.k, N: s.n, Lo: s.lo, Hi: s.hi}
			if s.capped {
				nd.N = 1
			}
			if s.isRef || s.win {
				t := nodes[s.ref]
				if t.K == RkRef || t.K == RkWindow || (s.win && t.K != RkBacking) {
					valid = false
					break
				}
				nd.Target = t
			}
			nodes[i] = nd
		}
		if valid {
			for i := 0; i < n; i++ {
				if p := parent[i]; p >= 0 {
					nodes[p].Kids = append(nodes[p].Kids, nodes[i])
				}
			}
			if !fn(NewRecipe(nodes[0])) {
				return false
			}
		}
		// odometer
		i := n - 1
		for ; i >= 0; i-- {
			pick[i]++
			if pick[i] < len(opts[i]) {
				break
			}
			pick[i] = 0
		}
		if i < 0 {
			return true
		}
	}
}

// exhaustParams are the parameter choices of a leaf kind in the exhaustive
// space (the length classes that matter: 1, 65, 4096).
func exhaustParams(k RK) []int {
	switch k {
	case RkStr, RkRaw, RkBytes:
		return []int{1, 4, 5}
	case RkBoxFree:
		return []int{0, 2, 5, 6} // 1 byte, 16, a 512-byte array, a string
	case RkBoxZero:
		return []int{0, 2}
	}
	return leafParams(k)
}

// SeedRecipes are the hand-made recipes of the historical defects of the
// budget, run by every adapter whatever the random space happens to draw: they
// are what keeps the model honest about the rounds that found them.
func SeedRecipes() map[string]*Recipe {
	str := func() *RNode { return RNN(RkStr, 5) } // 4,096 bytes: 65 units
	wide := func(k RK, n int) *RNode {
		kids := make([]*RNode, n)
		for i := range kids {
			kids[i] = str()
		}
		return RN(k, kids...)
	}
	out := map[string]*Recipe{}
	// prefix windows a[:k] of one backing array are one container (round 116: an
	// identity that includes the length misses them)
	back := wide(RkBacking, 40)
	out["prefix windows"] = NewRecipe(RN(RkSlice, back, RWin(back, 0, 20, false), RWin(back, 0, 30, true), RWin(back, 0, 40, false)))
	// a large container first met before the probe, met twice (round 116)
	x := wide(RkSlice, 40)
	out["early container twice"] = NewRecipe(RN(RkSlice, x, RRef(x)))
	// the same, as a typed pointer and as a typed slice (typed values are counted once)
	p := RN(RkPtr, wide(RkTSlice, 30))
	out["typed pointer shared"] = NewRecipe(RN(RkSlice, p, RRef(p), RRef(p)))
	// many zero-size pointers and slices are not one container (round 116)
	zs := make([]*RNode, 40)
	for i := range zs {
		zs[i] = RN(RkZeroPtr)
	}
	out["zero-size pointers"] = NewRecipe(RN(RkSlice, zs...))
	// modest sharing of a small object from many places is never rejected (round 115)
	small := RN(RkMap, RNN(RkStr, 1))
	places := []*RNode{small}
	for i := 0; i < 30; i++ {
		places = append(places, RRef(small))
	}
	out["small object from 31 places"] = NewRecipe(RN(RkSlice, places...))
	// text repeated by a shared container: the text counts (round 114/115)
	long := RN(RkMap, str(), str())
	out["shared long strings"] = NewRecipe(RN(RkSlice, long, RRef(long), RRef(long)))
	// a three-level fan (polynomial sharing, round 115)
	a := RN(RkMap, RNN(RkStr, 1), RNN(RkStr, 1))
	b := RN(RkMap, a, RRef(a), RRef(a))
	out["three levels fan 3"] = NewRecipe(RN(RkSlice, b, RRef(b), RRef(b)))
	return out
}
