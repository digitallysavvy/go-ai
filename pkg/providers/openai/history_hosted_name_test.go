package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
)

// A history call and result of a FUNCTION or MCP tool named like a hosted tool
// goes back as function_call / function_call_output with its arguments. Only the
// typed (Type "provider") tools of the request map a name to a hosted item
// (TS convert-to-openai-responses-input.ts: toolNameMapping.toProviderToolName
// and `part.toolName === toolSearchToolName`), never the literal name or its
// "openai." prefix.
func TestHistoryOfFunctionToolNamedLikeHostedStaysFunctionCall(t *testing.T) {
	var last []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"r","object":"response","created_at":1,"status":"completed","model":"gpt-5","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).ResponsesModel("gpt-5")
	if err != nil {
		t.Fatal(err)
	}
	typedShell := responses.NewLocalShellTool()
	typedShell.Name = "myShell"
	for _, tc := range []struct {
		name  string
		extra []types.Tool
		args  map[string]interface{}
	}{
		{"openai.tool_search", nil, map[string]interface{}{"paths": []interface{}{"x"}}},
		{"openai.programmatic_tool_calling", nil, map[string]interface{}{"code": "print(1)", "fingerprint": "f"}},
		{"openai.programmatic_tool_calling", nil, map[string]interface{}{"x": "a"}},
		{"openai.local_shell", []types.Tool{typedShell}, map[string]interface{}{"action": map[string]interface{}{"type": "exec", "command": []interface{}{"ls"}}}},
		{"openai.shell", nil, map[string]interface{}{"x": "a"}},
		{"openai.apply_patch", nil, map[string]interface{}{"x": "a"}},
		{"openai.computer", nil, map[string]interface{}{"x": "a"}},
	} {
		for _, typ := range []string{"", types.ToolTypeFunction, types.ToolTypeDynamic} {
			tool := types.Tool{Type: typ, Name: tc.name, Description: "d", Parameters: map[string]interface{}{"type": "object"}}
			msgs := []types.Message{
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
				{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_1", ToolName: tc.name, Arguments: tc.args}}},
				{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call_1", ToolName: tc.name, Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "ok"}}}},
			}
			last = nil
			if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: msgs}, Tools: append([]types.Tool{tool}, tc.extra...)}); err != nil {
				t.Fatalf("%s/%q: %v", tc.name, typ, err)
			}
			var body struct {
				Input []map[string]interface{} `json:"input"`
			}
			if err := json.Unmarshal(last, &body); err != nil {
				t.Fatalf("%s/%q: %v", tc.name, typ, err)
			}
			var sawCall, sawOutput bool
			for _, item := range body.Input {
				switch item["type"] {
				case "function_call":
					sawCall = item["name"] == tc.name && item["arguments"] != nil && item["arguments"] != ""
				case "function_call_output":
					sawOutput = item["call_id"] == "call_1"
				case "message", nil:
				default:
					t.Errorf("%s/%q: hosted history item %v", tc.name, typ, item["type"])
				}
			}
			if !sawCall || !sawOutput {
				t.Errorf("%s/%q: want function_call with arguments and function_call_output, got %s", tc.name, typ, last)
			}
		}
	}
}
