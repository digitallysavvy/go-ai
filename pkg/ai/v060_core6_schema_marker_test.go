package ai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const v060Core6Draft07 = "http://json-schema.org/draft-07/schema#"

type v060Core6MarkerItem struct {
	Name string `json:"name"`
}

type v060Core6MarkerTree struct {
	Name     string                 `json:"name"`
	Children []*v060Core6MarkerTree `json:"children"`
}

type v060Core6MarkerAnyJSON struct{ raw json.RawMessage }

func (v *v060Core6MarkerAnyJSON) UnmarshalJSON(b []byte) error { v.raw = b; return nil }

// v060Core6NoMarkerBelowRoot fails when "$schema" appears anywhere below the
// root of m: TS zodSchema writes it at the root only, and Output.array
// strips it from the element.
func v060Core6NoMarkerBelowRoot(t *testing.T, path string, v interface{}) {
	t.Helper()
	switch x := v.(type) {
	case map[string]interface{}:
		for k, child := range x {
			if k == "$schema" {
				t.Fatalf("$schema at %s", path)
			}
			v060Core6NoMarkerBelowRoot(t, path+"/"+k, child)
		}
	case []interface{}:
		for _, child := range x {
			v060Core6NoMarkerBelowRoot(t, path+"/[]", child)
		}
	}
}

// v060Core6Decoded round-trips v through JSON, as a request body carries it.
func v060Core6Decoded(t *testing.T, v interface{}) map[string]interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func v060Core6RootOnly(t *testing.T, m map[string]interface{}) {
	t.Helper()
	if m["$schema"] != v060Core6Draft07 {
		t.Fatalf("$schema = %v, want %s (schema %v)", m["$schema"], v060Core6Draft07, m)
	}
	for k, child := range m {
		if k != "$schema" {
			v060Core6NoMarkerBelowRoot(t, "#/"+k, child)
		}
	}
}

// SchemaFor's root carries the draft-07 marker, as TS zodSchema writes it
// (schema.test.ts snapshots); definitions, properties and items do not, and
// every position that embeds a SchemaFor schema below a root strips it.
func TestV060Core6SchemaForDraft07Marker(t *testing.T) {
	t.Run("object_root", func(t *testing.T) {
		v060Core6RootOnly(t, v060Core6Decoded(t, SchemaFor[v060Core6MarkerItem]()))
	})
	t.Run("recursive_definitions", func(t *testing.T) {
		m := v060Core6Decoded(t, SchemaFor[v060Core6MarkerTree]())
		if _, ok := m["definitions"]; !ok {
			t.Fatalf("no definitions in %v", m)
		}
		v060Core6RootOnly(t, m)
	})
	t.Run("validator_map", func(t *testing.T) {
		if got := sfSchemaMap[v060Core6MarkerItem](t)["$schema"]; got != v060Core6Draft07 {
			t.Fatalf("JSONSchema()[$schema] = %v", got)
		}
	})
	t.Run("tool_input", func(t *testing.T) {
		tool, err := NewTool("t", "d", func(context.Context, v060Core6MarkerItem, types.ToolExecutionOptions) (string, error) { return "", nil })
		if err != nil {
			t.Fatal(err)
		}
		v060Core6RootOnly(t, v060Core6Decoded(t, tool.Parameters))
	})
	t.Run("tool_input_any_json_root", func(t *testing.T) {
		// A struct with its own UnmarshalJSON is any JSON value; as a tool
		// input it is described as {"type":"object"}.
		tool, err := NewTool("t", "d", func(context.Context, v060Core6MarkerAnyJSON, types.ToolExecutionOptions) (string, error) {
			return "", nil
		})
		if err != nil {
			t.Fatal(err)
		}
		m := v060Core6Decoded(t, tool.Parameters)
		if m["type"] != "object" || len(m) != 2 {
			t.Fatalf("schema = %v, want {$schema, type: object}", m)
		}
		v060Core6RootOnly(t, m)
	})
	t.Run("object_output_response_format", func(t *testing.T) {
		out := ObjectOutput[v060Core6MarkerItem](ObjectOutputOptions{Schema: SchemaFor[v060Core6MarkerItem]()})
		format, err := out.ResponseFormat(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		v060Core6RootOnly(t, v060Core6Decoded(t, format.Schema))
	})
	t.Run("array_output_element_stripped", func(t *testing.T) {
		out := ArrayOutput[v060Core6MarkerTree](ArrayOutputOptions[v060Core6MarkerTree]{ElementSchema: SchemaFor[v060Core6MarkerTree]()})
		format, err := out.ResponseFormat(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		m := v060Core6Decoded(t, format.Schema)
		v060Core6RootOnly(t, m)
		if _, ok := m["definitions"]; !ok {
			t.Fatalf("definitions not hoisted to the wrapper root: %v", m)
		}
	})
	t.Run("stream_object_array_element_stripped", func(t *testing.T) {
		format, err := buildStreamObjectResponseFormat(StreamObjectOptions{OutputMode: ObjectModeArray, Schema: SchemaFor[v060Core6MarkerItem]()})
		if err != nil {
			t.Fatal(err)
		}
		v060Core6RootOnly(t, v060Core6Decoded(t, format.Schema))
	})
	t.Run("stream_object_object_mode", func(t *testing.T) {
		format, err := buildStreamObjectResponseFormat(StreamObjectOptions{OutputMode: ObjectModeObject, Schema: SchemaFor[v060Core6MarkerItem]()})
		if err != nil {
			t.Fatal(err)
		}
		v060Core6RootOnly(t, v060Core6Decoded(t, format.Schema))
	})
	t.Run("replies_still_validate", func(t *testing.T) {
		if err := sfValid[v060Core6MarkerItem](t, `{"name":"a"}`); err != nil {
			t.Fatalf("valid reply rejected: %v", err)
		}
		if err := sfValid[v060Core6MarkerItem](t, `{"name":1}`); err == nil {
			t.Fatal("invalid reply accepted")
		}
	})
}
