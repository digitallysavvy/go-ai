//go:build tsportred

package workflow

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Red: Go differs from TS (findings in the v060-workflow-2 report).

// TS: packages/workflow/src/serializable-schema.test.ts :: resolveSerializableTools > round-trips current function and dynamic tool fields
//
// Red: ResolveSerializableTools drops a dynamic tool's title and metadata
// (serializable_schema.go:488-492, a rule from an older TS pin); the pinned TS
// resolves dynamicTool({title, metadata, ...}). Fix: delete the
// `resolved.Title = ""` and `resolved.Metadata = nil` lines (Strict stays
// cleared: dynamicTool takes no strict) and update
// TestR74Carry_ResolveDynamicToolDropsTitleMetadataStrict.
func TestTSPortWf2ResolveRoundTripsFunctionAndDynamicFields(t *testing.T) {
	strict := true
	got := wf2Resolve(t, wf2Serialize(t,
		types.Tool{Name: "search", Title: "Search title", Metadata: map[string]interface{}{"source": "docs"}, Description: "Search documentation", Strict: &strict, Parameters: wf2QuerySchema()},
		types.Tool{Name: "dynamicSearch", Type: "dynamic", Title: "Dynamic search title", Metadata: map[string]interface{}{"source": "mcp"}, Parameters: wf2QuerySchema()},
	))
	s := got["search"]
	if s.Title != "Search title" || !reflect.DeepEqual(s.Metadata, map[string]interface{}{"source": "docs"}) || s.Strict == nil || !*s.Strict {
		t.Fatalf("search = title %q metadata %v strict %v, want the original fields", s.Title, s.Metadata, s.Strict)
	}
	d := got["dynamicSearch"]
	if d.Type != "dynamic" || d.Title != "Dynamic search title" || !reflect.DeepEqual(d.Metadata, map[string]interface{}{"source": "mcp"}) {
		t.Errorf("dynamicSearch = type %q title %q metadata %v, want dynamic with its title and metadata", d.Type, d.Title, d.Metadata)
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: serializeToolSet input schema reuse > serializes tools without an input schema
//
// TS also expects additionalProperties: false in the default schema; Go's
// definition for a tool without a schema has no input schema at all (nil),
// and ValidateInput of its resolved tool accepts any JSON value.
//
// Red: a tool without an input schema serializes to an empty schema
// (serializable_schema.go serializeToolParameters returns nil); TS serializes
// asSchema(undefined), {type: object, properties: {}, additionalProperties:
// false}. Fix: return that schema for a missing input schema.
func TestTSPortWf2SerializeToolWithoutInputSchema(t *testing.T) {
	tools := []types.Tool{{Name: "noInput", Description: "No input"}}
	first, err := SerializeToolSet(tools)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SerializeToolSet(tools)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated serialization differs: %+v vs %+v", first, second)
	}
	wantSchema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}, "additionalProperties": false}
	if !reflect.DeepEqual(first["noInput"].InputSchema, wantSchema) {
		t.Fatalf("inputSchema = %v, want %v", first["noInput"].InputSchema, wantSchema)
	}
}
