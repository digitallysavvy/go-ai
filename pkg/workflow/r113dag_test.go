package workflow

import (
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// r113dagViewSteps is the number of values the input view visits (memo hits
// are not visits).
func r113dagViewSteps(v interface{}) (steps int, err error) {
	st := &ajvViewState{path: cycleguard.New()}
	_, _, _, err = st.viewMemo(v)
	return st.steps, err
}

// The input view memoizes finished containers: a shared DAG is visited once
// per node, not once per path (ValidateSerializableToolInput took 23 s at 26
// levels, v0.5.2 constant time).
func TestR113dagInputViewVisitsASharedDAGOncePerNode(t *testing.T) {
	// Caps: about twice the steps measured at 12 levels. The memo starts
	// after ajvViewMemoAfter visits, so the count is that plus the nodes.
	caps := map[string]int{"map": 2*ajvViewMemoAfter + 200, "slice": 2*ajvViewMemoAfter + 200}
	for _, l := range adversarial.Ladders {
		cp, ok := caps[l.Name]
		if !ok {
			continue // pointer / struct ladders go through json.Marshal: see the r113dag size budget test
		}
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "ajvViewState.viewMemo", l.Name, 16, cp, func(levels int) int {
				steps, err := r113dagViewSteps(l.Build(levels))
				if err != nil {
					t.Fatal(err)
				}
				return steps
			})
		})
	}
}

// Level 40 is 2^40 paths: with the memo the call returns, and the count of
// values (which the step budget uses) is still the per-path count.
func TestR113dagValidateLadder40(t *testing.T) {
	for name, v := range map[string]interface{}{"map": adversarial.LadderMap(40), "slice": adversarial.LadderSlice(40)} {
		if got := collectActionableErrors(v, map[string]interface{}{}, nil, "data"); len(got) != 0 {
			t.Fatalf("%s: issues %v", name, got)
		}
		_, n, err := ajvInputView(v)
		if err != nil {
			t.Fatal(err)
		}
		// at least 2^30 values (the count saturates at ajvMaxCount, small on 32-bit)
		if want := min(1<<30, ajvMaxCount); n < want {
			t.Fatalf("%s: n = %d, want the per-path count (>= %d)", name, n, want)
		}
	}
}

// r113dagExpand copies a generic value into a tree (every path its own copy):
// what the view of a shared DAG used to walk.
func r113dagExpand(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		if t == nil {
			return t
		}
		o := make(map[string]interface{}, len(t))
		for k, e := range t {
			o[k] = r113dagExpand(e)
		}
		return o
	case []interface{}:
		if t == nil {
			return t
		}
		o := make([]interface{}, len(t))
		for i, e := range t {
			o[i] = r113dagExpand(e)
		}
		return o
	}
	return v
}

type r113dagStruct struct {
	A float64
	B []interface{}
}

// The result for a small DAG is the result for its expansion into a tree
// (issues, their paths and their order), which is what the code at
// 489b7b995 computed path by path.
func TestR113dagResultOfADAGIsTheResultOfItsExpansion(t *testing.T) {
	bad := "x\xffy"
	nan := r113dagStruct{A: 1}
	shared := map[string]interface{}{"n": 1.0, "s": bad, "k\xff": []interface{}{1.0, bad}}
	sharedClean := map[string]interface{}{"n": "str", "l": []interface{}{map[string]interface{}{"v": true}}}
	sharedStruct := map[string]interface{}{"s": nan, "t": &nan}
	inputs := map[string]interface{}{
		"ladder6": adversarial.LadderMap(6),
		"slice6":  adversarial.LadderSlice(6),
		"changed-shared": map[string]interface{}{
			"p": shared, "q": []interface{}{shared, shared}, "r": map[string]interface{}{"x": shared},
		},
		"clean-shared-wrong-type": map[string]interface{}{
			"p": sharedClean, "q": []interface{}{sharedClean, sharedClean},
		},
		"struct-in-shared": map[string]interface{}{"p": sharedStruct, "q": sharedStruct},
		"nan-in-shared": map[string]interface{}{
			"ok": sharedClean, "bad": map[string]interface{}{"deep": []interface{}{map[string]interface{}{"v": nanValue()}}},
		},
		"empty-shared": map[string]interface{}{"a": map[string]interface{}{}, "b": map[string]interface{}{}, "c": []interface{}{}},
	}
	schemas := map[string]map[string]interface{}{
		"object": {"type": "object"},
		"props": {"type": "object", "properties": map[string]interface{}{
			"p": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"n": map[string]interface{}{"type": "number"}}},
			"q": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"n": map[string]interface{}{"type": "number"}}}},
		}},
		"ref": {"$ref": "#/$defs/n", "$defs": map[string]interface{}{"n": map[string]interface{}{"type": "object", "properties": map[string]interface{}{
			"a": map[string]interface{}{"$ref": "#/$defs/n"}, "b": map[string]interface{}{"$ref": "#/$defs/n"}, "leaf": map[string]interface{}{"type": "string"}, "n": map[string]interface{}{"type": "number"},
		}}}},
	}
	for in, v := range inputs {
		for sn, sch := range schemas {
			got := collectActionableErrors(v, sch, nil, "data")
			want := collectActionableErrors(r113dagExpand(v), sch, nil, "data")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s / %s: DAG result differs from its expansion:\n got %q\nwant %q", in, sn, got, want)
			}
		}
		gv, gn, gerr := ajvInputView(v)
		wv, wn, werr := ajvInputView(r113dagExpand(v))
		if (gerr == nil) != (werr == nil) || (gerr == nil && (gn != wn || !reflect.DeepEqual(gv, wv))) || (gerr != nil && gerr.Error() != werr.Error()) {
			t.Errorf("%s: view differs: n %d vs %d, err %v vs %v", in, gn, wn, gerr, werr)
		}
	}
}

// A container reached again deeper than the first time still hits the nesting
// limit: the memo checks the depth the subtree needs at every hit.
func TestR113dagMemoKeepsTheNestingLimit(t *testing.T) {
	chain := func(depth int, leaf interface{}) interface{} {
		v := leaf
		for i := 0; i < depth; i++ {
			v = map[string]interface{}{"c": v}
		}
		return v
	}
	// Enough visits first for the memo to be active.
	pad := adversarial.LadderMap(14)
	d := chain(cycleguard.MaxDepth-20, map[string]interface{}{"leaf": 1.0})
	shallow := map[string]interface{}{"pad": pad, "first": d}
	_, _, err := ajvInputView(shallow)
	if err != nil {
		t.Fatalf("shallow: %v", err)
	}
	// The same subtree again, 30 levels down (past the limit by 10).
	deep := map[string]interface{}{"pad": pad, "first": d, "second": chain(30, d)}
	_, _, got := ajvInputView(deep)
	_, _, want := ajvInputView(map[string]interface{}{"second": chain(30, r113dagExpand(d))})
	if got == nil || want == nil || got.Error() != want.Error() {
		t.Fatalf("shared: %v, expanded: %v", got, want)
	}
	if !strings.Contains(ajvViewIssue(got, "data"), "nested more than") {
		t.Fatalf("issue: %s", ajvViewIssue(got, "data"))
	}
}

// The count that guards json.Marshal of a typed subtree is linear in the
// distinct values too.
func TestR113dagMarshaledValuesCountVisitsASharedDAGOncePerNode(t *testing.T) {
	for _, l := range adversarial.Ladders {
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "ajvCounter.count", l.Name, 12, 60, func(levels int) int {
				c := &ajvCounter{on: cycleguard.New()}
				c.count(reflect.ValueOf(l.Build(levels)))
				return c.steps
			})
		})
	}
}

// A typed shared DAG (pointers, structs) has a JSON form of 2^k values, which
// the view cannot avoid building: past the budget the call fails closed with
// an issue instead of marshaling gigabytes (v0.5.2 never marshaled it).
func TestR113dagTypedLadderFailsClosed(t *testing.T) {
	def := SerializableToolDef{Name: "t", Parameters: map[string]interface{}{"type": "object"}}
	for _, l := range adversarial.Ladders {
		if l.Name == "map" || l.Name == "slice" {
			continue
		}
		if _, err := ValidateSerializableToolInput(def, map[string]interface{}{"v": l.Build(8)}); err != nil {
			t.Errorf("%s ladder of 8 levels (2^8 values) rejected: %v", l.Name, err)
		}
		_, err := ValidateSerializableToolInput(def, map[string]interface{}{"v": l.Build(40)})
		if err == nil || !strings.Contains(err.Error(), "too large to validate") {
			t.Errorf("%s ladder of 40 levels: err = %v, want a too-large issue", l.Name, err)
		}
	}
}

// The schema walk applies an issue-free "$ref" application to a shared
// container once, not once per path.
func TestR113dagSchemaWalkVisitsASharedDAGOncePerNode(t *testing.T) {
	node := map[string]interface{}{"type": "object", "properties": map[string]interface{}{
		"a": map[string]interface{}{"$ref": "#/$defs/n"}, "b": map[string]interface{}{"$ref": "#/$defs/n"},
	}}
	sch := map[string]interface{}{"$ref": "#/$defs/n", "$defs": map[string]interface{}{"n": node}}
	defer func() { ajvHook = nil }()
	for _, name := range []string{"map"} {
		adversarial.AssertLinearSteps(t, "ajvWalker.errorsAt", name, 14, 20000, func(levels int) int {
			steps := 0
			ajvHook = func(ev ajvEvent) {
				if ev.kind == 's' {
					steps++
				}
			}
			if got := collectActionableErrors(adversarial.LadderMap(levels), sch, nil, "data"); len(got) != 0 {
				t.Fatalf("issues: %v", got)
			}
			return steps
		})
	}
}
