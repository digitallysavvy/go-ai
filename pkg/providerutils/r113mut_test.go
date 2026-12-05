package providerutils

import (
	"reflect"
	"testing"
)

type r113mutStruct struct {
	A int `json:"a"`
}

// cleanOptionValue cleans typed slices and string-keyed maps whose element
// kind can hold something to prune (struct, pointer, interface, map, slice,
// and for slices array) into []interface{} / map[string]interface{}, and
// returns any other typed container as it is.
// (Kills the `==` -> `!=` flips in the element-kind lists of optionCleaner.clean.)
func TestR113mutCleanElementKinds(t *testing.T) {
	var nilErr error
	clean := []struct {
		name string
		in   interface{}
		want reflect.Type
	}{
		{"slice of struct", []r113mutStruct{{1}}, reflect.TypeOf([]interface{}{})},
		{"slice of pointer", []*r113mutStruct{{1}}, reflect.TypeOf([]interface{}{})},
		{"slice of interface", []error{nilErr}, reflect.TypeOf([]interface{}{})},
		{"slice of map", []map[string]int{{"a": 1}}, reflect.TypeOf([]interface{}{})},
		{"slice of slice", [][]int{{1}}, reflect.TypeOf([]interface{}{})},
		{"slice of array", [][1]int{{1}}, reflect.TypeOf([]interface{}{})},
		{"array of struct", [1]r113mutStruct{{1}}, reflect.TypeOf([]interface{}{})},
		{"map of struct", map[string]r113mutStruct{"a": {1}}, reflect.TypeOf(map[string]interface{}{})},
		{"map of pointer", map[string]*r113mutStruct{"a": {1}}, reflect.TypeOf(map[string]interface{}{})},
		{"map of interface", map[string]error{"a": nilErr}, reflect.TypeOf(map[string]interface{}{})},
		{"map of map", map[string]map[string]int{"a": {"b": 1}}, reflect.TypeOf(map[string]interface{}{})},
		{"map of slice", map[string][]int{"a": {1}}, reflect.TypeOf(map[string]interface{}{})},
	}
	for _, c := range clean {
		got, ok := cleanOptionValue(c.in)
		if !ok || reflect.TypeOf(got) != c.want {
			t.Errorf("%s: got %T (ok %v), want %v", c.name, got, ok, c.want)
		}
	}
	asIs := []struct {
		name string
		in   interface{}
	}{
		{"slice of string", []string{"a"}},
		{"slice of int", []int{1}},
		{"slice of bool", []bool{true}},
		{"slice of float", []float64{1.5}},
		{"array of int", [2]int{1, 2}},
		{"map of string", map[string]string{"a": "b"}},
		{"map of int", map[string]int{"a": 1}},
		{"map of bool", map[string]bool{"a": true}},
		{"map of array", map[string][1]int{"a": {1}}},
		{"map with int keys", map[int]r113mutStruct{1: {1}}},
	}
	for _, c := range asIs {
		got, ok := cleanOptionValue(c.in)
		if !ok || reflect.TypeOf(got) != reflect.TypeOf(c.in) || !reflect.DeepEqual(got, c.in) {
			t.Errorf("%s: got %T %v (ok %v), want the value as it is", c.name, got, got, ok)
		}
	}
}

// The cleaner stops after maxOptionCleanDepth levels and returns what is
// deeper as it is: the container at depth maxOptionCleanDepth is cleaned, the
// one at maxOptionCleanDepth+1 is not (its typed nil member stays).
// (Kills `depth > maxOptionCleanDepth` -> `false` and -> `>=`.)
func TestR113mutCleanDepthLimit(t *testing.T) {
	const levels = maxOptionCleanDepth + 3
	var typedNil *int
	var inner interface{} = map[string]interface{}{"nil": typedNil}
	for i := levels - 1; i >= 0; i-- {
		inner = map[string]interface{}{"n": inner, "nil": typedNil}
	}
	got, ok := cleanOptionValue(inner)
	if !ok {
		t.Fatal("not ok")
	}
	cur := got
	for d := 0; d <= levels; d++ {
		m, isMap := cur.(map[string]interface{})
		if !isMap {
			t.Fatalf("level %d is %T", d, cur)
		}
		_, has := m["nil"]
		if want := d > maxOptionCleanDepth; has != want {
			t.Fatalf("level %d: typed nil member present = %v, want %v", d, has, want)
		}
		if d < levels {
			cur = m["n"]
		}
	}
}

// A func or chan is absent from an object and null in an array, as
// JSON.stringify has it. (Kills optionCleaner.clean `isFuncOrChan(v)` -> `false`.)
func TestR113mutCleanOmitsFuncAndChan(t *testing.T) {
	for _, v := range []interface{}{func() {}, make(chan int), (func())(nil)} {
		if got, ok := cleanOptionValue(v); ok || got != nil {
			t.Errorf("%T: got %v, ok %v; want absent", v, got, ok)
		}
	}
	got, ok := cleanOptionValue(map[string]interface{}{"f": func() {}, "c": make(chan int), "k": 1})
	if want := map[string]interface{}{"k": 1}; !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("object: got %v, want %v", got, want)
	}
	got, ok = cleanOptionValue([]interface{}{func() {}, 1})
	if want := []interface{}{nil, 1}; !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("array: got %v, want %v", got, want)
	}
}
