package errors

import (
	"strings"
	"testing"
)

type r112corePanic struct{}

func (r112corePanic) MarshalJSON() ([]byte, error) { panic("r112core marshaler panic") }

// Error() of an error that holds a caller value never overflows the stack on a
// value that contains itself, and never crashes on a marshaler that panics.
func TestR112coreErrorTextOfUnencodableValue(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	sl := []interface{}{nil}
	sl[0] = sl
	for name, v := range map[string]interface{}{
		"cycle-map":   cyc,
		"cycle-slice": sl,
		"panic":       r112corePanic{},
		"panic-nest":  map[string]interface{}{"a": r112corePanic{}},
	} {
		msg := NewInvalidResponseDataError(v, "").Error()
		if !strings.HasPrefix(msg, "Invalid response data: ") {
			t.Errorf("%s: InvalidResponseDataError text %q", name, msg)
		}
		msg = NewValidationErrorWithContext(v, "bad", nil, &ValidationContext{}).Error()
		if !strings.Contains(msg, "Value: ") {
			t.Errorf("%s: ValidationError text %q", name, msg)
		}
	}
}
