package schema

import (
	"reflect"
	"testing"
)

type r112corePanicM struct{}

func (r112corePanicM) MarshalJSON() ([]byte, error) { panic("boom") }

type r112coreHolder struct {
	A string         `json:"a"`
	P r112corePanicM `json:"p"`
}

type r112coreTarget struct {
	A string         `json:"a" validate:"required"`
	P r112corePanicM `json:"p"`
}

// A caller value whose own marshaler panics is an error or passes through; it
// never crashes a defaults / validation call (v0.5.2: no crash on defaults).
func TestR112coreCallerMarshalerPanic(t *testing.T) {
	sch := NewSimpleJSONSchema(map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"a": map[string]interface{}{"type": "string"},
			"z": map[string]interface{}{"type": "string", "default": "d"},
		},
	})
	run := func(name string, f func()) {
		t.Helper()
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s: panic %v", name, r)
			}
		}()
		f()
	}
	for name, in := range map[string]interface{}{
		"struct": r112coreHolder{A: "x"}, "ptr": &r112coreHolder{A: "x"},
		"nested": map[string]interface{}{"q": r112coreHolder{}},
	} {
		in := in
		run("ApplyDefaults "+name, func() { _ = ApplyDefaults(in, sch) })
		run("ApplyDefaultsErr "+name, func() { _, _ = ApplyDefaultsErr(in, sch) })
	}
	uniq := NewJSONSchema(map[string]interface{}{"type": "array", "uniqueItems": true})
	run("uniqueItems", func() {
		_ = uniq.Validate([]interface{}{r112coreHolder{A: "a"}, r112coreHolder{A: "b"}})
	})
	sv := NewStructSchema(reflect.TypeOf(r112coreTarget{}))
	run("StructValidator map", func() {
		_ = sv.Validate(map[string]interface{}{"a": "x", "p": r112corePanicM{}})
	})
}
