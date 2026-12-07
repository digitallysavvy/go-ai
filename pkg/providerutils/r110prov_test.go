package providerutils

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TestR110provWithoutTypedNilSchemasLeavesCallerAlone: for every kind of "no
// schema" value, and for ordinary schemas next to them, the caller's options,
// its ResponseFormat struct, its Tools slice and every tool in it are
// identical after the call (nothing written through the shared slice), and a
// second call on the same options gives the same answer.
func TestR110provWithoutTypedNilSchemasLeavesCallerAlone(t *testing.T) {
	real := map[string]interface{}{"type": "object"}
	forms := map[string]interface{}{
		"nilValidator": (*schema.JSONSchemaValidator)(nil), "nilStruct": (*schema.StructValidator)(nil),
		"nilSimple": (*schema.SimpleJSONSchema)(nil), "nilSimpleStruct": (*schema.SimpleStructSchema)(nil),
		"nilOrdered": (*schema.OrderedSchema)(nil), "nilMap": map[string]interface{}(nil),
		"zeroSimple": &schema.SimpleJSONSchema{}, "zeroSimpleStruct": &schema.SimpleStructSchema{},
		"zeroValidator": &schema.JSONSchemaValidator{}, "zeroStruct": &schema.StructValidator{},
		"simpleNilMap": schema.NewSimpleJSONSchema(nil),
	}
	for name, form := range forms {
		for _, rfNone := range []bool{false, true} {
			rfSchema := interface{}(real)
			if rfNone {
				rfSchema = form
			}
			rf := &provider.ResponseFormat{Type: "json_schema", Name: "n", Schema: rfSchema}
			tools := []types.Tool{{Name: "a", Parameters: form}, {Name: "b", Parameters: real}, {Name: "c", Parameters: form}}
			in := &provider.GenerateOptions{ResponseFormat: rf, Tools: tools}
			wantOpts := *in
			wantRF := *rf
			wantTools := make([]types.Tool, len(tools))
			copy(wantTools, tools)

			got := WithoutTypedNilSchemas(in)
			if got == in {
				t.Fatalf("%s: a copy was expected (tools carry %s)", name, name)
			}
			if !reflect.DeepEqual(*in, wantOpts) || in.ResponseFormat != rf || !reflect.DeepEqual(*rf, wantRF) {
				t.Errorf("%s rfNone=%v: caller's options or ResponseFormat modified", name, rfNone)
			}
			if len(in.Tools) != len(wantTools) || &in.Tools[0] != &tools[0] || !reflect.DeepEqual(in.Tools, wantTools) {
				t.Errorf("%s rfNone=%v: caller's tools modified", name, rfNone)
			}
			if &got.Tools[0] == &tools[0] {
				t.Errorf("%s: the result shares the caller's Tools array", name)
			}
			if got.Tools[0].Parameters != nil || got.Tools[2].Parameters != nil || !reflect.DeepEqual(got.Tools[1].Parameters, real) {
				t.Errorf("%s: result tools wrong: %+v", name, got.Tools)
			}
			if rfNone && got.ResponseFormat.Schema != nil {
				t.Errorf("%s: response schema kept", name)
			}
			if !rfNone && !reflect.DeepEqual(got.ResponseFormat.Schema, real) {
				t.Errorf("%s: ordinary response schema lost", name)
			}
			again := WithoutTypedNilSchemas(in)
			if !reflect.DeepEqual(again, got) {
				t.Errorf("%s: second call differs", name)
			}
		}
	}
}

// TestR110provToolParametersOrEmptyObject: every "no schema" value becomes a
// fresh empty object schema; populated values (and a zero OrderedSchema, which
// is the schema {}) come back as given.
func TestR110provToolParametersOrEmptyObject(t *testing.T) {
	want := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	for name, p := range map[string]interface{}{
		"nil": nil, "nilMap": map[string]interface{}(nil), "nilSimple": (*schema.SimpleJSONSchema)(nil),
		"zeroSimple": &schema.SimpleJSONSchema{}, "nilOrdered": (*schema.OrderedSchema)(nil),
	} {
		got := ToolParametersOrEmptyObject(p)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %#v", name, got)
		}
		got.(map[string]interface{})["x"] = 1
		if _, leaked := ToolParametersOrEmptyObject(p).(map[string]interface{})["x"]; leaked {
			t.Errorf("%s: shared map", name)
		}
	}
	real := map[string]interface{}{"type": "string"}
	if got := ToolParametersOrEmptyObject(real); !reflect.DeepEqual(got, real) {
		t.Errorf("populated changed: %#v", got)
	}
	ord := &schema.OrderedSchema{}
	if got := ToolParametersOrEmptyObject(ord); got != interface{}(ord) {
		t.Errorf("zero OrderedSchema (the schema {}) must pass through: %#v", got)
	}
}
