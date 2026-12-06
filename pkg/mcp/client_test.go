package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// mockTransport implements Transport interface for testing
type mockTransport struct {
	messages         chan *MCPMessage
	connected        bool
	protocolVersion  string
	initializeParams InitializeParams
	sentMu           sync.Mutex
	sent             []*MCPMessage
}

func newMockTransport() *mockTransport {
	return &mockTransport{
		messages: make(chan *MCPMessage, 10),
	}
}

func TestMCPRequestParamsMarshalArgumentsLikeTypeScript(t *testing.T) {
	toolNil, err := json.Marshal(CallToolParams{Name: "lookup"})
	if err != nil {
		t.Fatalf("marshal nil tool params: %v", err)
	}
	if string(toolNil) != `{"name":"lookup","arguments":{}}` {
		t.Fatalf("nil tool params JSON = %s, want arguments empty object", toolNil)
	}

	toolEmpty, err := json.Marshal(CallToolParams{Name: "lookup", Arguments: map[string]interface{}{}})
	if err != nil {
		t.Fatalf("marshal empty tool params: %v", err)
	}
	if string(toolEmpty) != `{"name":"lookup","arguments":{}}` {
		t.Fatalf("empty tool params JSON = %s, want arguments empty object", toolEmpty)
	}

	promptNil, err := json.Marshal(GetPromptParams{Name: "review"})
	if err != nil {
		t.Fatalf("marshal nil prompt params: %v", err)
	}
	if string(promptNil) != `{"name":"review"}` {
		t.Fatalf("nil prompt params JSON = %s, want arguments omitted", promptNil)
	}

	promptEmpty, err := json.Marshal(GetPromptParams{Name: "review", Arguments: map[string]interface{}{}})
	if err != nil {
		t.Fatalf("marshal empty prompt params: %v", err)
	}
	if string(promptEmpty) != `{"name":"review","arguments":{}}` {
		t.Fatalf("empty prompt params JSON = %s, want arguments empty object", promptEmpty)
	}
}

func TestMCPCallToolResultMarshalIsErrorDefaultLikeTypeScript(t *testing.T) {
	var contentResult CallToolResult
	if err := json.Unmarshal([]byte(`{"content":[{"type":"text","text":"ok"}]}`), &contentResult); err != nil {
		t.Fatalf("unmarshal content result: %v", err)
	}
	contentJSON, err := json.Marshal(contentResult)
	if err != nil {
		t.Fatalf("marshal content result: %v", err)
	}
	if string(contentJSON) != `{"content":[{"type":"text","text":"ok"}],"isError":false}` {
		t.Fatalf("content result JSON = %s, want TS default isError false", contentJSON)
	}

	manualContentJSON, err := json.Marshal(CallToolResult{
		Content: []ToolResultContent{{Type: "text", Text: "ok"}},
	})
	if err != nil {
		t.Fatalf("marshal manual content result: %v", err)
	}
	if string(manualContentJSON) != `{"content":[{"type":"text","text":"ok"}],"isError":false}` {
		t.Fatalf("manual content result JSON = %s, want TS default isError false", manualContentJSON)
	}

	var legacyResult CallToolResult
	if err := json.Unmarshal([]byte(`{"toolResult":{"ok":true}}`), &legacyResult); err != nil {
		t.Fatalf("unmarshal legacy result: %v", err)
	}
	legacyJSON, err := json.Marshal(legacyResult)
	if err != nil {
		t.Fatalf("marshal legacy result: %v", err)
	}
	if string(legacyJSON) != `{"toolResult":{"ok":true}}` {
		t.Fatalf("legacy result JSON = %s, want no default isError", legacyJSON)
	}

	var looseContentResult CallToolResult
	if err := json.Unmarshal([]byte(`{"content":[],"structuredContent":null,"extra":{"kept":true}}`), &looseContentResult); err != nil {
		t.Fatalf("unmarshal loose content result: %v", err)
	}
	looseJSON, err := json.Marshal(looseContentResult)
	if err != nil {
		t.Fatalf("marshal loose content result: %v", err)
	}
	if string(looseJSON) != `{"content":[],"structuredContent":null,"isError":false,"extra":{"kept":true}}` {
		t.Fatalf("loose content result JSON = %s, want TS loose-object fields and isError default", looseJSON)
	}
}

func (m *mockTransport) Connect(ctx context.Context) error {
	m.connected = true
	return nil
}

func (m *mockTransport) Close() error {
	m.connected = false
	if m.messages != nil {
		close(m.messages)
	}
	return nil
}

func (m *mockTransport) IsConnected() bool {
	return m.connected
}

func (m *mockTransport) SetProtocolVersion(version string) {
	m.protocolVersion = version
}

func (m *mockTransport) Send(ctx context.Context, msg *MCPMessage) error {
	m.sentMu.Lock()
	m.sent = append(m.sent, msg)
	m.sentMu.Unlock()

	// Simulate server response for tools/list
	if msg.Method == "tools/list" {
		response := &MCPMessage{
			JSONRpc: "2.0",
			ID:      msg.ID,
		}

		result := ListToolsResult{
			Tools: []MCPTool{
				{
					Name:        "test-tool",
					Description: "A test tool",
					InputSchema: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"input": map[string]interface{}{
								"type": "string",
							},
						},
					},
				},
			},
			NextCursor: "next-page-cursor",
		}

		resultBytes, _ := json.Marshal(result)
		response.Result = resultBytes

		select {
		case m.messages <- response:
		default:
		}
	}

	if msg.Method == "tools/call" {
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		result := CallToolResult{
			Content: []ToolResultContent{
				{Type: "text", Text: "tool-ok"},
			},
		}
		resultBytes, _ := json.Marshal(result)
		response.Result = resultBytes
		select {
		case m.messages <- response:
		default:
		}
	}

	if msg.Method == "resources/list" {
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		result := ListResourcesResult{
			Resources: []MCPResource{
				{Name: "r1", URI: "file://r1.txt"},
			},
		}
		resultBytes, _ := json.Marshal(result)
		response.Result = resultBytes
		select {
		case m.messages <- response:
		default:
		}
	}

	if msg.Method == "resources/read" {
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		result := ReadResourceResult{
			Contents: []ResourceContent{
				{URI: "file://r1.txt", Text: "hello"},
			},
		}
		resultBytes, _ := json.Marshal(result)
		response.Result = resultBytes
		select {
		case m.messages <- response:
		default:
		}
	}

	if msg.Method == "resources/templates/list" {
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		result := ListResourceTemplatesResult{
			ResourceTemplates: []MCPResourceTemplate{
				{URITemplate: "file:///{path}", Name: "t1", Description: "template one"},
			},
		}
		resultBytes, _ := json.Marshal(result)
		response.Result = resultBytes
		select {
		case m.messages <- response:
		default:
		}
	}

	if msg.Method == "prompts/list" {
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		result := ListPromptsResult{
			Prompts: []MCPPrompt{
				{Name: "p1", Description: "prompt one"},
			},
		}
		resultBytes, _ := json.Marshal(result)
		response.Result = resultBytes
		select {
		case m.messages <- response:
		default:
		}
	}

	if msg.Method == "prompts/get" {
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		result := GetPromptResult{
			Description: "prompt one",
			Messages: []PromptMessage{
				{Role: "user", Content: PromptContent{Type: "text", Text: "hello"}},
			},
		}
		resultBytes, _ := json.Marshal(result)
		response.Result = resultBytes
		select {
		case m.messages <- response:
		default:
		}
	}

	// Simulate initialize response
	if msg.Method == "initialize" {
		_ = json.Unmarshal(msg.Params, &m.initializeParams)
		response := &MCPMessage{
			JSONRpc: "2.0",
			ID:      msg.ID,
		}

		result := InitializeResult{
			ProtocolVersion: ProtocolVersion,
			Instructions:    "Use the test tools carefully.",
			ServerInfo: ServerInfo{
				Name:    "test-server",
				Version: "1.0.0",
			},
			Capabilities: ServerCapabilities{
				Tools:     &ToolsCapability{},
				Resources: &ResourcesCapability{},
				Prompts:   &PromptsCapability{},
			},
		}

		resultBytes, _ := json.Marshal(result)
		response.Result = resultBytes

		select {
		case m.messages <- response:
		default:
		}
	}

	return nil
}

func (m *mockTransport) sentMessages() []*MCPMessage {
	m.sentMu.Lock()
	defer m.sentMu.Unlock()
	out := make([]*MCPMessage, len(m.sent))
	copy(out, m.sent)
	return out
}

func TestMCPClientDefaultCapabilitiesMatchTypeScriptEmptyObject(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{})

	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	if transport.initializeParams.Capabilities.Experimental != nil ||
		transport.initializeParams.Capabilities.Extensions != nil ||
		transport.initializeParams.Capabilities.Roots != nil ||
		transport.initializeParams.Capabilities.Sampling != nil ||
		transport.initializeParams.Capabilities.Elicitation != nil {
		t.Fatalf("default capabilities = %#v, want empty object", transport.initializeParams.Capabilities)
	}
}

func TestMCPClientClientNameFallbacksAndNegotiatedProtocol(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{Name: "DeprecatedMCPServer"})

	if client.clientInfo.Name != "DeprecatedMCPServer" {
		t.Fatalf("client name = %q", client.clientInfo.Name)
	}

	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	if transport.protocolVersion != ProtocolVersion {
		t.Fatalf("negotiated protocolVersion = %q, want %q", transport.protocolVersion, ProtocolVersion)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > ping support > should respond to ping requests with an empty result per MCP spec
func TestMCPClientRespondsToPingRequestWithEmptyResult(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	transport.messages <- &MCPMessage{JSONRpc: "2.0", ID: "server-ping-1", Method: "ping"}

	deadline := time.After(time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for ping response")
		default:
		}
		for _, msg := range transport.sentMessages() {
			if msg.ID == "server-ping-1" {
				if msg.Error != nil {
					t.Fatalf("ping response error = %#v", msg.Error)
				}
				var result map[string]interface{}
				if err := json.Unmarshal(msg.Result, &result); err != nil {
					t.Fatalf("ping result unmarshal error = %v, raw=%s", err, string(msg.Result))
				}
				if len(result) != 0 {
					t.Fatalf("ping result = %#v, want empty object", result)
				}
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
}

func TestMCPClientDoesNotRespondToPingNotification(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	before := len(transport.sentMessages())
	transport.messages <- &MCPMessage{JSONRpc: "2.0", Method: "ping"}
	time.Sleep(20 * time.Millisecond)
	after := len(transport.sentMessages())
	if after != before {
		t.Fatalf("sent message count after ping notification = %d, want %d", after, before)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should expose MCP tool metadata on dynamic tools
// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should expose MCP Apps metadata on tools
func TestMCPToolConverterMetadataIncludesClientNameAndApp(t *testing.T) {
	client := NewMCPClient(newMockTransport(), MCPClientConfig{ClientName: "MyMCPClient"})
	client.serverInfo = ServerInfo{Name: "test-server", Version: "1.0.0"}

	converter := NewMCPToolConverter(client)
	mcpTool := MCPTool{
		Name:        "showDashboard",
		Description: "Show dashboard",
		InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"topic": map[string]interface{}{"type": "string"}}},
		Meta: map[string]interface{}{"ui": map[string]interface{}{
			"resourceUri": "ui://ai-sdk-e2e/dashboard",
			"visibility":  []interface{}{"model", "app"},
		}},
	}
	dynamic, err := converter.convertTool(mcpTool, nil)
	if err != nil {
		t.Fatalf("convertTool error: %v", err)
	}
	typed, err := converter.convertTool(mcpTool, &MCPToolSchema{InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"topic": map[string]interface{}{"type": "string"}}}})
	if err != nil {
		t.Fatalf("convertTool (typed) error: %v", err)
	}

	// In TS, tools.showDashboard.metadata is exactly (the app block carries the
	// resource URI, the visibility and the MCP App mime type), the same for
	// dynamic and typed tools.
	want := `{"app":{"mimeType":"text/html;profile=mcp-app","resourceUri":"ui://ai-sdk-e2e/dashboard","visibility":["model","app"]},"clientName":"MyMCPClient","toolName":"showDashboard"}`
	for name, tool := range map[string]types.Tool{"dynamic": dynamic, "typed": typed} {
		got, _ := json.Marshal(tool.Metadata)
		var g, w interface{}
		_ = json.Unmarshal(got, &g)
		_ = json.Unmarshal([]byte(want), &w)
		if !reflect.DeepEqual(g, w) {
			t.Fatalf("%s Metadata = %s\nwant %s", name, got, want)
		}
		if !reflect.DeepEqual(tool.ProviderMetadata["mcp"], tool.Metadata) {
			t.Fatalf("%s ProviderMetadata[mcp] = %#v differs from Metadata %#v", name, tool.ProviderMetadata["mcp"], tool.Metadata)
		}
	}
	if !reflect.DeepEqual(dynamic.Metadata, typed.Metadata) {
		t.Fatalf("dynamic Metadata %#v != typed Metadata %#v", dynamic.Metadata, typed.Metadata)
	}

	// A tool without _meta.ui has exactly {clientName, toolName}.
	plain, err := converter.convertTool(MCPTool{Name: "mock-tool", InputSchema: map[string]interface{}{"type": "object"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plain.Metadata, map[string]interface{}{"clientName": "MyMCPClient", "toolName": "mock-tool"}) {
		t.Fatalf("plain Metadata = %#v", plain.Metadata)
	}
}

func TestMCPClient_CallToolResourcesAndPrompts(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{
		ClientName:    "test-client",
		ClientVersion: "1.0.0",
	})

	ctx := context.Background()
	if err := client.Connect(ctx); err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer client.Close() //nolint:errcheck

	toolRes, err := client.CallTool(ctx, "test-tool", map[string]interface{}{"input": "x"})
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if len(toolRes.Content) != 1 || toolRes.Content[0].Text != "tool-ok" {
		t.Fatalf("CallTool content = %#v", toolRes.Content)
	}

	resources, err := client.ListResources(ctx)
	if err != nil {
		t.Fatalf("ListResources failed: %v", err)
	}
	if len(resources) != 1 || resources[0].Name != "r1" {
		t.Fatalf("ListResources = %#v", resources)
	}

	resource, err := client.ReadResource(ctx, "file://r1.txt")
	if err != nil {
		t.Fatalf("ReadResource failed: %v", err)
	}
	if len(resource.Contents) != 1 || resource.Contents[0].Text != "hello" {
		t.Fatalf("ReadResource contents = %#v", resource.Contents)
	}

	prompts, err := client.ListPrompts(ctx)
	if err != nil {
		t.Fatalf("ListPrompts failed: %v", err)
	}
	if len(prompts) != 1 || prompts[0].Name != "p1" {
		t.Fatalf("ListPrompts = %#v", prompts)
	}

	prompt, err := client.GetPrompt(ctx, "p1", nil)
	if err != nil {
		t.Fatalf("GetPrompt failed: %v", err)
	}
	if len(prompt.Messages) != 1 || prompt.Messages[0].Content.Text != "hello" {
		t.Fatalf("GetPrompt messages = %#v", prompt.Messages)
	}

	if client.ServerCapabilities().Tools == nil {
		t.Fatalf("ServerCapabilities() not populated: %#v", client.ServerCapabilities())
	}
}

func (m *mockTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	select {
	case msg, ok := <-m.messages:
		if !ok {
			return nil, context.Canceled
		}
		return msg, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should return serializable tool definitions via listTools()
func TestGetSerializableTools(t *testing.T) {
	// Create client with mock transport
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{
		ClientName:    "test-client",
		ClientVersion: "1.0.0",
	})

	ctx := context.Background()

	// Connect and initialize
	if err := client.Connect(ctx); err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer client.Close() //nolint:errcheck

	// Test GetSerializableTools
	result, err := client.GetSerializableTools(ctx)
	if err != nil {
		t.Fatalf("GetSerializableTools failed: %v", err)
	}

	// Verify result is not nil
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	// Verify tools are present
	if len(result.Tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(result.Tools))
	}

	// Verify tool details
	tool := result.Tools[0]
	if tool.Name != "test-tool" {
		t.Errorf("expected tool name 'test-tool', got '%s'", tool.Name)
	}
	if tool.Description != "A test tool" {
		t.Errorf("expected description 'A test tool', got '%s'", tool.Description)
	}

	// Verify pagination cursor
	if result.NextCursor != "next-page-cursor" {
		t.Errorf("expected NextCursor 'next-page-cursor', got '%s'", result.NextCursor)
	}
	if client.ServerInstructions() != "Use the test tools carefully." {
		t.Errorf("expected server instructions to be preserved, got %q", client.ServerInstructions())
	}

	// Test serialization
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("failed to marshal result: %v", err)
	}

	// Test deserialization
	var deserialized ListToolsResult
	if err := json.Unmarshal(data, &deserialized); err != nil {
		t.Fatalf("failed to unmarshal result: %v", err)
	}

	// Verify deserialized data matches original
	if len(deserialized.Tools) != len(result.Tools) {
		t.Errorf("deserialized tools count mismatch: expected %d, got %d",
			len(result.Tools), len(deserialized.Tools))
	}
	if deserialized.NextCursor != result.NextCursor {
		t.Errorf("deserialized NextCursor mismatch: expected '%s', got '%s'",
			result.NextCursor, deserialized.NextCursor)
	}

	// TS "should return serializable tool definitions via listTools()": the
	// default two-tool mock server, definitions with description and
	// inputSchema, and a JSON round trip.
	t.Run("the TS input: two tools with description and inputSchema, JSON-serializable", func(t *testing.T) {
		tsClient := tsConnect(t, newTSMockTransport(), MCPClientConfig{})
		defs, err := tsClient.GetSerializableTools(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(defs.Tools) != 2 {
			t.Fatalf("tools = %d, want 2", len(defs.Tools))
		}
		first := defs.Tools[0]
		if first.Name != "mock-tool" || first.Description != "A mock tool for testing" ||
			!reflect.DeepEqual(first.InputSchema, map[string]interface{}{"type": "object", "properties": map[string]interface{}{"foo": map[string]interface{}{"type": "string"}}}) {
			t.Fatalf("first tool = %#v", first)
		}
		if defs.Tools[1].Name != "mock-tool-no-args" {
			t.Fatalf("second tool = %q", defs.Tools[1].Name)
		}
		raw, err := json.Marshal(defs)
		if err != nil {
			t.Fatal(err)
		}
		var parsed struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Tools) != 2 || parsed.Tools[0].Name != "mock-tool" {
			t.Fatalf("round trip = %s, %v", raw, err)
		}
	})
}

func TestGetSerializableToolsNotInitialized(t *testing.T) {
	// Create client without connecting
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{
		ClientName:    "test-client",
		ClientVersion: "1.0.0",
	})

	ctx := context.Background()

	// Try to call GetSerializableTools without initializing
	_, err := client.GetSerializableTools(ctx)
	if err == nil {
		t.Fatal("expected error when calling GetSerializableTools without initialization")
	}

	if err.Error() != "Attempted to send a request from a closed client" {
		t.Errorf("unexpected error message: %s", err.Error())
	}
}

func TestGetSerializableToolsVsListTools(t *testing.T) {
	// Create client with mock transport
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{
		ClientName:    "test-client",
		ClientVersion: "1.0.0",
	})

	ctx := context.Background()

	// Connect and initialize
	if err := client.Connect(ctx); err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer client.Close() //nolint:errcheck

	// Get serializable tools
	serializableResult, err := client.GetSerializableTools(ctx)
	if err != nil {
		t.Fatalf("GetSerializableTools failed: %v", err)
	}

	// Get tools using ListTools
	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}

	// Verify both return the same tools
	if len(serializableResult.Tools) != len(tools) {
		t.Errorf("tool count mismatch: GetSerializableTools=%d, ListTools=%d",
			len(serializableResult.Tools), len(tools))
	}

	// Verify tool names match
	for i, tool := range tools {
		if tool.Name != serializableResult.Tools[i].Name {
			t.Errorf("tool name mismatch at index %d: expected '%s', got '%s'",
				i, serializableResult.Tools[i].Name, tool.Name)
		}
	}

	// GetSerializableTools should have pagination info, ListTools doesn't expose it
	if serializableResult.NextCursor == "" {
		t.Error("GetSerializableTools should include NextCursor for pagination")
	}
}

// pagedToolsTransport serves tools/list across two pages, keyed by the
// requested cursor, for testing ConvertToGoAITools' full pagination fetch
// (TS MCPClient.tools(), hash 1175434).
type pagedToolsTransport struct {
	messages  chan *MCPMessage
	connected bool
	mu        sync.Mutex
	cursors   []string
}

func newPagedToolsTransport() *pagedToolsTransport {
	return &pagedToolsTransport{messages: make(chan *MCPMessage, 10)}
}

func (t *pagedToolsTransport) Connect(ctx context.Context) error { t.connected = true; return nil }
func (t *pagedToolsTransport) Close() error {
	t.connected = false
	if t.messages != nil {
		close(t.messages)
	}
	return nil
}
func (t *pagedToolsTransport) IsConnected() bool           { return t.connected }
func (t *pagedToolsTransport) SetProtocolVersion(_ string) {}

func (t *pagedToolsTransport) Send(ctx context.Context, msg *MCPMessage) error {
	switch msg.Method {
	case "initialize":
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		result := InitializeResult{ProtocolVersion: ProtocolVersion, Capabilities: ServerCapabilities{Tools: &ToolsCapability{}, Resources: &ResourcesCapability{}, Prompts: &PromptsCapability{}}, ServerInfo: ServerInfo{Name: "paged-server", Version: "1.0.0"}}
		data, _ := json.Marshal(result)
		response.Result = data
		t.messages <- response
	case "tools/list":
		var params ListToolsParams
		_ = json.Unmarshal(msg.Params, &params)
		t.mu.Lock()
		t.cursors = append(t.cursors, params.Cursor)
		t.mu.Unlock()

		var result ListToolsResult
		switch params.Cursor {
		case "":
			result = ListToolsResult{
				Tools:      []MCPTool{{Name: "tool-page-1", InputSchema: map[string]interface{}{"type": "object"}}},
				NextCursor: "page-2",
			}
		case "page-2":
			result = ListToolsResult{
				Tools: []MCPTool{{Name: "tool-page-2", InputSchema: map[string]interface{}{"type": "object"}}},
			}
		}
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		data, _ := json.Marshal(result)
		response.Result = data
		t.messages <- response
	}
	return nil
}

func (t *pagedToolsTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	select {
	case msg, ok := <-t.messages:
		if !ok {
			return nil, context.Canceled
		}
		return msg, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should return tools from all paginated tool list responses
func TestConvertToGoAIToolsFetchesAllPaginatedPages(t *testing.T) {
	transport := newPagedToolsTransport()
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	tools, err := GetMCPToolsForAgent(context.Background(), client)
	if err != nil {
		t.Fatalf("GetMCPToolsForAgent failed: %v", err)
	}
	if len(tools) != 2 {
		t.Fatalf("tools = %#v, want 2 tools across both pages", tools)
	}
	// TS asserts the order: Object.keys(tools) is [first-page-tool, second-page-tool].
	if tools[0].Name != "tool-page-1" || tools[1].Name != "tool-page-2" {
		t.Fatalf("tool names = [%s %s], want [tool-page-1 tool-page-2] in page order", tools[0].Name, tools[1].Name)
	}

	transport.mu.Lock()
	cursors := append([]string(nil), transport.cursors...)
	transport.mu.Unlock()
	if len(cursors) != 2 || cursors[0] != "" || cursors[1] != "page-2" {
		t.Fatalf("cursors seen = %#v, want [\"\", \"page-2\"]", cursors)
	}
}

// retryableCallTransport fails the first failFirstN "tools/call" attempts at
// the transport level (simulating a connection error), then succeeds. Used to
// exercise MCPClientConfig.MaxRetries (TS mcp-client.ts callToolWithRetry,
// hash 8c616f0).
type retryableCallTransport struct {
	messages     chan *MCPMessage
	connected    bool
	mu           sync.Mutex
	callAttempts int
	failFirstN   int
	failErr      error
}

func newRetryableCallTransport(failFirstN int, failErr error) *retryableCallTransport {
	return &retryableCallTransport{messages: make(chan *MCPMessage, 10), failFirstN: failFirstN, failErr: failErr}
}

func (t *retryableCallTransport) Connect(ctx context.Context) error { t.connected = true; return nil }
func (t *retryableCallTransport) Close() error {
	t.connected = false
	if t.messages != nil {
		close(t.messages)
	}
	return nil
}
func (t *retryableCallTransport) IsConnected() bool           { return t.connected }
func (t *retryableCallTransport) SetProtocolVersion(_ string) {}

func (t *retryableCallTransport) Send(ctx context.Context, msg *MCPMessage) error {
	switch msg.Method {
	case "initialize":
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		result := InitializeResult{ProtocolVersion: ProtocolVersion, Capabilities: ServerCapabilities{Tools: &ToolsCapability{}, Resources: &ResourcesCapability{}, Prompts: &PromptsCapability{}}, ServerInfo: ServerInfo{Name: "retry-server", Version: "1.0.0"}}
		data, _ := json.Marshal(result)
		response.Result = data
		t.messages <- response
	case "tools/call":
		t.mu.Lock()
		t.callAttempts++
		attempt := t.callAttempts
		t.mu.Unlock()
		if attempt <= t.failFirstN {
			return t.failErr
		}
		response := &MCPMessage{JSONRpc: "2.0", ID: msg.ID}
		result := CallToolResult{Content: []ToolResultContent{{Type: "text", Text: "ok"}}}
		data, _ := json.Marshal(result)
		response.Result = data
		t.messages <- response
	}
	return nil
}

func (t *retryableCallTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	select {
	case msg, ok := <-t.messages:
		if !ok {
			return nil, context.Canceled
		}
		return msg, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (t *retryableCallTransport) attempts() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.callAttempts
}

// TestCallToolRetriesTransientTransportFailures mirrors TS mcp-client.test.ts
// "should retry network-style tool call failures when maxRetries is
// configured".
func TestCallToolRetriesTransientTransportFailures(t *testing.T) {
	transport := newRetryableCallTransport(1, fmt.Errorf("dial tcp 127.0.0.1:1234: connect: %w", syscall.ECONNREFUSED))
	client := NewMCPClient(transport, MCPClientConfig{MaxRetries: 1})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	result, err := client.CallTool(context.Background(), "retry-tool", nil)
	if err != nil {
		t.Fatalf("CallTool failed after retry: %v", err)
	}
	if len(result.Content) != 1 || result.Content[0].Text != "ok" {
		t.Fatalf("result = %#v", result)
	}
	if transport.attempts() != 2 {
		t.Fatalf("attempts = %d, want 2 (1 failure + 1 retry)", transport.attempts())
	}
}

// TestCallToolDoesNotRetryByDefault mirrors TS mcp-client.test.ts "should not
// retry tool calls by default".
func TestCallToolDoesNotRetryByDefault(t *testing.T) {
	transport := newRetryableCallTransport(1, fmt.Errorf("dial tcp 127.0.0.1:1234: connect: %w", syscall.ECONNREFUSED))
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	if _, err := client.CallTool(context.Background(), "retry-tool", nil); err == nil {
		t.Fatal("expected CallTool to fail without a retry")
	}
	if transport.attempts() != 1 {
		t.Fatalf("attempts = %d, want 1 (no retry by default)", transport.attempts())
	}
}

// TestConnectRejectsNegativeMaxRetries mirrors TS mcp-client.ts's
// prepareMaxRetries, which throws MCPClientError("maxRetries must be >= 0")
// synchronously from the constructor for a negative maxRetries. Go's
// constructor (NewMCPClient) cannot fail, so the check happens at the first
// fallible call, Connect.
func TestConnectRejectsNegativeMaxRetries(t *testing.T) {
	transport := newRetryableCallTransport(0, nil)
	client := NewMCPClient(transport, MCPClientConfig{MaxRetries: -1})
	err := client.Connect(context.Background())
	if err == nil {
		t.Fatal("expected Connect to reject a negative MaxRetries")
	}
	var mcpErr *MCPClientError
	if !errors.As(err, &mcpErr) {
		t.Fatalf("error = %T, want *MCPClientError", err)
	}
	if transport.connected {
		t.Fatal("transport should not have been connected after validation failure")
	}
}

// TestIsRetryableMCPToolCallError mirrors the retry classification in TS
// mcp-client.ts isRetryableMCPToolCallError and mcp-client.test.ts's "should
// not retry HTTP status codes outside the default retry list" / "should not
// retry invalid argument JSON-RPC errors" / "should not retry auth failures".
func TestIsRetryableMCPToolCallError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"HTTP 429 is retryable", &MCPClientError{StatusCode: 429}, true},
		{"HTTP 500 is retryable", &MCPClientError{StatusCode: 500}, true},
		{"HTTP 408 is retryable", &MCPClientError{StatusCode: 408}, true},
		{"HTTP 409 is retryable", &MCPClientError{StatusCode: 409}, true},
		{"HTTP 400 is not retryable", &MCPClientError{StatusCode: 400}, false},
		{"HTTP 404 is not retryable", &MCPClientError{StatusCode: 404}, false},
		{"HTTP 401 auth failure is not retryable", &MCPClientError{StatusCode: 401}, false},
		{"JSON-RPC invalid params error is not retryable", &MCPClientError{Code: ErrorCodeInvalidParams, Message: "bad args"}, false},
		{"JSON-RPC tool-not-found error is not retryable", &MCPClientError{Code: ErrorCodeToolNotFound}, false},
		{"connection refused is retryable", fmt.Errorf("dial: %w", syscall.ECONNREFUSED), true},
		{"connection reset is retryable", fmt.Errorf("read: %w", syscall.ECONNRESET), true},
		{"generic error is not retryable", fmt.Errorf("boom"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRetryableMCPToolCallError(tc.err); got != tc.want {
				t.Fatalf("isRetryableMCPToolCallError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestMCPClientListResourceTemplates ports the intent of TS's
// listResourceTemplates coverage (mcp-client.ts): the client sends
// `resources/templates/list` and returns the server's resourceTemplates.
func TestMCPClientListResourceTemplates(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{})

	ctx := context.Background()
	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	result, err := client.ListResourceTemplates(ctx)
	if err != nil {
		t.Fatalf("ListResourceTemplates failed: %v", err)
	}
	if len(result.ResourceTemplates) != 1 || result.ResourceTemplates[0].Name != "t1" ||
		result.ResourceTemplates[0].URITemplate != "file:///{path}" {
		t.Fatalf("ListResourceTemplates result = %#v", result.ResourceTemplates)
	}
}

func TestMCPClientListResourceTemplatesNotInitialized(t *testing.T) {
	client := NewMCPClient(newMockTransport(), MCPClientConfig{})
	if _, err := client.ListResourceTemplates(context.Background()); err == nil {
		t.Fatal("expected error when client is not initialized")
	}
}

// awaitResponseTo polls transport.sentMessages() until a response with the
// given id appears, or fails the test after a short deadline.
func awaitResponseTo(t *testing.T, transport *mockTransport, id interface{}) *MCPMessage {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for response to id=%v", id)
		default:
		}
		for _, msg := range transport.sentMessages() {
			if fmt.Sprint(msg.ID) == fmt.Sprint(id) {
				return msg
			}
		}
		time.Sleep(time.Millisecond)
	}
}

// TestMCPClientElicitationRequestRoundTrip ports the intent of TS
// DefaultMCPClient.onRequestMessage's `elicitation/create` branch
// (mcp-client.ts): a registered OnElicitationRequest handler is invoked with
// the request's message/requestedSchema, and its ElicitResult is sent back
// as the JSON-RPC result.
// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > elicitation support > should handle elicitation requests from the server
func TestMCPClientElicitationRequestRoundTrip(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{Capabilities: ClientCapabilities{Elicitation: map[string]interface{}{}}})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	var gotRequest ElicitationRequest
	client.OnElicitationRequest(func(ctx context.Context, req ElicitationRequest) (ElicitResult, error) {
		gotRequest = req
		return ElicitResult{Action: "accept", Content: map[string]interface{}{"name": "Ada"}}, nil
	})

	transport.messages <- &MCPMessage{
		JSONRpc: "2.0",
		ID:      "elicit-1",
		Method:  "elicitation/create",
		Params:  json.RawMessage(`{"message":"What is your name?","requestedSchema":{"type":"object"}}`),
	}

	response := awaitResponseTo(t, transport, "elicit-1")
	if response.Error != nil {
		t.Fatalf("elicitation response error = %#v", response.Error)
	}
	var result ElicitResult
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("unmarshal elicitation result: %v", err)
	}
	if result.Action != "accept" || result.Content["name"] != "Ada" {
		t.Fatalf("elicitation result = %#v", result)
	}
	if gotRequest.Message != "What is your name?" {
		t.Fatalf("handler request.Message = %q", gotRequest.Message)
	}
	// TS compares the whole params: message and requestedSchema.
	if !reflect.DeepEqual(gotRequest.RequestedSchema, map[string]interface{}{"type": "object"}) {
		t.Fatalf("handler request.RequestedSchema = %#v", gotRequest.RequestedSchema)
	}
	if result.Content["name"] != "Ada" {
		t.Fatalf("answer content = %#v", result.Content)
	}
}

// TestMCPClientElicitationRequestNoHandlerRegistered matches TS: with no
// handler registered, the client responds "Method not found" (-32601).
func TestMCPClientElicitationRequestNoHandlerRegistered(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	transport.messages <- &MCPMessage{
		JSONRpc: "2.0",
		ID:      "elicit-2",
		Method:  "elicitation/create",
		Params:  json.RawMessage(`{"message":"hi","requestedSchema":{}}`),
	}

	response := awaitResponseTo(t, transport, "elicit-2")
	if response.Error == nil || response.Error.Code != ErrorCodeMethodNotFound {
		t.Fatalf("response.Error = %#v, want code %d", response.Error, ErrorCodeMethodNotFound)
	}
}

// TestMCPClientElicitationRequestInvalidParams matches TS: a missing
// "message" field is an invalid params error (-32602).
func TestMCPClientElicitationRequestInvalidParams(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	client.OnElicitationRequest(func(ctx context.Context, req ElicitationRequest) (ElicitResult, error) {
		t.Fatal("handler should not be invoked for invalid params")
		return ElicitResult{}, nil
	})

	transport.messages <- &MCPMessage{
		JSONRpc: "2.0",
		ID:      "elicit-3",
		Method:  "elicitation/create",
		Params:  json.RawMessage(`{"requestedSchema":{}}`),
	}

	response := awaitResponseTo(t, transport, "elicit-3")
	if response.Error == nil || response.Error.Code != ErrorCodeInvalidParams {
		t.Fatalf("response.Error = %#v, want code %d", response.Error, ErrorCodeInvalidParams)
	}
}

// TestMCPClientElicitationRequestHandlerErrorRespondsInternalError matches
// In TS a handler error is reported as -32603 and surfaced via OnError.
func TestMCPClientElicitationRequestHandlerErrorRespondsInternalError(t *testing.T) {
	transport := newMockTransport()
	var onErrMu sync.Mutex
	var onErr error
	client := NewMCPClient(transport, MCPClientConfig{
		OnError: func(err error) {
			onErrMu.Lock()
			onErr = err
			onErrMu.Unlock()
		},
	})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	client.OnElicitationRequest(func(ctx context.Context, req ElicitationRequest) (ElicitResult, error) {
		return ElicitResult{}, fmt.Errorf("handler boom")
	})

	transport.messages <- &MCPMessage{
		JSONRpc: "2.0",
		ID:      "elicit-4",
		Method:  "elicitation/create",
		Params:  json.RawMessage(`{"message":"hi","requestedSchema":{}}`), // TS: requestedSchema must be present (z.unknown() in a zod 4 object)
	}

	response := awaitResponseTo(t, transport, "elicit-4")
	if response.Error == nil || response.Error.Code != ErrorCodeInternalError {
		t.Fatalf("response.Error = %#v, want code %d", response.Error, ErrorCodeInternalError)
	}
	// Matches TS: `error instanceof Error ? error.message : ...` — the
	// handler's actual error message is sent, not a generic fallback.
	if response.Error.Message != "handler boom" {
		t.Fatalf("response.Error.Message = %q, want %q", response.Error.Message, "handler boom")
	}

	deadline := time.After(time.Second)
	for {
		onErrMu.Lock()
		got := onErr
		onErrMu.Unlock()
		if got != nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for OnError callback")
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

// TestMCPClientElicitationRequestInvalidActionRespondsInternalError matches
// TS's ElicitResultSchema.parse(result) validation: an Action outside
// accept/decline/cancel is treated as a handler failure (-32603).
func TestMCPClientElicitationRequestInvalidActionRespondsInternalError(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	client.OnElicitationRequest(func(ctx context.Context, req ElicitationRequest) (ElicitResult, error) {
		return ElicitResult{Action: "not-a-real-action"}, nil
	})

	transport.messages <- &MCPMessage{
		JSONRpc: "2.0",
		ID:      "elicit-5",
		Method:  "elicitation/create",
		Params:  json.RawMessage(`{"message":"hi","requestedSchema":{}}`), // TS: requestedSchema must be present (z.unknown() in a zod 4 object)
	}

	response := awaitResponseTo(t, transport, "elicit-5")
	if response.Error == nil || response.Error.Code != ErrorCodeInternalError {
		t.Fatalf("response.Error = %#v, want code %d", response.Error, ErrorCodeInternalError)
	}
}

// TestMCPClientElicitationHandlerCanMakeNestedClientCall matches TS's
// non-awaited `this.onRequestMessage(message)` dispatch (mcp-client.ts
// transport.onmessage): the handler must not run on the transport's receive
// loop, since a handler that issues its own client call (e.g. to fetch data
// needed to build the elicitation prompt) depends on that same loop to
// deliver the nested call's response. A short RequestTimeoutMS means this
// test fails fast (via a timeout error from the nested call) if handleRequest
// regresses to running inline on the receive loop.
func TestMCPClientElicitationHandlerCanMakeNestedClientCall(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{RequestTimeoutMS: 500})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	nestedCallErrCh := make(chan error, 1)
	client.OnElicitationRequest(func(ctx context.Context, req ElicitationRequest) (ElicitResult, error) {
		_, err := client.ListResourceTemplates(ctx)
		nestedCallErrCh <- err
		return ElicitResult{Action: "accept"}, nil
	})

	transport.messages <- &MCPMessage{
		JSONRpc: "2.0",
		ID:      "elicit-6",
		Method:  "elicitation/create",
		Params:  json.RawMessage(`{"message":"hi","requestedSchema":{}}`), // TS: requestedSchema must be present (z.unknown() in a zod 4 object)
	}

	select {
	case err := <-nestedCallErrCh:
		if err != nil {
			t.Fatalf("nested ListResourceTemplates call from elicitation handler failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for nested call inside elicitation handler (handler is blocking the receive loop)")
	}

	response := awaitResponseTo(t, transport, "elicit-6")
	if response.Error != nil {
		t.Fatalf("elicitation response error = %#v", response.Error)
	}
}

// TestMCPClientElicitationRequestUnsupportedMethodRespondsMethodNotFound
// matches TS: any server->client request method other than ping/
// elicitation/create is rejected with -32601.
func TestMCPClientElicitationRequestUnsupportedMethodRespondsMethodNotFound(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	transport.messages <- &MCPMessage{
		JSONRpc: "2.0",
		ID:      "unsupported-1",
		Method:  "roots/list",
	}

	response := awaitResponseTo(t, transport, "unsupported-1")
	if response.Error == nil || response.Error.Code != ErrorCodeMethodNotFound {
		t.Fatalf("response.Error = %#v, want code %d", response.Error, ErrorCodeMethodNotFound)
	}
}

// TestCallToolRetryExhaustionKeepsLastErrorAsCause mirrors TS
// createRetryError: the MCPClientError that reports exhausted retries carries
// the last attempt's error as its cause.
func TestCallToolRetryExhaustionKeepsLastErrorAsCause(t *testing.T) {
	transport := newRetryableCallTransport(2, fmt.Errorf("dial tcp 127.0.0.1:1234: connect: %w", syscall.ECONNREFUSED))
	client := NewMCPClient(transport, MCPClientConfig{MaxRetries: 1})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	_, err := client.CallTool(context.Background(), "retry-tool", nil)
	var mcpErr *MCPClientError
	if !errors.As(err, &mcpErr) || !strings.Contains(mcpErr.Message, "Failed after 2 attempts") {
		t.Fatalf("err = %v, want MCPClientError Failed after 2 attempts", err)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("err = %v, want the last attempt's error as cause", err)
	}
}

// emptyCursorTransport answers tools/list with nextCursor "" on the first
// page; TS continues while nextCursor != null, sending cursor: "" next.
type emptyCursorTransport struct {
	*pagedToolsTransport
	raw []string
}

func (t *emptyCursorTransport) Send(ctx context.Context, msg *MCPMessage) error {
	if msg.Method != "tools/list" {
		return t.pagedToolsTransport.Send(ctx, msg)
	}
	t.mu.Lock()
	t.raw = append(t.raw, string(msg.Params))
	n := len(t.raw)
	t.mu.Unlock()
	body := `{"tools":[{"name":"p1","inputSchema":{"type":"object"}}],"nextCursor":""}`
	if n > 1 {
		body = `{"tools":[{"name":"p2","inputSchema":{"type":"object"}}]}`
	}
	t.messages <- &MCPMessage{JSONRpc: "2.0", ID: msg.ID, Result: json.RawMessage(body)}
	return nil
}

func TestListAllToolsContinuesOnEmptyStringNextCursor(t *testing.T) {
	transport := &emptyCursorTransport{pagedToolsTransport: newPagedToolsTransport()}
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close() //nolint:errcheck

	tools, err := client.ListAllTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 || tools[0].Name != "p1" || tools[1].Name != "p2" {
		t.Fatalf("tools = %#v, want p1,p2", tools)
	}
	transport.mu.Lock()
	defer transport.mu.Unlock()
	if len(transport.raw) != 2 || !strings.Contains(transport.raw[1], `"cursor":""`) {
		t.Fatalf("raw params = %v, want second request to carry cursor \"\"", transport.raw)
	}
}
