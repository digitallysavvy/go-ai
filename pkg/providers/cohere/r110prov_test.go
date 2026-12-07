package cohere

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TestR110provNilToolParametersIsEmptyObject: nil Parameters sends the empty object schema, never null.
func TestR110provNilToolParametersIsEmptyObject(t *testing.T) {
	for name, p := range map[string]interface{}{"nil": nil, "typedNilMap": map[string]interface{}(nil), "typedNilSimple": (*schema.SimpleJSONSchema)(nil)} {
		out, _, _ := prepareCohereTools([]types.Tool{{Name: "t", Parameters: p}}, types.ToolChoice{}, false)
		fn, _ := out[0]["function"].(map[string]interface{})
		if !reflect.DeepEqual(fn["parameters"], map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}) {
			t.Errorf("%s: parameters = %#v", name, fn["parameters"])
		}
	}
	real := map[string]interface{}{"type": "object"}
	out, _, _ := prepareCohereTools([]types.Tool{{Name: "t", Parameters: real}}, types.ToolChoice{}, false)
	if fn, _ := out[0]["function"].(map[string]interface{}); !reflect.DeepEqual(fn["parameters"], real) {
		t.Errorf("populated schema changed: %#v", fn["parameters"])
	}
}
