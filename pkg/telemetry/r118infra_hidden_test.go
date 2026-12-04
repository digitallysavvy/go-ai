package telemetry

import (
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Round 118: new holder shapes for the hidden-member pass, one more dimension
// than r117telemetry: a holder reached through a pointer to a pointer, held in
// an unexported interface field of another holder, in an unexported array /
// slice / map value of one, as the pointer KEY of a map, behind an embedded
// interface, or nested three deep, at the three positions. The credential lives
// only in unexported state. Oracle: nothing reachable by the subscriber, the
// caller's value byte-identical afterwards, no panic.

type r118hHolder struct {
	v    any
	Keep string
}

func (h *r118hHolder) Get() any { return h.v }

type r118hIface interface{ Get() any }

type r118hViaIface struct {
	i    any
	Keep string
}

type r118hViaArray struct {
	a    [2]any
	Keep string
}

type r118hViaSlice struct {
	s    []*r118hHolder
	Keep string
}

type r118hViaMap struct {
	m    map[string]*r118hHolder
	Keep string
}

type r118hViaKey struct {
	m    map[*r118hHolder]string
	Keep string
}

type r118hEmbIface struct {
	r118hIface
	Keep string
}

type r118hFunc struct {
	f    func() any
	v    any
	Keep string
}

type r118hShape struct {
	name string
	wrap func(inner any) any
}

func r118hShapes() []r118hShape {
	return []r118hShape{
		{"base", func(x any) any { return &r118hHolder{v: x, Keep: r117telKeep} }},
		// the hidden member holds a credential the JSON-level pass redacts AND another
		// holder whose own unexported state holds one: the two passes must combine
		// (a mutation that walked the original value after the JSON pass kept one)
		{"both-levels", func(x any) any {
			top := map[string]any{"inner": &r118hHolder{v: x}}
			if m, ok := x.(map[string]any); ok {
				for k, v := range m {
					top[k] = v
				}
			}
			return &r118hHolder{v: top, Keep: r117telKeep}
		}},
		{"both-levels-deep", func(x any) any {
			top := map[string]any{"a": []any{&r118hHolder{v: map[string]any{"b": &r118hHolder{v: x}}}}}
			if m, ok := x.(map[string]any); ok {
				for k, v := range m {
					top[k] = v
				}
			}
			return r118hViaIface{i: &r118hHolder{v: top}, Keep: r117telKeep}
		}},
		{"value", func(x any) any { return r118hHolder{v: x, Keep: r117telKeep} }},
		{"ptrptr", func(x any) any { p := &r118hHolder{v: x, Keep: r117telKeep}; return &p }},
		{"ptrptrptr", func(x any) any { p := &r118hHolder{v: x}; q := &p; return &q }},
		{"via-iface", func(x any) any { return &r118hViaIface{i: &r118hHolder{v: x}, Keep: r117telKeep} }},
		{"via-iface-value", func(x any) any { return r118hViaIface{i: r118hHolder{v: x}, Keep: r117telKeep} }},
		{"via-array", func(x any) any { return r118hViaArray{a: [2]any{nil, &r118hHolder{v: x}}, Keep: r117telKeep} }},
		{"via-slice", func(x any) any { return r118hViaSlice{s: []*r118hHolder{nil, {v: x}}, Keep: r117telKeep} }},
		{"via-map", func(x any) any { return &r118hViaMap{m: map[string]*r118hHolder{"k": {v: x}}, Keep: r117telKeep} }},
		{"via-ptr-key", func(x any) any {
			return &r118hViaKey{m: map[*r118hHolder]string{{v: x}: "value"}, Keep: r117telKeep}
		}},
		{"embedded-iface", func(x any) any { return r118hEmbIface{r118hIface: &r118hHolder{v: x}, Keep: r117telKeep} }},
		{"with-func-and-value", func(x any) any {
			return &r118hFunc{f: func() any { return x }, v: x, Keep: r117telKeep}
		}},
		{"any-slice-of-holder", func(x any) any { return []any{&r118hHolder{v: x}, nil} }},
		{"any-map-of-holder", func(x any) any { return map[string]any{"k": &r118hHolder{v: x}} }},
	}
}

func TestR118infraHiddenShapesNeverLeak(t *testing.T) {
	type position struct {
		name string
		key  string
		x    func() any
		put  func(h any) any
		get  func(any) any
	}
	ps := r117telPositions()
	positions := []position{
		{"Request.Body", "tools", func() any { return r117telToolsList() }, ps[0].place, ps[0].get},
		{"ProviderOptions.gateway", "byok", func() any { return r117telByok() }, func(h any) any { return r116c3Event{ProviderOptions: map[string]any{"gateway": h}} }, func(e any) any { return e.(r116c3Event).ProviderOptions }},
		{"Tools", "tools", func() any { return r116c3ToolMCP() }, func(h any) any { return r116c3Event{Tools: h} }, func(e any) any { return e.(r116c3Event).Tools }},
	}
	shapes := r118hShapes()
	cells := 0
	// single shapes, then every pair nested (outer wraps inner) = 14 + 196
	var combos [][]int
	for i := range shapes {
		combos = append(combos, []int{i})
	}
	for i := range shapes {
		for j := range shapes {
			combos = append(combos, []int{i, j})
		}
	}
	for _, p := range positions {
		for _, c := range combos {
			// the credential-bearing object sits under the position's key in the innermost holder
			var h any = map[string]any{p.key: p.x()}
			name := ""
			for k := len(c) - 1; k >= 0; k-- {
				h = shapes[c[k]].wrap(h)
				name = shapes[c[k]].name + "/" + name
			}
			ev := p.put(h)
			before := r117telSnap(ev)
			var out any
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s / %s: panic %v", p.name, name, r)
					}
				}()
				out = r117telRedact(ev)
			}()
			if out == nil {
				continue
			}
			cells++
			if r117telSnap(ev) != before {
				t.Errorf("%s / %s: the caller's value was modified", p.name, name)
			}
			if r117telHas(r117telReach(p.get(out))) {
				t.Errorf("%s / %s: a credential held in unexported state reaches the subscriber", p.name, name)
			}
		}
	}
	t.Logf("%d cells", cells)
	if cells < 700 {
		t.Fatalf("only %d cells", cells)
	}
}

// Bounded work with no clock: the redaction pass of an oversize or ladder-shaped
// holder stops through the injectable work limit (cycleguard.SetWorkLimitForTest),
// the walk's budget records no more than a small multiple of the limit, the
// credential is not reachable and the caller's value is unchanged.
func TestR118infraHiddenWorkIsBoundedByTheInjectedLimit(t *testing.T) {
	const limit = 1 << 11
	restore := cycleguard.SetWorkLimitForTest(limit)
	defer restore()
	secret := func() any { return map[string]any{"tools": r117telToolsList()} }
	build := map[string]func(depth int) any{
		"ladder-of-holders": func(d int) any {
			var cur any = &r118hHolder{v: secret()}
			for i := 0; i < d; i++ {
				cur = []any{cur, cur}
			}
			return cur
		},
		"hidden-ladder": func(d int) any {
			var cur any = "x"
			for i := 0; i < d; i++ {
				cur = []any{cur, cur}
			}
			return &r118hHolder{v: map[string]any{"tools": r117telToolsList(), "l": cur}}
		},
		"wide-hidden": func(d int) any {
			wide := make([]any, 0, 4*limit)
			for i := 0; i < 4*limit; i++ {
				wide = append(wide, &r118hHolder{v: i})
			}
			return &r118hHolder{v: map[string]any{"tools": r117telToolsList(), "wide": wide}}
		},
		"holder-cycle": func(d int) any {
			a := &r118hHolder{}
			a.v = map[string]any{"tools": r117telToolsList(), "self": a}
			return a
		},
	}
	pos := r117telPositions()[0]
	for name, f := range build {
		maxTotal := map[int]int{}
		for _, depth := range []int{6, 12, 20, 40} {
			h := f(depth)
			ev := pos.place(h)
			before := r117telSnap(ev)
			stop := cycleguard.TrackBudgetsForTest()
			out := r117telRedact(ev)
			budgets := stop()
			if r117telSnap(ev) != before {
				t.Errorf("%s/%d: the caller's value was modified", name, depth)
			}
			if r117telHas(r117telReach(pos.get(out))) {
				t.Errorf("%s/%d: credential reachable", name, depth)
			}
			if len(budgets) == 0 {
				t.Errorf("%s/%d: no budget was created: the pass did not run through the injectable limit", name, depth)
			}
			for _, b := range budgets {
				maxTotal[depth] = max(maxTotal[depth], b.Total())
			}
		}
		// Work is bounded by the value, not by its path count: a wide value costs
		// units linear in its size, a ladder (2^depth paths) must not cost more at
		// depth 40 than at depth 12 beyond one limit.
		switch name {
		case "wide-hidden":
			if got, size := maxTotal[40], 4*limit+16; got > 8*size {
				t.Errorf("%s: %d units for a value of %d members", name, got, size)
			}
		default:
			// the rejection saturates: 2^20 paths and 2^40 paths cost the same
			// units, a small multiple of the limit (observed 64 x limit)
			if got, base := maxTotal[40], maxTotal[20]; got > base+limit || got > 66*limit {
				t.Errorf("%s: work grows with the path count: %d units at depth 40, %d at depth 20 (limit %d)", name, got, base, limit)
			}
		}
		t.Logf("%s: max budget total by depth %v", name, maxTotal)
	}
}

// A tool list whose Go-level walk cannot finish within the budget (an oversize
// shared ladder in a member the JSON form omits) must not be delivered as it is: the tools'
// credentials in members their JSON form omits (Tool.ProviderOptions,
// Tool.ProviderArgs) would stay. The walk's failure replaces the value (fail
// closed) at the Tools position and at a body position that holds hosted tools.
// Found by the round-118 run of the mutation tool over redactValueJSON: the
// guard `if !ok { return redactedToolValue, true }` after mapTools survived.
func TestR118infraToolListWithOversizeNeighbourFailsClosed(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(256)()
	ladder := func(depth int, leaf any) any {
		cur := leaf
		for i := 0; i < depth; i++ {
			cur = []any{cur, cur}
		}
		return cur
	}
	mk := func() []any {
		// the ladder sits in a member the tool's JSON form omits, so only the
		// Go-level walk (mapTools) meets it, and exceeds its budget there
		shell := r116c3ToolShell()
		shell.ProviderOptions.(map[string]any)["ladder"] = ladder(30, "x")
		return []any{r116c3ToolMCP(), shell}
	}
	cases := map[string]struct {
		ev  func() any
		get func(any) any
	}{
		"Tools": {func() any { return r116c3Event{Tools: mk()} }, func(e any) any { return e.(r116c3Event).Tools }},
		"Request.Body": {func() any {
			return r116c3Event{Request: types.StepRequest{Body: map[string]any{"model": "m", "tools": mk()}}}
		}, func(e any) any { return e.(r116c3Event).Request }},
	}
	for name, c := range cases {
		ev := c.ev()
		before := r117telSnap(ev)
		out := r117telRedact(ev)
		if r117telSnap(ev) != before {
			t.Errorf("%s: the caller's value was modified", name)
		}
		if r117telHas(r117telReach(c.get(out))) {
			t.Errorf("%s: a tool credential is reachable after the walk exceeded its budget", name)
		}
	}
}

// JSON nested deeper than the tree decoder reads (cycleguard.MaxDepth) but within
// what encoding/json writes: the credential at the top of the same body must not
// survive (fail closed). Mutation survivor of the round-118 run:
// `if tree, ok := decodeTree(enc); !ok { return redactedToolValue, true }`.
func TestR118infraDeepBodyWithACredentialFailsClosed(t *testing.T) {
	for _, depth := range []int{cycleguard.MaxDepth - 2, cycleguard.MaxDepth - 1, cycleguard.MaxDepth, cycleguard.MaxDepth + 1, cycleguard.MaxDepth + 50, 2000} {
		var deep any = "x"
		for i := 0; i < depth; i++ {
			deep = []any{deep}
		}
		body := func() any {
			return map[string]any{"model": "m", "tools": r117telToolsList(), "deep": deep}
		}
		for pi, p := range r117telPositions()[:3] {
			ev := p.place(body())
			before := r117telSnap(ev)
			out := r117telRedact(ev)
			if r117telSnap(ev) != before {
				t.Errorf("depth %d / %s: the caller's value was modified", depth, p.name)
			}
			if r117telHas(r117telReach(p.get(out))) {
				t.Errorf("depth %d / position %d %s: the credential is reachable in a body nested %d deep", depth, pi, p.name, depth)
			}
		}
	}
}

type r118unenc struct {
	Fn    func()
	Tools []any
	Deep  any
}

// Neither the plain JSON view nor the partial one (a func member, and a shared
// ladder past the partial view's budget) can be written: the body is replaced
// whole, never delivered as it is. Mutation survivor of the round-118 run:
// `if enc, lossy, ok = partialView(v); !ok { return redactedToolValue, true }`.
func TestR118infraUnwritableBodyIsReplacedWhole(t *testing.T) {
	prev := partialWorkLimit
	partialWorkLimit = 256
	defer func() { partialWorkLimit = prev }()
	ladder := func(depth int, leaf any) any {
		cur := leaf
		for i := 0; i < depth; i++ {
			cur = []any{cur, cur}
		}
		return cur
	}
	for pi, p := range r117telPositions()[:3] {
		v := &r118unenc{Fn: func() {}, Tools: r117telToolsList(), Deep: ladder(30, "x")}
		ev := p.place(map[string]any{"tools": r117telToolsList(), "holder": v})
		before := r117telSnap(ev)
		out := r117telRedact(ev)
		if r117telSnap(ev) != before {
			t.Errorf("position %d: the caller's value was modified", pi)
		}
		if r117telHas(r117telReach(p.get(out))) {
			t.Errorf("position %d (%s): the credential is reachable though the body could not be written", pi, p.name)
		}
		ev2 := p.place(v)
		if r117telHas(r117telReach(p.get(r117telRedact(ev2)))) {
			t.Errorf("position %d (%s): the credential is reachable in an unwritable root", pi, p.name)
		}
	}
}

// A map[string]any body keeps the Go values of the members that were not
// rewritten (their Go types), whether one or several members were redacted.
// Mutation survivor of the round-118 run: `len(touched) > 0` with the bound 0
// moved to 1 sent a body with exactly one redacted member through the decoded
// tree, which flattens the other members to JSON-decoded values.
func TestR118infraRedactedMapKeepsTheGoTypesOfTheRest(t *testing.T) {
	type named struct{ A int }
	for _, extra := range []string{"", "second"} {
		body := map[string]any{"model": "m", "tools": r117telToolsList(), "keep": []string{"a", "b"}, "n": int32(5), "named": named{A: 1}}
		if extra != "" {
			// a second member the rewrite touches (gateway BYOK credentials)
			body["providerOptions"] = map[string]any{"gateway": map[string]any{"byok": r117telByok()}}
		}
		ev := r117telPositions()[0].place(body)
		out := r117telPositions()[0].get(r117telRedact(ev)).(types.StepRequest).Body.(map[string]any)
		if _, ok := out["keep"].([]string); !ok {
			t.Errorf("extra=%q: keep is %T after the rewrite, want []string", extra, out["keep"])
		}
		if _, ok := out["n"].(int32); !ok {
			t.Errorf("extra=%q: n is %T, want int32", extra, out["n"])
		}
		if _, ok := out["named"].(named); !ok {
			t.Errorf("extra=%q: named is %T, want the caller's struct", extra, out["named"])
		}
		if r117telHas(r117telReach(out)) {
			t.Errorf("extra=%q: the credential is reachable", extra)
		}
	}
}
