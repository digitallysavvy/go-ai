package mcp

import (
	"strings"
	"testing"
)

// TS mcp-events.test.ts 'accepts servers that declare events under
// capabilities.extensions' (cab85298ef, SEP-3415).
func TestR100toolsbEventsAcceptExtensionsCapability(t *testing.T) {
	tr := newEventsTransport()
	tr.eventsCaps = map[string]interface{}{
		"extensions": map[string]interface{}{MCPEventsExtensionName: map[string]interface{}{}},
	}
	client := connectEventsClient(t, tr, &MCPEventsConfig{Store: newMemEventStore()})
	res, err := client.ExperimentalEvents().List(t.Context(), ListEventsOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("events = %d", len(res.Events))
	}
}

// An extensions map without the events entry, or with a null entry, is not
// events support (TS `extensions?.[name] == null`).
func TestR100toolsbEventsRejectOtherExtensions(t *testing.T) {
	for name, ext := range map[string]map[string]interface{}{
		"other extension": {"io.example/other": map[string]interface{}{}},
		"null entry":      {MCPEventsExtensionName: nil},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newEventsTransport()
			tr.eventsCaps = map[string]interface{}{"extensions": ext}
			client := connectEventsClient(t, tr, &MCPEventsConfig{Store: newMemEventStore()})
			_, err := client.ExperimentalEvents().List(t.Context(), ListEventsOptions{})
			if err == nil || !strings.Contains(err.Error(), "Server does not support events") {
				t.Fatalf("err = %v", err)
			}
			if tr.count("events/list") != 0 {
				t.Fatal("request sent")
			}
		})
	}
}

// TS ServerCapabilitiesSchema `extensions: z.optional(z.record(...))`: a
// non-object extensions value fails the initialize result.
func TestR100toolsbServerCapabilitiesExtensionsMustBeObject(t *testing.T) {
	tr := newEventsTransport()
	tr.eventsCaps = map[string]interface{}{"extensions": "nope"}
	c := NewMCPClient(tr, MCPClientConfig{})
	if err := c.Connect(t.Context()); err == nil {
		_ = c.Close()
		t.Fatal("connect accepted a string extensions capability")
	}
}

// TS mcp-http-transport.test.ts 'should send Mcp-Name on events requests that
// carry a name' (cab85298ef); events/poll and events/stream carry it too
// (MCP_NAME_PARAM_METHODS).
func TestR100toolsbHTTPSendsMcpNameOnEventsRequests(t *testing.T) {
	cases := []struct {
		method string
		params map[string]interface{}
		want   string
	}{
		{"events/list", map[string]interface{}{}, ""},
		{"events/subscribe", map[string]interface{}{"name": "incident.created"}, "incident.created"},
		{"events/unsubscribe", map[string]interface{}{"name": "incident.created"}, "incident.created"},
		{"events/poll", map[string]interface{}{"name": "incident.created"}, "incident.created"},
		{"events/stream", map[string]interface{}{"name": "incident.created"}, "incident.created"},
	}
	for i, tc := range cases {
		msg, _ := CreateRequest(i+1, tc.method, tc.params)
		h := postAndCaptureHeaders(t, LatestProtocolVersion, nil, msg)
		if h.Get("Mcp-Method") != tc.method || h.Get("Mcp-Name") != tc.want {
			t.Fatalf("%s: headers = %v", tc.method, h)
		}
		if _, present := h["Mcp-Name"]; present != (tc.want != "") {
			t.Fatalf("%s: Mcp-Name presence = %v", tc.method, present)
		}
	}
}

// TS mcp-event-webhook.test.ts 'accepts a per-message webhook-id that differs
// from the eventId' (cab85298ef).
func TestR100toolsbWebhookAcceptsPerMessageID(t *testing.T) {
	h := newWebhookHarness(t)
	if code := h.do(signedEventRequest(h.sub, testEvent, "msg_2KWPBgLlAfxdpx2AI54pPJ85f4W")); code != 204 {
		t.Fatalf("status = %d, want 204", code)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.events != 1 {
		t.Fatalf("OnEvent calls = %d, want 1", h.events)
	}
}

// A nil slice of tool definitions is an empty list of tools (an MCP server
// without tools lists a nil slice), not JSON null; an untyped nil stays
// invalid like TS undefined.
func TestR100toolsbCreateMCPToolsNilSliceIsEmpty(t *testing.T) {
	for name, definitions := range map[string]interface{}{
		"nil []MCPTool":                []MCPTool(nil),
		"nil []interface{}":            []interface{}(nil),
		"nil []map[string]interface{}": []map[string]interface{}(nil),
		"empty []MCPTool":              []MCPTool{},
		"empty JSON array":             []byte(`[]`),
		"empty []interface{}":          []interface{}{},
	} {
		tools, err := CreateMCPTools(definitions)
		if err != nil || len(tools) != 0 {
			t.Errorf("%s: tools=%v err=%v", name, tools, err)
		}
	}
	for name, definitions := range map[string]interface{}{"untyped nil": nil, "JSON null": []byte(`null`), "empty bytes": []byte(nil)} {
		if _, err := CreateMCPTools(definitions); err == nil || !strings.Contains(err.Error(), "Invalid MCP tool definitions") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// The request id in "SSE stream ended before the response for request <id>" is
// a JS number in a template string: 1e21 prints as 1e+21, 0.5 as 0.5.
func TestR100toolsbSSERequestIDTextIsAJSNumber(t *testing.T) {
	for id, want := range map[interface{}]string{
		float64(7): "7", 0.5: "0.5", 1e21: "1e+21", 12345678: "12345678", "abc": "abc",
	} {
		if got := mcpSSERequestIDText(id); got != want {
			t.Errorf("%v: %q, want %q", id, got, want)
		}
	}
}
