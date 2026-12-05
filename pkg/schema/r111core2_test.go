package schema

import (
	"reflect"
	"strings"
	"testing"
)

type r111core2Dash struct {
	Name string         `json:"name" validate:"required"`
	Up   *r111core2Dash `json:"-"`
}

type r111core2Hide struct {
	Name string `json:"name"`
	Up   *r111core2Hide
}

func (r111core2Hide) MarshalJSON() ([]byte, error) { return []byte(`{"name":"h"}`), nil }

type r111core2Unexp struct {
	Name string `json:"name"`
	up   *r111core2Unexp
}

type r111core2Skip struct {
	Name string         `json:"name"`
	Up   *r111core2Skip `json:"up" validate:"-"`
}

type r111core2Kids struct {
	Name string           `json:"name"`
	Kids []*r111core2Kids `json:"kids"`
}

type r111core2DiveKids struct {
	Name string               `json:"name"`
	Kids []*r111core2DiveKids `json:"kids" validate:"dive"`
}

// The struct validator walks validate tags, not json tags: a cycle it would
// follow for ever is an error whatever encoding/json writes, and one it never
// follows is not reported.
func TestR111core2StructValidateWalksWhatPlaygroundWalks(t *testing.T) {
	dash := &r111core2Dash{Name: "a"}
	dash.Up = dash
	hide := &r111core2Hide{Name: "a"}
	hide.Up = hide
	unexp := &r111core2Unexp{Name: "a"}
	unexp.up = unexp
	skip := &r111core2Skip{Name: "a"}
	skip.Up = skip
	kids := &r111core2Kids{Name: "a"}
	kids.Kids = []*r111core2Kids{kids}
	dive := &r111core2DiveKids{Name: "a"}
	dive.Kids = []*r111core2DiveKids{dive}
	for _, tc := range []struct {
		name  string
		v     interface{}
		cycle bool
	}{
		{"json dash back pointer", dash, true},
		{"marshaler hides the pointer", hide, true},
		{"unexported pointer", unexp, false},
		{"validate dash", skip, false},
		{"slice without dive", kids, false},
		{"slice with dive", dive, true},
	} {
		err := NewStructSchema(reflect.TypeOf(tc.v)).Validate(tc.v)
		if got := err != nil && strings.Contains(err.Error(), "reference to itself"); got != tc.cycle {
			t.Errorf("%s: err = %v, want cycle %v", tc.name, err, tc.cycle)
		}
	}
}

type r111core2Node struct {
	Name string         `json:"name"`
	Next *r111core2Node `json:"next"`
}

type r111core2MarshalList []interface{}

func (r111core2MarshalList) MarshalJSON() ([]byte, error) { return []byte("[]"), nil }

// The JSON Schema validator reads maps, slices and pointers, and takes a
// struct as a leaf: a struct whose json fields form a cycle is not one it
// meets (v0.5.2 validated it), and a slice type that has its own MarshalJSON
// is walked, so one that holds itself is an error and not a stack overflow.
func TestR111core2JSONSchemaValidateWalksWhatItWalks(t *testing.T) {
	obj := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"name": map[string]interface{}{"type": "string"}}}
	n := &r111core2Node{Name: "a"}
	n.Next = n
	if err := NewJSONSchema(obj).Validate(n); err != nil {
		t.Errorf("struct with a json cycle: %v", err)
	}
	if err := NewJSONSchema(obj).Validate(map[string]interface{}{"k": n}); err != nil {
		t.Errorf("map holding such a struct: %v", err)
	}
	rec := map[string]interface{}{"$defs": map[string]interface{}{"n": map[string]interface{}{"type": "array", "items": map[string]interface{}{"$ref": "#/$defs/n"}}}, "$ref": "#/$defs/n"}
	l := r111core2MarshalList{nil}
	l[0] = l
	if err := NewJSONSchema(rec).Validate(l); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Errorf("marshaler slice holding itself: %v", err)
	}
	self := []interface{}{nil}
	self[0] = self
	if err := NewJSONSchema(rec).Validate(self); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Errorf("slice holding itself: %v", err)
	}
	if err := NewJSONSchema(rec).Validate([]interface{}{[]interface{}{}}); err != nil {
		t.Errorf("ordinary nested list: %v", err)
	}
}
