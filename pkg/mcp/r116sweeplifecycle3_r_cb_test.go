//go:build !windows

package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

func r116sl3cbCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

// r116sl3cbHTTPServer: initialize answers with a session id, the next request
// answers 404 (session expiry), the next 500; GET answers an event stream that
// ends at once, so the inbound loop reports errors from its goroutine.
func r116sl3cbHTTPServer(t *testing.T) *httptest.Server {
	var n atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
		case http.MethodDelete:
			w.WriteHeader(200)
		default:
			switch n.Add(1) {
			case 1:
				w.Header().Set("mcp-session-id", "sess-1")
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"`+LatestLegacyProtocolVersion+`","capabilities":{},"serverInfo":{"name":"s","version":"1"}}}`)
			case 2:
				w.WriteHeader(http.StatusAccepted)
			case 3:
				w.WriteHeader(http.StatusNotFound)
			default:
				http.Error(w, "boom", 500)
			}
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func r116sl3cbDrive(tr Transport) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := tr.Connect(ctx); err != nil {
		return "error: " + err.Error()
	}
	defer func() { _ = tr.Close() }()
	var last error
	for i, m := range []string{"initialize", "notifications/initialized", "tools/list", "tools/list", "tools/list"} {
		var msg *MCPMessage
		var err error
		if strings.HasPrefix(m, "notifications") {
			msg, err = CreateNotification(m, nil)
		} else {
			msg, err = CreateRequest(i+1, m, nil)
		}
		if err != nil {
			return "error: " + err.Error()
		}
		last = tr.Send(ctx, msg)
	}
	// let the inbound loop run (and report) for a moment: bounded by Close
	time.Sleep(100 * time.Millisecond)
	return fmt.Sprint("returned, last err=", last)
}

var r116sl3cbTable = cbcell.Table{
	"HTTPTransportConfig": {Zero: HTTPTransportConfig{}, Run: func(t *testing.T, plug func(interface{})) string {
		return r116sl3cbCatch(func() string {
			s := r116sl3cbHTTPServer(t)
			cfg := HTTPTransportConfig{URL: s.URL, InitialProtocolVersion: LatestLegacyProtocolVersion}
			plug(&cfg)
			return r116sl3cbDrive(NewHTTPTransport(cfg))
		})
	}},
	"SSETransportConfig": {Zero: SSETransportConfig{}, Run: func(t *testing.T, plug func(interface{})) string {
		return r116sl3cbCatch(func() string {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.Header().Set("Content-Type", "text/event-stream")
					w.WriteHeader(200)
					_, _ = fmt.Fprint(w, "event: endpoint\ndata: /post\n\n")
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
					_, _ = fmt.Fprint(w, "event: message\ndata: not json\n\n")
					return
				}
				http.Error(w, "boom", 500)
			}))
			defer s.Close()
			cfg := SSETransportConfig{URL: s.URL}
			plug(&cfg)
			tr := NewSSETransport(cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := tr.Connect(ctx); err != nil {
				return "error: " + err.Error()
			}
			defer func() { _ = tr.Close() }()
			msg, _ := CreateRequest(1, "ping", nil)
			err := tr.Send(ctx, msg)
			time.Sleep(100 * time.Millisecond)
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"StdioTransportConfig": {Zero: StdioTransportConfig{}, Run: func(t *testing.T, plug func(interface{})) string {
		return r116sl3cbCatch(func() string {
			cfg := StdioTransportConfig{Command: "/bin/sh", Args: []string{"-c", `echo notjson; echo '{"jsonrpc":"2.0","method":"x"}'; read l`}}
			plug(&cfg)
			tr := NewStdioTransport(cfg)
			if err := tr.Connect(context.Background()); err != nil {
				return "error: " + err.Error()
			}
			defer func() { _ = tr.Close() }()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			m, err := tr.Receive(ctx)
			return fmt.Sprint("returned ", m != nil, err)
		})
	}},
}

func r116sl3cbOAuthServer(t *testing.T) *httptest.Server {
	var u string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "oauth-protected-resource") {
			_, _ = fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q]}`, u, u)
			return
		}
		_, _ = fmt.Fprint(w, `{"access_token":"a","token_type":"Bearer","expires_in":3600,"refresh_token":"r"}`)
	}))
	u = s.URL
	t.Cleanup(s.Close)
	return s
}

func init() {
	for k, v := range map[string]cbcell.Entry{
		"OAuthConfig": {Zero: OAuthConfig{}, Run: func(t *testing.T, plug func(interface{})) string {
			return r116sl3cbCatch(func() string {
				cfg := &OAuthConfig{AccessToken: "old"}
				plug(cfg)
				h := NewHTTPTransport(HTTPTransportConfig{URL: "https://example.com/mcp", OAuth: cfg})
				s := NewSSETransport(SSETransportConfig{URL: "https://example.com/sse", OAuth: cfg})
				// a panic reaches the caller of the refresh and releases the single flight
				first := r116sl3cbCatch(func() string { return fmt.Sprint(h.refreshOAuthToken(context.Background())) })
				second := r116sl3cbCatch(func() string { return fmt.Sprint(s.refreshOAuthToken(context.Background())) })
				return first + " | " + second
			})
		}},
		"OAuthDiscoveryOptions": {Zero: OAuthDiscoveryOptions{}, Run: func(t *testing.T, plug func(interface{})) string {
			return r116sl3cbCatch(func() string {
				srv := r116sl3cbOAuthServer(t)
				o := OAuthDiscoveryOptions{HTTPClient: srv.Client(), TrustedOrigin: srv.URL}
				plug(&o)
				_, _, err := SelectOAuthAuthorizationServerURL(context.Background(), srv.URL+"/mcp", o)
				return fmt.Sprint("returned, err=", err)
			})
		}},
		"ExchangeOAuthAuthorizationParams": {Zero: ExchangeOAuthAuthorizationParams{}, Run: func(t *testing.T, plug func(interface{})) string {
			return r116sl3cbCatch(func() string {
				srv := r116sl3cbOAuthServer(t)
				p := ExchangeOAuthAuthorizationParams{Metadata: &OAuthAuthorizationServerMetadata{TokenEndpoint: srv.URL + "/token"}, AuthorizationCode: "c", CodeVerifier: "v", RedirectURI: "http://localhost/cb", HTTPClient: srv.Client(), TrustedOrigin: srv.URL}
				plug(&p)
				_, err := ExchangeOAuthAuthorization(context.Background(), srv.URL, p)
				return fmt.Sprint("returned, err=", err)
			})
		}},
		"RefreshOAuthAuthorizationParams": {Zero: RefreshOAuthAuthorizationParams{}, Run: func(t *testing.T, plug func(interface{})) string {
			return r116sl3cbCatch(func() string {
				srv := r116sl3cbOAuthServer(t)
				p := RefreshOAuthAuthorizationParams{Metadata: &OAuthAuthorizationServerMetadata{TokenEndpoint: srv.URL + "/token"}, RefreshToken: "r", HTTPClient: srv.Client(), TrustedOrigin: srv.URL}
				plug(&p)
				_, err := RefreshOAuthAuthorization(context.Background(), srv.URL, p)
				return fmt.Sprint("returned, err=", err)
			})
		}},
	} {
		r116sl3cbTable[k] = v
	}
}

func TestR116SweepLifecycle3MCPCallbackCellChild(t *testing.T) { cbcell.Child(t, r116sl3cbTable) }
func TestR116SweepLifecycle3MCPCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3cbTable, "TestR116SweepLifecycle3MCPCallbackCellChild")
}

// Exemptions (every struct below has func-typed exported fields):
//   - MCPClientConfig.OnError: panicking cell is TestR116SweepLifecycleMCPClient/onerror-panics
//     (the callback is dropped, the receive loop goes on).
//   - MCPEventsConfig.ValidateArguments: called synchronously inside
//     MCPEvents.Subscribe on the caller's goroutine, no lock held; a panic reaches the
//     caller (no state to release).
//   - MCPEventWebhookOptions (ValidatePayload, OnEvent, OnGap, OnTerminated, OnError):
//     run inside ServeHTTP, i.e. on the net/http server's per-request goroutine, whose
//     recover ends the request, not the process; the helper keeps no state between requests.
//   - MCPTransportSendOptions.OnResumptionToken: declared in transport.go and never
//     invoked by any transport (grep finds no call site).
func TestR116SweepLifecycle3MCPCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3cbTable, map[string]string{
		"MCPClientConfig":         "OnError: TestR116SweepLifecycleMCPClient/onerror-panics (callback dropped, receive loop continues)",
		"MCPEventsConfig":         "ValidateArguments runs synchronously in MCPEvents.Subscribe on the caller's goroutine with no lock held: a panic reaches the caller",
		"MCPEventWebhookOptions":  "callbacks run inside ServeHTTP on the net/http per-request goroutine (its recover ends the request); the helper keeps no state between requests",
		"MCPTransportSendOptions": "OnResumptionToken is declared but no transport ever calls it (no call site in non-test code)",
	})
}
