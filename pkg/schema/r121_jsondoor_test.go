package schema

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

func requireSchemaJSONCycle(t *testing.T, err error) {
	t.Helper()
	var cycle *json.UnsupportedValueError
	if !errors.As(err, &cycle) || !strings.HasPrefix(cycle.Str, "encountered a cycle via ") {
		t.Fatalf("error = %v, want a JSON cycle error", err)
	}
}

func TestR121SchemaJSONDoor(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "marshal-schema", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, ok, err := MarshalSchema(NewSimpleJSONSchema(map[string]any{"const": loop}))
			if out != nil || !ok {
				t.Fatalf("MarshalSchema returned %q, ok=%v", out, ok)
			}
			requireSchemaJSONCycle(t, err)
		}},
		{Name: "json-schema-validator-marshal", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := NewJSONSchema(map[string]any{"const": loop}).MarshalJSON()
			requireSchemaJSONCycle(t, err)
			if out != nil {
				t.Fatalf("MarshalJSON returned %q", out)
			}
		}},
		{Name: "simple-json-schema-marshal", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := NewSimpleJSONSchema(map[string]any{"const": loop}).MarshalJSON()
			requireSchemaJSONCycle(t, err)
			if out != nil {
				t.Fatalf("MarshalJSON returned %q", out)
			}
		}},
		{Name: "struct-validator-decoded-map", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			validator := NewStructSchema(reflect.TypeFor[struct{ Value any }]())
			requireSchemaJSONCycle(t, validator.Validate(map[string]any{"Value": loop}))
		}},
	})
}
