package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS google-vertex-anthropic-structured-output.test.ts (vertex-opt-in, and the
// Node/Edge "uses native output by default" cases): with
// supportsNativeStructuredOutput the request carries output_config.format and
// no json tool, no tool_choice, no beta header and no jsonTool warning, for
// claude-opus-5 / claude-opus-5-5 as well, generate and stream.
func TestR101catbVertexNativeOutputOptInRequestBody(t *testing.T) {
	schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}, "required": []interface{}{"a"}, "additionalProperties": false}
	for _, model := range []string{"claude-opus-5", "claude-opus-5-5", "claude-sonnet-4-6"} {
		for _, stream := range []bool{false, true} {
			var body map[string]interface{}
			var beta string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(raw, &body)
				beta = r.Header.Get("anthropic-beta")
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"x\",\"content\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"x","content":[{"type":"text","text":"{\"a\":\"b\"}"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
			}))
			p := New(Options{BaseURL: srv.URL, SupportsNativeStructuredOutput: true, AuthToken: func(context.Context) (string, error) { return "tok", nil }})
			m, _ := p.LanguageModel(model)
			opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: schema}}
			var warnings []types.Warning
			if stream {
				s, err := m.DoStream(context.Background(), opts)
				if err != nil {
					t.Fatal(err)
				}
				for {
					if _, err := s.Next(); err != nil {
						break
					}
				}
				_ = s.Close()
			} else {
				res, err := m.DoGenerate(context.Background(), opts)
				if err != nil {
					t.Fatal(err)
				}
				warnings = res.Warnings
			}
			srv.Close()
			oc, _ := body["output_config"].(map[string]interface{})
			format, _ := oc["format"].(map[string]interface{})
			if format["type"] != "json_schema" || body["tools"] != nil || body["tool_choice"] != nil || beta != "" {
				t.Errorf("%s stream=%v: body %v beta %q", model, stream, body, beta)
			}
			for _, w := range warnings {
				t.Errorf("%s: warning %+v", model, w)
			}
		}
	}
}
