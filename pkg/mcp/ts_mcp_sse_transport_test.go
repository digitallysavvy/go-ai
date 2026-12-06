package mcp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// tsSSEConnect connects an SSETransport over the recording client of
// sse_transport_test.go and answers the endpoint handshake.
func tsSSEConnect(t *testing.T, cfg SSETransportConfig) (*SSETransport, *sseRecordingClient, *io.PipeWriter) {
	t.Helper()
	reader, writer := io.Pipe()
	client := &sseRecordingClient{stream: reader}
	cfg.URL = "http://localhost:3000/sse"
	cfg.SSEClient = client
	tr := NewSSETransport(cfg)
	done := make(chan error, 1)
	go func() { done <- tr.Connect(t.Context()) }()
	_, _ = writer.Write([]byte("event: endpoint\ndata: http://localhost:3000/messages\n\n"))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tr.Close(); _ = writer.Close() })
	return tr, client, writer
}

// tsErrors collects OnError values and lets a test wait for the nth.
type tsErrors struct {
	mu  sync.Mutex
	got []error
	ch  chan error
}

func newTSErrors() *tsErrors { return &tsErrors{ch: make(chan error, 16)} }
func (e *tsErrors) report(err error) {
	e.mu.Lock()
	e.got = append(e.got, err)
	e.mu.Unlock()
	e.ch <- err
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should reject when the connection closes before receiving an endpoint
func TestTSSSETransportRejectsWhenConnectionClosesBeforeEndpoint(t *testing.T) {
	reader, writer := io.Pipe()
	errs := newTSErrors()
	tr := NewSSETransport(SSETransportConfig{URL: "http://localhost:3000/sse", SSEClient: &sseRecordingClient{stream: reader}, OnError: errs.report})
	done := make(chan error, 1)
	go func() { done <- tr.Connect(t.Context()) }()
	_ = writer.Close()
	err := <-done
	if err == nil || !strings.Contains(err.Error(), "MCP SSE Transport Error: Connection closed before endpoint event was received") {
		t.Fatalf("Connect err = %v", err)
	}
	var e *MCPClientError
	if reported := <-errs.ch; !errors.As(reported, &e) {
		t.Fatalf("reported = %T %v, want *MCPClientError", reported, reported)
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should handle valid JSON-RPC messages
func TestTSSSETransportHandlesValidJSONRPCMessages(t *testing.T) {
	tr, _, w := tsSSEConnect(t, SSETransportConfig{})
	_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"test\",\"params\":{\"foo\":\"bar\"},\"id\":\"1\"}\n\n"))
	got, err := tr.Receive(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, got, `{"jsonrpc":"2.0","method":"test","params":{"foo":"bar"},"id":"1"}`)
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should reject SSE messages containing __proto__ (prototype pollution)
func TestTSSSETransportRejectsSSEMessagesWithProto(t *testing.T) {
	errs := newTSErrors()
	_, _, w := tsSSEConnect(t, SSETransportConfig{OnError: errs.report})
	_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"__proto__\":{\"polluted\":true}}}\n\n"))
	err := <-errs.ch
	var e *MCPClientError
	if !errors.As(err, &e) || e.Message != "MCP SSE Transport Error: Failed to parse message" {
		t.Fatalf("reported = %#v", err)
	}
	const payload = `{"jsonrpc":"2.0","id":1,"result":{"__proto__":{"polluted":true}}}`
	want := "JSON parsing failed: Text: " + payload + ".\nError message: SyntaxError: Object contains forbidden prototype property"
	if e.Cause == nil || e.Cause.Error() != want {
		t.Fatalf("cause = %v\nwant    %s", e.Cause, want)
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should send messages as POST requests
func TestTSSSETransportSendsMessagesAsPOST(t *testing.T) {
	tr, client, _ := tsSSEConnect(t, SSETransportConfig{})
	msg, _ := CreateRequest("1", "test", map[string]interface{}{"foo": "bar"})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	req, body := client.firstPost()
	if req == nil || req.Method != http.MethodPost || req.URL.String() != "http://localhost:3000/messages" {
		t.Fatalf("POST = %v", req)
	}
	tsAssertJSON(t, json.RawMessage(body), `{"jsonrpc":"2.0","method":"test","params":{"foo":"bar"},"id":"1"}`)
	if len(client.postReqs) != 1 {
		t.Fatalf("POST count = %d", len(client.postReqs))
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should reject cross-origin endpoints before connecting
func TestTSSSETransportRejectsCrossOriginEndpointAndReportsIt(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close() //nolint:errcheck
	errs := newTSErrors()
	client := &sseRecordingClient{stream: reader}
	tr := NewSSETransport(SSETransportConfig{URL: "http://localhost:3000/sse", SSEClient: client, OnError: errs.report})
	done := make(chan error, 1)
	go func() { done <- tr.Connect(t.Context()) }()
	_, _ = writer.Write([]byte("event: endpoint\ndata: http://localhost:3333/messages\n\n"))
	err := <-done
	if err == nil || !strings.Contains(err.Error(), "Endpoint origin does not match connection origin: http://localhost:3333") {
		t.Fatalf("Connect err = %v", err)
	}
	var e *MCPClientError
	if reported := <-errs.ch; !errors.As(reported, &e) {
		t.Fatalf("reported = %T", reported)
	}
	if tr.IsConnected() {
		t.Fatal("connected after a cross-origin endpoint")
	}
	if err := tr.Send(t.Context(), &MCPMessage{JSONRpc: "2.0", Method: "test", ID: "1"}); err == nil || !strings.Contains(err.Error(), "Not connected") {
		t.Fatalf("Send err = %v", err)
	}
	if len(client.postReqs) != 0 {
		t.Fatal("a POST reached the foreign origin")
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should reject non-2xx POST responses with HTTP details
func TestTSSSETransportNon2xxPOSTReportsHTTPDetails(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close() //nolint:errcheck
	errs := newTSErrors()
	client := &sseRecordingClient{stream: reader, postStatus: 500, postBody: "Internal Server Error"}
	tr := NewSSETransport(SSETransportConfig{URL: "http://localhost:3000/sse", SSEClient: client, OnError: errs.report})
	done := make(chan error, 1)
	go func() { done <- tr.Connect(t.Context()) }()
	_, _ = writer.Write([]byte("event: endpoint\ndata: http://localhost:3000/messages\n\n"))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	err := tr.Send(t.Context(), &MCPMessage{JSONRpc: "2.0", Method: "test", ID: "1", Params: []byte(`{"foo":"bar"}`)})
	var e *MCPClientError
	if !errors.As(err, &e) || e.Message != "MCP SSE Transport Error: POSTing to endpoint (HTTP 500): Internal Server Error" ||
		e.StatusCode != 500 || e.URL != "http://localhost:3000/messages" || e.ResponseBody != "Internal Server Error" {
		t.Fatalf("Send err = %#v", err)
	}
	var reported *MCPClientError
	if r := <-errs.ch; !errors.As(r, &reported) || reported.StatusCode != 500 || reported.URL != "http://localhost:3000/messages" || reported.ResponseBody != "Internal Server Error" {
		t.Fatalf("reported = %#v", r)
	}
	if !tr.IsConnected() {
		t.Fatal("transport disconnected after a POST error")
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should send custom headers with all requests
func TestTSSSETransportSendsCustomHeadersWithAllRequests(t *testing.T) {
	tr, client, _ := tsSSEConnect(t, SSETransportConfig{Config: TransportConfig{Headers: map[string]string{
		"authorization": "Bearer test-token", "x-custom-header": "test-value",
	}}})
	msg, _ := CreateRequest("1", "test", map[string]interface{}{"foo": "bar"})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	check := func(label string, h http.Header, want map[string]string) {
		t.Helper()
		for k, v := range want {
			if h.Get(k) != v {
				t.Fatalf("%s %s = %q, want %q (headers %v)", label, k, h.Get(k), v, h)
			}
		}
		if !strings.Contains(h.Get("User-Agent"), "ai-sdk/") {
			t.Fatalf("%s User-Agent = %q", label, h.Get("User-Agent"))
		}
	}
	check("GET", client.getReq.Header, map[string]string{
		"Mcp-Protocol-Version": LatestLegacyProtocolVersion, "Accept": "text/event-stream",
		"Authorization": "Bearer test-token", "X-Custom-Header": "test-value",
	})
	post, _ := client.firstPost()
	check("POST", post.Header, map[string]string{
		"Content-Type": "application/json", "Mcp-Protocol-Version": LatestLegacyProtocolVersion,
		"Authorization": "Bearer test-token", "X-Custom-Header": "test-value",
	})
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should share one OAuth refresh for %s stale 401 responses
func TestTSSSETransportSharesOneOAuthRefreshForStale401s(t *testing.T) {
	for _, timing := range []string{"simultaneous", "after-save"} {
		// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should share one OAuth refresh for <timing> stale 401 responses
		t.Run("should share one OAuth refresh for "+timing+" stale 401 responses", func(t *testing.T) {
			const serverURL = "https://mcp.test/"
			provider := newFakeOAuthProvider()
			provider.clientInfo = &OAuthClientInformation{ClientID: "client"}
			provider.tokens = &OAuthTokens{
				AccessToken: "access-old", RefreshToken: "refresh-stable",
				Issuer: "https://auth.test/", AuthorizationServer: "https://auth.test/", TokenEndpoint: "https://auth.test/token",
			}
			var mu sync.Mutex
			valid := "access-old"
			refreshes, oldRequests := 0, 0
			bothStarted := make(chan struct{})
			saved := make(chan struct{})
			var savedOnce sync.Once
			pr, pw := io.Pipe()
			defer pw.Close() //nolint:errcheck
			f := &tsFetch{}
			f.fn = func(req *http.Request, c tsFetchCall) (*http.Response, error) {
				switch {
				case req.URL.String() == serverURL && req.Method == http.MethodGet:
					go func() { _, _ = io.WriteString(pw, "event: endpoint\ndata: "+serverURL+"messages\n\n") }()
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: pr}, nil
				case strings.HasSuffix(req.URL.Path, "/.well-known/oauth-protected-resource"):
					return jsonResponse(200, `{"resource":"`+serverURL+`","authorization_servers":["https://auth.test/"]}`), nil
				case req.URL.String() == "https://auth.test/.well-known/oauth-authorization-server":
					return jsonResponse(200, `{"issuer":"https://auth.test/","authorization_endpoint":"https://auth.test/authorize","token_endpoint":"https://auth.test/token","response_types_supported":["code"],"grant_types_supported":["refresh_token"],"token_endpoint_auth_methods_supported":["none"],"code_challenge_methods_supported":["S256"]}`), nil
				case req.URL.String() == "https://auth.test/token" && req.Method == http.MethodPost:
					// Both stale requests are in flight before the refresh
					// completes (the TS Promise.all ordering, made explicit).
					<-bothStarted
					mu.Lock()
					refreshes++
					valid = "access-" + string(rune('0'+refreshes))
					token := valid
					mu.Unlock()
					return jsonResponse(200, `{"access_token":"`+token+`","refresh_token":"refresh-stable","token_type":"Bearer"}`), nil
				case req.URL.String() == serverURL+"messages" && req.Method == http.MethodPost:
					mu.Lock()
					stale := req.Header.Get("Authorization") != "Bearer "+valid
					if stale {
						oldRequests++
					}
					n := oldRequests
					mu.Unlock()
					if stale {
						if n == 2 {
							close(bothStarted)
						}
						if timing == "after-save" && n == 2 {
							// wait until the first refresh's tokens were saved
							for {
								if tk, _ := provider.Tokens(req.Context()); tk != nil && tk.AccessToken != "access-old" {
									break
								}
								runtimeGosched()
							}
							savedOnce.Do(func() { close(saved) })
						}
						return tsResp(401, "", ""), nil
					}
					return tsResp(202, "", ""), nil
				}
				return tsResp(404, "", ""), nil
			}
			tr := NewSSETransport(SSETransportConfig{URL: serverURL, HTTPClient: f.client(), AuthHTTPClient: f.client(), AuthProvider: provider})
			if err := tr.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer tr.Close() //nolint:errcheck
			mu.Lock()
			valid = "access-invalidated"
			mu.Unlock()
			var wg sync.WaitGroup
			for id := 1; id <= 2; id++ {
				wg.Add(1)
				go func(id int) {
					defer wg.Done()
					msg, _ := CreateRequest(id, "resources/list", nil)
					if err := tr.Send(t.Context(), msg); err != nil {
						t.Errorf("Send %d: %v", id, err)
					}
				}(id)
			}
			wg.Wait()
			mu.Lock()
			defer mu.Unlock()
			if refreshes != 1 || oldRequests != 2 {
				t.Fatalf("refreshes = %d, stale requests = %d; want 1 and 2", refreshes, oldRequests)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > redirect option > should pass redirect: error to GET fetch on start()
// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > redirect option > should default redirect to error
func TestTSSSETransportRedirectErrorOnGET(t *testing.T) {
	for _, tc := range []struct {
		title string
		mode  MCPRedirectMode
	}{
		{"should pass redirect: error to GET fetch on start()", MCPRedirectError},
		{"should default redirect to error", ""},
	} {
		mode := tc.mode
		// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > redirect option > <title>
		t.Run(tc.title, func(t *testing.T) {
			var mu sync.Mutex
			hits := 0
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				hits++
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: endpoint\ndata: /messages\n\n")
			}))
			defer target.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"/sse", http.StatusFound)
			}))
			defer srv.Close()
			tr := NewSSETransport(SSETransportConfig{URL: srv.URL + "/sse", Config: TransportConfig{Redirect: mode}})
			if err := tr.Connect(t.Context()); err == nil {
				_ = tr.Close()
				t.Fatal("Connect followed a redirect; want an error")
			}
			mu.Lock()
			defer mu.Unlock()
			if hits != 0 {
				t.Fatalf("redirect target hit %d times", hits)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > redirect option > should pass redirect: error to POST fetch on send()
func TestTSSSETransportRedirectErrorOnPOST(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
	}))
	defer target.Close()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			http.Redirect(w, r, target.URL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "event: endpoint\ndata: "+srv.URL+"/messages\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	tr := NewSSETransport(SSETransportConfig{URL: srv.URL + "/sse", Config: TransportConfig{Redirect: MCPRedirectError}, OnError: func(error) {}})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	msg, _ := CreateRequest("1", "test", map[string]interface{}{})
	if err := tr.Send(t.Context(), msg); err == nil {
		t.Fatal("Send followed a redirect; want an error")
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("redirect target hit %d times", hits)
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > custom fetch > should use provided fetch function for SSE connection
func TestTSSSETransportUsesProvidedClientForSSEConnection(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close() //nolint:errcheck
	f := &tsFetch{fn: func(req *http.Request, c tsFetchCall) (*http.Response, error) {
		go func() { _, _ = io.WriteString(pw, "event: endpoint\ndata: http://localhost:3000/messages\n\n") }()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: pr}, nil
	}}
	tr := NewSSETransport(SSETransportConfig{URL: "http://localhost:3000/sse", HTTPClient: f.client()})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	gets := f.find(http.MethodGet)
	if len(gets) != 1 || gets[0].URL != "http://localhost:3000/sse" || len(gets[0].Header) == 0 {
		t.Fatalf("GET calls = %#v", gets)
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > custom fetch > should use provided fetch function for POST send()
func TestTSSSETransportUsesProvidedClientForPOST(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close() //nolint:errcheck
	f := &tsFetch{fn: func(req *http.Request, c tsFetchCall) (*http.Response, error) {
		if c.Method == http.MethodPost {
			return tsResp(200, "", ""), nil
		}
		go func() { _, _ = io.WriteString(pw, "event: endpoint\ndata: http://localhost:3000/messages\n\n") }()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: pr}, nil
	}}
	tr := NewSSETransport(SSETransportConfig{URL: "http://localhost:3000/sse", HTTPClient: f.client()})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	msg, _ := CreateRequest("1", "test", map[string]interface{}{})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	posts := f.find(http.MethodPost)
	if len(posts) != 1 || posts[0].URL != "http://localhost:3000/messages" {
		t.Fatalf("POST calls = %#v", posts)
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: deserializeMessage > should reject payloads containing __proto__ (prototype pollution)
// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: deserializeMessage > should reject payloads containing constructor.prototype
func TestTSDeserializeMessageRejectsPrototypePollution(t *testing.T) {
	for _, tc := range []struct{ title, payload string }{
		{"should reject payloads containing __proto__ (prototype pollution)", `{"jsonrpc":"2.0","id":1,"result":{"__proto__":{"polluted":true}}}`},
		{"should reject payloads containing constructor.prototype", `{"jsonrpc":"2.0","id":1,"result":{"constructor":{"prototype":{"polluted":true}}}}`},
	} {
		// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: deserializeMessage > <title>
		t.Run(tc.title, func(t *testing.T) {
			_, err := parseMCPMessage([]byte(tc.payload))
			want := "JSON parsing failed: Text: " + tc.payload + ".\nError message: SyntaxError: Object contains forbidden prototype property"
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v\nwant  %s", err, want)
			}
		})
	}
}
