package mcp

// Round 116 lifecycle sweep for the streamable HTTP and the legacy SSE
// transports, driven through MCPClient against httptest servers whose
// behaviour is switched per cell: answers (JSON / SSE), a stream that ends
// before the answer, a server that holds the POST open, an error status, a
// reset connection, a hung session DELETE, an inbound stream that keeps
// ending.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type r116httpServer struct {
	*httptest.Server
	mode    atomic.Value // string
	release chan struct{}
	gets    atomic.Int64
	deletes atomic.Int64
	once    sync.Once
}

func (s *r116httpServer) setMode(m string) { s.mode.Store(m) }
func (s *r116httpServer) unblock()         { s.once.Do(func() { close(s.release) }) }

func r116result(id interface{}) string {
	b, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": id, "result": map[string]interface{}{"content": []interface{}{map[string]interface{}{"type": "text", "text": "ok"}}}})
	return string(b)
}

func newR116httpServer(t *testing.T) *r116httpServer {
	s := &r116httpServer{release: make(chan struct{})}
	s.setMode("json")
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode := s.mode.Load().(string)
		switch r.Method {
		case http.MethodGet:
			s.gets.Add(1)
			if mode == "get-eof-loop" {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(200)
				return
			}
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodDelete:
			s.deletes.Add(1)
			if mode == "delete-hangs" {
				select {
				case <-s.release:
				case <-r.Context().Done():
				}
			}
			w.WriteHeader(200)
		case http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			var msg map[string]interface{}
			_ = json.Unmarshal(body, &msg)
			if msg["method"] != "tools/call" {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			id := msg["id"]
			switch mode {
			case "sse":
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(200)
				_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", r116result(id))
			case "sse-no-response":
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(200)
				_, _ = fmt.Fprint(w, ": nothing\n\n")
			case "hang":
				select {
				case <-s.release:
				case <-r.Context().Done():
				}
			case "500":
				http.Error(w, "boom", 500)
			case "reset":
				hj, _ := w.(http.Hijacker)
				c, _, _ := hj.Hijack()
				_ = c.Close()
			default:
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, r116result(id))
			}
		}
	}))
	t.Cleanup(func() { s.unblock(); s.Close() })
	return s
}

func r116httpClient(t *testing.T, s *r116httpServer, cfg MCPClientConfig) (*MCPClient, *HTTPTransport) {
	t.Helper()
	tr := NewHTTPTransport(HTTPTransportConfig{URL: s.URL, OnError: func(error) {}})
	cfg.InitialInitializeResult = &InitializeResult{ProtocolVersion: LatestLegacyProtocolVersion, Capabilities: ServerCapabilities{Tools: &ToolsCapability{}}}
	c := NewMCPClient(tr, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	return c, tr
}

func r116callWithin(t *testing.T, c *MCPClient, ctx context.Context, d time.Duration, what string) error {
	t.Helper()
	ch := make(chan error, 1)
	go func() { _, err := c.CallTool(ctx, "t", nil); ch <- err }()
	select {
	case err := <-ch:
		return err
	case <-time.After(d):
		t.Fatalf("%s: CallTool blocked: a hang is a failure", what)
		return nil
	}
}

func r116closeClient(t *testing.T, c *MCPClient, what string) {
	t.Helper()
	for i := 0; i < 2; i++ {
		ch := make(chan struct{})
		go func() { _ = c.Close(); close(ch) }()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: Close #%d blocked", what, i+1)
		}
	}
	if n := c.r116pendingLen(); n != 0 {
		t.Fatalf("%s: %d pending request(s) after Close", what, n)
	}
}

func TestR116SweepLifecycleMCPHTTP(t *testing.T) {
	cell := func(name string, fn func(t *testing.T, s *r116httpServer, c *MCPClient, tr *HTTPTransport)) {
		t.Run(name, func(t *testing.T) {
			before := r116mcpGoroutines()
			s := newR116httpServer(t)
			c, tr := r116httpClient(t, s, MCPClientConfig{})
			fn(t, s, c, tr)
			r116closeClient(t, c, name)
			s.unblock()
			s.CloseClientConnections()
			r116mcpWaitNoNew(t, before, name)
		})
	}
	bg := context.Background()

	cell("json-answer", func(t *testing.T, s *r116httpServer, c *MCPClient, _ *HTTPTransport) {
		for i := 0; i < 3; i++ {
			if err := r116callWithin(t, c, bg, 3*time.Second, "json"); err != nil {
				t.Fatal(err)
			}
		}
	})
	cell("sse-answer", func(t *testing.T, s *r116httpServer, c *MCPClient, _ *HTTPTransport) {
		s.setMode("sse")
		for i := 0; i < 3; i++ {
			if err := r116callWithin(t, c, bg, 3*time.Second, "sse"); err != nil {
				t.Fatal(err)
			}
		}
	})
	cell("sse-ends-before-answer", func(t *testing.T, s *r116httpServer, c *MCPClient, _ *HTTPTransport) {
		s.setMode("sse-no-response")
		if err := r116callWithin(t, c, bg, 3*time.Second, "sse-no-response"); err == nil {
			t.Fatal("a stream that ended before the answer produced no error")
		}
		s.setMode("json")
		if err := r116callWithin(t, c, bg, 3*time.Second, "next"); err != nil {
			t.Fatalf("next call: %v", err)
		}
	})
	cell("error-status-then-next", func(t *testing.T, s *r116httpServer, c *MCPClient, _ *HTTPTransport) {
		s.setMode("500")
		if err := r116callWithin(t, c, bg, 3*time.Second, "500"); err == nil {
			t.Fatal("500 produced no error")
		}
		s.setMode("json")
		if err := r116callWithin(t, c, bg, 3*time.Second, "next"); err != nil {
			t.Fatalf("next call: %v", err)
		}
	})
	cell("reset-then-next", func(t *testing.T, s *r116httpServer, c *MCPClient, _ *HTTPTransport) {
		s.setMode("reset")
		if err := r116callWithin(t, c, bg, 3*time.Second, "reset"); err == nil {
			t.Fatal("reset produced no error")
		}
		s.setMode("json")
		if err := r116callWithin(t, c, bg, 3*time.Second, "next"); err != nil {
			t.Fatalf("next call: %v", err)
		}
	})
	cell("hang-then-ctx-cancel", func(t *testing.T, s *r116httpServer, c *MCPClient, _ *HTTPTransport) {
		s.setMode("hang")
		ctx, cancel := context.WithTimeout(bg, 100*time.Millisecond)
		defer cancel()
		if err := r116callWithin(t, c, ctx, 3*time.Second, "hang"); err == nil {
			t.Fatal("call to a hung server returned nil")
		}
		s.unblock()
		s.setMode("json")
		if err := r116callWithin(t, c, bg, 3*time.Second, "next"); err != nil {
			t.Fatalf("next call after a cancelled hung call: %v", err)
		}
	})
	cell("hang-then-close", func(t *testing.T, s *r116httpServer, c *MCPClient, _ *HTTPTransport) {
		s.setMode("hang")
		ch := make(chan error, 1)
		go func() { _, err := c.CallTool(bg, "t", nil); ch <- err }()
		time.Sleep(50 * time.Millisecond)
		r116closeClient(t, c, "hang-then-close")
		select {
		case err := <-ch:
			if err == nil {
				t.Fatal("call returned nil after Close")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("call blocked after Close")
		}
	})
	cell("hung-session-delete-bounded-close", func(t *testing.T, s *r116httpServer, c *MCPClient, tr *HTTPTransport) {
		tr.setSessionID("sess-1")
		s.setMode("delete-hangs")
		ctx, cancel := context.WithTimeout(bg, 200*time.Millisecond)
		defer cancel()
		ch := make(chan struct{})
		go func() { _ = c.closeWith(ctx); close(ch) }()
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("CloseContext ignored its context on a hung DELETE")
		}
		s.setMode("json")
	})
	cell("inbound-stream-keeps-ending", func(t *testing.T, s *r116httpServer, c *MCPClient, _ *HTTPTransport) {
		s.setMode("get-eof-loop")
		time.Sleep(60 * time.Millisecond)
	})
}

func TestR116SweepLifecycleMCPHTTPNoReconnectAfterClose(t *testing.T) {
	s := newR116httpServer(t)
	s.setMode("get-eof-loop")
	tr := NewHTTPTransport(HTTPTransportConfig{URL: s.URL, OnError: func(error) {}})
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	_ = tr.Close()
	n := s.gets.Load()
	time.Sleep(300 * time.Millisecond)
	if got := s.gets.Load(); got != n {
		t.Fatalf("inbound stream reconnected after Close: %d -> %d GETs", n, got)
	}
	_ = tr.Close()
}

// legacy SSE transport

type r116sseServer struct {
	*httptest.Server
	mode    atomic.Value
	streams chan chan string // one channel per GET stream
	release chan struct{}
	once    sync.Once
}

func (s *r116sseServer) unblock() { s.once.Do(func() { close(s.release) }) }

// wstreamWait bounds how long a POST waits for the event stream to be free.
const wstreamWait = 5 * time.Second

func newR116sseServer(t *testing.T) *r116sseServer {
	s := &r116sseServer{streams: make(chan chan string, 8), release: make(chan struct{})}
	s.mode.Store("answer")
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			fl := w.(http.Flusher)
			// Register the stream before the endpoint event: the client may
			// POST as soon as it reads the event.
			out := make(chan string, 16)
			s.streams <- out
			_, _ = fmt.Fprint(w, "event: endpoint\ndata: /messages\n\n")
			fl.Flush()
			for {
				select {
				case msg, ok := <-out:
					if !ok {
						return
					}
					_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg)
					fl.Flush()
				case <-r.Context().Done():
					return
				case <-s.release:
					return
				}
			}
		}
		body, _ := io.ReadAll(r.Body)
		var msg map[string]interface{}
		_ = json.Unmarshal(body, &msg)
		if msg["method"] != "tools/call" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		switch s.mode.Load().(string) {
		case "500":
			http.Error(w, "boom", 500)
		case "hang":
			select {
			case <-s.release:
			case <-r.Context().Done():
			}
		case "drop-stream":
			w.WriteHeader(http.StatusAccepted)
			// Wait for the live stream (a concurrent POST may hold it for a
			// moment); a non-blocking take missed it on the Linux CI and the
			// stream was never dropped.
			select {
			case out := <-s.streams:
				close(out)
			case <-r.Context().Done():
			case <-time.After(wstreamWait):
			}
		default:
			w.WriteHeader(http.StatusAccepted)
			// the live stream is the first one opened
			select {
			case out := <-s.streams:
				out <- r116result(msg["id"])
				s.streams <- out
			case <-r.Context().Done():
			case <-time.After(wstreamWait):
			}
		}
	}))
	t.Cleanup(func() { s.unblock(); s.Close() })
	return s
}

func TestR116SweepLifecycleMCPSSE(t *testing.T) {
	cell := func(name string, fn func(t *testing.T, s *r116sseServer, c *MCPClient)) {
		t.Run(name, func(t *testing.T) {
			before := r116mcpGoroutines()
			s := newR116sseServer(t)
			tr := NewSSETransport(SSETransportConfig{URL: s.URL, OnError: func(error) {}})
			c := NewMCPClient(tr, MCPClientConfig{InitialInitializeResult: &InitializeResult{ProtocolVersion: LatestLegacyProtocolVersion, Capabilities: ServerCapabilities{Tools: &ToolsCapability{}}}})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := c.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			fn(t, s, c)
			r116closeClient(t, c, name)
			s.unblock()
			s.CloseClientConnections()
			r116mcpWaitNoNew(t, before, name)
		})
	}
	bg := context.Background()
	cell("answer", func(t *testing.T, s *r116sseServer, c *MCPClient) {
		for i := 0; i < 3; i++ {
			if err := r116callWithin(t, c, bg, 3*time.Second, "answer"); err != nil {
				t.Fatal(err)
			}
		}
	})
	cell("post-500-then-next", func(t *testing.T, s *r116sseServer, c *MCPClient) {
		s.mode.Store("500")
		if err := r116callWithin(t, c, bg, 3*time.Second, "500"); err == nil {
			t.Fatal("500 produced no error")
		}
		s.mode.Store("answer")
		if err := r116callWithin(t, c, bg, 3*time.Second, "next"); err != nil {
			t.Fatalf("next call: %v", err)
		}
	})
	cell("hang-then-ctx-cancel", func(t *testing.T, s *r116sseServer, c *MCPClient) {
		s.mode.Store("hang")
		ctx, cancel := context.WithTimeout(bg, 100*time.Millisecond)
		defer cancel()
		if err := r116callWithin(t, c, ctx, 3*time.Second, "hang"); err == nil {
			t.Fatal("hung call returned nil")
		}
		s.mode.Store("answer")
		if err := r116callWithin(t, c, bg, 3*time.Second, "next"); err != nil {
			t.Fatalf("next call: %v", err)
		}
	})
	cell("stream-ends-mid-call", func(t *testing.T, s *r116sseServer, c *MCPClient) {
		s.mode.Store("drop-stream")
		if err := r116callWithin(t, c, bg, 5*time.Second, "stream drop"); err == nil {
			t.Fatal("call answered although the event stream ended")
		}
		// the client now fails at once instead of waiting
		if err := r116callWithin(t, c, bg, 3*time.Second, "after drop"); err == nil {
			t.Fatal("call succeeded after the event stream ended")
		}
	})
	cell("close-mid-call", func(t *testing.T, s *r116sseServer, c *MCPClient) {
		s.mode.Store("hang")
		ch := make(chan error, 1)
		go func() { _, err := c.CallTool(bg, "t", nil); ch <- err }()
		time.Sleep(50 * time.Millisecond)
		r116closeClient(t, c, "close-mid-call")
		select {
		case err := <-ch:
			if err == nil {
				t.Fatal("call returned nil after Close")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("call blocked after Close")
		}
	})
}
