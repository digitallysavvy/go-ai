package workflow

import (
	"fmt"
	"reflect"
	"testing"
)

type r107integPtrStruct struct {
	A int    `json:"a"`
	B string `json:"b"`
}

// Round 107: the active-pair key of the serializable input validator called
// reflect.Value.Len on a pointer, so ValidateSerializableToolInput panicked
// on any pointer in the input that a sub-schema was applied to (round-105
// cycle guard, ec61854f5). Results match v0.5.2 (a pointer to a struct or map is an object).
func TestR107integSerializableInputPointerValues(t *testing.T) {
	m := map[string]any{"a": 1}
	schemas := []map[string]any{
		{"type": "object", "properties": map[string]any{"x": map[string]any{}}},
		{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "object"}}},
		{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "object", "required": []any{"a"}, "properties": map[string]any{"a": map[string]any{"type": "integer"}}}}},
		{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "string"}}},
	}
	// A pointer to a struct or a map is a JSON object (v0.5.2 and encoding/json
	// agree); round 110 (r110wfv) fixed the walk, which had taken it for a leaf.
	wantErr := []string{"", "", "", "workflow: invalid input for tool: data/x must be string"}
	values := map[string]any{"ptrStruct": &r107integPtrStruct{A: 1, B: "b"}, "ptrMap": &m}
	for i, sch := range schemas {
		def := SerializableToolDef{Parameters: sch}
		for name, v := range values {
			var out any
			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						err = fmt.Errorf("panic: %v", r)
					}
				}()
				out, err = ValidateSerializableToolInput(def, map[string]any{"x": v})
			}()
			if got := fmt.Sprint(err); (wantErr[i] == "" && err != nil) || (wantErr[i] != "" && got != wantErr[i]) {
				t.Fatalf("schema %d, %s: error = %v, want %q", i, name, err, wantErr[i])
			}
			if wantErr[i] != "" {
				continue
			}
			x := out.(map[string]any)["x"]
			switch i {
			case 0:
				if x != v {
					t.Fatalf("schema 0, %s: x = %#v, want the input value", name, x)
				}
			case 2:
				want := map[string]any{"a": 1}
				if name == "ptrStruct" {
					want["b"] = "b"
				}
				if !reflect.DeepEqual(fmt.Sprint(x), fmt.Sprint(want)) {
					t.Fatalf("schema 2, %s: x = %#v, want %v", name, x, want)
				}
			}
		}
	}
	// A pointer that is part of a cycle is still reported, not followed.
	type node struct{ Next *node }
	n := &node{}
	n.Next = n
	if _, err := ValidateSerializableToolInput(SerializableToolDef{Parameters: schemas[0]}, map[string]any{"x": n}); err == nil {
		t.Fatal("self-referencing pointer: no error")
	}
}
