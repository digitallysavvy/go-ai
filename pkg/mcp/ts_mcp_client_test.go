package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// tsAssertJSON fails unless got marshals to the same JSON value as want.
func tsAssertJSON(t *testing.T, got interface{}, want string) {
	t.Helper()
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var g, w interface{}
	if err := json.Unmarshal(gb, &g); err != nil {
		t.Fatalf("unmarshal got %s: %v", gb, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad want %s: %v", want, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("got  %s\nwant %s", gb, want)
	}
}

// tsTools connects over tr and returns the dynamic tool set by name.
func tsTools(t *testing.T, tr *tsMockTransport, cfg MCPClientConfig) (*MCPClient, map[string]types.Tool) {
	t.Helper()
	client := tsConnect(t, tr, cfg)
	tools, err := NewMCPToolConverter(client).ConvertToGoAITools(t.Context())
	if err != nil {
		t.Fatalf("ConvertToGoAITools: %v", err)
	}
	byName := map[string]types.Tool{}
	for _, tool := range tools {
		byName[tool.Name] = tool
	}
	return client, byName
}

func tsExec(t *testing.T, tool types.Tool, input map[string]interface{}) interface{} {
	t.Helper()
	res, err := tool.Execute(t.Context(), input, types.ToolExecutionOptions{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	return res
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should return AI SDK compatible tool set
func TestTSMCPClientReturnsAISDKCompatibleToolSet(t *testing.T) {
	_, tools := tsTools(t, newTSMockTransport(), MCPClientConfig{})
	tool, ok := tools["mock-tool"]
	if !ok {
		t.Fatalf("tools = %v, want mock-tool", tools)
	}
	params, _ := tool.Parameters.(map[string]interface{})
	if params["type"] != "object" {
		t.Fatalf("Parameters = %#v", tool.Parameters)
	}
	tsAssertJSON(t, params["properties"], `{"foo":{"type":"string"}}`)
	if tool.Type != types.ToolTypeDynamic {
		t.Fatalf("Type = %q, want dynamic", tool.Type)
	}
	tsAssertJSON(t, tsExec(t, tool, map[string]interface{}{"foo": "bar"}),
		`{"content":[{"type":"text","text":"Mock tool call result"}],"isError":false}`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should normalize structured tool results that omit content
func TestTSMCPClientNormalizesStructuredResultsThatOmitContent(t *testing.T) {
	structured := map[string]interface{}{
		"products": []interface{}{map[string]interface{}{"id": "gid://shopify/Product/1", "title": "Trail Shoes"}},
	}
	tr := newTSMockTransport()
	tr.toolCallResults["mock-tool"] = map[string]interface{}{"structuredContent": structured}
	client := tsConnect(t, tr, MCPClientConfig{})

	res, err := client.CallTool(t.Context(), "mock-tool", map[string]interface{}{"foo": "bar"})
	if err != nil {
		t.Fatal(err)
	}
	text, _ := json.Marshal(structured)
	tsAssertJSON(t, res, fmt.Sprintf(`{"content":[{"type":"text","text":%q}],"structuredContent":%s,"isError":false}`, text, text))
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should support deprecated client name for MCP tool metadata
func TestTSMCPClientDeprecatedNameInToolMetadata(t *testing.T) {
	_, tools := tsTools(t, newTSMockTransport(), MCPClientConfig{Name: "DeprecatedMCPServer"})
	tsAssertJSON(t, tools["mock-tool"].Metadata, `{"clientName":"DeprecatedMCPServer","toolName":"mock-tool"}`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should create tools from cached definitions via toolsFromDefinitions()
func TestTSMCPClientToolsFromDefinitions(t *testing.T) {
	structured := map[string]interface{}{"value": float64(42)}
	tr := newTSMockTransport()
	tr.toolCallResults["mock-tool"] = map[string]interface{}{"structuredContent": structured}
	client := tsConnect(t, tr, MCPClientConfig{})

	defs, err := client.GetSerializableTools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewMCPToolConverter(client).ToolsFromDefinitions(defs.Tools, nil)
	if err != nil {
		t.Fatal(err)
	}
	var tool *types.Tool
	for i := range tools {
		if tools[i].Name == "mock-tool" {
			tool = &tools[i]
		}
	}
	if tool == nil || tool.Parameters == nil || tool.Execute == nil {
		t.Fatalf("tools = %#v", tools)
	}
	tsAssertJSON(t, tsExec(t, *tool, map[string]interface{}{"foo": "bar"}),
		`{"content":[{"type":"text","text":"{\"value\":42}"}],"structuredContent":{"value":42},"isError":false}`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > preserves prototype-named tools with %s schemas
func TestTSMCPClientPreservesPrototypeNamedTools(t *testing.T) {
	names := []string{"__proto__", "constructor", "toString"}
	for _, mode := range []string{"automatic", "explicit"} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > preserves prototype-named tools with %s schemas
		t.Run(mode, func(t *testing.T) {
			tr := newTSMockTransport()
			tr.tools = nil
			for _, n := range names {
				tr.tools = append(tr.tools, MCPTool{Name: n, InputSchema: map[string]interface{}{"type": "object"}})
				tr.toolCallResults[n] = map[string]interface{}{
					"content": []interface{}{map[string]interface{}{"type": "text", "text": n}},
				}
			}
			client := tsConnect(t, tr, MCPClientConfig{})
			var tools []types.Tool
			var err error
			if mode == "automatic" {
				tools, err = NewMCPToolConverter(client).ConvertToGoAITools(t.Context())
			} else {
				schemas := map[string]MCPToolSchema{}
				for _, n := range names {
					schemas[n] = MCPToolSchema{InputSchema: map[string]interface{}{"type": "object"}}
				}
				tools, err = NewMCPToolConverter(client).ConvertToGoAIToolsWithSchemas(t.Context(), schemas)
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(tools) != len(names) {
				t.Fatalf("got %d tools, want %d", len(tools), len(names))
			}
			for i, n := range names {
				if tools[i].Name != n {
					t.Fatalf("tool %d = %q, want %q", i, tools[i].Name, n)
				}
				res := tsExec(t, tools[i], map[string]interface{}{}).(*CallToolResult)
				if len(res.Content) != 1 || res.Content[0].Text != n {
					t.Fatalf("%s result = %#v", n, res)
				}
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should allow caching workflow with listTools() and toolsFromDefinitions()
func TestTSMCPClientCachingWorkflow(t *testing.T) {
	client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
	defs, err := client.GetSerializableTools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cached, err := json.Marshal(defs)
	if err != nil {
		t.Fatal(err)
	}
	var restored ListToolsResult
	if err := json.Unmarshal(cached, &restored); err != nil {
		t.Fatal(err)
	}
	tools, err := NewMCPToolConverter(client).ToolsFromDefinitions(restored.Tools, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range tools {
		if tool.Name == "mock-tool" && tool.Execute != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("restored tools = %#v, want mock-tool with Execute", tools)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should convert MCP image content to AI SDK format via toModelOutput
func TestTSMCPClientToModelOutputFromServerResults(t *testing.T) {
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg=="
	img := func(data string) map[string]interface{} {
		return map[string]interface{}{"type": "image", "data": data, "mimeType": "image/png"}
	}
	txt := func(s string) map[string]interface{} { return map[string]interface{}{"type": "text", "text": s} }
	cases := []struct {
		title, tool string
		result      map[string]interface{}
		wantExec    string
		wantType    types.ToolResultOutputType
		wantBlocks  []types.ToolResultContentBlock
		wantJSON    string
	}{
		{
			title: "should convert MCP image content to AI SDK format via toModelOutput", tool: "get-image",
			result:   map[string]interface{}{"content": []interface{}{img(png)}, "isError": false},
			wantExec: `{"content":[{"type":"image","data":"` + png + `","mimeType":"image/png"}],"isError":false}`,
			wantType: types.ToolResultOutputContent,
			wantBlocks: []types.ToolResultContentBlock{
				types.FileContentBlock{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeData, MediaType: "image/png", DataString: png}},
			},
		},
		{
			title: "should convert MCP text content to AI SDK format via toModelOutput", tool: "get-text",
			result:     map[string]interface{}{"content": []interface{}{txt("Hello world")}, "isError": false},
			wantExec:   `{"content":[{"type":"text","text":"Hello world"}],"isError":false}`,
			wantType:   types.ToolResultOutputContent,
			wantBlocks: []types.ToolResultContentBlock{types.TextContentBlock{Text: "Hello world"}},
		},
		{
			title: "should convert mixed MCP content to AI SDK format via toModelOutput", tool: "get-mixed",
			result:   map[string]interface{}{"content": []interface{}{txt("Here is an image:"), img("aGVsbG8=")}, "isError": false},
			wantExec: `{"content":[{"type":"text","text":"Here is an image:"},{"type":"image","data":"aGVsbG8=","mimeType":"image/png"}],"isError":false}`,
			wantType: types.ToolResultOutputContent,
			wantBlocks: []types.ToolResultContentBlock{
				types.TextContentBlock{Text: "Here is an image:"},
				types.FileContentBlock{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeData, MediaType: "image/png", DataString: "aGVsbG8="}},
			},
		},
		{
			title: "should fallback to JSON for unknown content types via toModelOutput", tool: "get-unknown",
			result:     map[string]interface{}{"content": []interface{}{map[string]interface{}{"type": "custom", "data": map[string]interface{}{"foo": "bar"}}}, "isError": false},
			wantExec:   `{"content":[{"type":"custom","data":{"foo":"bar"}}],"isError":false}`,
			wantType:   types.ToolResultOutputContent,
			wantBlocks: []types.ToolResultContentBlock{types.TextContentBlock{Text: `{"type":"custom","data":{"foo":"bar"}}`}},
		},
		{
			title: "should fallback to JSON when result has no content array via toModelOutput", tool: "get-raw",
			result:   map[string]interface{}{"toolResult": map[string]interface{}{"value": float64(42)}, "isError": false},
			wantExec: `{"isError":false,"toolResult":{"value":42}}`,
			wantType: types.ToolResultOutputJSON,
			wantJSON: `{"isError":false,"toolResult":{"value":42}}`,
		},
	}
	for _, tc := range cases {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should convert MCP text content to AI SDK format via toModelOutput
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should convert mixed MCP content to AI SDK format via toModelOutput
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should fallback to JSON for unknown content types via toModelOutput
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should fallback to JSON when result has no content array via toModelOutput
		t.Run(tc.title, func(t *testing.T) {
			tr := newTSMockTransport()
			tr.tools = []MCPTool{{Name: tc.tool, InputSchema: map[string]interface{}{"type": "object"}}}
			tr.toolCallResults[tc.tool] = tc.result
			_, tools := tsTools(t, tr, MCPClientConfig{})
			tool := tools[tc.tool]
			out := tsExec(t, tool, map[string]interface{}{})
			tsAssertJSON(t, out, tc.wantExec)
			if tool.ToModelOutput == nil {
				t.Fatal("ToModelOutput is nil")
			}
			mo, err := tool.ToModelOutput(t.Context(), types.ToModelOutputOptions{ToolCallID: "1", Input: map[string]interface{}{}, Output: out})
			if err != nil {
				t.Fatal(err)
			}
			if mo.Type != tc.wantType {
				t.Fatalf("type = %q, want %q (%#v)", mo.Type, tc.wantType, mo)
			}
			if tc.wantType == types.ToolResultOutputJSON {
				tsAssertJSON(t, mo.Value, tc.wantJSON)
				return
			}
			if !reflect.DeepEqual(mo.Content, tc.wantBlocks) {
				t.Fatalf("content = %#v\nwant      %#v", mo.Content, tc.wantBlocks)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should convert non-object output $output via toModelOutput
func TestTSMCPClientToModelOutputNonObject(t *testing.T) {
	_, tools := tsTools(t, newTSMockTransport(), MCPClientConfig{})
	tool := tools["mock-tool"]
	mo, err := tool.ToModelOutput(t.Context(), types.ToModelOutputOptions{ToolCallID: "1", Input: map[string]interface{}{}, Output: nil})
	if err != nil || mo.Type != types.ToolResultOutputJSON || mo.Value != nil {
		t.Fatalf("undefined/nil output -> %#v, %v; want json null", mo, err)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should convert a string returned by a wrapped MCP execute function
func TestTSMCPClientToModelOutputWrappedStringExecute(t *testing.T) {
	_, tools := tsTools(t, newTSMockTransport(), MCPClientConfig{})
	tool := tools["mock-tool"]
	raw, err := json.Marshal(tsExec(t, tool, map[string]interface{}{}))
	if err != nil {
		t.Fatal(err)
	}
	output := string(raw)
	if output != `{"content":[{"type":"text","text":"Mock tool call result"}],"isError":false}` {
		t.Fatalf("wrapped output = %s", output)
	}
	mo, err := tool.ToModelOutput(t.Context(), types.ToModelOutputOptions{ToolCallID: "1", Input: map[string]interface{}{}, Output: output})
	if err != nil || mo.Type != types.ToolResultOutputText || mo.Value != output {
		t.Fatalf("mo = %#v, %v; want text of the wrapped string", mo, err)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should expose _meta field from MCP tool definition
func TestTSMCPClientExposesToolMeta(t *testing.T) {
	tr := newTSMockTransport()
	tr.tools = []MCPTool{{
		Name: "tool-with-meta", Description: "A tool with metadata",
		InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"input": map[string]interface{}{"type": "string"}}},
		Meta:        map[string]interface{}{"openai/outputTemplate": "{{result}}"},
	}}
	_, tools := tsTools(t, tr, MCPClientConfig{})
	if got := tools["tool-with-meta"].Meta["openai/outputTemplate"]; got != "{{result}}" {
		t.Fatalf("Meta = %#v", tools["tool-with-meta"].Meta)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should list resources from the server
func TestTSMCPClientListResources(t *testing.T) {
	client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
	res, err := client.ListResourcesWithCursor(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, res.Resources, `[{"description":"Mock resource","mimeType":"text/plain","name":"resource.txt","uri":"file:///mock/resource.txt"}]`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should read resource contents
func TestTSMCPClientReadResource(t *testing.T) {
	client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
	res, err := client.ReadResource(t.Context(), "file:///mock/resource.txt")
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, res.Contents, `[{"mimeType":"text/plain","text":"Mock resource content","uri":"file:///mock/resource.txt"}]`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should list resource templates
func TestTSMCPClientListResourceTemplates(t *testing.T) {
	client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
	res, err := client.ListResourceTemplates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, res.ResourceTemplates, `[{"description":"Mock template","name":"mock-template","uriTemplate":"file:///{path}"}]`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should request completions from the server
func TestTSMCPClientRequestsCompletions(t *testing.T) {
	tr := newTSMockTransport()
	tr.completionResult = map[string]interface{}{"completion": map[string]interface{}{
		"values": []interface{}{"auth", "auth-staging"}, "total": 2, "hasMore": false,
	}}
	client := tsConnect(t, tr, MCPClientConfig{})
	res, err := client.Complete(t.Context(), CompleteRequestParams{
		ResourceRef: &ResourceReference{Type: "ref/resource", URI: "kubernetes://namespaced/{plural}/{namespace}"},
		Argument:    CompletionArgument{Name: "namespace", Value: "auth"},
		Context:     &CompletionContext{Arguments: map[string]string{"plural": "deployments"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, res, `{"completion":{"hasMore":false,"total":2,"values":["auth","auth-staging"]}}`)
	reqs := tr.requests("completion/complete")
	if len(reqs) != 1 {
		t.Fatalf("completion requests = %d", len(reqs))
	}
	tsAssertJSON(t, json.RawMessage(reqs[0].Params), `{"ref":{"type":"ref/resource","uri":"kubernetes://namespaced/{plural}/{namespace}"},"argument":{"name":"namespace","value":"auth"},"context":{"arguments":{"plural":"deployments"}}}`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should throw if the server does not support completions
func TestTSMCPClientCompletionsUnsupported(t *testing.T) {
	tr := newTSMockTransport()
	client := tsConnect(t, tr, MCPClientConfig{})
	_, err := client.Complete(t.Context(), CompleteRequestParams{
		PromptRef: &PromptReference{Type: "ref/prompt", Name: "code_review"},
		Argument:  CompletionArgument{Name: "language", Value: "py"},
	})
	var mcpErr *MCPClientError
	if !errors.As(err, &mcpErr) {
		t.Fatalf("err = %v, want *MCPClientError", err)
	}
	if n := len(tr.requests("completion/complete")); n != 0 {
		t.Fatalf("completion/complete was sent %d times", n)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should list prompts from the server with %s
func TestTSMCPClientListPrompts(t *testing.T) {
	// The experimental_listPrompts alias does not exist in Go.
	// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should list prompts from the server with listPrompts
	t.Run("should list prompts from the server with listPrompts", func(t *testing.T) {
		tsListPrompts(t)
	})
}

func tsListPrompts(t *testing.T) {
	client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
	prompts, err := client.ListPromptsWithCursor(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, prompts.Prompts, `[{"arguments":[{"description":"The code to review","name":"code","required":true}],"description":"Asks the LLM to analyze code quality and suggest improvements","name":"code_review","title":"Request Code Review"}]`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should get a prompt by name with %s
func TestTSMCPClientGetPrompt(t *testing.T) {
	// The experimental_getPrompt alias does not exist in Go.
	// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should get a prompt by name with getPrompt
	t.Run("should get a prompt by name with getPrompt", func(t *testing.T) {
		tsGetPrompt(t)
	})
}

func tsGetPrompt(t *testing.T) {
	client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
	prompt, err := client.GetPrompt(t.Context(), "code_review", map[string]interface{}{"code": "print(42)"})
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, prompt, `{"description":"Code review prompt","messages":[{"content":{"text":"Please review this code:\nfunction add(a, b) { return a + b; }","type":"text"},"role":"user"}]}`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should throw if the server does not support prompts
func TestTSMCPClientPromptsUnsupported(t *testing.T) {
	tr := newTSMockTransport()
	tr.resources = nil
	tr.prompts = nil
	client := tsConnect(t, tr, MCPClientConfig{})
	var mcpErr *MCPClientError
	if _, err := client.ListPrompts(t.Context()); !errors.As(err, &mcpErr) {
		t.Fatalf("ListPrompts err = %v, want *MCPClientError", err)
	}
	if _, err := client.GetPrompt(t.Context(), "code_review", nil); !errors.As(err, &mcpErr) {
		t.Fatalf("GetPrompt err = %v, want *MCPClientError", err)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should return typed AI SDK compatible tool set when schemas are provided
func TestTSMCPClientTypedToolSetWithSchemas(t *testing.T) {
	tr := newTSMockTransport()
	tr.tools = []MCPTool{{
		Name: "mock-tool-only-input-schema", Description: "A mock tool for testing custom transports",
		InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"foo": map[string]interface{}{"type": "string"}}},
	}}
	client := tsConnect(t, tr, MCPClientConfig{})
	schemas := map[string]MCPToolSchema{"mock-tool-only-input-schema": {InputSchema: map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"foo": map[string]interface{}{"type": "string"}}, "required": []interface{}{"foo"},
	}}}
	tools, err := NewMCPToolConverter(client).ConvertToGoAIToolsWithSchemas(t.Context(), schemas)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "mock-tool-only-input-schema" || tools[0].Type != types.ToolTypeFunction {
		t.Fatalf("tools = %#v", tools)
	}
	if _, ok := tsExec(t, tools[0], map[string]interface{}{"foo": "bar"}).(*CallToolResult); !ok {
		t.Fatal("typed tool did not return *CallToolResult")
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should not return user-defined tool if it is nonexistent
func TestTSMCPClientNonexistentUserDefinedToolNotReturned(t *testing.T) {
	client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
	tools, err := NewMCPToolConverter(client).ConvertToGoAIToolsWithSchemas(t.Context(), map[string]MCPToolSchema{
		"nonexistent-tool": {InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"bar": map[string]interface{}{"type": "string"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Name == "nonexistent-tool" {
			t.Fatalf("nonexistent tool returned: %#v", tool)
		}
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should not return server tools named after Object.prototype properties unless explicitly allowed
func TestTSMCPClientPrototypeNamedServerToolsNeedExplicitSchema(t *testing.T) {
	tr := newTSMockTransport()
	tr.tools = []MCPTool{
		{Name: "allowed-tool", Description: "An explicitly allowed tool", InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"foo": map[string]interface{}{"type": "string"}}}},
		{Name: "constructor", InputSchema: map[string]interface{}{"type": "object"}},
		{Name: "toString", InputSchema: map[string]interface{}{"type": "object"}},
		{Name: "__proto__", InputSchema: map[string]interface{}{"type": "object"}},
	}
	client := tsConnect(t, tr, MCPClientConfig{})
	tools, err := NewMCPToolConverter(client).ConvertToGoAIToolsWithSchemas(t.Context(), map[string]MCPToolSchema{
		"allowed-tool": {InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"foo": map[string]interface{}{"type": "string"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	if !reflect.DeepEqual(names, []string{"allowed-tool"}) {
		t.Fatalf("names = %v, want only allowed-tool", names)
	}
}

// tsFailFirstCall scripts the TS FailsFirstToolCallTransport: the first
// tools/call fails in the given way, later calls succeed.
func tsFailFirstCall(kind string, attempts *int) func(*MCPMessage, *tsMockTransport) (bool, error) {
	return func(msg *MCPMessage, m *tsMockTransport) (bool, error) {
		if msg.Method != "tools/call" {
			return false, nil
		}
		*attempts++
		text := func(s string) []interface{} {
			return []interface{}{map[string]interface{}{"type": "text", "text": s}}
		}
		if *attempts == 1 {
			switch kind {
			case "transient-http":
				return true, &MCPClientError{Message: "temporary overload", StatusCode: 503}
			case "unlisted-http":
				return true, &MCPClientError{Message: "not retryable by default", StatusCode: 418}
			case "network":
				return true, fmt.Errorf("connection reset: %w", syscall.ECONNRESET)
			case "auth":
				return true, &MCPClientError{Message: "Unauthorized", StatusCode: 401}
			case "invalid-params":
				m.replyError(msg.ID, -32602, "Invalid params", nil)
				return true, nil
			case "tool-result-error":
				m.reply(msg.ID, map[string]interface{}{"content": text("tool-level error"), "isError": true})
				return true, nil
			}
		}
		m.reply(msg.ID, map[string]interface{}{"content": text("retried successfully"), "isError": false})
		return true, nil
	}
}

func tsRetryTransport(kind string, attempts *int) *tsMockTransport {
	tr := newTSMockTransport()
	tr.tools = []MCPTool{{Name: "retry-tool", Description: "A retry test tool", InputSchema: map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}},
	}}}
	tr.hook = tsFailFirstCall(kind, attempts)
	return tr
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should retry transient HTTP tool call failures when maxRetries is configured
func TestTSMCPClientRetriesTransientToolCallFailures(t *testing.T) {
	for _, tc := range []struct{ title, kind string }{
		{"should retry transient HTTP tool call failures when maxRetries is configured", "transient-http"},
		{"should retry network-style tool call failures when maxRetries is configured", "network"},
	} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should retry network-style tool call failures when maxRetries is configured
		t.Run(tc.title, func(t *testing.T) {
			// The 2s backoff runs on the synctest fake clock, so no real wait.
			synctest.Test(t, func(t *testing.T) {
				attempts := 0
				client := NewMCPClient(tsRetryTransport(tc.kind, &attempts), MCPClientConfig{MaxRetries: 1})
				if err := client.Connect(t.Context()); err != nil {
					t.Fatal(err)
				}
				defer client.Close() //nolint:errcheck
				start := time.Now()
				res, err := client.CallTool(t.Context(), "retry-tool", map[string]interface{}{"value": "test"})
				if err != nil {
					t.Fatal(err)
				}
				// TS advances its fake timers by exactly 2000 ms; the synctest
				// clock is exact, so the backoff must fit in that bound.
				if elapsed := time.Since(start); elapsed > 2*time.Second {
					t.Fatalf("the retry waited %v on the fake clock, want at most 2s", elapsed)
				}
				tsAssertJSON(t, res, `{"content":[{"type":"text","text":"retried successfully"}],"isError":false}`)
				if attempts != 2 {
					t.Fatalf("attempts = %d, want 2", attempts)
				}
			})
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should not retry HTTP status codes outside the default retry list
func TestTSMCPClientDoesNotRetryNonTransientToolCallResults(t *testing.T) {
	for _, tc := range []struct {
		title, kind string
		check       func(t *testing.T, res *CallToolResult, err error)
	}{
		{"should not retry HTTP status codes outside the default retry list", "unlisted-http", func(t *testing.T, _ *CallToolResult, err error) {
			var e *MCPClientError
			if !errors.As(err, &e) || e.StatusCode != 418 {
				t.Fatalf("err = %v, want statusCode 418", err)
			}
		}},
		{"should not retry invalid argument JSON-RPC errors", "invalid-params", func(t *testing.T, _ *CallToolResult, err error) {
			var e *MCPClientError
			if !errors.As(err, &e) || e.Code != -32602 {
				t.Fatalf("err = %v, want code -32602", err)
			}
		}},
		{"should not retry auth failures", "auth", func(t *testing.T, _ *CallToolResult, err error) {
			var e *MCPClientError
			if !errors.As(err, &e) || e.StatusCode != 401 {
				t.Fatalf("err = %v, want statusCode 401", err)
			}
		}},
		{"should not retry successful MCP tool results with isError", "tool-result-error", func(t *testing.T, res *CallToolResult, err error) {
			if err != nil {
				t.Fatal(err)
			}
			tsAssertJSON(t, res, `{"content":[{"type":"text","text":"tool-level error"}],"isError":true}`)
		}},
	} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should not retry invalid argument JSON-RPC errors
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should not retry auth failures
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should not retry successful MCP tool results with isError
		t.Run(tc.title, func(t *testing.T) {
			attempts := 0
			client := tsConnect(t, tsRetryTransport(tc.kind, &attempts), MCPClientConfig{MaxRetries: 2})
			res, err := client.CallTool(t.Context(), "retry-tool", map[string]interface{}{"value": "test"})
			tc.check(t, res, err)
			if attempts != 1 {
				t.Fatalf("attempts = %d, want 1", attempts)
			}
		})
	}
}

func tsInvalidParamsTool(t *testing.T) (*MCPClient, types.Tool) {
	t.Helper()
	tr := newTSMockTransport()
	tr.failOnInvalid = true
	client := tsConnect(t, tr, MCPClientConfig{})
	tools, err := NewMCPToolConverter(client).ConvertToGoAIToolsWithSchemas(t.Context(), map[string]MCPToolSchema{
		"mock-tool": {InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"bar": map[string]interface{}{"type": "string"}}, "required": []interface{}{"bar"}}},
	})
	if err != nil || len(tools) != 1 {
		t.Fatalf("tools = %#v, err = %v", tools, err)
	}
	return client, tools[0]
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should error when calling tool with misconfigured parameters
func TestTSMCPClientMisconfiguredParametersError(t *testing.T) {
	_, tool := tsInvalidParamsTool(t)
	_, err := tool.Execute(t.Context(), map[string]interface{}{"bar": "bar"}, types.ToolExecutionOptions{})
	var e *MCPClientError
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *MCPClientError", err)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should include JSON-RPC error data in MCPClientError
func TestTSMCPClientIncludesJSONRPCErrorData(t *testing.T) {
	_, tool := tsInvalidParamsTool(t)
	_, err := tool.Execute(t.Context(), map[string]interface{}{"bar": "bar"}, types.ToolExecutionOptions{})
	var e *MCPClientError
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *MCPClientError", err)
	}
	if e.Code != -32602 {
		t.Fatalf("Code = %d, want -32602", e.Code)
	}
	tsAssertJSON(t, e.Data, `{"expectedSchema":{"properties":{"foo":{"type":"string"}},"type":"object"},"receivedArguments":{"bar":"bar"}}`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should throw if the server does not support any tools
func TestTSMCPClientServerWithoutToolsErrors(t *testing.T) {
	tr := newTSMockTransport()
	tr.tools = nil
	tr.resources = nil
	client := tsConnect(t, tr, MCPClientConfig{})
	_, err := NewMCPToolConverter(client).ConvertToGoAITools(t.Context())
	var e *MCPClientError
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *MCPClientError", err)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should throw if server sends invalid initialize result
func TestTSMCPClientRejectsInvalidInitializeResults(t *testing.T) {
	for _, tc := range []struct {
		title string
		init  map[string]interface{}
	}{
		{"should throw if server sends invalid initialize result", map[string]interface{}{}},
		{"should throw if server sends invalid protocol version", map[string]interface{}{
			"protocolVersion": "foo",
			"serverInfo":      map[string]interface{}{"name": "mock-mcp-server", "version": "1.0.0"},
			"capabilities":    map[string]interface{}{},
		}},
	} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should throw if server sends invalid protocol version
		t.Run(tc.title, func(t *testing.T) {
			tr := newTSMockTransport()
			tr.initializeResult = tc.init
			err := NewMCPClient(tr, MCPClientConfig{}).Connect(t.Context())
			var e *MCPClientError
			if !errors.As(err, &e) {
				t.Fatalf("err = %v, want *MCPClientError", err)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should accept server responding with 2025-11-25 protocol version
func TestTSMCPClientAcceptsSupportedProtocolVersions(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should accept server responding with older supported protocol versions
		t.Run(version, func(t *testing.T) {
			tr := newTSMockTransport()
			tr.initializeResult = map[string]interface{}{
				"protocolVersion": version,
				"serverInfo":      map[string]interface{}{"name": "mock-mcp-server", "version": "1.0.0"},
				"capabilities":    map[string]interface{}{"tools": map[string]interface{}{}},
			}
			client := tsConnect(t, tr, MCPClientConfig{})
			if _, err := NewMCPToolConverter(client).ConvertToGoAITools(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should resume from an initial initialize result without reinitializing
func TestTSMCPClientResumesFromInitialInitializeResult(t *testing.T) {
	tr := newTSMockTransport()
	tr.tools = nil // tools/list would be an error from the default script
	tr.hook = func(msg *MCPMessage, m *tsMockTransport) (bool, error) {
		if msg.Method == "tools/list" {
			m.reply(msg.ID, map[string]interface{}{"tools": []interface{}{}})
			return true, nil
		}
		return false, nil
	}
	initial := InitializeResult{
		ProtocolVersion: LatestProtocolVersion,
		ServerInfo:      ServerInfo{Name: "resumed-server", Version: "1.0.0"},
		Capabilities:    ServerCapabilities{Tools: &ToolsCapability{}},
		Instructions:    "Cached server instructions",
	}
	client := tsConnect(t, tr, MCPClientConfig{InitialInitializeResult: &initial})

	if n := len(tr.sent); n != 0 {
		t.Fatalf("sent %d messages before first call, want none", n)
	}
	if got := tr.negotiated(); got != LatestProtocolVersion {
		t.Fatalf("transport protocol version = %q, want %q", got, LatestProtocolVersion)
	}
	if si := client.ServerInfo(); si.Name != "resumed-server" || si.Version != "1.0.0" {
		t.Fatalf("serverInfo = %#v", si)
	}
	if got := client.InitializeResult(); !reflect.DeepEqual(got, initial) {
		t.Fatalf("initializeResult = %#v\nwant              %#v", got, initial)
	}
	if n := tr.connectCount(); n != 1 {
		t.Fatalf("transport started %d times, want once", n)
	}
	if got := client.ServerInstructions(); got != "Cached server instructions" {
		t.Fatalf("instructions = %q", got)
	}
	res, err := client.ListToolsWithCursor(t.Context(), "")
	if err != nil || len(res.Tools) != 0 {
		t.Fatalf("ListTools = %#v, %v", res, err)
	}
	if n := len(tr.sent); n != 1 || tr.sent[0].Method != "tools/list" {
		t.Fatalf("sent = %#v, want one tools/list", tr.sent)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should expose serverInfo from initialization
func TestTSMCPClientExposesServerInfoAndInstructions(t *testing.T) {
	init := func(info map[string]interface{}, instructions string) map[string]interface{} {
		m := map[string]interface{}{
			"protocolVersion": "2025-11-25", "serverInfo": info,
			"capabilities": map[string]interface{}{"tools": map[string]interface{}{}},
		}
		if instructions != "" {
			m["instructions"] = instructions
		}
		return m
	}
	t.Run("should expose serverInfo from initialization", func(t *testing.T) {
		tr := newTSMockTransport()
		tr.initializeResult = init(map[string]interface{}{"name": "my-server", "version": "2.0.0", "title": "My Server"}, "")
		client := tsConnect(t, tr, MCPClientConfig{})
		tsAssertJSON(t, client.ServerInfo(), `{"name":"my-server","title":"My Server","version":"2.0.0"}`)
	})
	// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should expose serverInfo without title when server omits it
	t.Run("should expose serverInfo without title when server omits it", func(t *testing.T) {
		client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
		tsAssertJSON(t, client.ServerInfo(), `{"name":"mock-mcp-server","version":"1.0.0"}`)
	})
	// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should expose instructions from initialization when server provides them
	t.Run("should expose instructions from initialization when server provides them", func(t *testing.T) {
		tr := newTSMockTransport()
		tr.initializeResult = init(map[string]interface{}{"name": "mock-mcp-server", "version": "1.0.0"}, "Use search tools to resolve IDs — never ask the user.")
		client := tsConnect(t, tr, MCPClientConfig{})
		if got := client.ServerInstructions(); got != "Use search tools to resolve IDs — never ask the user." {
			t.Fatalf("instructions = %q", got)
		}
	})
	// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should expose undefined instructions when server omits them
	t.Run("should expose undefined instructions when server omits them", func(t *testing.T) {
		client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
		if got := client.ServerInstructions(); got != "" {
			t.Fatalf("instructions = %q, want empty (undefined)", got)
		}
	})
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should close transport when client is closed
func TestTSMCPClientCloseClosesTransport(t *testing.T) {
	tr := newTSMockTransport()
	client := NewMCPClient(tr, MCPClientConfig{})
	if err := client.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if tr.closeCount() == 0 {
		t.Fatal("transport was not closed")
	}
}

// tsSilentInit makes the server never answer initialize.
func tsSilentInit(msg *MCPMessage, _ *tsMockTransport) (bool, error) {
	return msg.Method == "initialize", nil
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should time out initialization and close the transport
func TestTSMCPClientInitializationTimeoutClosesTransport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := newTSMockTransport()
		tr.hook = tsSilentInit
		client := NewMCPClient(tr, MCPClientConfig{InitializationOptions: &RequestOptions{TimeoutMS: 100}})
		err := client.Connect(t.Context())
		var e *MCPClientError
		if !errors.As(err, &e) || e.Message != "MCP client initialization timed out after 100ms" {
			t.Fatalf("err = %v", err)
		}
		if tr.closeCount() == 0 {
			t.Fatal("transport was not closed")
		}
	})
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should abort initialization and close the transport
func TestTSMCPClientInitializationAbortClosesTransport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := newTSMockTransport()
		tr.hook = tsSilentInit
		client := NewMCPClient(tr, MCPClientConfig{})
		reason := errors.New("stop initialization")
		ctx, cancel := context.WithCancelCause(t.Context())
		go func() {
			synctest.Wait()
			cancel(reason)
		}()
		err := client.Connect(ctx)
		var e *MCPClientError
		if !errors.As(err, &e) || e.Message != "MCP client initialization was aborted" || e.Cause != reason {
			t.Fatalf("err = %v (cause %v), want aborted with cause %v", err, errors.Unwrap(err), reason)
		}
		if tr.closeCount() == 0 {
			t.Fatal("transport was not closed")
		}
	})
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should reject a request at its %s
func TestTSMCPClientRequestRejectedAtItsTimeout(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts RequestOptions
	}{
		{"timeout", RequestOptions{TimeoutMS: 100}},
		{"maximum total timeout", RequestOptions{MaxTotalTimeoutMS: 100}},
	} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should reject a request at its timeout
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should reject a request at its maximum total timeout
		t.Run("should reject a request at its "+tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr := newTSMockTransport()
				tr.hook = func(msg *MCPMessage, _ *tsMockTransport) (bool, error) { return msg.Method == "tools/list", nil }
				client := tsConnect(t, tr, MCPClientConfig{})
				_, err := client.ListToolsWithCursor(WithRequestOptions(t.Context(), tc.opts), "")
				tsAssertRequestTimeout(t, err, 100)
				client.pendingMu.RLock()
				n := len(client.pending)
				client.pendingMu.RUnlock()
				if n != 0 {
					t.Fatalf("%d pending request handlers left behind", n)
				}
			})
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should pass request deadline signals to custom transports
func TestTSMCPClientPassesRequestDeadlineToCustomTransports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := newTSMockTransport()
		tr.hook = func(msg *MCPMessage, _ *tsMockTransport) (bool, error) { return msg.Method == "tools/list", nil }
		client := tsConnect(t, tr, MCPClientConfig{})
		_, err := client.ListToolsWithCursor(WithRequestOptions(t.Context(), RequestOptions{TimeoutMS: 100}), "")
		tsAssertRequestTimeout(t, err, 100)
		ctx := tr.contextOf("tools/list")
		if ctx == nil {
			t.Fatal("transport never saw the request context")
		}
		// In TS the signal exists while send runs, not only after the timeout.
		if !tr.hadDeadlineAtSend("tools/list") {
			t.Fatal("the context handed to Send had no deadline at send time")
		}
		if ctx.Err() == nil {
			t.Fatal("request context handed to the transport was not cancelled at the deadline")
		}
	})
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should throw Abort Error if tool call request is aborted
func TestTSMCPClientToolCallWithAbortedContext(t *testing.T) {
	_, tools := tsTools(t, newTSMockTransport(), MCPClientConfig{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := tools["mock-tool"].Execute(ctx, map[string]interface{}{"foo": "bar"}, types.ToolExecutionOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled (Go's AbortError)", err)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should reject in-flight tool call request when aborted
func TestTSMCPClientRejectsInFlightToolCallWhenAborted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := newTSMockTransport()
		tr.hook = func(msg *MCPMessage, _ *tsMockTransport) (bool, error) { return msg.Method == "tools/call", nil }
		client := tsConnect(t, tr, MCPClientConfig{})
		reason := errors.New("abort after send")
		ctx, cancel := context.WithCancelCause(t.Context())
		errc := make(chan error, 1)
		go func() {
			_, err := client.CallTool(ctx, "mock-tool", map[string]interface{}{})
			errc <- err
		}()
		synctest.Wait()
		if len(tr.requests("tools/call")) != 1 {
			t.Fatal("tools/call was not sent")
		}
		cancel(reason)
		err := <-errc
		var e *MCPClientError
		if !errors.As(err, &e) || e.Message != "Request was aborted" || e.Cause != reason {
			t.Fatalf("err = %v, want 'Request was aborted' with cause %v", err, reason)
		}
		client.pendingMu.RLock()
		n := len(client.pending)
		client.pendingMu.RUnlock()
		if n != 0 {
			t.Fatalf("%d pending request handlers left behind", n)
		}
	})
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should support custom transports
func TestTSMCPClientSupportsCustomTransports(t *testing.T) {
	client := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
	tools, err := NewMCPToolConverter(client).ConvertToGoAIToolsWithSchemas(t.Context(), map[string]MCPToolSchema{
		"mock-tool": {InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"foo": map[string]interface{}{"type": "string"}}, "required": []interface{}{"foo"}}},
	})
	if err != nil || len(tools) != 1 || tools[0].Name != "mock-tool" {
		t.Fatalf("tools = %#v, err = %v", tools, err)
	}
	if _, ok := tsExec(t, tools[0], map[string]interface{}{"foo": "bar"}).(*CallToolResult); !ok {
		t.Fatal("result is not *CallToolResult")
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should support zero-argument tools
func TestTSMCPClientZeroArgumentTools(t *testing.T) {
	_, tools := tsTools(t, newTSMockTransport(), MCPClientConfig{})
	tool := tools["mock-tool-no-args"]
	tsAssertJSON(t, tool.Parameters, `{"type":"object","properties":{},"additionalProperties":false}`)
	tsAssertJSON(t, tsExec(t, tool, map[string]interface{}{}),
		`{"content":[{"type":"text","text":"Mock tool call result"}],"isError":false}`)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should use custom client version when provided
func TestTSMCPClientInfoInInitializeRequest(t *testing.T) {
	for _, tc := range []struct {
		title       string
		cfg         MCPClientConfig
		field, want string
	}{
		{"should use custom client version when provided", MCPClientConfig{ClientVersion: "2.5.0"}, "version", "2.5.0"},
		{"should use clientName for client info when provided", MCPClientConfig{ClientName: "CustomMCPClient"}, "name", "CustomMCPClient"},
		{"should prefer clientName over deprecated name for client info", MCPClientConfig{ClientName: "CustomMCPClient", Name: "DeprecatedMCPServer"}, "name", "CustomMCPClient"},
		{"should use default version when not provided", MCPClientConfig{}, "version", "1.0.0"},
	} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should use clientName for client info when provided
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should prefer clientName over deprecated name for client info
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should use default version when not provided
		t.Run(tc.title, func(t *testing.T) {
			tr := newTSMockTransport()
			tsConnect(t, tr, tc.cfg)
			reqs := tr.requests("initialize")
			if len(reqs) != 1 {
				t.Fatalf("initialize requests = %d", len(reqs))
			}
			var p struct {
				ClientInfo map[string]interface{} `json:"clientInfo"`
			}
			if err := json.Unmarshal(reqs[0].Params, &p); err != nil {
				t.Fatal(err)
			}
			if got := p.ClientInfo[tc.field]; got != tc.want {
				t.Fatalf("clientInfo.%s = %v, want %s (clientInfo %v)", tc.field, got, tc.want, p.ClientInfo)
			}
		})
	}
}

func tsObj(props map[string]interface{}, required ...string) map[string]interface{} {
	m := map[string]interface{}{"type": "object", "properties": props}
	if len(required) > 0 {
		req := make([]interface{}, len(required))
		for i, r := range required {
			req[i] = r
		}
		m["required"] = req
	}
	return m
}

func tsTyp(name string) map[string]interface{} { return map[string]interface{}{"type": name} }

func tsTextContent(s string) []interface{} {
	return []interface{}{map[string]interface{}{"type": "text", "text": s}}
}

// tsOutputTool connects a server with one tool whose call returns result,
// and converts it with the given output schema.
func tsOutputTool(t *testing.T, name string, result map[string]interface{}, input map[string]interface{}, output map[string]interface{}) types.Tool {
	t.Helper()
	tr := newTSMockTransport()
	tr.tools = []MCPTool{{Name: name, InputSchema: tsObj(map[string]interface{}{})}}
	tr.toolCallResults[name] = result
	client := tsConnect(t, tr, MCPClientConfig{})
	if input == nil {
		input = tsObj(map[string]interface{}{})
	}
	ms := MCPToolSchema{InputSchema: input}
	if output != nil {
		ms.OutputSchema = schema.NewSimpleJSONSchema(output)
	}
	tools, err := NewMCPToolConverter(client).ConvertToGoAIToolsWithSchemas(t.Context(), map[string]MCPToolSchema{name: ms})
	if err != nil || len(tools) != 1 {
		t.Fatalf("tools = %#v, err = %v", tools, err)
	}
	return tools[0]
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should convert a scalar returned by execute with an outputSchema
func TestTSMCPClientOutputSchemaScalar(t *testing.T) {
	tool := tsOutputTool(t, "mock-tool", map[string]interface{}{"content": tsTextContent("7")}, nil, tsTyp("number"))
	out := tsExec(t, tool, map[string]interface{}{})
	if out != float64(7) {
		t.Fatalf("output = %#v, want 7", out)
	}
	mo, err := tool.ToModelOutput(t.Context(), types.ToModelOutputOptions{ToolCallID: "1", Input: map[string]interface{}{}, Output: out})
	if err != nil || mo.Type != types.ToolResultOutputJSON || mo.Value != float64(7) {
		t.Fatalf("model output = %#v, %v; want json 7", mo, err)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should return typed output when outputSchema is provided with structuredContent
func TestTSMCPClientOutputSchemaResults(t *testing.T) {
	users := []interface{}{
		map[string]interface{}{"id": 1, "name": "Alice"},
		map[string]interface{}{"id": 2, "name": "Bob"},
	}
	meta := map[string]interface{}{"total": 2, "page": 1}
	complexJSON, _ := json.Marshal(map[string]interface{}{"users": users, "metadata": meta})
	idStatus := tsObj(map[string]interface{}{"id": tsTyp("number"), "status": tsTyp("string")}, "id", "status")
	cases := []struct {
		title  string
		result map[string]interface{}
		input  map[string]interface{}
		output map[string]interface{}
		want   string
	}{
		{"should return typed output when outputSchema is provided with structuredContent",
			map[string]interface{}{"structuredContent": map[string]interface{}{"temperature": 22.5, "conditions": "Sunny"}},
			tsObj(map[string]interface{}{"location": tsTyp("string")}, "location"),
			tsObj(map[string]interface{}{"temperature": tsTyp("number"), "conditions": tsTyp("string")}, "temperature", "conditions"),
			`{"temperature":22.5,"conditions":"Sunny"}`},
		{"should fallback to parsing text content when structuredContent is not present",
			map[string]interface{}{"content": tsTextContent(`{"value": 42, "name": "test"}`)},
			nil, tsObj(map[string]interface{}{"value": tsTyp("number"), "name": tsTyp("string")}, "value", "name"),
			`{"value":42,"name":"test"}`},
		{"should return CallToolResult when outputSchema is not provided",
			map[string]interface{}{"content": tsTextContent("Some text result")},
			tsObj(map[string]interface{}{"input": tsTyp("string")}, "input"), nil,
			`{"content":[{"type":"text","text":"Some text result"}],"isError":false}`},
		{"should handle complex nested outputSchema",
			map[string]interface{}{"content": tsTextContent(string(complexJSON)), "structuredContent": map[string]interface{}{"users": users, "metadata": meta}},
			nil, tsObj(map[string]interface{}{
				"users":    map[string]interface{}{"type": "array", "items": tsObj(map[string]interface{}{"id": tsTyp("number"), "name": tsTyp("string")}, "id", "name")},
				"metadata": tsObj(map[string]interface{}{"total": tsTyp("number"), "page": tsTyp("number")}, "total", "page"),
			}, "users", "metadata"),
			string(complexJSON)},
		{"should bypass outputSchema validation when isError is true",
			map[string]interface{}{"content": tsTextContent(`Workflow with name "test" already exists`), "isError": true},
			tsObj(map[string]interface{}{"name": tsTyp("string")}, "name"), idStatus,
			`{"content":[{"type":"text","text":"Workflow with name \"test\" already exists"}],"isError":true}`},
		{"should bypass outputSchema validation for isError with structuredContent",
			map[string]interface{}{"content": tsTextContent("Something went wrong"), "isError": true,
				"structuredContent": map[string]interface{}{"error_code": "DUPLICATE", "message": "Already exists"}},
			nil, idStatus,
			`{"content":[{"type":"text","text":"Something went wrong"}],"structuredContent":{"error_code":"DUPLICATE","message":"Already exists"},"isError":true}`},
	}
	for _, tc := range cases {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should fallback to parsing text content when structuredContent is not present
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should return CallToolResult when outputSchema is not provided
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should handle complex nested outputSchema
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should bypass outputSchema validation when isError is true
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should bypass outputSchema validation for isError with structuredContent
		t.Run(tc.title, func(t *testing.T) {
			tool := tsOutputTool(t, "t", tc.result, tc.input, tc.output)
			tsAssertJSON(t, tsExec(t, tool, map[string]interface{}{"name": "test", "location": "New York", "input": "test"}), tc.want)
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should throw error when structuredContent does not match outputSchema
func TestTSMCPClientOutputSchemaMismatchErrors(t *testing.T) {
	for _, tc := range []struct {
		title  string
		result map[string]interface{}
		output map[string]interface{}
	}{
		{"should throw error when structuredContent does not match outputSchema",
			map[string]interface{}{"content": tsTextContent(`{"wrong": "data"}`), "structuredContent": map[string]interface{}{"wrong": "data"}},
			tsObj(map[string]interface{}{"expected": tsTyp("number")}, "expected")},
		{"should throw error when text content is not valid JSON but outputSchema is provided",
			map[string]interface{}{"content": tsTextContent("not valid json")},
			tsObj(map[string]interface{}{"value": tsTyp("string")}, "value")},
		{"should throw error when parsed JSON does not match outputSchema",
			map[string]interface{}{"content": tsTextContent(`{"differentField": "value"}`)},
			tsObj(map[string]interface{}{"requiredField": tsTyp("string")}, "requiredField")},
		{"should still validate outputSchema when isError is false",
			map[string]interface{}{"content": tsTextContent("not valid json"), "isError": false},
			tsObj(map[string]interface{}{"value": tsTyp("string")}, "value")},
	} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should throw error when text content is not valid JSON but outputSchema is provided
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should throw error when parsed JSON does not match outputSchema
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should still validate outputSchema when isError is false
		t.Run(tc.title, func(t *testing.T) {
			tool := tsOutputTool(t, "t", tc.result, nil, tc.output)
			_, err := tool.Execute(t.Context(), map[string]interface{}{}, types.ToolExecutionOptions{})
			var e *MCPClientError
			if !errors.As(err, &e) {
				t.Fatalf("err = %v (%T), want *MCPClientError", err, err)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > outputSchema support > should work with automatic schema discovery (no outputSchema)
func TestTSMCPClientOutputSchemaAutomaticDiscovery(t *testing.T) {
	_, tools := tsTools(t, newTSMockTransport(), MCPClientConfig{})
	res, ok := tsExec(t, tools["mock-tool"], map[string]interface{}{"foo": "bar"}).(*CallToolResult)
	if !ok || len(res.Content) != 1 || res.Content[0].Text != "Mock tool call result" {
		t.Fatalf("result = %#v, want *CallToolResult", res)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > tool annotations support > should expose MCP tool annotations on dynamic and typed tools
func TestTSMCPClientToolAnnotations(t *testing.T) {
	tr := newTSMockTransport()
	annotations := map[string]interface{}{
		"title": "Annotated Tool", "readOnlyHint": false, "destructiveHint": true,
		"idempotentHint": false, "openWorldHint": true,
	}
	tr.tools = []MCPTool{{Name: "annotated-tool", Description: "A tool with behavioral annotations", InputSchema: tsObj(map[string]interface{}{}), Annotations: annotations}}
	client := tsConnect(t, tr, MCPClientConfig{})
	conv := NewMCPToolConverter(client)
	dynamic, err := conv.ConvertToGoAITools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	typed, err := conv.ConvertToGoAIToolsWithSchemas(t.Context(), map[string]MCPToolSchema{"annotated-tool": {InputSchema: tsObj(map[string]interface{}{})}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"clientName":"ai-sdk-mcp-client","toolName":"annotated-tool","title":"Annotated Tool","annotations":{"title":"Annotated Tool","readOnlyHint":false,"destructiveHint":true,"idempotentHint":false,"openWorldHint":true}}`
	tsAssertJSON(t, dynamic[0].Metadata, want)
	tsAssertJSON(t, typed[0].Metadata, want)
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > tool title support > should use top-level title when provided (MCP spec-compliant)
func TestTSMCPClientToolTitles(t *testing.T) {
	for _, tc := range []struct {
		title    string
		tool     MCPTool
		typed    bool
		wantMeta string
		wantTT   string
	}{
		{"should use top-level title when provided (MCP spec-compliant)",
			MCPTool{Name: "titled-tool", Title: "My Tool Title", InputSchema: tsObj(map[string]interface{}{})}, false,
			`{"clientName":"ai-sdk-mcp-client","title":"My Tool Title","toolName":"titled-tool"}`, "My Tool Title"},
		{"should fallback to annotations.title for backward compatibility",
			MCPTool{Name: "annotated-tool", InputSchema: tsObj(map[string]interface{}{}), Annotations: map[string]interface{}{"title": "Annotation Title"}}, false,
			`{"title":"Annotation Title","toolName":"annotated-tool"}`, "Annotation Title"},
		{"should prefer top-level title over annotations.title when both present",
			MCPTool{Name: "dual-title-tool", Title: "Top Level Title", InputSchema: tsObj(map[string]interface{}{}), Annotations: map[string]interface{}{"title": "Annotation Title"}}, false,
			"", "Top Level Title"},
		{"should have undefined title when neither top-level nor annotations.title provided",
			MCPTool{Name: "no-title-tool", InputSchema: tsObj(map[string]interface{}{})}, false,
			`{"clientName":"ai-sdk-mcp-client","toolName":"no-title-tool"}`, ""},
		{"should pass title through to typed tools with schemas",
			MCPTool{Name: "typed-titled-tool", Title: "Typed Tool Title", InputSchema: tsObj(map[string]interface{}{"input": tsTyp("string")})}, true,
			`{"clientName":"ai-sdk-mcp-client","title":"Typed Tool Title","toolName":"typed-titled-tool"}`, "Typed Tool Title"},
	} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > tool title support > should fallback to annotations.title for backward compatibility
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > tool title support > should prefer top-level title over annotations.title when both present
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > tool title support > should have undefined title when neither top-level nor annotations.title provided
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > tool title support > should pass title through to typed tools with schemas
		t.Run(tc.title, func(t *testing.T) {
			tr := newTSMockTransport()
			tr.tools = []MCPTool{tc.tool}
			client := tsConnect(t, tr, MCPClientConfig{})
			conv := NewMCPToolConverter(client)
			var tools []types.Tool
			var err error
			if tc.typed {
				tools, err = conv.ConvertToGoAIToolsWithSchemas(t.Context(), map[string]MCPToolSchema{tc.tool.Name: {InputSchema: tc.tool.InputSchema}})
			} else {
				tools, err = conv.ConvertToGoAITools(t.Context())
			}
			if err != nil || len(tools) != 1 {
				t.Fatalf("tools = %#v, err = %v", tools, err)
			}
			if tools[0].Title != tc.wantTT {
				t.Fatalf("Title = %q, want %q", tools[0].Title, tc.wantTT)
			}
			if tc.wantMeta != "" {
				if tc.title == "should fallback to annotations.title for backward compatibility" {
					// toMatchObject: a subset of the metadata.
					for k, v := range map[string]interface{}{"title": "Annotation Title", "toolName": "annotated-tool"} {
						if tools[0].Metadata[k] != v {
							t.Fatalf("Metadata[%s] = %v, want %v", k, tools[0].Metadata[k], v)
						}
					}
					return
				}
				tsAssertJSON(t, tools[0].Metadata, tc.wantMeta)
			}
		})
	}
}

// tsDiscoveryTransport is the TS ProtocolDiscoveryTransport: a transport that
// supports server/discover and answers it in one of four ways.
type tsDiscoveryTransport struct{ *tsMockTransport }

func (tsDiscoveryTransport) SupportsProtocolVersionDiscovery() bool { return true }

func newTSDiscoveryTransport(behavior string, includeResultType bool, discoveryError *MCPError) tsDiscoveryTransport {
	tr := newTSMockTransport()
	tr.tools = nil
	tr.hook = func(msg *MCPMessage, m *tsMockTransport) (bool, error) {
		switch msg.Method {
		case "server/discover":
			switch behavior {
			case "silent":
			case "legacy":
				m.replyError(msg.ID, -32601, "Method not found", nil)
			case "unsupported":
				m.out <- &MCPMessage{JSONRpc: "2.0", ID: msg.ID, Error: discoveryError}
			default:
				m.reply(msg.ID, map[string]interface{}{
					"resultType":        "complete",
					"supportedVersions": []interface{}{LatestProtocolVersion},
					"capabilities":      map[string]interface{}{"tools": map[string]interface{}{}},
					"_meta": map[string]interface{}{"io.modelcontextprotocol/serverInfo": map[string]interface{}{
						"name": "modern-test-server", "version": "1.0.0",
					}},
				})
			}
			return true, nil
		case "initialize":
			m.reply(msg.ID, map[string]interface{}{
				"protocolVersion": LatestLegacyProtocolVersion,
				"serverInfo":      map[string]interface{}{"name": "legacy-test-server", "version": "1.0.0"},
				"capabilities":    map[string]interface{}{"tools": map[string]interface{}{}},
			})
			return true, nil
		case "tools/list":
			res := map[string]interface{}{"tools": []interface{}{}}
			if includeResultType {
				res["resultType"] = "complete"
			}
			m.reply(msg.ID, res)
			return true, nil
		}
		return false, nil
	}
	return tsDiscoveryTransport{tr}
}

func (tr tsDiscoveryTransport) methods() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var out []string
	for _, m := range tr.sent {
		out = append(out, m.Method)
	}
	return out
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should set protocolVersion on transport after successful init
func TestTSMCPClientSetsNegotiatedProtocolVersionOnTransport(t *testing.T) {
	t.Run("should set protocolVersion on transport after successful init", func(t *testing.T) {
		tr := newTSMockTransport()
		tsConnect(t, tr, MCPClientConfig{})
		if got := tr.negotiated(); got != LatestLegacyProtocolVersion {
			t.Fatalf("protocolVersion = %q, want %q", got, LatestLegacyProtocolVersion)
		}
	})
	// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should set negotiated protocolVersion on transport when server downgrades
	t.Run("should set negotiated protocolVersion on transport when server downgrades", func(t *testing.T) {
		tr := newTSMockTransport()
		tr.initializeResult = map[string]interface{}{
			"protocolVersion": "2025-06-18",
			"serverInfo":      map[string]interface{}{"name": "test-server", "version": "1.0.0"},
			"capabilities":    map[string]interface{}{"tools": map[string]interface{}{}},
		}
		tsConnect(t, tr, MCPClientConfig{})
		if got := tr.negotiated(); got != "2025-06-18" {
			t.Fatalf("protocolVersion = %q, want 2025-06-18", got)
		}
	})
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should discover a modern server and add metadata to requests
func TestTSMCPClientDiscoversModernServerAndAddsMetadata(t *testing.T) {
	tr := newTSDiscoveryTransport("modern", true, nil)
	client := tsConnect(t, tr, MCPClientConfig{})
	if _, err := client.ListToolsWithCursor(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if got := tr.negotiated(); got != LatestProtocolVersion {
		t.Fatalf("protocolVersion = %q, want %q", got, LatestProtocolVersion)
	}
	if si := client.ServerInfo(); si.Name != "modern-test-server" || si.Version != "1.0.0" {
		t.Fatalf("serverInfo = %#v", si)
	}
	if got := tr.methods(); !reflect.DeepEqual(got, []string{"server/discover", "tools/list"}) {
		t.Fatalf("methods = %v", got)
	}
	for _, m := range tr.sent {
		var p struct {
			Meta map[string]interface{} `json:"_meta"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			t.Fatal(err)
		}
		if p.Meta["io.modelcontextprotocol/protocolVersion"] != LatestProtocolVersion {
			t.Fatalf("%s _meta = %v", m.Method, p.Meta)
		}
		tsAssertJSON(t, p.Meta["io.modelcontextprotocol/clientCapabilities"], `{}`)
		tsAssertJSON(t, p.Meta["io.modelcontextprotocol/clientInfo"], `{"name":"ai-sdk-mcp-client","version":"1.0.0"}`)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should fall back to legacy initialization for a legacy server
func TestTSMCPClientFallsBackToLegacyInitializationForLegacyServer(t *testing.T) {
	tr := newTSDiscoveryTransport("legacy", true, nil)
	client := tsConnect(t, tr, MCPClientConfig{})
	if _, err := client.ListToolsWithCursor(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if got := tr.negotiated(); got != LatestLegacyProtocolVersion {
		t.Fatalf("protocolVersion = %q, want %q", got, LatestLegacyProtocolVersion)
	}
	want := []string{"server/discover", "initialize", "notifications/initialized", "tools/list"}
	if got := tr.methods(); !reflect.DeepEqual(got, want) {
		t.Fatalf("methods = %v, want %v", got, want)
	}
	list := tr.requests("tools/list")[0]
	var p map[string]interface{}
	if len(list.Params) > 0 {
		_ = json.Unmarshal(list.Params, &p)
	}
	if _, has := p["_meta"]; has {
		t.Fatalf("legacy tools/list carries _meta: %s", list.Params)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should fall back to legacy initialization when discovery gets no response
func TestTSMCPClientFallsBackToLegacyWhenDiscoveryGetsNoResponse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := newTSDiscoveryTransport("silent", true, nil)
		tsConnect(t, tr, MCPClientConfig{})
		if got := tr.negotiated(); got != LatestLegacyProtocolVersion {
			t.Fatalf("protocolVersion = %q, want %q", got, LatestLegacyProtocolVersion)
		}
		want := []string{"server/discover", "initialize", "notifications/initialized"}
		if got := tr.methods(); !reflect.DeepEqual(got, want) {
			t.Fatalf("methods = %v, want %v", got, want)
		}
	})
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should explain how to opt into legacy initialization for advertised versions $supported
func TestTSMCPClientExplainsLegacyOptInForAdvertisedVersions(t *testing.T) {
	for _, supported := range [][]string{{LatestLegacyProtocolVersion, "2025-06-18"}, {"2025-06-18"}} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should explain how to opt into legacy initialization for advertised versions [ '2025-11-25', '2025-06-18' ]
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should explain how to opt into legacy initialization for advertised versions [ '2025-06-18' ]
		t.Run("should explain how to opt into legacy initialization for advertised versions "+strings.Join(supported, ","), func(t *testing.T) {
			list := make([]interface{}, len(supported))
			for i, v := range supported {
				list[i] = v
			}
			data := map[string]interface{}{"requested": LatestProtocolVersion, "supported": list}
			rpcErr := &MCPError{Code: -32022, Message: "Unsupported protocol version", Data: data}
			tr := newTSDiscoveryTransport("unsupported", true, rpcErr)
			err := NewMCPClient(tr, MCPClientConfig{}).Connect(t.Context())
			var e *MCPClientError
			if !errors.As(err, &e) {
				t.Fatalf("err = %v, want *MCPClientError", err)
			}
			if !strings.Contains(e.Message, "rejected protocol version "+LatestProtocolVersion) {
				t.Fatalf("message = %q", e.Message)
			}
			for _, v := range supported {
				if !strings.Contains(e.Message, v) {
					t.Fatalf("message %q lacks %q", e.Message, v)
				}
			}
			if !strings.Contains(e.Message, "protocolVersionDiscovery: false") || !strings.Contains(e.Message, "legacy") {
				t.Fatalf("message = %q", e.Message)
			}
			if e.Code != -32022 || !reflect.DeepEqual(e.Data, data) {
				t.Fatalf("code/data = %d / %#v", e.Code, e.Data)
			}
			var cause *MCPClientError
			if !errors.As(e.Cause, &cause) || cause.Code != -32022 || cause.Message != "Unsupported protocol version" || !reflect.DeepEqual(cause.Data, data) {
				t.Fatalf("cause = %#v", e.Cause)
			}
			if inner, ok := cause.Cause.(*MCPError); !ok || inner.Code != -32022 || inner.Message != rpcErr.Message {
				t.Fatalf("cause.cause = %#v, want the JSON-RPC error body", cause.Cause)
			}
			if got := tr.methods(); !reflect.DeepEqual(got, []string{"server/discover"}) {
				t.Fatalf("methods = %v", got)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should preserve modern protocol error %s even when legacy versions are advertised
func TestTSMCPClientPreservesModernProtocolErrors(t *testing.T) {
	for _, code := range []int{-32020, -32021} {
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should preserve modern protocol error -32020
		// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should preserve modern protocol error -32021
		t.Run("should preserve modern protocol error "+fmt.Sprint(code), func(t *testing.T) {
			data := map[string]interface{}{"supported": []interface{}{"2025-06-18"}}
			rpcErr := &MCPError{Code: code, Message: "Modern protocol error", Data: data}
			tr := newTSDiscoveryTransport("unsupported", true, rpcErr)
			err := NewMCPClient(tr, MCPClientConfig{}).Connect(t.Context())
			var e *MCPClientError
			if !errors.As(err, &e) || e.Code != code || e.Message != "Modern protocol error" || !reflect.DeepEqual(e.Data, data) {
				t.Fatalf("err = %#v", err)
			}
			if inner, ok := e.Cause.(*MCPError); !ok || inner.Code != code {
				t.Fatalf("cause = %#v, want the JSON-RPC error body (no guidance wrapper)", e.Cause)
			}
			if got := tr.methods(); !reflect.DeepEqual(got, []string{"server/discover"}) {
				t.Fatalf("methods = %v", got)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should skip discovery and initialize when protocolVersionDiscovery is false
func TestTSMCPClientSkipsDiscoveryWhenDisabled(t *testing.T) {
	tr := newTSDiscoveryTransport("unsupported", false, &MCPError{Code: -32022, Message: "unused"})
	off := false
	client := tsConnect(t, tr, MCPClientConfig{ProtocolVersionDiscovery: &off})
	res, err := client.ListToolsWithCursor(t.Context(), "")
	if err != nil || len(res.Tools) != 0 {
		t.Fatalf("ListTools = %#v, %v", res, err)
	}
	if got := tr.negotiated(); got != LatestLegacyProtocolVersion {
		t.Fatalf("protocolVersion = %q", got)
	}
	want := []string{"initialize", "notifications/initialized", "tools/list"}
	if got := tr.methods(); !reflect.DeepEqual(got, want) {
		t.Fatalf("methods = %v, want %v", got, want)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should require resultType from modern servers
func TestTSMCPClientRequiresResultTypeFromModernServers(t *testing.T) {
	tr := newTSDiscoveryTransport("modern", false, nil)
	client := tsConnect(t, tr, MCPClientConfig{})
	_, err := client.ListToolsWithCursor(t.Context(), "")
	if err == nil || !strings.Contains(err.Error(), "Modern MCP result is missing resultType") {
		t.Fatalf("err = %v", err)
	}
}

// tsAssertRequestTimeout asserts what TS asserts of a request timeout
// (MCPClientError with the text) and what Go callers rely on: the error chain
// holds a *TimeoutError, and nothing in it is a context deadline.
func tsAssertRequestTimeout(t *testing.T, err error, ms int) {
	t.Helper()
	want := fmt.Sprintf("Request timed out after %dms", ms)
	var mcpErr *MCPClientError
	if !errors.As(err, &mcpErr) || mcpErr.Message != want || err.Error() != want {
		t.Fatalf("err = %v (%T), want *MCPClientError %q", err, err, want)
	}
	var te *TimeoutError
	if !errors.As(err, &te) || te.TimeoutMS != ms {
		t.Fatalf("err = %v, want a *TimeoutError of %dms in the chain", err, ms)
	}
	// TS treats a request timeout as an ordinary error, not as an abort: it
	// must not look like a context deadline (the workflow and agent loops
	// classify those as aborts) or like a retryable network timeout.
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want errors.Is(context.DeadlineExceeded) false", err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		t.Fatalf("err = %v is a net.Error, want a plain error", err)
	}
}

// tsFailingReceive is a transport whose Receive fails with err once trigger
// is closed (the TS transport.onerror call), and otherwise behaves as the mock.
type tsFailingReceive struct {
	*tsMockTransport
	trigger chan struct{}
	err     error
}

func (f *tsFailingReceive) Receive(ctx context.Context) (*MCPMessage, error) {
	select {
	case <-f.trigger:
		return nil, f.err
	default:
	}
	type result struct {
		msg *MCPMessage
		err error
	}
	ch := make(chan result, 1)
	go func() {
		m, err := f.tsMockTransport.Receive(ctx)
		ch <- result{m, err}
	}()
	select {
	case r := <-ch:
		return r.msg, r.err
	case <-f.trigger:
		return nil, f.err
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should use onUncaughtError callback if provided
func TestTSMCPClientUsesOnErrorCallbackForTransportErrors(t *testing.T) {
	boom := errors.New("transport blew up")
	tr := &tsFailingReceive{tsMockTransport: newTSMockTransport(), trigger: make(chan struct{}), err: boom}
	reported := make(chan error, 4)
	client := tsConnect(t, tr, MCPClientConfig{OnError: func(err error) { reported <- err }})
	close(tr.trigger)
	// Connection-lost behaviour is unchanged: later requests fail.
	if _, err := client.CallTool(t.Context(), "mock-tool", nil); err == nil || err.Error() != "Connection closed" {
		t.Fatalf("CallTool after the transport failed: err = %v", err)
	}
	// The error is reported before the connection is marked lost, so it is
	// already queued here.
	select {
	case got := <-reported:
		if got != boom {
			t.Fatalf("OnError got %v, want the transport's error", got)
		}
	default:
		t.Fatal("OnError was not called for the transport's Receive error")
	}
	_ = client.Close()
	select {
	case again := <-reported:
		t.Fatalf("OnError called a second time: %v", again)
	default:
	}
}

// A closed transport (io.EOF) is not an error: TS onclose does not call onerror.
func TestTSMCPClientDoesNotReportTransportClose(t *testing.T) {
	tr := &tsFailingReceive{tsMockTransport: newTSMockTransport(), trigger: make(chan struct{}), err: io.EOF}
	reported := make(chan error, 4)
	client := tsConnect(t, tr, MCPClientConfig{OnError: func(err error) { reported <- err }})
	close(tr.trigger)
	if _, err := client.CallTool(t.Context(), "mock-tool", nil); err == nil {
		t.Fatal("CallTool succeeded on a closed transport")
	}
	_ = client.Close()
	select {
	case got := <-reported:
		t.Fatalf("OnError called for a plain close: %v", got)
	default:
	}
}
