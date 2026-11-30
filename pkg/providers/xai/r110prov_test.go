package xai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TestR110provNilToolParametersIsEmptyObject: nil Parameters sends the empty object schema, never null.
func TestR110provNilToolParametersIsEmptyObject(t *testing.T) {
	for name, p := range map[string]interface{}{"nil": nil, "typedNilMap": map[string]interface{}(nil), "typedNilSimple": (*schema.SimpleJSONSchema)(nil)} {
		m, _ := convertXAIResponsesTool(types.Tool{Name: "t", Parameters: p}).(map[string]interface{})
		if !reflect.DeepEqual(m["parameters"], map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}) {
			t.Errorf("%s: %#v", name, m)
		}
	}
	real := map[string]interface{}{"type": "object"}
	if m, _ := convertXAIResponsesTool(types.Tool{Name: "t", Parameters: real}).(map[string]interface{}); !reflect.DeepEqual(m["parameters"], real) {
		t.Errorf("populated schema changed: %#v", m)
	}
}

// TestR110provRealtimeNilToolParametersIsEmptyObject: a realtime tool with nil
// Parameters sends the empty object schema, never null.
func TestR110provRealtimeNilToolParametersIsEmptyObject(t *testing.T) {
	out := xaiRealtimeTools([]provider.RealtimeToolDefinition{{Name: "t"}})
	if len(out) != 1 || !reflect.DeepEqual(out[0]["parameters"], map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}) {
		t.Errorf("%#v", out)
	}
}
