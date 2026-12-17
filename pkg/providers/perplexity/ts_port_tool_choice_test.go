package perplexity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tsToolChoiceRun sends one request through DoGenerate or DoStream of a model
// and returns the request body and the warnings (the stream-start warnings
// for a stream).
func tsToolChoiceRun(t *testing.T, method, modelID string, opts *provider.GenerateOptions) (map[string]interface{}, []types.Warning) {
	t.Helper()
	var captured map[string]interface{}
	var handler http.HandlerFunc
	if method == "doGenerate" {
		handler = jsonResponseHandler(t, createTestResponse(nil), nil, &captured)
	} else {
		handler = streamHandler(t, createTestStreamChunks(nil), &captured)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	model := NewLanguageModel(New(Config{BaseURL: srv.URL, APIKey: "test-token"}), modelID)
	if method == "doGenerate" {
		res, err := model.DoGenerate(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		return captured, res.Warnings
	}
	stream, err := model.DoStream(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close() //nolint:errcheck
	chunks := collectChunks(t, stream)
	if len(chunks) == 0 || chunks[0].Type != provider.ChunkTypeStreamStart {
		t.Fatalf("first chunk = %#v, want stream-start", chunks)
	}
	return captured, chunks[0].Warnings
}

func TestTSPortToolChoice(t *testing.T) {
	weather := types.Tool{Name: "weather", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}
	native := []interface{}{
		map[string]interface{}{"type": "web_search"},
		map[string]interface{}{"type": "mcp", "server_label": "test", "server_url": "https://example.com/mcp", "authorization": "test-mcp-token", "headers": map[string]interface{}{"x-api-key": "test-mcp-key"}},
		map[string]interface{}{"type": "connector", "id": "test-connector", "server_label": "test"},
	}
	none := types.ToolChoice{Type: types.ToolChoiceNone}
	for _, method := range []string{"doGenerate", "doStream"} {
		for _, modelID := range []string{"low", "openai/gpt-5.1"} {
			t.Run(method+"/"+modelID, func(t *testing.T) {
				// TS: packages/perplexity/src/perplexity-language-model.test.ts :: %s tool choice > model %s > disables all tools with none and max_tool_calls %s
				t.Run("none", func(t *testing.T) {
					for _, maxToolCalls := range []interface{}{nil, 5} {
						pplx := map[string]interface{}{"tools": native}
						if maxToolCalls != nil {
							pplx["max_tool_calls"] = maxToolCalls
						}
						body, warnings := tsToolChoiceRun(t, method, modelID, &provider.GenerateOptions{
							Prompt: types.Prompt{Messages: testPrompt}, Tools: []types.Tool{weather}, ToolChoice: none,
							ProviderOptions: map[string]interface{}{"perplexity": pplx},
						})
						raw, _ := json.Marshal(body)
						if _, ok := body["tools"]; ok || body["max_tool_calls"] != float64(0) {
							t.Errorf("max_tool_calls %v: body = %s", maxToolCalls, raw)
						}
						if strings.Contains(string(raw), "test-mcp-token") || strings.Contains(string(raw), "test-mcp-key") {
							t.Errorf("native tool credentials sent: %s", raw)
						}
						if len(warnings) != 0 {
							t.Errorf("warnings = %+v", warnings)
						}
					}
				})

				// TS: packages/perplexity/src/perplexity-language-model.test.ts :: %s tool choice > model %s > disables preset tools even without explicit tools
				t.Run("preset tools", func(t *testing.T) {
					body, _ := tsToolChoiceRun(t, method, modelID, &provider.GenerateOptions{Prompt: types.Prompt{Messages: testPrompt}, ToolChoice: none})
					if _, ok := body["tools"]; ok || body["max_tool_calls"] != float64(0) {
						t.Errorf("body = %v", body)
					}
				})

				// TS: packages/perplexity/src/perplexity-language-model.test.ts :: %s tool choice > model %s > omits disabled provider-defined tools without unsupported warnings
				t.Run("provider-defined tool", func(t *testing.T) {
					body, warnings := tsToolChoiceRun(t, method, modelID, &provider.GenerateOptions{
						Prompt: types.Prompt{Messages: testPrompt}, ToolChoice: none,
						Tools: []types.Tool{{Type: types.ToolTypeProviderDefined, Name: "search", ProviderID: "perplexity.web_search"}},
					})
					if _, ok := body["tools"]; ok || body["max_tool_calls"] != float64(0) || len(warnings) != 0 {
						t.Errorf("body = %v warnings = %+v", body, warnings)
					}
				})

				// TS: packages/perplexity/src/perplexity-language-model.test.ts :: %s tool choice > model %s > keeps prior tool calls and results while disabling new tool use
				t.Run("prior tool calls", func(t *testing.T) {
					prompt := append(append([]types.Message{}, testPrompt...),
						types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{}}}},
						types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call-1", ToolName: "weather", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "Sunny"}}}},
					)
					body, _ := tsToolChoiceRun(t, method, modelID, &provider.GenerateOptions{
						Prompt: types.Prompt{Messages: prompt}, Tools: []types.Tool{weather}, ToolChoice: none,
						ProviderOptions: map[string]interface{}{"perplexity": map[string]interface{}{"tools": native, "max_tool_calls": 5}},
					})
					if _, ok := body["tools"]; ok || body["max_tool_calls"] != float64(0) {
						t.Errorf("body = %v", body)
					}
					want := []interface{}{
						map[string]interface{}{"type": "message", "role": "user", "content": "Hello"},
						map[string]interface{}{"type": "function_call", "call_id": "call-1", "name": "weather", "arguments": "{}"},
						map[string]interface{}{"type": "function_call_output", "call_id": "call-1", "name": "weather", "output": "Sunny"},
					}
					if !reflect.DeepEqual(body["input"], want) {
						t.Errorf("input = %#v", body["input"])
					}
				})

				// TS: packages/perplexity/src/perplexity-language-model.test.ts :: %s tool choice > model %s > preserves tools and limits with tool choice %s
				t.Run("auto keeps tools", func(t *testing.T) {
					for _, choice := range []types.ToolChoice{{}, {Type: types.ToolChoiceAuto}} {
						body, _ := tsToolChoiceRun(t, method, modelID, &provider.GenerateOptions{
							Prompt: types.Prompt{Messages: testPrompt}, Tools: []types.Tool{weather}, ToolChoice: choice,
							ProviderOptions: map[string]interface{}{"perplexity": map[string]interface{}{"tools": native, "max_tool_calls": 5}},
						})
						want := append(append([]interface{}{}, native...), map[string]interface{}{"type": "function", "name": "weather", "parameters": weather.Parameters})
						if !reflect.DeepEqual(body["tools"], want) || body["max_tool_calls"] != float64(5) {
							t.Errorf("choice %q: body = %v", choice.Type, body)
						}
					}
				})
			})
		}
	}
}
