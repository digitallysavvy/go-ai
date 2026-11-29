package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

// TS commonHeaders spreads the per-request headers before the protocol version
// and appends the ai-sdk User-Agent suffix to whatever User-Agent is there.
func TestR100toolsbHTTPPerRequestHeadersCannotOverrideProtocolVersion(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	tr := NewHTTPTransport(HTTPTransportConfig{URL: srv.URL})
	tr.connected = true
	msg, _ := CreateRequest(1, "tools/call", nil)
	err := tr.SendWithHeaders(t.Context(), msg, map[string]string{
		"mcp-protocol-version": "1999-01-01",
		"User-Agent":           "custom/1",
		"X-Extra":              "kept",
	})
	if err != nil {
		t.Fatal(err)
	}
	if v := got.Get("mcp-protocol-version"); v != LatestProtocolVersion {
		t.Fatalf("protocol version = %q", v)
	}
	if ua := got.Get("User-Agent"); !strings.HasPrefix(ua, "custom/1 ai-sdk/") {
		t.Fatalf("User-Agent = %q", ua)
	}
	if got.Get("X-Extra") != "kept" {
		t.Fatal("extra header dropped")
	}
}

// TS CallToolResultSchema: isError is z.boolean().default(false).optional(),
// which rejects null; only a result that also carries toolResult parses (the
// loose arm).
func TestR100toolsbCallToolResultNullIsErrorRejected(t *testing.T) {
	for _, tc := range []struct {
		result string
		ok     bool
	}{
		{`{"resultType":"complete","content":[],"isError":null}`, false},
		{`{"resultType":"complete","structuredContent":{"a":1},"isError":null}`, false},
		{`{"resultType":"complete","content":[],"isError":null,"toolResult":1}`, true},
		{`{"resultType":"complete","content":[],"isError":false}`, true},
	} {
		c, _ := r85toolsSetup(t, tc.result)
		_, err := c.CallTool(t.Context(), "deploy", nil)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok %v", tc.result, err, tc.ok)
		}
	}
}

// TS PromptMessageSchema and its content schemas are loose objects, and
// ResultSchema carries _meta: the keys a server adds to a prompt message or
// content block (annotations, _meta) and a list result's _meta survive.
func TestR100toolsbPromptAndListResultsKeepLooseKeys(t *testing.T) {
	c, _ := r85toolsSetup(t,
		`{"resultType":"complete","messages":[{"role":"user","note":1,"content":{"type":"text","text":"hi","annotations":{"audience":["user"]},"_meta":{"k":"v"}}}]}`,
		`{"resultType":"complete","prompts":[],"_meta":{"page":"1"}}`,
	)
	got, err := c.GetPrompt(t.Context(), "p", nil)
	if err != nil {
		t.Fatal(err)
	}
	msg := got.Messages[0]
	if msg.Extra["note"] != float64(1) {
		t.Fatalf("message extra = %v", msg.Extra)
	}
	if _, ok := msg.Content.Extra["annotations"].(map[string]interface{}); !ok || msg.Content.Extra["_meta"] == nil {
		t.Fatalf("content extra = %v", msg.Content.Extra)
	}
	out, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"annotations":{"audience":["user"]}`) || !strings.Contains(string(out), `"note":1`) {
		t.Fatalf("marshaled message = %s", out)
	}
	list, err := c.ListPromptsWithCursor(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if list.Meta["page"] != "1" {
		t.Fatalf("list meta = %v", list.Meta)
	}
}

// TS ResourceSchema.size is z.number(): a resource whose size is not an
// integer does not fail the list.
func TestR100toolsbResourceSizeAcceptsAnyNumber(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int64
	}{
		{`{"uri":"u","name":"n","size":42}`, 42},
		{`{"uri":"u","name":"n","size":1e3}`, 1000},
		{`{"uri":"u","name":"n","size":5.0}`, 5},
		{`{"uri":"u","name":"n","size":1.5}`, -1},
		{`{"uri":"u","name":"n","size":1e21}`, -1},
		{`{"uri":"u","name":"n"}`, -1},
	} {
		var r MCPResource
		if err := json.Unmarshal([]byte(tc.in), &r); err != nil {
			t.Fatalf("%s: %v", tc.in, err)
		}
		if tc.want < 0 && r.Size != nil || tc.want >= 0 && (r.Size == nil || *r.Size != tc.want) {
			t.Fatalf("%s: size = %v", tc.in, r.Size)
		}
	}
}

// TS completion.total is z.number().int(): 5.0 and 1e2 parse to integers.
func TestR100toolsbCompletionTotalAcceptsIntegralNumbers(t *testing.T) {
	for in, want := range map[string]int{`{"values":["a"],"total":5.0}`: 5, `{"values":[],"total":1e2}`: 100, `{"values":[],"total":7}`: 7} {
		var c CompleteResultCompletion
		if err := json.Unmarshal([]byte(in), &c); err != nil || c.Total == nil || *c.Total != want {
			t.Fatalf("%s: %+v %v", in, c, err)
		}
	}
	var c CompleteResultCompletion
	if err := json.Unmarshal([]byte(`{"values":[]}`), &c); err != nil || c.Total != nil {
		t.Fatalf("absent total: %+v %v", c, err)
	}
}

// TS mcp-http-transport.test.ts 204 'should reject a tool call when its SSE
// response %s before a JSON-RPC response': the client's callTool rejects with
// an MCPClientError instead of hanging.
func TestR100toolsbToolCallRejectsWhenSSEEndsBeforeResponse(t *testing.T) {
	for _, mode := range []string{"ends cleanly", "breaks off"} {
		t.Run(mode, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				var msg MCPMessage
				_ = json.NewDecoder(r.Body).Decode(&msg)
				switch msg.Method {
				case "initialize":
					w.Header().Set("Content-Type", "application/json")
					id, _ := json.Marshal(msg.ID)
					_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"result":{"protocolVersion":"` + LatestLegacyProtocolVersion + `","capabilities":{"tools":{}},"serverInfo":{"name":"test-server","version":"1.0.0"}}}`))
				case "notifications/initialized":
					w.WriteHeader(http.StatusAccepted)
				default:
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte(": keep-alive\n\n"))
					w.(http.Flusher).Flush()
					<-release
					if mode == "breaks off" {
						panic(http.ErrAbortHandler)
					}
				}
			}))
			defer srv.Close()
			off := false
			c := NewMCPClient(NewHTTPTransport(HTTPTransportConfig{URL: srv.URL, OnError: func(error) {}}), MCPClientConfig{ProtocolVersionDiscovery: &off})
			if err := c.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer c.Close() //nolint:errcheck
			errc := make(chan error, 1)
			go func() {
				_, err := c.CallTool(t.Context(), "echo", map[string]interface{}{})
				errc <- err
			}()
			time.Sleep(100 * time.Millisecond)
			close(release)
			select {
			case err := <-errc:
				var ce *MCPClientError
				if !errors.As(err, &ce) {
					t.Fatalf("err = %#v, want an MCPClientError", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("callTool hung")
			}
		})
	}
}

// TS mcp-http-transport.test.ts 951 'should expose HTTP status, URL, and
// response body on 404 from POST': the error the send rejects with is also
// reported through OnError.
func TestR100toolsbPOST404ExposesStatusURLAndBody(t *testing.T) {
	var captured error
	transport := NewHTTPTransport(HTTPTransportConfig{
		InitialProtocolVersion: LatestLegacyProtocolVersion,
		URL:                    "http://localhost:4000/mcp",
		SSEClient:              &staticSSEClient{status: 404, contentType: "text/plain", body: strings.NewReader("Not Found")},
		OnError:                func(err error) { captured = err },
	})
	transport.connected = true
	msg, _ := CreateRequest(1, "initialize", nil)
	if err := transport.Send(t.Context(), msg); err == nil || !strings.Contains(err.Error(), "POSTing to endpoint") {
		t.Fatalf("err = %v", err)
	}
	var ce *MCPClientError
	if !errors.As(captured, &ce) {
		t.Fatalf("captured = %#v", captured)
	}
	if ce.StatusCode != 404 || ce.URL != "http://localhost:4000/mcp" || ce.ResponseBody != "Not Found" || !strings.Contains(ce.Message, "does not support HTTP transport") {
		t.Fatalf("error = %+v", ce)
	}
}

// TS mcp-http-transport.test.ts 906 asserts the JSON-RPC error data on the
// rejection too.
func TestR100toolsbJSONRPCErrorFromPOSTCarriesData(t *testing.T) {
	body := `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Unauthorized: token expired","data":{"reason":"expired"}}}`
	transport := NewHTTPTransport(HTTPTransportConfig{
		URL:       "http://localhost:4000/mcp",
		SSEClient: &staticSSEClient{status: 401, contentType: "application/json", body: strings.NewReader(body)},
	})
	transport.connected = true
	msg, _ := CreateRequest(1, "tools/list", nil)
	err := transport.Send(t.Context(), msg)
	var ce *MCPClientError
	if !errors.As(err, &ce) || ce.StatusCode != 401 {
		t.Fatalf("err = %#v", err)
	}
	data, ok := ce.Data.(map[string]interface{})
	if !ok || data["reason"] != "expired" {
		t.Fatalf("data = %#v", ce.Data)
	}
}
