package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

type r119Store struct {
	MCPEventStore
	v interface{}
}

func (s r119Store) Get(context.Context, string) (*MCPEventSubscription, error) { panic(s.v) }

type r119Transport struct {
	Transport
	v interface{}
}

func (t r119Transport) Receive(context.Context) (*MCPMessage, error) { panic(t.v) }

// Round 119: every direct recover of the package that builds panic text uses
// cycleguard.PanicText, so a panic value whose Error / String panics or
// calls runtime.Goexit is the site's error, not the end of the goroutine.
func TestR119providersMCPPanicTextSites(t *testing.T) {
	sites := []struct {
		name string
		run  func(v interface{}) string // the reported text
	}{
		{"webhook", func(v interface{}) string {
			var got string
			h := &mcpEventWebhook{opts: MCPEventWebhookOptions{Store: r119Store{v: v}, OnError: func(err error) { got = err.Error() }}}
			req := httptest.NewRequest(http.MethodPost, "/?"+MCPEventCallbackKey+"=k", strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-MCP-Subscription-Id", "id")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("status %d", rec.Code)
			}
			return got
		}},
		{"receive", func(v interface{}) string {
			var got string
			c := NewMCPClient(r119Transport{v: v}, MCPClientConfig{OnError: func(err error) { got = err.Error() }})
			c.receiveLoop()
			return got
		}},
		{"elicitation", func(v interface{}) string {
			_, err := callElicitationHandler(func(context.Context, ElicitationRequest) (ElicitResult, error) { panic(v) }, context.Background(), ElicitationRequest{})
			if err == nil {
				t.Error("no error")
				return ""
			}
			return err.Error()
		}},
		{"userCallback", func(v interface{}) string {
			var got string
			tr := &HTTPTransport{onError: func(err error) { got = err.Error() }, onSessionIDChange: func(string) { panic(v) }}
			tr.setSessionID("changed")
			return got
		}},
		{"recoverBackground", func(v interface{}) string {
			var mu sync.Mutex
			var got string
			tr := &HTTPTransport{onError: func(err error) { mu.Lock(); got = err.Error(); mu.Unlock() }}
			tr.bg.add()
			tr.bgDone(guard.Call("inbound SSE callback", func() { panic(v) }))
			tr.bg.wait()
			mu.Lock()
			defer mu.Unlock()
			return got
		}},
		{"asValidator", func(v interface{}) string {
			client := oauthTestClient(func(req *http.Request) (*http.Response, error) {
				return jsonResponse(http.StatusOK, `{"resource":"https://api.example.com/mcp-server","authorization_servers":["https://evil.example"]}`), nil
			})
			_, _, err := SelectOAuthAuthorizationServerURL(context.Background(), "https://api.example.com/mcp-server", OAuthDiscoveryOptions{
				HTTPClient:                     client,
				ValidateAuthorizationServerURL: func(string, string) error { panic(v) },
			})
			if err == nil {
				t.Error("no error")
				return ""
			}
			return err.Error()
		}},
	}
	n := 0
	for _, s := range sites {
		for _, pv := range panicvals.All() {
			s, pv := s, pv
			n++
			t.Run(s.name+"/"+pv.Name, func(t *testing.T) {
				var got string
				ended := make(chan bool, 1)
				// the site must return on its own goroutine: a Goexit in the
				// value's text method must not end it
				go func() {
					finished := false
					defer func() { ended <- finished }()
					got = s.run(pv.V)
					finished = true
				}()
				if !<-ended {
					t.Fatal("the goroutine ended (runtime.Goexit) inside the site")
				}
				if !strings.Contains(got, "panicked") {
					t.Fatalf("text %q does not report the panic", got)
				}
				if len(got) > 2<<20 {
					t.Fatalf("text of %d bytes", len(got))
				}
			})
		}
	}
	t.Logf("%d cells", n)
}

type r119LoopTransport struct {
	mockTransport
	arm   chan struct{} // closed: the next Receive faults (or returns the bad message)
	fault func()
	bad   bool // return a response without an id instead (OnError is called)
	sent  chan struct{}
}

func (p *r119LoopTransport) Connect(context.Context) error { return nil }
func (p *r119LoopTransport) Close() error                  { return nil }
func (p *r119LoopTransport) IsConnected() bool             { return true }
func (p *r119LoopTransport) Send(ctx context.Context, m *MCPMessage) error {
	if m.Method == "tools/list" {
		select {
		case p.sent <- struct{}{}:
		default:
		}
	}
	return nil
}
func (p *r119LoopTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	select {
	case <-p.arm:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if p.bad {
		return &MCPMessage{Result: json.RawMessage(`{}`)}, nil
	}
	p.fault()
	return nil, errors.New("unreachable")
}

// Round 119: a fault of the receive loop (Transport.Receive, or the OnError the
// loop calls for a protocol error, each a panic or a runtime.Goexit) fails the
// call that is waiting AND every later call, without waiting for a response the
// dead loop would have delivered. The report of the fault may itself call a
// faulting OnError: the connection-lost state is recorded first.
func TestR119providersMCPReceiveLoopFaultFailsEveryCall(t *testing.T) {
	loopFaults := []struct {
		name string
		bad  bool
		do   func()
	}{
		{"receive-panic", false, func() { panic("receive panic") }},
		{"receive-goexit", false, func() { runtime.Goexit() }},
		{"protocol-error-onerror", true, nil},
	}
	onErrors := map[string]func(error){
		"ok":     func(error) {},
		"panic":  func(error) { panic("OnError panic") },
		"goexit": func(error) { runtime.Goexit() },
	}
	cells := 0
	for _, lf := range loopFaults {
		for oname, onerr := range onErrors {
			if lf.bad && oname == "ok" {
				continue // no fault at all: a protocol error does not end the loop
			}
			lf, oname, onerr := lf, oname, onerr
			cells++
			t.Run(lf.name+"/onerror-"+oname, func(t *testing.T) {
				tr := &r119LoopTransport{arm: make(chan struct{}), fault: lf.do, bad: lf.bad, sent: make(chan struct{}, 1)}
				c := NewMCPClient(tr, MCPClientConfig{OnError: onerr, InitialInitializeResult: &InitializeResult{ProtocolVersion: LatestLegacyProtocolVersion, Capabilities: ServerCapabilities{Tools: &ToolsCapability{}}}})
				if err := c.Connect(context.Background()); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = c.Close() }()
				pending := make(chan error, 1)
				go func() {
					_, err := c.ListTools(context.Background())
					pending <- err
				}()
				<-tr.sent // the call is waiting for its response
				close(tr.arm)
				if lf.bad && oname != "ok" {
					// the loop survives OnError's panic; only a Goexit ends it
					if oname == "panic" {
						t.Skip("a panic of OnError does not end the loop")
					}
				}
				select {
				case err := <-pending:
					if err == nil {
						t.Fatal("the pending call succeeded")
					}
				case <-time.After(20 * time.Second):
					t.Fatal("HANG: the pending call is still waiting after the receive loop died")
				}
				later := make(chan error, 1)
				go func() {
					_, err := c.ListTools(context.Background())
					later <- err
				}()
				select {
				case err := <-later:
					if err == nil {
						t.Fatal("a later call succeeded")
					}
				case <-time.After(20 * time.Second):
					t.Fatal("HANG: a later call waits on the dead loop")
				}
			})
		}
	}
	t.Logf("%d cells", cells)
}

// Round 119: the elicitation handler Goexits (the guard reports) and the
// caller's OnError Goexits too: the server's request is still answered (the
// reply goes out before OnError is called).
func TestR119providersMCPRequestAnsweredBeforeOnError(t *testing.T) {
	for _, onerr := range []string{"ok", "panic", "goexit"} {
		onerr := onerr
		t.Run(onerr, func(t *testing.T) {
			tr := &r118csTransport{requests: make(chan *MCPMessage, 1)}
			tr.requests <- &MCPMessage{JSONRpc: "2.0", ID: 9, Method: "elicitation/create", Params: []byte(`{"message":"m","requestedSchema":{"type":"object"}}`)}
			cfg := MCPClientConfig{OnError: func(error) {
				switch onerr {
				case "panic":
					panic("OnError panic")
				case "goexit":
					runtime.Goexit()
				}
			}}
			c := NewMCPClient(tr, cfg)
			c.OnElicitationRequest(func(context.Context, ElicitationRequest) (ElicitResult, error) {
				runtime.Goexit()
				return ElicitResult{}, nil
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c.ctx, c.cancel = ctx, cancel
			go c.receiveLoop()
			deadline := time.Now().Add(20 * time.Second) // a failure bound, not an assertion of speed
			for tr.replyCount() == 0 && time.Now().Before(deadline) {
				time.Sleep(2 * time.Millisecond)
			}
			if tr.replyCount() == 0 {
				t.Fatal("the server request was never answered")
			}
			cancel()
		})
	}
}
