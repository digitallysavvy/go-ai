package huggingface

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TestR110provNilToolParametersIsEmptyObject: nil Parameters sends the empty object schema, never null.
func TestR110provNilToolParametersIsEmptyObject(t *testing.T) {
	for name, p := range map[string]interface{}{"nil": nil, "typedNilMap": map[string]interface{}(nil), "typedNilSimple": (*schema.SimpleJSONSchema)(nil)} {
		out, _, _, _ := prepareResponsesTools([]types.Tool{{Name: "t", Parameters: p}}, types.ToolChoice{})
		if len(out) != 1 || !reflect.DeepEqual(out[0].Parameters, map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}) {
			t.Errorf("%s: %+v", name, out)
		}
	}
	real := map[string]interface{}{"type": "object"}
	if out, _, _, _ := prepareResponsesTools([]types.Tool{{Name: "t", Parameters: real}}, types.ToolChoice{}); !reflect.DeepEqual(out[0].Parameters, real) {
		t.Errorf("populated schema changed: %+v", out)
	}
}
