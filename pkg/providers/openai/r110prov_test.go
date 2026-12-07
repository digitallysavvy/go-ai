package openai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TestR110provRealtimeNilToolParametersIsEmptyObject: a realtime tool with nil
// Parameters sends the empty object schema, never null.
func TestR110provRealtimeNilToolParametersIsEmptyObject(t *testing.T) {
	out := realtimeTools([]provider.RealtimeToolDefinition{{Name: "t"}})
	if len(out) != 1 || !reflect.DeepEqual(out[0]["parameters"], map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}) {
		t.Errorf("%#v", out)
	}
}
