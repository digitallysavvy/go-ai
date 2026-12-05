package schema

import (
	"encoding/json"
	"fmt"
	"testing"
)

// TestR108integTypedNilWrappersNeverPanic: a typed nil (and a zero value) of
// every exported schema wrapper type is "no schema" in every method a
// provider or the SDK calls on it: no panic, JSONSchema nil, Validate accepts
// any value, MarshalJSON writes {}, Validator() is nil or itself.
func TestR108integTypedNilWrappersNeverPanic(t *testing.T) {
	type subject struct {
		name string
		v    interface{}
		// panicOnly: only "never panics" is asserted (a zero StructValidator
		// has no target type; it is not a typed nil and keeps its behavior).
		panicOnly bool
	}
	subjects := []subject{
		{"nil *JSONSchemaValidator", (*JSONSchemaValidator)(nil), false},
		{"zero JSONSchemaValidator", &JSONSchemaValidator{}, false},
		{"nil *StructValidator", (*StructValidator)(nil), false},
		{"zero StructValidator", &StructValidator{}, true},
		{"nil *SimpleJSONSchema", (*SimpleJSONSchema)(nil), false},
		{"zero SimpleJSONSchema", &SimpleJSONSchema{}, false},
		{"nil *SimpleStructSchema", (*SimpleStructSchema)(nil), false},
		{"zero SimpleStructSchema", &SimpleStructSchema{}, false},
		{"nil *OrderedSchema", (*OrderedSchema)(nil), false},
		{"zero OrderedSchema", &OrderedSchema{}, false},
	}
	var strict bool
	call := func(t *testing.T, name string, f func()) {
		t.Helper()
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s panicked: %v", name, r)
			}
		}()
		f()
	}
	for _, s := range subjects {
		t.Run(s.name, func(t *testing.T) {
			strict = !s.panicOnly
			if v, ok := s.v.(Validator); ok {
				call(t, "JSONSchema", func() {
					if m := v.JSONSchema(); strict && len(m) != 0 {
						t.Errorf("JSONSchema() = %v, want empty", m)
					}
				})
				for _, data := range []interface{}{nil, "x", 1.5, map[string]interface{}{"a": 1}, []interface{}{1}} {
					call(t, fmt.Sprintf("Validate(%v)", data), func() {
						if err := v.Validate(data); strict && err != nil {
							t.Errorf("Validate(%v) = %v, want nil (no schema)", data, err)
						}
					})
				}
			}
			if sc, ok := s.v.(Schema); ok {
				call(t, "Validator", func() {
					if val := sc.Validator(); val != nil && !isNilValue(val) {
						if m := val.JSONSchema(); strict && len(m) != 0 {
							t.Errorf("Validator().JSONSchema() = %v, want empty", m)
						}
					}
				})
				call(t, "MarshalSchema", func() { _, _, _ = MarshalSchema(sc) })
			}
			if m, ok := s.v.(json.Marshaler); ok {
				call(t, "MarshalJSON", func() {
					b, err := m.MarshalJSON()
					if strict && (err != nil || string(b) != "{}") {
						t.Errorf("MarshalJSON() = %s, %v; want {}", b, err)
					}
				})
			}
			call(t, "json.Marshal", func() { _, _ = json.Marshal(s.v) })
		})
	}
}
