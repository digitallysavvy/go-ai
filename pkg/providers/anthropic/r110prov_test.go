package anthropic

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TestR110provNilToolParametersIsEmptyObject: a tool with nil (or typed nil)
// Parameters sends the empty object schema as input_schema, never null; a
// populated schema is unchanged.
func TestR110provNilToolParametersIsEmptyObject(t *testing.T) {
	real := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}
	for name, p := range map[string]interface{}{"nil": nil, "typedNilMap": map[string]interface{}(nil), "typedNilSimple": (*schema.SimpleJSONSchema)(nil)} {
		got := prepareTools(prepareToolsOptions{tools: []types.Tool{{Name: "t", Parameters: p}, {Name: "r", Parameters: real}}})
		if len(got.tools) != 2 {
			t.Fatalf("%s: %d tools", name, len(got.tools))
		}
		if !reflect.DeepEqual(got.tools[0]["input_schema"], map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}) {
			t.Errorf("%s: input_schema = %#v", name, got.tools[0]["input_schema"])
		}
		if reflect.DeepEqual(got.tools[1]["input_schema"], nil) || got.tools[1]["name"] != "r" {
			t.Errorf("%s: populated tool changed: %#v", name, got.tools[1])
		}
	}
}
