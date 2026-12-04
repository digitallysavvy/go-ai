package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Round 117 CR (crprov item 2): caller hooks that run on goroutines the SDK
// started (the receive loop, the server-request goroutine, the inbound SSE
// goroutine and its reconnect timer) must not end the process. A panic is
// routed: the transport / client error callback (OnError), never silently.
// The entries are called synchronously here: a panic that escapes is the
// defect (on the SDK goroutine it would be a crash).

var r117crprovPanicValues = []struct {
	name string
	v    interface{}
}{
	{"string", "boom"},
	{"error", errors.New("boom")},
	{"nil", nil},
	{"int", 7},
}

type r117crprovErrSink struct {
	mu   sync.Mutex
	errs []error
}

func (s *r117crprovErrSink) add(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs = append(s.errs, err)
}

func (s *r117crprovErrSink) joined() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for _, e := range s.errs {
		b.WriteString(e.Error() + "\n")
	}
	return b.String()
}

func r117crprovNoPanic(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	var rec interface{}
	var panicked bool
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				panicked, rec = true, r
			}
		}()
		fn()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: blocked", what)
	}
	if panicked {
		t.Errorf("%s: a caller panic escaped the SDK goroutine entry: %v", what, rec)
	}
}

type r117crprovPanicTransport struct {
	mockTransport
	onReceive func()
	onSend    func()
}

func (p *r117crprovPanicTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	if p.onReceive != nil {
		p.onReceive()
	}
	return nil, errors.New("closed")
}

func (p *r117crprovPanicTransport) Send(ctx context.Context, m *MCPMessage) error {
	if p.onSend != nil {
		p.onSend()
	}
	return nil
}

func TestR117crprovMCPClientTransportPanicOnSDKGoroutines(t *testing.T) {
	for _, pv := range r117crprovPanicValues {
		pv := pv
		t.Run("receive/"+pv.name, func(t *testing.T) {
			sink := &r117crprovErrSink{}
			tr := &r117crprovPanicTransport{onReceive: func() { panic(pv.v) }}
			c := NewMCPClient(tr, MCPClientConfig{OnError: sink.add})
			r117crprovNoPanic(t, "receiveLoop", c.receiveLoop)
			if !strings.Contains(sink.joined(), "panicked") {
				t.Errorf("the panic of Transport.Receive was not reported through OnError: %q", sink.joined())
			}
		})
		t.Run("sendReply/"+pv.name, func(t *testing.T) {
			sink := &r117crprovErrSink{}
			tr := &r117crprovPanicTransport{onSend: func() { panic(pv.v) }}
			c := NewMCPClient(tr, MCPClientConfig{OnError: sink.add})
			r117crprovNoPanic(t, "handleRequest(ping)", func() {
				c.handleRequest(&MCPMessage{JSONRpc: "2.0", ID: 1, Method: "ping"})
			})
			if !strings.Contains(sink.joined(), "panicked") {
				t.Errorf("the panic of Transport.Send was not reported through OnError: %q", sink.joined())
			}
		})
	}
}

type r117crprovPanicAuth struct {
	fakeOAuthProvider
	v interface{}
}

func (p *r117crprovPanicAuth) Tokens(ctx context.Context) (*OAuthTokens, error) { panic(p.v) }

// The inbound SSE goroutine and its reconnect timer: the OAuth provider's
// Tokens and the config's RefreshTokenFunc run there.
func TestR117crprovMCPInboundSSECallbackPanics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
	}))
	defer srv.Close()
	for _, pv := range r117crprovPanicValues {
		pv := pv
		for _, which := range []string{"Tokens", "RefreshTokenFunc"} {
			t.Run(which+"/"+pv.name, func(t *testing.T) {
				sink := &r117crprovErrSink{}
				cfg := HTTPTransportConfig{URL: srv.URL, OnError: sink.add}
				if which == "Tokens" {
					cfg.AuthProvider = &r117crprovPanicAuth{v: pv.v}
				} else {
					cfg.OAuth = &OAuthConfig{AccessToken: "stale", RefreshTokenFunc: func(context.Context, *OAuthConfig) (string, time.Duration, error) { panic(pv.v) }}
				}
				tr := NewHTTPTransport(cfg)
				tr.SetProtocolVersion(ProtocolVersion)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				r117crprovNoPanic(t, "openInboundSSE", func() { tr.openInboundSSE(ctx, false, "") })
				if !strings.Contains(sink.joined(), "panicked") {
					t.Errorf("the panic was not reported through OnError: %q", sink.joined())
				}
				_ = tr.Close()
			})
		}
	}
	_ = fmt.Sprint
}

type r117crprovPanicStore struct {
	*memEventStore
	v interface{}
}

func (s *r117crprovPanicStore) Get(context.Context, string) (*MCPEventSubscription, error) {
	panic(s.v)
}

// A panic in the caller's Store (or OnEvent) is a failed delivery: 503 and
// OnError; a panic inside OnError itself is dropped. The handler never panics.
func TestR117crprovMCPEventWebhookCallbackPanics(t *testing.T) {
	for _, pv := range r117crprovPanicValues {
		for _, onErrPanics := range []bool{false, true} {
			pv, onErrPanics := pv, onErrPanics
			t.Run(fmt.Sprintf("%s/onErrorPanics=%v", pv.name, onErrPanics), func(t *testing.T) {
				sink := &r117crprovErrSink{}
				h, err := ExperimentalCreateMCPEventWebhook(MCPEventWebhookOptions{
					Store:   &r117crprovPanicStore{memEventStore: newMemEventStore(), v: pv.v},
					OnEvent: func(context.Context, MCPEventWebhookEventArgs) error { return nil },
					OnError: func(err error) {
						sink.add(err)
						if onErrPanics {
							panic("onerror")
						}
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest(http.MethodPost, "/hook?"+MCPEventCallbackKey+"=k", strings.NewReader("{}"))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-MCP-Subscription-Id", "s1")
				rec := httptest.NewRecorder()
				r117crprovNoPanic(t, "ServeHTTP", func() { h.ServeHTTP(rec, req) })
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("status = %d, want 503", rec.Code)
				}
				if !strings.Contains(sink.joined(), "panicked") {
					t.Errorf("OnError did not receive the panic: %q", sink.joined())
				}
			})
		}
	}
}
