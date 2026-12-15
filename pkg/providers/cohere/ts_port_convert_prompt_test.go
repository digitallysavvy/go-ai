package cohere

import (
	"encoding/base64"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/cohere/src/convert-to-cohere-chat-prompt.test.ts. The TS
// converter is called directly; Go's counterpart is the request body the
// language model builds (buildRequestBody), so messages and documents are read
// from it.

func tsCohereBody(t *testing.T, messages []types.Message) map[string]interface{} {
	t.Helper()
	model := &LanguageModel{modelID: "command-r-plus"}
	body, err := model.buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Messages: messages}})
	if err != nil {
		t.Fatalf("buildRequestBody error: %v", err)
	}
	return body
}

// TS: packages/cohere/src/convert-to-cohere-chat-prompt.test.ts :: convert to cohere chat prompt > file processing > should decode base64 document content: %s
func TestTSPortCohereDecodesBase64DocumentContent(t *testing.T) {
	for _, text := range []string{"This is file content", "Résumé: café, 日本語"} {
		t.Run(text, func(t *testing.T) {
			// TS runs the same case for the bytes and for their base64 string.
			datas := map[string]types.FileData{
				"bytes":  {Type: types.FileDataTypeData, Data: []byte(text), MediaType: "text/plain"},
				"base64": {Type: types.FileDataTypeData, DataString: base64Std([]byte(text)), MediaType: "text/plain"},
			}
			for name, data := range datas {
				t.Run(name, func(t *testing.T) {
					body := tsCohereBody(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
						types.FileContent{FileData: data, Filename: "test.txt"},
					}}})
					want := []map[string]interface{}{{"data": map[string]interface{}{"text": text, "title": "test.txt"}}}
					if got := body["documents"]; !reflect.DeepEqual(got, want) {
						t.Errorf("documents = %#v, want %#v", got, want)
					}
				})
			}
		})
	}
}

// TS: packages/cohere/src/convert-to-cohere-chat-prompt.test.ts :: convert to cohere chat prompt > tool argument and output serialization resilience > preserves malformed argument replay: %s
func TestTSPortCoherePreservesMalformedArgumentReplay(t *testing.T) {
	for _, c := range []struct{ input, args string }{
		{`{"query":`, `"{\"query\":"`},   // JSON.stringify('{"query":')
		{`unparseable`, `"unparseable"`}, // JSON.stringify('unparseable')
	} {
		t.Run(c.input, func(t *testing.T) {
			body := tsCohereBody(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "call-1", ToolName: "search", Input: c.input},
			}}})
			msgs := body["messages"].([]map[string]interface{})
			want := map[string]interface{}{
				"role": "assistant",
				"tool_calls": []map[string]interface{}{{
					"id": "call-1", "type": "function",
					"function": map[string]interface{}{"name": "search", "arguments": c.args},
				}},
			}
			if len(msgs) != 1 || !reflect.DeepEqual(msgs[0], want) {
				t.Errorf("messages = %#v\nwant [%#v] (content and tool_plan undefined = absent keys)", msgs, want)
			}
		})
	}
}

func base64Std(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
