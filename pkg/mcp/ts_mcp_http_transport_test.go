package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// tsFetch is the Go form of the TS tests' injected `fetch`: an
// http.RoundTripper that records what the transport sent and answers from fn.
// There is no socket, so the tests need no ports and no timers.
type tsFetch struct {
	mu    sync.Mutex
	calls []tsFetchCall
	fn    func(req *http.Request, call tsFetchCall) (*http.Response, error)
}

type tsFetchCall struct {
	Method, URL string
	Header      http.Header
	Body        string
}

// rpcMethod is the JSON-RPC method of a POST body ("" when there is none).
func (c tsFetchCall) rpcMethod() string {
	var m struct {
		Method string `json:"method"`
	}
	_ = json.Unmarshal([]byte(c.Body), &m)
	return m.Method
}

func (c tsFetchCall) rpcID() interface{} {
	var m struct {
		ID interface{} `json:"id"`
	}
	_ = json.Unmarshal([]byte(c.Body), &m)
	return m.ID
}

func (f *tsFetch) RoundTrip(req *http.Request) (*http.Response, error) {
	var body string
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		body = string(b)
	}
	call := tsFetchCall{Method: req.Method, URL: req.URL.String(), Header: req.Header.Clone(), Body: body}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
	resp, err := f.fn(req, call)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}

func (f *tsFetch) client() *http.Client { return &http.Client{Transport: f} }

func (f *tsFetch) snapshot() []tsFetchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tsFetchCall(nil), f.calls...)
}

// find returns the calls with the given HTTP method.
func (f *tsFetch) find(method string) []tsFetchCall {
	var out []tsFetchCall
	for _, c := range f.snapshot() {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// postMethods are the JSON-RPC methods POSTed, in order.
func (f *tsFetch) postMethods() []string {
	var out []string
	for _, c := range f.find(http.MethodPost) {
		out = append(out, c.rpcMethod())
	}
	return out
}

func tsResp(status int, contentType, body string, kv ...string) *http.Response {
	h := http.Header{}
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func tsJSONRPCResp(id interface{}, result string, kv ...string) *http.Response {
	idJSON, _ := json.Marshal(id)
	return tsResp(200, "application/json", `{"jsonrpc":"2.0","id":`+string(idJSON)+`,"result":`+result+`}`, kv...)
}

const tsInitResult = `{"protocolVersion":"` + LatestLegacyProtocolVersion + `","capabilities":{"tools":{}},"serverInfo":{"name":"test-server","version":"1.0.0"}}`

// tsLegacyServer answers like the TS fetch stubs: GET 405 (no inbound SSE),
// initialize with the test server's result, initialized with 202.
func tsLegacyServer(other func(req *http.Request, c tsFetchCall) (*http.Response, error)) func(*http.Request, tsFetchCall) (*http.Response, error) {
	return func(req *http.Request, c tsFetchCall) (*http.Response, error) {
		if c.Method != http.MethodPost {
			return tsResp(405, "", ""), nil
		}
		switch c.rpcMethod() {
		case "initialize":
			return tsJSONRPCResp(c.rpcID(), tsInitResult), nil
		case "notifications/initialized":
			return tsResp(202, "", ""), nil
		}
		return other(req, c)
	}
}

func tsLegacyTransport(f *tsFetch, mod func(*HTTPTransportConfig)) *HTTPTransport {
	cfg := HTTPTransportConfig{URL: "http://localhost:4000/mcp", InitialProtocolVersion: LatestLegacyProtocolVersion, HTTPClient: f.client()}
	if mod != nil {
		mod(&cfg)
	}
	return NewHTTPTransport(cfg)
}

func tsNoDiscovery() *bool { b := false; return &b }

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should POST JSON and receive JSON response
func TestTSHTTPTransportPostJSONAndReceiveJSON(t *testing.T) {
	f := &tsFetch{fn: func(_ *http.Request, c tsFetchCall) (*http.Response, error) {
		if c.Method == http.MethodGet {
			return tsResp(405, "", ""), nil
		}
		return tsJSONRPCResp(1, `{"ok":true}`, "mcp-session-id", "abc123"), nil
	}}
	tr := tsLegacyTransport(f, nil)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	msg, _ := CreateRequest(1, "initialize", map[string]interface{}{})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	got, err := tr.Receive(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, got, `{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`)
	posts := f.find(http.MethodPost)
	if len(posts) != 1 {
		t.Fatalf("POST calls = %d", len(posts))
	}
	h := posts[0].Header
	if h.Get("Mcp-Protocol-Version") != LatestLegacyProtocolVersion || h.Get("Accept") != "application/json, text/event-stream" ||
		h.Get("Content-Type") != "application/json" || h.Get("Mcp-Session-Id") != "" {
		t.Fatalf("POST headers = %v", h)
	}
	var keys []string
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if !reflect.DeepEqual(keys, []string{"Accept", "Content-Type", "Mcp-Protocol-Version", "User-Agent"}) {
		t.Fatalf("POST header names = %v", keys)
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should handle text/event-stream responses
func TestTSHTTPTransportHandlesEventStreamResponses(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close() //nolint:errcheck
	f := &tsFetch{fn: func(_ *http.Request, c tsFetchCall) (*http.Response, error) {
		if c.Method == http.MethodGet {
			return tsResp(405, "", ""), nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: pr}, nil
	}}
	tr := tsLegacyTransport(f, nil)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	msg, _ := CreateRequest(2, "initialize", map[string]interface{}{})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = io.WriteString(pw, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"ok\":true}}\n\n")
	}()
	got, err := tr.Receive(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, got, `{"jsonrpc":"2.0","id":2,"result":{"ok":true}}`)
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should initialize MCP client from SSE response without explicit event field
func TestTSHTTPTransportInitializeFromSSEWithoutEventField(t *testing.T) {
	f := &tsFetch{fn: func(_ *http.Request, c tsFetchCall) (*http.Response, error) {
		switch {
		case c.Method == http.MethodGet:
			return tsResp(405, "", ""), nil
		case c.rpcMethod() == "initialize":
			return tsResp(200, "text/event-stream", "data: "+`{"jsonrpc":"2.0","id":`+jsonID(c.rpcID())+`,"result":{"protocolVersion":"`+LatestLegacyProtocolVersion+`","capabilities":{},"serverInfo":{"name":"test-server","version":"1.0.0"}}}`+"\n\n"), nil
		}
		return tsResp(202, "", ""), nil
	}}
	tr := NewHTTPTransport(HTTPTransportConfig{URL: "http://localhost:4000/stream", HTTPClient: f.client()})
	client := tsConnect(t, tr, MCPClientConfig{ProtocolVersionDiscovery: tsNoDiscovery()})
	if si := client.ServerInfo(); si.Name != "test-server" || si.Version != "1.0.0" {
		t.Fatalf("serverInfo = %#v", si)
	}
	if got := f.postMethods(); !reflect.DeepEqual(got, []string{"initialize", "notifications/initialized"}) {
		t.Fatalf("POST methods = %v", got)
	}
}

func jsonID(id interface{}) string { b, _ := json.Marshal(id); return string(b) }

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should wait for a slow protocol discovery response instead of falling back to initialize
func TestTSHTTPTransportWaitsForSlowDiscoveryResponse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &tsFetch{fn: func(req *http.Request, c tsFetchCall) (*http.Response, error) {
			if c.Method != http.MethodPost {
				return tsResp(405, "", ""), nil
			}
			if c.rpcMethod() != "server/discover" {
				return tsResp(200, "application/json", `{"jsonrpc":"2.0","id":`+jsonID(c.rpcID())+`,"error":{"code":-32022,"message":"Unsupported protocol version: `+LatestLegacyProtocolVersion+`"}}`), nil
			}
			select {
			case <-afterFake(2000):
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			return tsJSONRPCResp(c.rpcID(), `{"resultType":"complete","supportedVersions":["`+LatestProtocolVersion+`"],"capabilities":{"tools":{}}}`), nil
		}}
		tr := NewHTTPTransport(HTTPTransportConfig{URL: "http://localhost:4000/mcp", HTTPClient: f.client()})
		client := NewMCPClient(tr, MCPClientConfig{})
		if err := client.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := f.postMethods(); !reflect.DeepEqual(got, []string{"server/discover"}) {
			t.Fatalf("POST methods = %v, want only server/discover", got)
		}
		_ = client.Close()
		tsSettle()
	})
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should explain legacy discovery incompatibility from an HTTP 400 without falling back
func TestTSHTTPTransportExplainsLegacyDiscoveryIncompatibilityFromHTTP400(t *testing.T) {
	f := &tsFetch{fn: func(_ *http.Request, c tsFetchCall) (*http.Response, error) {
		return tsResp(400, "application/json", `{"jsonrpc":"2.0","id":`+jsonID(c.rpcID())+`,"error":{"code":-32022,"message":"Unsupported protocol version","data":{"requested":"`+LatestProtocolVersion+`","supported":["2025-06-18"]}}}`), nil
	}}
	tr := NewHTTPTransport(HTTPTransportConfig{URL: "http://localhost:4000/mcp", HTTPClient: f.client()})
	err := NewMCPClient(tr, MCPClientConfig{}).Connect(t.Context())
	var e *MCPClientError
	if !errors.As(err, &e) {
		t.Fatalf("err = %v (%T)", err, err)
	}
	if !strings.Contains(e.Message, "protocolVersionDiscovery: false") || e.Code != -32022 || e.StatusCode != 400 || e.URL != "http://localhost:4000/mcp" {
		t.Fatalf("err = %#v", e)
	}
	tsAssertJSON(t, e.Data, `{"requested":"`+LatestProtocolVersion+`","supported":["2025-06-18"]}`)
	var cause *MCPClientError
	if !errors.As(e.Cause, &cause) {
		t.Fatalf("cause = %#v, want *MCPClientError", e.Cause)
	}
	if got := f.postMethods(); !reflect.DeepEqual(got, []string{"server/discover"}) {
		t.Fatalf("POST methods = %v", got)
	}
}

// afterFake returns a channel that fires after ms on the (fake) clock.
func afterFake(ms int) <-chan struct{} {
	c := make(chan struct{})
	go func() { tsSleep(ms); close(c) }()
	return c
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should abort an unterminated request response at its %s
func TestTSHTTPTransportAbortsUnterminatedRequestResponse(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts RequestOptions
	}{
		{"timeout", RequestOptions{TimeoutMS: 100}},
		{"maximum total timeout", RequestOptions{MaxTotalTimeoutMS: 100}},
	} {
		// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should abort an unterminated request response at its timeout
		// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should abort an unterminated request response at its maximum total timeout
		t.Run("should abort an unterminated request response at its "+tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				aborted := false
				f := &tsFetch{}
				f.fn = tsLegacyServer(func(req *http.Request, c tsFetchCall) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: &tsAbortableBody{ctx: req.Context(), onAbort: func() { mu.Lock(); aborted = true; mu.Unlock() }}}, nil
				})
				tr := tsLegacyTransport(f, nil)
				client := NewMCPClient(tr, MCPClientConfig{ProtocolVersionDiscovery: tsNoDiscovery()})
				if err := client.Connect(t.Context()); err != nil {
					t.Fatal(err)
				}
				_, err := client.ListToolsWithCursor(WithRequestOptions(t.Context(), tc.opts), "")
				if err == nil || err.Error() != "Request timed out after 100ms" {
					t.Fatalf("err = %v", err)
				}
				synctest.Wait()
				mu.Lock()
				ok := aborted
				mu.Unlock()
				_ = client.Close()
				if !ok {
					t.Fatal("the unterminated response body was not aborted")
				}
				tsSettle()
			})
		})
	}
}

// tsAbortableBody is an SSE body that never ends until its request is aborted.
type tsAbortableBody struct {
	ctx     context.Context
	onAbort func()
}

func (b *tsAbortableBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	b.onAbort()
	return 0, b.ctx.Err()
}
func (b *tsAbortableBody) Close() error { return nil }

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should send custom headers with all requests
func TestTSHTTPTransportSendsCustomHeadersWithAllRequests(t *testing.T) {
	f := &tsFetch{fn: func(_ *http.Request, c tsFetchCall) (*http.Response, error) {
		if c.Method == http.MethodGet {
			return tsResp(405, "", ""), nil
		}
		return tsJSONRPCResp("1", `{"ok":true}`), nil
	}}
	tr := tsLegacyTransport(f, func(c *HTTPTransportConfig) {
		c.Config.Headers = map[string]string{"authorization": "Bearer test-token", "x-custom-header": "test-value"}
	})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	msg, _ := CreateRequest("1", "test", map[string]interface{}{"foo": "bar"})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	for len(f.find(http.MethodGet)) == 0 {
		runtimeGosched() // the inbound SSE GET is opened by a goroutine
	}
	gets, posts := f.find(http.MethodGet), f.find(http.MethodPost)
	if len(gets) == 0 || len(posts) != 1 {
		t.Fatalf("GET %d, POST %d", len(gets), len(posts))
	}
	// toEqual on the request headers: exactly this set, the user agent apart.
	tsAssertExactHeaders(t, "GET", gets[0].Header, map[string]string{
		"Mcp-Protocol-Version": LatestLegacyProtocolVersion, "Accept": "text/event-stream",
		"Authorization": "Bearer test-token", "X-Custom-Header": "test-value",
	})
	tsAssertExactHeaders(t, "POST", posts[0].Header, map[string]string{
		"Content-Type": "application/json", "Mcp-Protocol-Version": LatestLegacyProtocolVersion,
		"Accept": "application/json, text/event-stream", "Authorization": "Bearer test-token", "X-Custom-Header": "test-value",
	})
}

// tsAssertExactHeaders is TS `expect(requestHeaders).toEqual({...})` plus
// `expect(requestUserAgent).toContain('ai-sdk/')`: h holds exactly the headers
// of want (names and values) and a User-Agent naming the SDK.
func tsAssertExactHeaders(t *testing.T, label string, h http.Header, want map[string]string) {
	t.Helper()
	got := map[string]string{}
	for k := range h {
		if k == "User-Agent" {
			continue
		}
		got[k] = h.Get(k)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s headers = %v, want exactly %v", label, got, want)
	}
	if !strings.Contains(h.Get("User-Agent"), "ai-sdk/") {
		t.Fatalf("%s User-Agent = %q", label, h.Get("User-Agent"))
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should deduplicate OAuth refresh when inbound SSE and initialize both get 401
func TestTSHTTPTransportDeduplicatesOAuthRefreshOnInboundSSEAndInitialize(t *testing.T) {
	// The synctest bubble makes the TS ordering exact: Wait returns once every
	// goroutine is blocked, i.e. both requests got their 401 and joined the
	// refresh that is held on the gate.
	synctest.Test(t, func(t *testing.T) {
		provider := newFakeOAuthProvider()
		provider.clientInfo = &OAuthClientInformation{ClientID: "test-client"}
		provider.tokens = &OAuthTokens{
			AccessToken: "expired-access-token", RefreshToken: "rotating-refresh-token",
			Issuer: "http://localhost:4000", AuthorizationServer: "http://localhost:4000/", TokenEndpoint: "http://localhost:4000/token",
		}
		gate := make(chan struct{})
		var mu sync.Mutex
		refreshes := 0
		seen401 := map[string]bool{}
		f := &tsFetch{}
		f.fn = func(req *http.Request, c tsFetchCall) (*http.Response, error) {
			switch {
			case req.URL.Path == "/mcp":
				if req.Header.Get("Authorization") == "Bearer expired-access-token" {
					mu.Lock()
					seen401[c.Method] = true
					mu.Unlock()
					return tsResp(401, "", "", "WWW-Authenticate", `Bearer resource_metadata="http://localhost:4000/.well-known/oauth-protected-resource"`), nil
				}
				if c.Method == http.MethodGet {
					return tsResp(405, "", ""), nil
				}
				if strings.Contains(c.Body, "notifications/initialized") {
					return tsResp(202, "", ""), nil
				}
				return tsJSONRPCResp(c.rpcID(), `{"protocolVersion":"`+LatestLegacyProtocolVersion+`","capabilities":{},"serverInfo":{"name":"test-server","version":"1.0.0"}}`), nil
			case strings.HasSuffix(req.URL.Path, "/.well-known/oauth-protected-resource"):
				return jsonResponse(200, `{"resource":"http://localhost:4000/mcp","authorization_servers":["http://localhost:4000"]}`), nil
			case strings.HasSuffix(req.URL.Path, "/.well-known/oauth-authorization-server"):
				return jsonResponse(200, `{"issuer":"http://localhost:4000","authorization_endpoint":"http://localhost:4000/authorize","token_endpoint":"http://localhost:4000/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"],"grant_types_supported":["refresh_token"],"token_endpoint_auth_methods_supported":["none"]}`), nil
			case req.URL.Path == "/token":
				mu.Lock()
				refreshes++
				n := refreshes
				mu.Unlock()
				<-gate
				return jsonResponse(200, `{"access_token":"refreshed-access-token-`+string(rune('0'+n))+`","token_type":"Bearer","refresh_token":"rotating-refresh-token-`+string(rune('0'+n))+`"}`), nil
			}
			return tsResp(404, "", ""), nil
		}
		tr := NewHTTPTransport(HTTPTransportConfig{
			URL: "http://localhost:4000/mcp", InitialProtocolVersion: LatestLegacyProtocolVersion,
			HTTPClient: f.client(), AuthHTTPClient: f.client(), AuthProvider: provider,
		})
		client := NewMCPClient(tr, MCPClientConfig{ProtocolVersionDiscovery: tsNoDiscovery()})
		done := make(chan error, 1)
		go func() { done <- client.Connect(t.Context()) }()
		synctest.Wait()
		mu.Lock()
		n := refreshes
		mu.Unlock()
		if n != 1 || !seen401["GET"] || !seen401["POST"] {
			t.Fatalf("with both 401s in and the refresh held: refresh requests = %d (401 on GET %v, POST %v), want 1", n, seen401["GET"], seen401["POST"])
		}
		close(gate)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		_ = client.Close()
		tsSettle()
		mu.Lock()
		defer mu.Unlock()
		if refreshes != 1 {
			t.Fatalf("refresh requests = %d, want 1", refreshes)
		}
	})
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > redirect option > should pass redirect: error to POST fetch on send()
func TestTSHTTPTransportRedirectErrorOnPOST(t *testing.T) {
	var hits int
	var mu sync.Mutex
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(405)
			return
		}
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()
	tr := NewHTTPTransport(HTTPTransportConfig{URL: srv.URL, InitialProtocolVersion: LatestLegacyProtocolVersion, Config: TransportConfig{Redirect: MCPRedirectError}, OnError: func(error) {}})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	msg, _ := CreateRequest(1, "initialize", map[string]interface{}{})
	if err := tr.Send(t.Context(), msg); err == nil {
		t.Fatal("a redirect on POST was followed or ignored; want an error")
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("redirect target was requested %d times", hits)
	}
}

// tsRedirectGET runs Connect against a server that redirects the inbound SSE
// GET and returns the errors OnError saw and the hits on the redirect target.
func tsRedirectGET(t *testing.T, mode MCPRedirectMode) (errs []error, hits int) {
	t.Helper()
	var mu sync.Mutex
	reported := make(chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.WriteHeader(405)
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()
	tr := NewHTTPTransport(HTTPTransportConfig{
		URL: srv.URL, InitialProtocolVersion: LatestLegacyProtocolVersion, Config: TransportConfig{Redirect: mode},
		OnError: func(err error) {
			mu.Lock()
			errs = append(errs, err)
			mu.Unlock()
			select {
			case reported <- struct{}{}:
			default:
			}
		},
	})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-reported
	_ = tr.Close()
	mu.Lock()
	defer mu.Unlock()
	return append([]error(nil), errs...), hits
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > redirect option > should pass redirect: error to GET fetch on start()
func TestTSHTTPTransportRedirectErrorOnGET(t *testing.T) {
	errs, hits := tsRedirectGET(t, MCPRedirectError)
	if len(errs) == 0 || hits != 0 {
		t.Fatalf("errors = %v, redirect target hits = %d; want the redirect refused", errs, hits)
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > redirect option > should default redirect to error
func TestTSHTTPTransportRedirectDefaultsToError(t *testing.T) {
	errs, hits := tsRedirectGET(t, "")
	if len(errs) == 0 || hits != 0 {
		t.Fatalf("errors = %v, redirect target hits = %d; want the redirect refused by default", errs, hits)
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > custom fetch > should use provided fetch function instead of globalThis.fetch
func TestTSHTTPTransportUsesProvidedClientForGET(t *testing.T) {
	f := &tsFetch{fn: func(*http.Request, tsFetchCall) (*http.Response, error) { return tsResp(405, "", ""), nil }}
	tr := tsLegacyTransport(f, nil)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	for len(f.find(http.MethodGet)) == 0 {
		runtimeGosched()
	}
	if g := f.find(http.MethodGet)[0]; g.URL != "http://localhost:4000/mcp" {
		t.Fatalf("GET url = %s", g.URL)
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > custom fetch > should use provided fetch function for POST send()
func TestTSHTTPTransportUsesProvidedClientForPOST(t *testing.T) {
	f := &tsFetch{fn: func(_ *http.Request, c tsFetchCall) (*http.Response, error) {
		return tsJSONRPCResp(1, `{"ok":true}`, "mcp-session-id", "abc123"), nil
	}}
	tr := tsLegacyTransport(f, nil)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	msg, _ := CreateRequest(1, "initialize", map[string]interface{}{})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	if posts := f.find(http.MethodPost); len(posts) != 1 || posts[0].URL != "http://localhost:4000/mcp" {
		t.Fatalf("POST calls = %#v", posts)
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > protocol version downgrade > should use LATEST_LEGACY_PROTOCOL_VERSION by default
func TestTSHTTPTransportDefaultProtocolVersionHeader(t *testing.T) {
	f := &tsFetch{fn: func(_ *http.Request, c tsFetchCall) (*http.Response, error) {
		if c.Method == http.MethodGet {
			return tsResp(405, "", ""), nil
		}
		return tsJSONRPCResp(1, `{"ok":true}`), nil
	}}
	tr := tsLegacyTransport(f, nil)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	msg, _ := CreateRequest(1, "initialize", map[string]interface{}{})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	if got := f.find(http.MethodPost)[0].Header.Get("Mcp-Protocol-Version"); got != LatestLegacyProtocolVersion {
		t.Fatalf("mcp-protocol-version = %q", got)
	}
}

func runtimeGosched() { runtime.Gosched() }

// tsSleep waits on the clock the caller runs under (fake inside synctest).
func tsSleep(ms int) { time.Sleep(time.Duration(ms) * time.Millisecond) }

// tsSettle lets background loops that poll on the fake clock observe a Close.
func tsSettle() { time.Sleep(time.Second) }
