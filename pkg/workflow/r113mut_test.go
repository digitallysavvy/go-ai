package workflow

import (
	"reflect"
	"strings"
	"testing"
)

// r113mutDeepSchema is a schema that spends hops nested allOf edges on every
// level of an array nest, under a root wrapped in lead more allOf edges: the
// deepest path of validating levels nested arrays is a function of lead.
func r113mutDeepSchema(hops, lead int) map[string]interface{} {
	var n map[string]interface{} = map[string]interface{}{"items": map[string]interface{}{"$ref": "#/$defs/n"}}
	for i := 0; i < hops; i++ {
		n = map[string]interface{}{"allOf": []interface{}{n}}
	}
	var root map[string]interface{} = map[string]interface{}{"$ref": "#/$defs/n"}
	for i := 0; i < lead; i++ {
		root = map[string]interface{}{"allOf": []interface{}{root}}
	}
	root["$defs"] = map[string]interface{}{"n": n}
	return root
}

func r113mutNest(levels int) interface{} {
	var v interface{} = []interface{}{}
	for i := 1; i < levels; i++ {
		v = []interface{}{v}
	}
	return v
}

// r113mutRun validates and reports the deepest hop the walk made and its issues.
func r113mutRun(t *testing.T, hops, lead int) (int, []string) {
	t.Helper()
	maxd := 0
	prev := ajvHook
	ajvHook = func(ev ajvEvent) {
		if ev.kind == 's' && ev.depth > maxd {
			maxd = ev.depth
		}
	}
	defer func() { ajvHook = prev }()
	return maxd, collectActionableErrors(r113mutNest(2000), r113mutDeepSchema(hops, lead), nil, "data")
}

// The walk stops at a path of more than ajvMaxDepth hops and not before: a
// path of exactly ajvMaxDepth hops validates, one more is "too complex".
// (Kills ajvWalker.visit `depth > ajvMaxDepth` -> `>=`.)
func TestR113mutWalkDepthLimitIsExact(t *testing.T) {
	m0, issues := r113mutRun(t, 47, 0)
	if len(issues) != 0 || m0 <= 0 || m0 > ajvMaxDepth {
		t.Fatalf("calibration: deepest %d (limit %d), issues %v", m0, ajvMaxDepth, issues)
	}
	lead := ajvMaxDepth - m0
	got, issues := r113mutRun(t, 47, lead)
	if got != ajvMaxDepth {
		t.Fatalf("calibration: with lead %d the deepest hop is %d, want %d", lead, got, ajvMaxDepth)
	}
	if len(issues) != 0 {
		t.Fatalf("a path of exactly %d hops must validate, got %v", ajvMaxDepth, issues)
	}
	_, issues = r113mutRun(t, 47, lead+1)
	if len(issues) != 1 || !strings.Contains(issues[0], "too deeply nested or too complex") {
		t.Fatalf("a path of %d hops must stop the walk, got %v", ajvMaxDepth+1, issues)
	}
}

// A tool with no schema at all accepts any JSON value and returns it as it
// is; it must not be handed to the schema normalizer.
// The mutant (second `params == nil` guard of validateSerializableInputWith
// -> false) gives the same results but walks the input with an empty schema;
// the walker event count tells them apart.
func TestR113mutNoSchemaAcceptsAnyValue(t *testing.T) {
	def := SerializableToolDef{Name: "plain"}
	for _, in := range []interface{}{nil, "s", 1.5, true, []interface{}{1, "a"}, map[string]interface{}{"a": map[string]interface{}{"b": nil}}} {
		got, err := ValidateSerializableToolInput(def, in)
		if err != nil {
			t.Fatalf("input %v: %v", in, err)
		}
		if !reflect.DeepEqual(got, in) {
			t.Fatalf("input %v: got %v", in, got)
		}
	}
	// No schema means no walk: the validator is not run at all (only the
	// encode check of the JSON view is).
	events := 0
	prev := ajvHook
	ajvHook = func(ajvEvent) { events++ }
	defer func() { ajvHook = prev }()
	if _, err := ValidateSerializableToolInput(def, r113mutNest(50)); err != nil {
		t.Fatal(err)
	}
	if events != 0 {
		t.Fatalf("a tool without a schema walked its input: %d walker events", events)
	}
	// A value that cannot be sent is still an issue under no schema.
	if _, err := ValidateSerializableToolInput(def, map[string]interface{}{"f": make(chan int)}); err == nil {
		t.Fatal("a channel member must be rejected")
	}
}
