package schema

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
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

type r112coreSchemaPanic struct{}

func (r112coreSchemaPanic) MarshalJSON() ([]byte, error) { panic("r112core marshaler panic") }

// A JSON Schema map holding a value whose MarshalJSON panics is a schema that
// cannot be written (an error / not a schema), never a crash.
func TestR112coreSchemaMapMarshalerPanic(t *testing.T) {
	m := map[string]interface{}{"type": "object", "default": r112coreSchemaPanic{}}
	for name, s := range map[string]interface{}{
		"simple":    NewSimpleJSONSchema(m),
		"validator": NewJSONSchema(m),
	} {
		if _, ok, err := MarshalSchema(s); !ok || err == nil {
			t.Errorf("%s: MarshalSchema ok=%v err=%v, want ok with an error", name, ok, err)
		}
	}
	if _, ok := ParametersMap(jsonorder.Hinted{V: struct{ P r112coreSchemaPanic }{}}); ok {
		t.Error("ParametersMap accepted an unencodable Hinted value")
	}
}
