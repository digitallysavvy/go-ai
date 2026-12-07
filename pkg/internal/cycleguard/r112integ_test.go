package cycleguard

import (
	"encoding/json"
	"errors"
	"testing"
)

type r112integPanicker struct{ v any }

func (p r112integPanicker) MarshalJSON() ([]byte, error) { panic(p.v) }

// r112integPanicValues are panic values a caller's MarshalJSON may raise that
// a recover site must survive: uncomparable dynamic types (the site compares
// the value with http.ErrAbortHandler) and a cyclic value (the site formats
// it into the error text).
func r112integPanicValues() map[string]any {
	cyc := map[string]any{}
	cyc["self"] = cyc
	sl := []any{nil}
	sl[0] = sl
	return map[string]any{
		"slice": []int{1}, "map": map[string]int{"a": 1}, "func": func() {},
		"cyclic map": cyc, "cyclic slice": sl, "error": errors.New("boom"),
	}
}

func TestR112integCatchMarshalSurvivesAnyPanicValue(t *testing.T) {
	for name, v := range r112integPanicValues() {
		_, err := CatchMarshal("value", func() ([]byte, error) { return json.Marshal(r112integPanicker{v}) })
		if !errors.Is(err, ErrMarshalPanic) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
