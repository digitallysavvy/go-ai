package ai

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// The nullable rule of SchemaFor, per kind, against TS parseNullableDef
// (provider-utils to-json-schema/zod3-to-json-schema/parsers/nullable.ts):
// z.string(), z.number(), z.boolean() without checks become
// {"type": [T, "null"]}; every other inner schema (a checked primitive such as
// number().int() or string().min(), enums, objects, arrays, records, refs)
// becomes {"anyOf": [inner, {"type": "null"}]}. A .nullable() field is
// required; .optional() (omitempty / omitzero here) is not.

type v060c5Inner struct {
	A string `json:"a"`
}

type v060c5Node struct {
	Name string       `json:"name"`
	Next *v060c5Node  `json:"next"`
	Kids []v060c5Node `json:"kids"`
}

type v060c5Base struct {
	Promoted *string `json:"promoted"`
}

type v060c5Nullables struct {
	*v060c5Base
	Str       *string                 `json:"str"`
	Num       *float64                `json:"num"`
	Bool      *bool                   `json:"bool"`
	Int       *int                    `json:"int"`
	Bounded   *string                 `json:"bounded" validate:"min=2"`
	Enum      *string                 `json:"enum" validate:"oneof=a b"`
	Const     *string                 `json:"const" validate:"eq=x"`
	When      *time.Time              `json:"when"`
	Obj       *v060c5Inner            `json:"obj"`
	List      *[]string               `json:"list"`
	Items     []*string               `json:"items"`
	Values    map[string]*bool        `json:"values"`
	Desc      *string                 `json:"desc" description:"a described field"`
	Quoted    *int                    `json:"quoted,string"`
	Bytes     *[]byte                 `json:"bytes"`
	Raw       *json.RawMessage        `json:"raw"`
	Opt       *string                 `json:"opt,omitempty"`
	OptZero   *float64                `json:"optZero,omitzero"`
	Tree      *v060c5Node             `json:"tree"`
	PtrPtr    **string                `json:"ptrPtr"`
	MapOfObjs map[string]*v060c5Inner `json:"mapOfObjs"`
}

func TestV060Core5SchemaForNullableRulePerKind(t *testing.T) {
	m := sfSchemaMap[v060c5Nullables](t)
	props := sfProps(t, m)
	inner := `{"type":"object","properties":{"a":{"type":"string"}},"required":["a"],"additionalProperties":false}`
	want := map[string]string{
		"str":       `{"type":["string","null"]}`,
		"num":       `{"type":["number","null"]}`,
		"bool":      `{"type":["boolean","null"]}`,
		"int":       `{"anyOf":[{"type":"integer"},{"type":"null"}]}`,
		"bounded":   `{"anyOf":[{"type":"string","minLength":2},{"type":"null"}]}`,
		"enum":      `{"anyOf":[{"type":"string","enum":["a","b"]},{"type":"null"}]}`,
		"const":     `{"anyOf":[{"type":"string","const":"x"},{"type":"null"}]}`,
		"when":      `{"anyOf":[{"type":"string","format":"date-time"},{"type":"null"}]}`,
		"obj":       `{"anyOf":[` + inner + `,{"type":"null"}]}`,
		"list":      `{"anyOf":[{"type":"array","items":{"type":"string"}},{"type":"null"}]}`,
		"items":     `{"type":"array","items":{"type":["string","null"]}}`,
		"values":    `{"type":"object","propertyNames":{"type":"string"},"additionalProperties":{"type":["boolean","null"]}}`,
		"desc":      `{"type":["string","null"],"description":"a described field"}`,
		"quoted":    `{"type":["string","null"]}`,
		"bytes":     `{"type":["string","null"]}`,
		"raw":       `{"anyOf":[{},{"type":"null"}]}`,
		"opt":       `{"type":["string","null"]}`,
		"optZero":   `{"type":["number","null"]}`,
		"tree":      `{"anyOf":[{"$ref":"#/definitions/__schema0"},{"type":"null"}]}`,
		"ptrPtr":    `{"type":["string","null"]}`,
		"mapOfObjs": `{"type":"object","propertyNames":{"type":"string"},"additionalProperties":{"anyOf":[` + inner + `,{"type":"null"}]}}`,
		"promoted":  `{"type":["string","null"]}`,
	}
	for name, w := range want {
		got, _ := json.Marshal(props[name])
		var g, e interface{}
		_ = json.Unmarshal(got, &g)
		if err := json.Unmarshal([]byte(w), &e); err != nil {
			t.Fatalf("%s: bad want: %v", name, err)
		}
		if !reflect.DeepEqual(g, e) {
			t.Errorf("%s = %s, want %s", name, got, w)
		}
	}
	if len(props) != len(want) {
		t.Errorf("%d properties, want %d", len(props), len(want))
	}
	// Required: every field without omitempty/omitzero, pointers included;
	// a field promoted through an embedded pointer is not (it is absent when
	// the embedded pointer is nil).
	wantReq := []string{"bool", "bounded", "bytes", "const", "desc", "enum", "int", "items", "list", "mapOfObjs",
		"num", "obj", "ptrPtr", "quoted", "raw", "str", "tree", "values", "when"}
	if got := sfRequired(m); !reflect.DeepEqual(got, wantReq) {
		t.Errorf("required = %v\nwant       %v", got, wantReq)
	}
}

// The reply is validated and decoded as before the nullable change: null is
// accepted for every pointer, a missing nullable key is accepted and decodes
// to nil, and a value of the wrong type is still rejected.
func TestV060Core5SchemaForNullableReplyValidation(t *testing.T) {
	type rec struct {
		Str *string  `json:"str"`
		Num *float64 `json:"num"`
		Int *int     `json:"int"`
	}
	for _, tc := range []struct {
		name, doc string
		ok        bool
	}{
		{"all null", `{"str":null,"num":null,"int":null}`, true},
		{"all set", `{"str":"x","num":1.5,"int":2}`, true},
		{"keys missing", `{}`, true},
		{"wrong type for type array", `{"str":1}`, false},
		{"wrong type for anyOf", `{"int":"x"}`, false},
		{"fraction for integer", `{"int":1.5}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := sfValid[rec](t, tc.doc)
			if (err == nil) != tc.ok {
				t.Fatalf("Validate(%s) err = %v, want ok=%v", tc.doc, err, tc.ok)
			}
		})
	}
}
