package jsonorder

import (
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

type r116c3Rung struct{ A, B *r116c3Rung }

func r116c3Ladder(n int) *r116c3Rung {
	r := &r116c3Rung{}
	for i := 0; i < n; i++ {
		r = &r116c3Rung{A: r, B: r}
	}
	return r
}

// ToJSONValue and Hinted.MarshalJSON hand the value to encoding/json first: a
// ladder of shared rungs is 2^n bytes there. Both stop it before the encoder.
func TestR116crcore3EncoderPassSizeCheck(t *testing.T) {
	if got := ToJSONValue(r116c3Ladder(60)); got != nil {
		t.Errorf("ToJSONValue = %v, want the marshal-failure nil", got)
	}
	if got := ToJSONValue(map[string]any{"x": r116c3Ladder(60)}); got != nil {
		t.Errorf("ToJSONValue (nested) = %v, want nil", got)
	}
	_, err := Hinted{V: r116c3Ladder(60), Hint: nil}.MarshalJSON()
	if !errors.Is(err, jsonstr.ErrSharedValueTooLarge) {
		t.Errorf("Hinted.MarshalJSON error = %v, want ErrSharedValueTooLarge", err)
	}
	// plain values are unchanged
	if got := ToJSONValue(map[string]any{"a": []any{1, "x", nil}}); got == nil {
		t.Error("a plain value was rejected")
	}
	b, err := Hinted{V: map[string]any{"b": 1, "a": 2}, Hint: nil}.MarshalJSON()
	if err != nil || string(b) != `{"a":2,"b":1}` {
		t.Errorf("plain Hinted = %s, %v", b, err)
	}
}

func r116c3Env() adversarial.Env {
	return adversarial.Env{
		SetStepBound: cycleguard.SetStepBoundForTest,
		IsStepBound:  cycleguard.IsStepBound,
		SetLimit:     cycleguard.SetWorkLimitForTest,
		Track: func() func() []adversarial.BudgetView {
			stop := cycleguard.TrackBudgetsForTest()
			return func() []adversarial.BudgetView {
				var out []adversarial.BudgetView
				for _, b := range stop() {
					out = append(out, b)
				}
				return out
			}
		},
	}
}

func r116c3NilLike(v any) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

var r116c3Kinds = []adversarial.RK{adversarial.RkPtr, adversarial.RkBox, adversarial.RkArr, adversarial.RkEmbed, adversarial.RkEmbedPtr, adversarial.RkMap, adversarial.RkSlice, adversarial.RkTSlice, adversarial.RkTMap,
	adversarial.RkBacking, adversarial.RkWindow,
	adversarial.RkStr, adversarial.RkFloat, adversarial.RkBool, adversarial.RkNull, adversarial.RkNilMap, adversarial.RkEmptyMap,
	adversarial.RkNilSlice, adversarial.RkEmptySlice, adversarial.RkEmptyTMap}

// Budget models of the two entries that run encoding/json on the caller's value.
func TestR116crcore3BudgetModelToJSONValue(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:     "jsonorder.ToJSONValue",
		Covers:   []string{"pkg/internal/jsonorder.ToJSONValue"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.Weights{},
		UnitsOff: true,
		Kinds:    r116c3Kinds,
		MaxStr:   65,
		Skip:     adversarial.NoLongStrings,
		Positions: []adversarial.Position{{Name: "value", Call: func(v any) adversarial.CallOutcome {
			out := ToJSONValue(v)
			if out == nil && !r116c3NilLike(v) {
				return adversarial.CallOutcome{Err: errors.New("marshal-failure nil"), Rejected: true}
			}
			return adversarial.CallOutcome{Out: out}
		}}},
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostLight)
	cfg.Limits = []int{8, 64, 1000}
	adversarial.RunModel(t, a, r116c3Env(), cfg).Report(t, a.Name)
}

func TestR116crcore3BudgetModelHintedMarshalJSON(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:     "jsonorder.Hinted.MarshalJSON",
		Covers:   []string{"pkg/internal/jsonorder.Hinted.MarshalJSON"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.Weights{},
		UnitsOff: true,
		Kinds:    r116c3Kinds,
		MaxStr:   65,
		Skip:     adversarial.NoLongStrings,
		Positions: []adversarial.Position{{Name: "value", Call: func(v any) adversarial.CallOutcome {
			b, err := Hinted{V: v}.MarshalJSON()
			return adversarial.CallOutcome{Out: string(b), Err: err, Rejected: errors.Is(err, jsonstr.ErrSharedValueTooLarge)}
		}}},
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostLight)
	cfg.Limits = []int{8, 64, 1000}
	adversarial.RunModel(t, a, r116c3Env(), cfg).Report(t, a.Name)
}
