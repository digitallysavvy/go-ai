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

func r112coreNest(n int) interface{} {
	var v interface{} = "leaf"
	for i := 0; i < n; i++ {
		v = []interface{}{v}
	}
	return v
}

func TestR112coreBoundary(t *testing.T) {
	sch := map[string]interface{}{"type": "array", "items": map[string]interface{}{"anyOf": []interface{}{map[string]interface{}{"type": "string"}, map[string]interface{}{"$ref": "#"}}}}
	for _, n := range []int{9998, 9999, 10000, 10001} {
		_, iss, err := validateSerializableInput(SerializableToolDef{Name: "t", Parameters: sch}, r112coreNest(n))
		wantDeep := n > 10000
		if err != nil || (iss != "") != wantDeep || (wantDeep && !strings.Contains(iss, "nested more than 10000 levels")) {
			t.Errorf("n=%d: issues %.120q, err %v", n, iss, err)
		}
	}
}

type r112corePanicM struct{}

func (r112corePanicM) MarshalJSON() ([]byte, error) { panic("boom") }

type r112coreHolder struct {
	A string         `json:"a"`
	P r112corePanicM `json:"p"`
}

func TestR112corePanickingFieldWithDefaults(t *testing.T) {
	def := SerializableToolDef{Name: "t", Parameters: map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}, "z": map[string]interface{}{"type": "string", "default": "d"}},
	}}
	for name, in := range map[string]interface{}{"struct": r112coreHolder{A: "x"}, "ptr": &r112coreHolder{A: "x"}, "nested": map[string]interface{}{"q": r112coreHolder{}}} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic %v", name, r)
				}
			}()
			_, iss, err := validateSerializableInput(def, in)
			if err != nil || !strings.Contains(iss, "must be JSON-encodable") {
				t.Errorf("%s: issues %q, err %v: want a JSON-encodable issue", name, iss, err)
			}
		}()
	}
}
