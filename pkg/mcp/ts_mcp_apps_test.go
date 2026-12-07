package mcp

import (
	"reflect"
	"testing"
)

// TS: packages/mcp/src/tool/mcp-apps.test.ts :: MCP Apps helpers > reads text MCP App resources
func TestTSMCPAppsReadsTextMCPAppResources(t *testing.T) {
	tr := newTSMockTransport()
	tr.resourceContents = []map[string]interface{}{{
		"uri":      "ui://ai-sdk-e2e/dashboard",
		"mimeType": MCPAppMimeType,
		"text":     "<!doctype html><html></html>",
		"_meta":    map[string]interface{}{"ui": map[string]interface{}{"prefersBorder": true}},
	}}
	client := tsConnect(t, tr, MCPClientConfig{Capabilities: MCPAppClientCapabilities()})

	got, err := ReadMCPAppResource(t.Context(), client, "ui://ai-sdk-e2e/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	want := MCPAppResource{
		URI:      "ui://ai-sdk-e2e/dashboard",
		MimeType: "text/html;profile=mcp-app",
		HTML:     "<!doctype html><html></html>",
		Meta:     map[string]interface{}{"prefersBorder": true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resource = %#v, want %#v", got, want)
	}
}

// TS: packages/mcp/src/tool/mcp-apps.test.ts :: MCP Apps helpers > calls app-visible tools through the MCP client
func TestTSMCPAppsCallsAppVisibleToolsThroughClient(t *testing.T) {
	tr := newTSMockTransport()
	tr.tools = []MCPTool{{
		Name:        "refreshDashboardData",
		Description: "Refresh dashboard data",
		InputSchema: map[string]interface{}{"type": "object"},
		Meta: map[string]interface{}{"ui": map[string]interface{}{
			"resourceUri": "ui://ai-sdk-e2e/dashboard",
			"visibility":  []interface{}{"app"},
		}},
	}}
	tr.toolCallResults["refreshDashboardData"] = map[string]interface{}{
		"content":           []interface{}{map[string]interface{}{"type": "text", "text": "Refreshed"}},
		"structuredContent": map[string]interface{}{"ok": true},
	}
	client := tsConnect(t, tr, MCPClientConfig{})

	res, err := client.CallTool(t.Context(), "refreshDashboardData", map[string]interface{}{"reason": "test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) != 1 || res.Content[0].Type != "text" || res.Content[0].Text != "Refreshed" || res.IsError {
		t.Fatalf("result = %#v", res)
	}
	if !reflect.DeepEqual(res.StructuredContent, map[string]interface{}{"ok": true}) {
		t.Fatalf("structuredContent = %#v", res.StructuredContent)
	}
}
