package mcp

// Round 116, sweep-dropped2, item 6: the MCP request paths. A tool-call or
// prompt argument that cannot be encoded must fail the call before the
// tools/call (prompts/get) request is sent; it must not be dropped or sent
// without the member.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type r116sweepdropped2FailsToEncode struct{}

func (r116sweepdropped2FailsToEncode) MarshalJSON() ([]byte, error) {
	return nil, errors.New("cannot encode")
}

type r116sweepdropped2Server struct {
	*httptest.Server
	mu      sync.Mutex
	methods []string
	bodies  []string
}

func r116sweepdropped2NewServer() *r116sweepdropped2Server {
	s := &r116sweepdropped2Server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(b, &msg)
		s.mu.Lock()
		s.methods = append(s.methods, msg.Method)
		s.bodies = append(s.bodies, string(b))
		s.mu.Unlock()
		if len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result string
		switch msg.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-03-26","capabilities":{"tools":{},"prompts":{}},"serverInfo":{"name":"s","version":"1"}}`
		case "tools/call":
			result = `{"content":[{"type":"text","text":"ok"}]}`
		case "prompts/get":
			result = `{"messages":[]}`
		default:
			result = `{}`
		}
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":`+string(msg.ID)+`,"result":`+result+`}`)
	}))
	return s
}

func (s *r116sweepdropped2Server) count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, m := range s.methods {
		if m == method {
			n++
		}
	}
	return n
}

func TestR116sweepdropped2UnencodableArgumentsFailBeforeTheRequest(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	kinds := map[string]interface{}{
		"fails":  r116sweepdropped2FailsToEncode{},
		"cycle":  cyc,
		"func":   func() {},
		"chan":   make(chan int),
		"nested": map[string]interface{}{"a": []interface{}{r116sweepdropped2FailsToEncode{}}},
	}
	for name, v := range kinds {
		for _, call := range []string{"tools/call", "prompts/get"} {
			srv := r116sweepdropped2NewServer()
			client, err := CreateHTTPMCPClient(srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := client.Connect(ctx); err != nil {
				cancel()
				srv.Close()
				t.Fatalf("connect: %v", err)
			}
			args := map[string]interface{}{"ok": 1, "bad": v}
			var callErr error
			if call == "tools/call" {
				_, callErr = client.CallTool(ctx, "t", args)
			} else {
				_, callErr = client.GetPrompt(ctx, "p", args)
			}
			sent := srv.count(call)
			_ = client.Close()
			cancel()
			srv.Close()
			// a func / chan member is an error here (tool input), like every
			// tool input of the SDK
			if callErr == nil || sent != 0 {
				t.Errorf("%s with a %s member: err=%v, %d %s requests sent, want an error and zero requests (bodies: %s)", call, name, callErr, sent, call, strings.Join(srv.bodies, " | "))
			}
		}
	}
}
