package workflow

import (
	"strings"
	"testing"
)

type r112coreDeepM struct{ n int }

func (d r112coreDeepM) MarshalJSON() ([]byte, error) {
	return []byte(strings.Repeat("[", d.n) + strings.Repeat("]", d.n)), nil
}

func TestR112coreDeepMarshalerNilParams(t *testing.T) {
	for _, n := range []int{9000, 9999, 10000, 10001, 20000} {
		for _, wrap := range []int{0, 1, 5} {
			var v interface{} = r112coreDeepM{n}
			for i := 0; i < wrap; i++ {
				v = []interface{}{v}
			}
			_, i1, e1 := validateSerializableInput(SerializableToolDef{Name: "t"}, v)
			_, i2, e2 := validateSerializableInput(SerializableToolDef{Name: "t", Parameters: map[string]interface{}{}}, v)
			t.Logf("n=%d wrap=%d nilparams: %q %v | emptyparams: %q %v", n, wrap, i1, e1, i2, e2)
			if i1 != i2 {
				t.Errorf("n=%d wrap=%d differ", n, wrap)
			}
		}
	}
}
