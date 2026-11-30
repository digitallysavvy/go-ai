package schema

import "testing"

func TestR109coreIsNone(t *testing.T) {
	for name, tc := range map[string]struct {
		s    Schema
		none bool
	}{
		"nil interface":     {nil, true},
		"nil SimpleJSON":    {(*SimpleJSONSchema)(nil), true},
		"zero SimpleJSON":   {&SimpleJSONSchema{}, true},
		"nil SimpleStruct":  {(*SimpleStructSchema)(nil), true},
		"zero SimpleStruct": {&SimpleStructSchema{}, true},
		"nil Ordered":       {(*OrderedSchema)(nil), true},
		"real JSON":         {NewSimpleJSONSchema(map[string]interface{}{"type": "object"}), false},
		"zero Ordered":      {&OrderedSchema{}, false},
	} {
		if got := IsNone(tc.s); got != tc.none {
			t.Errorf("%s: IsNone = %v, want %v", name, got, tc.none)
		}
	}
}
