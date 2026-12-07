package mistral

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// A realtime tool without parameters sends the empty object schema, never
// JSON null (TS requires parameters on a realtime tool); a populated schema is
// unchanged.
func TestR111provRealtimeNilToolParametersIsEmptyObject(t *testing.T) {
	build := func(params map[string]interface{}) map[string]interface{} {
		got, err := BuildRealtimeSessionConfig(provider.RealtimeSessionConfig{
			Tools: []provider.RealtimeToolDefinition{{Type: "function", Name: "ping", Parameters: params}},
		}, "m", false)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	fn := func(cfg map[string]interface{}) map[string]interface{} {
		b, _ := json.Marshal(cfg)
		var back struct {
			Tools []struct {
				Function map[string]interface{} `json:"function"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(b, &back); err != nil || len(back.Tools) != 1 {
			t.Fatalf("tools: %s %v", b, err)
		}
		return back.Tools[0].Function
	}
	nilForm := fn(build(nil))
	p, ok := nilForm["parameters"].(map[string]interface{})
	if !ok || p["type"] != "object" {
		t.Fatalf("nil parameters sent %v, want the empty object schema", nilForm["parameters"])
	}
	pop := fn(build(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}))
	if props, _ := pop["parameters"].(map[string]interface{})["properties"].(map[string]interface{}); props["a"] == nil {
		t.Fatalf("populated schema changed: %v", pop["parameters"])
	}
}
