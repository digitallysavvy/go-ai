package schema

import (
	"reflect"
	"testing"
)

// IsNone and IsNoneValue are one predicate (round-109 integrator, Apply 1).
// A validator holding no schema map or no struct type is no schema, alone or
// inside its Simple wrapper; a zero OrderedSchema and an empty map are the
// empty schema {}.
func TestR109integIsNoneValue(t *testing.T) {
	type pt struct{ A int }
	for name, tc := range map[string]struct {
		v    interface{}
		none bool
	}{
		"nil":                     {nil, true},
		"nil map":                 {map[string]interface{}(nil), true},
		"empty map":               {map[string]interface{}{}, false},
		"zero JSONSchema":         {&JSONSchemaValidator{}, true},
		"NewSimpleJSONSchema nil": {NewSimpleJSONSchema(nil), true},
		"zero StructValidator":    {&StructValidator{}, true},
		"Simple zero Struct":      {&SimpleStructSchema{validator: &StructValidator{}}, true},
		"zero Ordered":            {&OrderedSchema{}, false},
		"nil Ordered":             {(*OrderedSchema)(nil), true},
		"struct schema":           {NewSimpleStructSchema(reflect.TypeOf(pt{})), false},
		"struct validator":        {NewStructSchema(reflect.TypeOf(pt{})), false},
		"json schema":             {NewSimpleJSONSchema(map[string]interface{}{}), false},
	} {
		if got := IsNoneValue(tc.v); got != tc.none {
			t.Errorf("%s: IsNoneValue = %v, want %v", name, got, tc.none)
		}
		if s, ok := tc.v.(Schema); ok {
			if got := IsNone(s); got != tc.none {
				t.Errorf("%s: IsNone = %v, want %v", name, got, tc.none)
			}
		}
	}
	if _, ok := ParametersMap(&SimpleStructSchema{validator: &StructValidator{}}); ok {
		t.Errorf("ParametersMap of a zero struct validator wrapper: ok, want no schema")
	}
}
