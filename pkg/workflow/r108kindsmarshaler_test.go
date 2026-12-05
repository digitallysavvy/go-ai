package workflow

import (
	"encoding/json"
	"testing"
)

type r108kindsMarshaler struct{ V any }

func (m r108kindsMarshaler) MarshalJSON() ([]byte, error) { return json.Marshal(m.V) }

// A json.Marshaler struct value holding a map must not panic the walker.
func TestR108KindsMarshalerStructValueHoldingMap(t *testing.T) {
	def := SerializableToolDef{Parameters: map[string]any{
		"type":       "object",
		"properties": map[string]any{"x": map[string]any{"type": "object"}},
	}}
	for _, v := range []any{
		r108kindsMarshaler{V: map[string]any{"a": 1}},
		[1]any{map[string]any{"a": 1}},
		struct{ F any }{F: []any{1}},
	} {
		if _, err := ValidateSerializableToolInput(def, map[string]any{"x": v}); err != nil {
			t.Logf("%T: err %v", v, err)
		}
	}
}

type r108kindsNaNStruct struct {
	F float64
	V any
}

type r108kindsPtrAlias *r108kindsPtrAlias

// Every value kind that reaches ajvWalker.enter must be accepted without a
// panic, whatever schema keyword applies (type, const, enum, uniqueItems,
// contains, unevaluated*).
func TestR108KindsEnterNeverPanicsOnAnyKind(t *testing.T) {
	ch := make(chan int)
	var np *int
	var nm map[string]any
	var ns []any
	self := r108kindsPtrAlias(nil)
	values := []any{
		nil, true, int8(1), uint64(2), float32(1.5), complex(1, 2), "s", ch, np, nm, ns,
		func() {}, [2]any{map[string]any{}, 1}, [0]int{}, struct{}{},
		r108kindsNaNStruct{F: nanValue(), V: []any{1}},
		r108kindsNaNStruct{F: nanValue()},
		r108kindsMarshaler{V: []any{map[string]any{}}},
		&r108kindsMarshaler{V: map[string]any{}},
		[]any{[1]any{map[string]any{}}, [1]any{map[string]any{}}},
		map[string]any{"k": r108kindsMarshaler{V: func() {}}},
		self,
	}
	schemas := []map[string]any{
		{"type": "object"},
		{"type": "array", "uniqueItems": true, "contains": map[string]any{"type": "object"}, "items": map[string]any{"type": "object"}},
		{"$schema": "https://json-schema.org/draft/2020-12/schema", "unevaluatedItems": false, "unevaluatedProperties": false, "prefixItems": []any{map[string]any{}}},
		{"const": map[string]any{"a": 1}},
		{"enum": []any{1, "a", map[string]any{}}},
		{"allOf": []any{map[string]any{"$ref": "#"}}, "not": map[string]any{"type": "null"}},
	}
	for i, sch := range schemas {
		for j, v := range values {
			def := SerializableToolDef{Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{"x": sch},
			}}
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("schema %d value %d (%T): panic %v", i, j, v, r)
					}
				}()
				_, _ = ValidateSerializableToolInput(def, map[string]any{"x": v})
				_, _ = ValidateSerializableToolInput(def, map[string]any{"x": []any{v, v}})
			}()
		}
	}
}

func nanValue() float64 {
	zero := 0.0
	return zero / zero
}
