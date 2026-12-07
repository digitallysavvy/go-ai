package jsonstr

import (
	"errors"
	"math"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

type r112corePanicker struct{}

func (r112corePanicker) MarshalJSON() ([]byte, error) { panic("boom") }

// A value with a non-finite float AND a panicking marshaler reports the
// marshaler's panic (the retry that nulls the float runs the marshaler).
func TestR112coreNonFiniteThenPanic(t *testing.T) {
	type v struct {
		F float64
		P r112corePanicker
	}
	for name, in := range map[string]interface{}{
		"struct": v{F: math.NaN()},
		"map":    map[string]interface{}{"a": math.Inf(1), "p": r112corePanicker{}},
		"slice":  []interface{}{math.NaN(), r112corePanicker{}},
	} {
		_, err := Marshal(in)
		var pe *MarshalPanicError
		if !errors.As(err, &pe) || !errors.Is(err, cycleguard.ErrMarshalPanic) {
			t.Errorf("%s: err = %v, want *MarshalPanicError", name, err)
		}
	}
}
