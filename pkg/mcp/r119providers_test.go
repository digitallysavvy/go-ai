package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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
			st, _ := h.handleSafe(httptest.NewRecorder(), req)
			if st != http.StatusServiceUnavailable {
				t.Errorf("status %d", st)
			}
			return got
		}},
		{"receive", func(v interface{}) string {
			var got string
			c := &MCPClient{transport: r119Transport{v: v}, config: MCPClientConfig{OnError: func(err error) { got = err.Error() }}}
			_, err := c.receiveSafe()
			if err == nil {
				t.Error("no error")
				return ""
			}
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
			tr := &HTTPTransport{onError: func(err error) { got = err.Error() }}
			tr.runUserCallback("cb", func() { panic(v) })
			return got
		}},
		{"recoverBackground", func(v interface{}) string {
			var mu sync.Mutex
			var got string
			tr := &HTTPTransport{onError: func(err error) { mu.Lock(); got = err.Error(); mu.Unlock() }}
			func() { defer tr.recoverBackground("bg"); panic(v) }()
			tr.bg.wait()
			mu.Lock()
			defer mu.Unlock()
			return got
		}},
		{"asValidator", func(v interface{}) string {
			err := validateASURLRecovering(func() error { panic(v) })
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
