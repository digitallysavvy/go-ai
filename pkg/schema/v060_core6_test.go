package schema

import (
	"encoding/json"
	"reflect"
	"testing"
)

type v060Core6NullInner struct {
	A string `json:"a"`
}

type v060Core6Nullable struct {
	S    *string             `json:"s"`
	F    *float64            `json:"f"`
	B    *bool               `json:"b"`
	I    *int                `json:"i"`
	SMin *string             `json:"smin" validate:"omitempty,min=2"`
	E    *string             `json:"e" validate:"omitempty,oneof=x y"`
	O    *v060Core6NullInner `json:"o"`
	Req  *string             `json:"req" jsonschema:"required"`
	Desc *string             `json:"desc" jsonschema:"description=described"`
}

// NewStructSchema writes a nullable field the way TS writes zod .nullable()
// / .nullish(), the rule SchemaFor follows: a plain string, number or boolean
// as {"type": [T, "null"]}, anything else (integer, a string with rules, an
// enum, an object) as {"anyOf": [T, {"type": "null"}]}. Required stays the
// struct-tag rule (Validate accepts a missing pointer field: zod .nullish());
// the root carries the draft-07 marker.
func TestV060Core6StructSchemaNullableShape(t *testing.T) {
	m := NewSimpleStructSchema(reflect.TypeFor[v060Core6Nullable]()).Validator().JSONSchema()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["$schema"] != "http://json-schema.org/draft-07/schema#" {
		t.Fatalf("$schema = %v", doc["$schema"])
	}
	props := doc["properties"].(map[string]interface{})
	typeArray := func(name, typ string) {
		t.Helper()
		want := map[string]interface{}{"type": []interface{}{typ, "null"}}
		if !reflect.DeepEqual(props[name], want) {
			t.Errorf("%s = %v, want %v", name, props[name], want)
		}
	}
	typeArray("s", "string")
	typeArray("f", "number")
	typeArray("b", "boolean")
	typeArray("req", "string")
	if d := props["desc"].(map[string]interface{}); d["description"] != "described" || !reflect.DeepEqual(d["type"], []interface{}{"string", "null"}) {
		t.Errorf("desc = %v, want type [string null] with its description", d)
	}
	for _, name := range []string{"i", "smin", "e", "o"} {
		p, _ := props[name].(map[string]interface{})
		anyOf, _ := p["anyOf"].([]interface{})
		if len(anyOf) != 2 || !reflect.DeepEqual(anyOf[1], map[string]interface{}{"type": "null"}) || p["type"] != nil {
			t.Errorf("%s = %v, want anyOf [T, {type: null}]", name, p)
		}
	}
	if !reflect.DeepEqual(doc["required"], []interface{}{"req"}) {
		t.Errorf("required = %v, want [req]", doc["required"])
	}
	v := NewSimpleStructSchema(reflect.TypeFor[v060Core6Nullable]()).Validator()
	for _, tc := range []struct {
		doc  string
		ok   bool
		name string
	}{
		{`{"req":null}`, true, "missing nullable fields"},
		{`{"req":"x","s":null,"f":null,"b":null}`, true, "null scalars"},
		{`{"req":"x","s":"a","f":1.5,"b":true}`, true, "values"},
		{`{"req":"x","s":1}`, false, "wrong type"},
	} {
		var data interface{}
		if err := json.Unmarshal([]byte(tc.doc), &data); err != nil {
			t.Fatal(err)
		}
		if err := v.Validate(data); (err == nil) != tc.ok {
			t.Errorf("%s: Validate(%s) = %v, want ok %v", tc.name, tc.doc, err, tc.ok)
		}
	}
}
