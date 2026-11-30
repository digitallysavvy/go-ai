package schema

import (
	"reflect"
	"testing"
	"time"
)

// ParametersMap says "no map" for every form IsNoneValue calls no schema (a nil
// map included) and a map for every other form it can give one for.
func TestR110coreParametersMapAgreesWithIsNoneValue(t *testing.T) {
	for name, f := range map[string]interface{}{
		"nil":          nil,
		"nil map":      map[string]interface{}(nil),
		"typed nil":    (*SimpleJSONSchema)(nil),
		"zero simple":  &SimpleJSONSchema{},
		"nil map jsv":  NewJSONSchema(nil),
		"zero struct":  &StructValidator{},
		"nil validtr":  (*JSONSchemaValidator)(nil),
		"empty map":    map[string]interface{}{},
		"populated":    map[string]interface{}{"type": "object"},
		"simple":       NewSimpleJSONSchema(map[string]interface{}{"type": "object"}),
		"empty simple": NewSimpleJSONSchema(map[string]interface{}{}),
	} {
		m, ok := ParametersMap(f)
		if IsNoneValue(f) && ok {
			t.Errorf("%s: IsNoneValue but ParametersMap = %v, true", name, m)
		}
		if !IsNoneValue(f) && !ok {
			t.Errorf("%s: a present schema but ParametersMap has no map", name)
		}
	}
}

type r110coreSelfPtr *r110coreSelfPtr

type r110coreSelfPtrHolder struct {
	F r110coreSelfPtr `json:"f"`
}

// r110coreEnds fails the test when fn does not return within two seconds.
func r110coreEnds(t *testing.T, name string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Errorf("%s did not return for a self-referencing named pointer type (type P *P)", name)
	}
}

// A struct schema over a type that is, or holds, a self-referencing named
// pointer type (type P *P) ends: no pointer-chain loop follows the type forever.
func TestR110coreSelfPointerTypeEnds(t *testing.T) {
	var p r110coreSelfPtr
	p = &p
	for name, typ := range map[string]reflect.Type{
		"P":             reflect.TypeOf(p),
		"struct with P": reflect.TypeOf(r110coreSelfPtrHolder{}),
		"*struct":       reflect.TypeOf(&r110coreSelfPtrHolder{}),
	} {
		v := NewStructSchema(typ)
		r110coreEnds(t, name+" JSONSchema", func() { v.JSONSchema() })
		r110coreEnds(t, name+" Validate", func() { _ = v.Validate(map[string]interface{}{"f": map[string]interface{}{}}) })
		r110coreEnds(t, name+" MarshalJSON", func() { _, _ = v.MarshalJSON() })
		r110coreEnds(t, name+" Validate(value)", func() { _ = v.Validate(r110coreSelfPtrHolder{F: p}) })
	}
}

type r110coreOrdinary struct {
	Name string            `json:"name" validate:"required"`
	Tags []string          `json:"tags"`
	Next *r110coreOrdinary `json:"next"`
}

// The self-pointer guards leave ordinary input alone: a struct value, a
// decoded map and a recursive type validate as before.
func TestR110coreStructValidateOrdinaryInput(t *testing.T) {
	v := NewStructSchema(reflect.TypeOf(r110coreOrdinary{}))
	if err := v.Validate(r110coreOrdinary{Name: "a", Next: &r110coreOrdinary{Name: "b"}}); err != nil {
		t.Errorf("valid struct value: %v", err)
	}
	if err := v.Validate(r110coreOrdinary{}); err == nil {
		t.Error("a struct value missing a required field was accepted")
	}
	if err := v.Validate(map[string]interface{}{"name": "a", "tags": []interface{}{"x"}, "next": map[string]interface{}{"name": "b"}}); err != nil {
		t.Errorf("valid decoded map: %v", err)
	}
	if err := v.Validate(map[string]interface{}{"name": 3}); err == nil {
		t.Error("a decoded map with a wrong field type was accepted")
	}
	if got := v.JSONSchema()["type"]; got != "object" {
		t.Errorf("JSONSchema type = %v", got)
	}
}
