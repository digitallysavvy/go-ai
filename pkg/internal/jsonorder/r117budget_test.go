package jsonorder

import (
	"math"
	"reflect"
	"testing"
)

type r117budgetIface interface{ M() }
type r117budgetW struct{ V any }

func (r117budgetW) M() {}

type r117budgetTop struct {
	F float64
	A any
	I r117budgetIface
	L []r117budgetIface
}

// One box (a struct value held by an interface) held through two interface
// types (any, then a non-empty interface converted from it: the data word is
// shared) next to a NaN in a struct field: replaceNonFinite reused the memoized
// copy typed as the first place and panicked in reflect.Set at the second.
func TestR117budgetReplaceNonFiniteBoxHeldThroughTwoInterfaceTypes(t *testing.T) {
	var a any = r117budgetW{V: []any{1}}
	v := r117budgetTop{F: math.NaN(), A: a, I: a.(r117budgetIface), L: []r117budgetIface{a.(r117budgetIface)}}
	got := ToJSONValue(v)
	want := map[string]any{"F": nil, "A": map[string]any{"V": []any{1.0}}, "I": map[string]any{"V": []any{1.0}}, "L": []any{map[string]any{"V": []any{1.0}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ToJSONValue = %v, want %v", got, want)
	}
}
