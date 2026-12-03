package adversarial

import (
	"fmt"
	"strings"
)

// Recipes (round 116): a recipe is a tree of nodes; a node is a KIND from the
// alphabet (recipe_kinds.go) plus children, or a REF to an earlier node of the
// same recipe (one that is finished when the REF is met, never an ancestor:
// recipes are acyclic). From one recipe two Go values are built:
//
//   - Shared(r): a REF is real aliasing (the same map, the same pointer, the
//     same slice backing array);
//   - Unshared(r): a REF rebuilds the subtree it names, fresh, so no two
//     containers alias. Its JSON is the JSON of Shared(r).
//
// Nothing is copied by reflection: both values come from the recipe. The spec
// functions (recipe_spec.go) read the recipe only.

// RK is a kind of the alphabet.
type RK uint8

// Kinds. The order is part of the printed form only.
const (
	RkMap           RK = iota // map[string]any; N = key length class
	RkSlice                   // []any
	RkPtr                     // *recP{A, B, C any}
	RkTSlice                  // recSlice ([]any, named type)
	RkTMap                    // recMap (map[string]any, named type)
	RkEmbed                   // struct{ recBase (exported embedded struct); X any }
	RkEmbedPtr                // struct{ *recHid (embedded pointer to unexported struct); X any }
	RkHidden                  // struct{ hidden any (unexported); X any }: kid 0 is hidden, kid 1 is X
	RkBox                     // recBox{V any} (struct value)
	RkArr                     // [3]recElem{A any} (array of structs)
	RkBacking                 // []any backing array (the full window)
	RkWindow                  // window of the RkBacking Ref names: [Lo:Hi], capped when N == 1
	RkMapInt                  // map[int]any
	RkZeroPtr                 // *struct{}
	RkZeroSlice               // []struct{} of N elements
	RkNilMap                  // map[string]any(nil)
	RkEmptyMap                // map[string]any{}
	RkNilSlice                // []any(nil)
	RkEmptySlice              // []any{}
	RkNilPtr                  // (*recP)(nil)
	RkEmptyTMap               // recMap{}
	RkMarshalV                // recMV: value-receiver MarshalJSON
	RkMarshalP                // *recMP: pointer-receiver MarshalJSON, held by pointer
	RkMarshalPNA              // recMP held by value in an interface (not addressable: the fields are written)
	RkMarshalPSlice           // []recMP of N elements (addressable: MarshalJSON is called)
	RkTextV                   // recTV: value-receiver MarshalText
	RkTextP                   // *recTP: pointer-receiver MarshalText
	RkRaw                     // json.RawMessage holding a JSON string of N bytes
	RkNumber                  // json.Number
	RkBytes                   // []byte of N bytes
	RkStr                     // string of N bytes
	RkFloat                   // float64
	RkBool                    // bool
	RkNull                    // nil
	RkBoxMaps                 // [2]map[string]any{{"k": kid0}, {"k": kid1}} (array of maps; boxed)
	RkBoxSmall                // struct{ P *any } (one word, pointer-shaped; kid 0 behind the pointer)
	RkBoxPtrs                 // struct{ P, Q *any } (two pointers to interface variables holding kids 0 and 1)
	RkBoxNE                   // struct{ A, B recM } (fields of a NON-EMPTY interface type: the box sits in an iface)
	RkBoxZero                 // struct{} (N == 0) or [0]*recP (N == 1): zero size
	RkBoxFree                 // pointer-free struct or array, N = size class (BoxFreeSizes)
	RkBoxNil                  // struct of nil pointer, map, slice and interface fields (a constant or zero value)
	RkRef                     // REF to node Ref
	rkCount
)

// RkCount is the number of kinds.
const RkCount = int(rkCount)

var rkNames = [...]string{"Map", "Slice", "Ptr", "TSlice", "TMap", "Embed", "EmbedPtr", "Hidden", "Box", "Arr", "Backing", "Window", "MapInt",
	"ZeroPtr", "ZeroSlice", "NilMap", "EmptyMap", "NilSlice", "EmptySlice", "NilPtr", "EmptyTMap", "MarshalV", "MarshalP", "MarshalPNA",
	"MarshalPSlice", "TextV", "TextP", "Raw", "Number", "Bytes", "Str", "Float", "Bool", "Null",
	"BoxMaps", "BoxSmall", "BoxPtrs", "BoxNE", "BoxZero", "BoxFree", "BoxNil", "Ref"}

func (k RK) String() string {
	if int(k) < len(rkNames) {
		return rkNames[k]
	}
	return fmt.Sprintf("RK(%d)", int(k))
}

// StrLens are the length classes of strings, byte slices and raw messages.
var StrLens = [...]int{0, 1, 63, 64, 65, 4096}

// KeyLens are the length classes of map keys (N of RkMap).
var KeyLens = [...]int{2, 63, 64, 65}

// RNode is one node of a recipe.
type RNode struct {
	K      RK
	Kids   []*RNode
	Target *RNode // RkRef, RkWindow: the node it names (set by the constructors)
	Ref    int    // RkRef, RkWindow: the preorder index of Target (set by Index)
	N      int    // a length class index or a count (see the kinds)
	Lo     int    // RkWindow
	Hi     int    // RkWindow
	ID     int    // preorder index (set by Index)
}

// Recipe is a tree of nodes.
type Recipe struct {
	Root  *RNode
	nodes []*RNode
}

// Index numbers the nodes in preorder and normalises the recipe: a REF names
// an earlier node that is not an ancestor and not itself a REF or window, a
// window names an RkBacking; a reference that does not hold (its target was
// removed by the minimiser) becomes RkNull. It returns the recipe.
func (r *Recipe) Index() *Recipe {
	r.nodes = r.nodes[:0]
	id := map[*RNode]int{}
	var number func(n *RNode)
	number = func(n *RNode) {
		n.ID = len(r.nodes)
		id[n] = n.ID
		r.nodes = append(r.nodes, n)
		for _, k := range n.Kids {
			number(k)
		}
	}
	number(r.Root)
	anc := map[*RNode]bool{}
	var resolve func(n *RNode)
	resolve = func(n *RNode) {
		if n.K == RkRef || n.K == RkWindow {
			t := n.Target
			_, in := id[t]
			ok := t != nil && in && t.ID < n.ID && !anc[t] && t.K != RkRef && t.K != RkWindow && (n.K != RkWindow || t.K == RkBacking)
			if !ok {
				n.K, n.Target, n.Kids = RkNull, nil, nil
			} else {
				n.Ref = t.ID
			}
		}
		anc[n] = true
		for _, k := range n.Kids {
			resolve(k)
		}
		delete(anc, n)
	}
	resolve(r.Root)
	return r
}

// Nodes is the nodes in preorder.
func (r *Recipe) Nodes() []*RNode { return r.nodes }

// Size is the number of nodes.
func (r *Recipe) Size() int { return len(r.nodes) }

// String prints the recipe as Go-ish text, for a failure message.
func (r *Recipe) String() string {
	var b strings.Builder
	var w func(n *RNode)
	w = func(n *RNode) {
		switch n.K {
		case RkRef:
			fmt.Fprintf(&b, "ref(#%d)", n.Ref)
			return
		case RkWindow:
			fmt.Fprintf(&b, "window(#%d[%d:%d]", n.Ref, n.Lo, n.Hi)
			if n.N == 1 {
				b.WriteString(" capped")
			}
			b.WriteString(")")
			return
		}
		fmt.Fprintf(&b, "#%d:%v", n.ID, n.K)
		switch n.K {
		case RkStr, RkRaw, RkBytes:
			fmt.Fprintf(&b, "(%d)", StrLens[n.N])
		case RkMap:
			if n.N != 0 {
				fmt.Fprintf(&b, "<key%d>", KeyLens[n.N])
			}
		case RkZeroSlice, RkMarshalPSlice, RkBoxZero, RkBoxFree:
			fmt.Fprintf(&b, "(%d)", n.N)
		}
		if len(n.Kids) > 0 {
			b.WriteString("{")
			for i, k := range n.Kids {
				if i > 0 {
					b.WriteString(", ")
				}
				w(k)
			}
			b.WriteString("}")
		}
	}
	w(r.Root)
	return b.String()
}

// Fork copies the recipe (for the minimiser).
func (r *Recipe) Fork() *Recipe {
	m := map[*RNode]*RNode{}
	var c func(n *RNode) *RNode
	c = func(n *RNode) *RNode {
		d := *n
		d.Kids = nil
		m[n] = &d
		for _, k := range n.Kids {
			d.Kids = append(d.Kids, c(k))
		}
		return &d
	}
	root := c(r.Root)
	for _, d := range m {
		if d.Target != nil {
			d.Target = m[d.Target]
		}
	}
	return (&Recipe{Root: root}).Index()
}

// HasRef reports whether the recipe shares anything (a REF or a window).
func HasRef(r *Recipe) bool {
	for _, n := range r.nodes {
		if n.K == RkRef || n.K == RkWindow {
			return true
		}
	}
	return false
}

// Shared builds the value with real aliasing.
func Shared(r *Recipe) any {
	return (&recBuilder{r: r, shared: true, memo: map[int]any{}}).build(r.Root)
}

// Unshared builds the value with every REF rebuilt: no two containers alias.
func Unshared(r *Recipe) any { return (&recBuilder{r: r}).build(r.Root) }

type recBuilder struct {
	r      *Recipe
	shared bool
	memo   map[int]any
}

func (b *recBuilder) build(n *RNode) any {
	switch n.K {
	case RkRef:
		if b.shared {
			return b.memo[n.Ref]
		}
		return b.build(b.r.nodes[n.Ref])
	case RkWindow:
		var back []any
		if b.shared {
			back = b.memo[n.Ref].([]any)
		} else {
			back = b.build(b.r.nodes[n.Ref]).([]any)
		}
		hi := min(n.Hi, len(back))
		lo := min(n.Lo, hi)
		if n.N == 1 {
			return back[lo:hi:hi]
		}
		return back[lo:hi]
	}
	kids := make([]any, len(n.Kids))
	for i, k := range n.Kids {
		kids[i] = b.build(k)
	}
	v := buildKind(n, kids)
	if b.shared {
		b.memo[n.ID] = v
	}
	return v
}
