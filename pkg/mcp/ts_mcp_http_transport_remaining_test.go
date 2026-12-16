package mcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// Ports of mcp-http-transport.test.ts cases. The TS test server is a
// scriptedSSEClient (an in-memory http client; no network); `callNumber` is
// the index of the request, as in the TS server.

func jsonBodyResponse(status int, body string) *http.Response {
	r := statusResponse(status, body)
	r.Header.Set("Content-Type", "application/json")
	return r
}

func tsWatch(t *testing.T) <-chan time.Time {
	t.Helper()
	timer := time.NewTimer(20 * time.Second)
	t.Cleanup(func() { timer.Stop() })
	return timer.C
}

func tsSessionHeader(req *http.Request) string { return req.Header.Get("mcp-session-id") }

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should send initial session id on resumed HTTP requests
func TestTSHTTPTransportRemainingSendsInitialSessionIDOnResumedRequests(t *testing.T) {
	const initialSessionID, initialProtocol = "saved-session", "2025-06-18"
	sse := &scriptedSSEClient{}
	sse.respond = func(n int, _ *http.Request) (*http.Response, error) {
		switch n {
		case 0:
			return statusResponse(405, ""), nil
		case 1:
			return jsonBodyResponse(200, `{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`), nil
		case 2:
			return jsonBodyResponse(200, `{"jsonrpc":"2.0","id":2,"result":{"ok":true}}`), nil
		}
		return statusResponse(200, ""), nil
	}
	transport := NewHTTPTransport(HTTPTransportConfig{URL: "http://localhost:9999/mcp", SSEClient: sse, InitialSessionID: initialSessionID, InitialProtocolVersion: initialProtocol})
	if err := transport.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer transport.Close() //nolint:errcheck
	// The standing GET is fire-and-forget (TS waits for it the same way):
	// call 0 must be the GET before any POST goes out.
	waitForCallCount(t, sse, 1, 5*time.Second)
	for _, m := range []struct {
		method string
		id     int
	}{{"initialize", 1}, {"tools/list", 2}} {
		msg, _ := CreateRequest(m.id, m.method, map[string]interface{}{})
		if err := transport.Send(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
	}
	waitForCallCount(t, sse, 3, 5*time.Second)
	want := []struct{ method, session string }{{"GET", initialSessionID}, {"POST", ""}, {"POST", initialSessionID}}
	for i, w := range want {
		req := sse.callAt(i)
		if req.Method != w.method || tsSessionHeader(req) != w.session || req.Header.Get("mcp-protocol-version") != initialProtocol {
			t.Errorf("call %d = %s session %q protocol %q, want %s session %q protocol %q", i, req.Method, tsSessionHeader(req), req.Header.Get("mcp-protocol-version"), w.method, w.session, initialProtocol)
		}
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should notify and clear the session id when POST returns 404
func TestTSHTTPTransportRemainingPOST404NotifiesAndClearsSessionID(t *testing.T) {
	sse := &scriptedSSEClient{}
	sse.respond = func(n int, _ *http.Request) (*http.Response, error) {
		switch n {
		case 0:
			return statusResponse(405, ""), nil
		case 1:
			return statusResponse(404, "Not Found"), nil
		case 2:
			return jsonBodyResponse(200, `{"jsonrpc":"2.0","id":2,"result":{"ok":true}}`), nil
		}
		return statusResponse(200, ""), nil
	}
	var mu sync.Mutex
	var changes, expired []string
	transport := NewHTTPTransport(HTTPTransportConfig{
		URL: "http://localhost:9999/mcp", SSEClient: sse, InitialSessionID: "expired-session", InitialProtocolVersion: LatestLegacyProtocolVersion,
		OnSessionIDChange: func(id string) { mu.Lock(); changes = append(changes, id); mu.Unlock() },
		OnSessionExpired:  func(id string) { mu.Lock(); expired = append(expired, id); mu.Unlock() },
	})
	if err := transport.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer transport.Close() //nolint:errcheck
	waitForCallCount(t, sse, 1, 5*time.Second)
	first, _ := CreateRequest(1, "tools/list", map[string]interface{}{})
	if err := transport.Send(t.Context(), first); err == nil || !strings.Contains(err.Error(), "The MCP session expired") {
		t.Fatalf("err = %v, want The MCP session expired", err)
	}
	mu.Lock()
	// TS: undefined is the cleared id, "" in Go.
	if !reflect.DeepEqual(expired, []string{"expired-session"}) || !reflect.DeepEqual(changes, []string{""}) {
		t.Errorf("expired = %q, changes = %q", expired, changes)
	}
	mu.Unlock()
	second, _ := CreateRequest(2, "tools/list", map[string]interface{}{})
	if err := transport.Send(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	if got := tsSessionHeader(sse.callAt(2)); got != "" {
		t.Errorf("the next POST carried session id %q, want none", got)
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should notify and clear the session id when inbound SSE returns 404
func TestTSHTTPTransportRemainingInboundSSE404NotifiesAndClearsSessionID(t *testing.T) {
	sse := &scriptedSSEClient{}
	sse.respond = func(int, *http.Request) (*http.Response, error) { return statusResponse(404, "Not Found"), nil }
	expired := make(chan string, 4)
	var mu sync.Mutex
	var changes []string
	transport := NewHTTPTransport(HTTPTransportConfig{
		URL: "http://localhost:9999/mcp", SSEClient: sse, InitialSessionID: "expired-session", InitialProtocolVersion: LatestLegacyProtocolVersion,
		OnSessionIDChange: func(id string) { mu.Lock(); changes = append(changes, id); mu.Unlock() },
		OnSessionExpired:  func(id string) { expired <- id },
	})
	if err := transport.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer transport.Close() //nolint:errcheck
	select {
	case id := <-expired:
		if id != "expired-session" {
			t.Fatalf("expired id = %q", id)
		}
	case <-tsWatch(t):
		t.Fatal("OnSessionExpired was not called")
	}
	req := sse.callAt(0)
	if req.Method != http.MethodGet || tsSessionHeader(req) != "expired-session" {
		t.Errorf("call 0 = %s session %q", req.Method, tsSessionHeader(req))
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(changes, []string{""}) {
		t.Errorf("OnSessionIDChange calls = %q, want one call clearing the id", changes)
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should expose HTTP status and JSON-RPC error details on a JSON-RPC error from POST
func TestTSHTTPTransportRemainingExposesStatusAndJSONRPCErrorDetailsFromPOST(t *testing.T) {
	const body = `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Unauthorized: token expired","data":{"reason":"expired"}}}`
	sse := &scriptedSSEClient{}
	sse.respond = func(n int, req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			return jsonBodyResponse(401, body), nil
		}
		return statusResponse(405, ""), nil
	}
	var mu sync.Mutex
	var reported []error
	var messages int
	transport := NewHTTPTransport(HTTPTransportConfig{
		URL: "http://localhost:9999/mcp", SSEClient: sse, InitialProtocolVersion: LatestLegacyProtocolVersion,
		OnError: func(err error) { mu.Lock(); reported = append(reported, err); mu.Unlock() },
	})
	if err := transport.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer transport.Close() //nolint:errcheck
	msg, _ := CreateRequest(1, "tools/list", map[string]interface{}{})
	err := transport.Send(t.Context(), msg)
	var ce *MCPClientError
	if !errors.As(err, &ce) {
		t.Fatalf("err = %T %v, want an MCPClientError", err, err)
	}
	if ce.Message != "Unauthorized: token expired" || ce.Code != -32000 || ce.StatusCode != 401 || ce.URL != "http://localhost:9999/mcp" || ce.ResponseBody != body {
		t.Fatalf("error = %+v", ce)
	}
	if !reflect.DeepEqual(ce.Data, map[string]interface{}{"reason": "expired"}) {
		t.Errorf("data = %#v", ce.Data)
	}
	var cause *MCPError
	if !errors.As(ce.Cause, &cause) || cause.Code != -32000 || cause.Message != "Unauthorized: token expired" {
		t.Errorf("cause = %#v", ce.Cause)
	}
	ctx, cancel := contextWithTimeout(t, 50*time.Millisecond)
	defer cancel()
	if got, _ := transport.Receive(ctx); got != nil {
		messages++
	}
	mu.Lock()
	defer mu.Unlock()
	if messages != 0 {
		t.Errorf("a message was delivered")
	}
	for _, r := range reported {
		if r == err {
			t.Errorf("the rejection the caller handles was also reported through OnError")
		}
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should handle inbound SSE messages without explicit event field
func TestTSHTTPTransportRemainingInboundSSEMessageWithoutExplicitEvent(t *testing.T) {
	sse := &scriptedSSEClient{}
	var pw *io.PipeWriter
	ready := make(chan struct{})
	sse.respond = func(_ int, req *http.Request) (*http.Response, error) {
		var resp *http.Response
		resp, pw = newSSEStreamResponse(req)
		close(ready)
		return resp, nil
	}
	transport := NewHTTPTransport(HTTPTransportConfig{URL: "http://localhost:9999/mcp", SSEClient: sse, InitialProtocolVersion: LatestLegacyProtocolVersion})
	if err := transport.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer transport.Close() //nolint:errcheck
	select {
	case <-ready:
	case <-tsWatch(t):
		t.Fatal("the inbound GET never opened")
	}
	if sse.callAt(0).Method != http.MethodGet {
		t.Fatalf("call 0 = %s", sse.callAt(0).Method)
	}
	if _, err := pw.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}\n\n")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := contextWithTimeout(t, 20*time.Second)
	defer cancel()
	got, err := transport.Receive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != float64(1) || got.JSONRpc != "2.0" || string(got.Result) != `{"ok":true}` {
		t.Fatalf("message = %+v", got)
	}
}

// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should handle invalid JSON-RPC messages from inbound SSE
func TestTSHTTPTransportRemainingInboundSSEInvalidJSONRPCMessage(t *testing.T) {
	sse := &scriptedSSEClient{}
	var pw *io.PipeWriter
	ready := make(chan struct{})
	sse.respond = func(_ int, req *http.Request) (*http.Response, error) {
		var resp *http.Response
		resp, pw = newSSEStreamResponse(req)
		close(ready)
		return resp, nil
	}
	errs := make(chan error, 4)
	transport := NewHTTPTransport(HTTPTransportConfig{URL: "http://localhost:9999/mcp", SSEClient: sse, InitialProtocolVersion: LatestLegacyProtocolVersion,
		OnError: func(err error) { errs <- err }})
	if err := transport.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer transport.Close() //nolint:errcheck
	select {
	case <-ready:
	case <-tsWatch(t):
		t.Fatal("the inbound GET never opened")
	}
	// TS input: syntactically valid JSON that is not a JSON-RPC message.
	if _, err := pw.Write([]byte("event: message\ndata: {\"foo\":\"bar\"}\n\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errs:
		var ce *MCPClientError
		if !errors.As(err, &ce) || !strings.Contains(ce.Message, "Failed to parse message") {
			t.Fatalf("error = %T %v, want an MCPClientError containing Failed to parse message", err, err)
		}
	case <-tsWatch(t):
		t.Fatal("no error was reported for a message that is not JSON-RPC")
	}
}

func contextWithTimeout(t *testing.T, d time.Duration) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(t.Context(), d)
}
