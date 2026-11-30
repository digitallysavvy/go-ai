package providerutils

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func r110provfixCyclic() map[string]interface{} {
	m := map[string]interface{}{"type": "object"}
	m["properties"] = map[string]interface{}{"a": m}
	return m
}

func TestR110provfixCheckResponseFormatSchema(t *testing.T) {
	slice := make([]interface{}, 1)
	slice[0] = slice
	bad := map[string]interface{}{
		"plain":          r110provfixCyclic(),
		"validator":      schema.NewJSONSchema(r110provfixCyclic()),
		"simple":         schema.NewSimpleJSONSchema(r110provfixCyclic()),
		"validatorInMap": map[string]interface{}{"properties": map[string]interface{}{"a": schema.NewJSONSchema(r110provfixCyclic())}},
		"slice":          map[string]interface{}{"anyOf": slice},
	}
	for name, s := range bad {
		for _, typ := range []string{"json", "json_schema"} {
			err := CheckResponseFormatSchema(&provider.GenerateOptions{ResponseFormat: &provider.ResponseFormat{Type: typ, Schema: s}})
			if err == nil || !strings.Contains(err.Error(), "responseFormat.schema") || !strings.Contains(err.Error(), "reference cycle") {
				t.Fatalf("%s/%s: err = %v, want a responseFormat.schema reference cycle error", name, typ, err)
			}
		}
	}
	err := CheckResponseFormatSchema(&provider.GenerateOptions{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"x": make(chan int)}}})
	if err == nil || !strings.Contains(err.Error(), "responseFormat.schema") {
		t.Fatalf("channel in schema: err = %v", err)
	}
	ok := []*provider.GenerateOptions{
		nil,
		{},
		{ResponseFormat: &provider.ResponseFormat{Type: "json"}},
		{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: (*schema.JSONSchemaValidator)(nil)}},
		{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: &schema.SimpleJSONSchema{}}},
		{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object"}}},
		{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: schema.NewJSONSchema(map[string]interface{}{"type": "object"})}},
		{ResponseFormat: &provider.ResponseFormat{Type: "text", Schema: r110provfixCyclic()}},
	}
	for i, o := range ok {
		if err := CheckResponseFormatSchema(o); err != nil {
			t.Fatalf("ok[%d]: %v", i, err)
		}
	}
	// A schema shared twice is not a cycle.
	shared := map[string]interface{}{"type": "string"}
	if err := CheckResponseFormatSchema(&provider.GenerateOptions{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"properties": map[string]interface{}{"a": shared, "b": shared}}}}); err != nil {
		t.Fatalf("shared acyclic schema: %v", err)
	}
}
