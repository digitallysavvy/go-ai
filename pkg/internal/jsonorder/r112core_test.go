package jsonorder

import (
	"math"
	"testing"
)

type r112corePanic struct{}

func (r112corePanic) MarshalJSON() ([]byte, error) { panic("r112core marshaler panic") }

// A caller value whose MarshalJSON panics is a marshal failure (nil, an error
// from Hinted), never a crash.
func TestR112coreMarshalerPanic(t *testing.T) {
	for name, v := range map[string]interface{}{
		"direct":    r112corePanic{},
		"member":    struct{ P r112corePanic }{},
		"nested":    map[string]interface{}{"a": []interface{}{r112corePanic{}}},
		"nan+panic": map[string]interface{}{"n": math.NaN(), "p": r112corePanic{}},
	} {
		if got := ToJSONValue(v); got != nil {
			t.Errorf("%s: ToJSONValue = %v, want nil", name, got)
		}
		if _, err := (Hinted{V: v}).MarshalJSON(); err == nil {
			t.Errorf("%s: Hinted.MarshalJSON gave no error", name)
		}
	}
}
