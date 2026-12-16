package groq

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/groq/src/convert-to-groq-chat-messages.test.ts :: top-level-only media type resolution > tool argument and output serialization resilience > preserves malformed argument replay: %s
func TestTSPortGroqPreservesMalformedArgumentReplay(t *testing.T) {
	// Go idiom: the converter is read through the request body the language
	// model builds.
	for _, c := range []struct{ input, args string }{
		{`{"query":`, `"{\"query\":"`},   // JSON.stringify('{"query":')
		{`unparseable`, `"unparseable"`}, // JSON.stringify('unparseable')
	} {
		t.Run(c.input, func(t *testing.T) {
			model := &LanguageModel{modelID: "llama-3.3-70b-versatile"}
			body := model.buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{
				Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call-1", ToolName: "search", Input: c.input}},
			}}}}, false)
			msgs, ok := body["messages"].([]map[string]interface{})
			if !ok || len(msgs) != 1 {
				t.Fatalf("messages = %#v", body["messages"])
			}
			want := map[string]interface{}{
				"role": "assistant", "content": "",
				"tool_calls": []map[string]interface{}{{
					"id": "call-1", "type": "function",
					"function": map[string]interface{}{"name": "search", "arguments": c.args},
				}},
			}
			if !reflect.DeepEqual(msgs[0], want) {
				t.Errorf("message = %#v\nwant %#v", msgs[0], want)
			}
		})
	}
}
