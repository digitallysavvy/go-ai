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

// satAdd at the 32-bit limit, emulated on the 64-bit host (no 386 emulator
// was available): the counts it adds are each at most 1<<30, so the sum of two
// fits int64 and wraps in int32 to a negative number; truncating the sum to
// int32 shows what a 32-bit build computes.
func TestR117budgetSatAddMatchesInt32Wraparound(t *testing.T) {
	edge := []int{0, 1, 2, 1 << 20, 1<<30 - 1, 1 << 30}
	for _, a := range edge {
		for _, b := range edge {
			got := satAdd(a, b)
			if got < 0 || got > 1<<30 {
				t.Errorf("satAdd(%d, %d) = %d: outside [0, 1<<30]", a, b, got)
			}
			// the 32-bit evaluation of the same expression
			s := int(int32(a + b))
			want := s
			if s > 1<<30 || s < 0 {
				want = 1 << 30
			}
			if got != want {
				t.Errorf("satAdd(%d, %d) = %d, a 32-bit build computes %d", a, b, got, want)
			}
		}
	}
}

type r117budgetArr [2]any

func (r117budgetArr) M() {}

// the same, for an array value, with the first holder a non-empty interface and
// the second one `any`, and for the box held three times
func TestR117budgetReplaceNonFiniteArrayBoxHeldThroughInterfaces(t *testing.T) {
	var i r117budgetIface = r117budgetArr{1, []any{2}}
	var a any = i
	v := struct {
		F    float64
		I, J r117budgetIface
		A, B any
	}{math.NaN(), i, i, a, a}
	got := ToJSONValue(v)
	arr := []any{1.0, []any{2.0}}
	want := map[string]any{"F": nil, "I": arr, "J": arr, "A": arr, "B": arr}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ToJSONValue = %v, want %v", got, want)
	}
}
