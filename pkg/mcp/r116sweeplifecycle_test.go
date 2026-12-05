package mcp

// Round 116 lifecycle sweep for MCPClient over an in-memory transport: every
// exit event of a request (answer, error answer, send failure, peer EOF,
// cancel, deadline, Close, panic in a caller callback) must leave no pending
// entry, no goroutine and a client that either works or fails at once.

import (
	"context"
	"errors"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type r116mcpTransport struct {
	mu        sync.Mutex
	in        chan *MCPMessage
	closed    chan struct{}
	closeOnce sync.Once
	onSend    func(msg *MCPMessage) error
	sent      []*MCPMessage
	connected bool
}

func newR116mcpTransport() *r116mcpTransport {
	return &r116mcpTransport{in: make(chan *MCPMessage, 64), closed: make(chan struct{})}
}

func (t *r116mcpTransport) Connect(context.Context) error {
	t.mu.Lock()
	t.connected = true
	t.mu.Unlock()
	return nil
}
func (t *r116mcpTransport) Close() error {
	t.closeOnce.Do(func() { close(t.closed) })
	return nil
}
func (t *r116mcpTransport) IsConnected() bool { return true }
func (t *r116mcpTransport) Send(ctx context.Context, m *MCPMessage) error {
	t.mu.Lock()
	t.sent = append(t.sent, m)
	fn := t.onSend
	t.mu.Unlock()
	if fn != nil {
		return fn(m)
	}
	return nil
}
func (t *r116mcpTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	select {
	case m := <-t.in:
		return m, nil
	default:
	}
	select {
	case m := <-t.in:
		return m, nil
	case <-t.closed:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (t *r116mcpTransport) sentMethods() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []string
	for _, m := range t.sent {
		out = append(out, m.Method)
	}
	return out
}

func r116mcpGoroutines() map[string]bool {
	buf := make([]byte, 1<<22)
	buf = buf[:runtime.Stack(buf, true)]
	out := map[string]bool{}
	for _, blk := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(blk, "go-ai/pkg/mcp") && !strings.Contains(blk, "testing.tRunner") && !strings.Contains(blk, "runtime.Stack") {
			out[strings.SplitN(blk, "[", 2)[0]] = true
		}
	}
	return out
}

func r116mcpWaitNoNew(t *testing.T, before map[string]bool, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var left []string
		for g := range r116mcpGoroutines() {
			if !before[g] {
				left = append(left, g)
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: goroutines started by the client still running: %v", what, left)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (c *MCPClient) r116pendingLen() int {
	c.pendingMu.RLock()
	defer c.pendingMu.RUnlock()
	return len(c.pending)
}

type r116mcpEnv struct {
	t  *testing.T
	tr *r116mcpTransport
	c  *MCPClient
}

func r116mcpNew(t *testing.T, cfg MCPClientConfig) *r116mcpEnv {
	t.Helper()
	tr := newR116mcpTransport()
	cfg.InitialInitializeResult = &InitializeResult{ProtocolVersion: LatestLegacyProtocolVersion, Capabilities: ServerCapabilities{Tools: &ToolsCapability{}}}
	c := NewMCPClient(tr, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	return &r116mcpEnv{t: t, tr: tr, c: c}
}

// answerWith makes the fake server answer every tools/call with result text.
func (e *r116mcpEnv) answerCalls() {
	e.tr.mu.Lock()
	e.tr.onSend = func(m *MCPMessage) error {
		if m.Method == "tools/call" {
			resp, _ := CreateResponse(m.ID, map[string]interface{}{"content": []interface{}{map[string]interface{}{"type": "text", "text": "ok"}}})
			e.tr.in <- resp
		}
		return nil
	}
	e.tr.mu.Unlock()
}

func (e *r116mcpEnv) call(ctx context.Context) error {
	e.t.Helper()
	ch := make(chan error, 1)
	go func() { _, err := e.c.CallTool(ctx, "t", nil); ch <- err }()
	select {
	case err := <-ch:
		return err
	case <-time.After(3 * time.Second):
		e.t.Fatal("CallTool blocked: a hang is a failure")
		return nil
	}
}

func (e *r116mcpEnv) waitSent(n int) {
	e.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		cnt := 0
		for _, m := range e.tr.sentMethods() {
			if m == "tools/call" {
				cnt++
			}
		}
		if cnt >= n {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatal("request never sent")
		}
		time.Sleep(time.Millisecond)
	}
}

func (e *r116mcpEnv) closeTwice(what string) {
	e.t.Helper()
	for i := 0; i < 2; i++ {
		ch := make(chan struct{})
		go func() { _ = e.c.Close(); close(ch) }()
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			e.t.Fatalf("%s: Close #%d blocked", what, i+1)
		}
	}
}

func TestR116SweepLifecycleMCPClient(t *testing.T) {
	cell := func(name string, cfg MCPClientConfig, fn func(e *r116mcpEnv)) {
		t.Run(name, func(t *testing.T) {
			before := r116mcpGoroutines()
			e := r116mcpNew(t, cfg)
			fn(e)
			e.closeTwice(name)
			if n := e.c.r116pendingLen(); n != 0 {
				t.Fatalf("%s: %d pending request(s) left after Close", name, n)
			}
			// after Close, a call fails at once
			if err := e.call(context.Background()); err == nil {
				t.Fatalf("%s: call on a closed client succeeded", name)
			}
			r116mcpWaitNoNew(t, before, name)
		})
	}

	cell("answer", MCPClientConfig{}, func(e *r116mcpEnv) {
		e.answerCalls()
		for i := 0; i < 3; i++ {
			if err := e.call(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if n := e.c.r116pendingLen(); n != 0 {
			t.Fatalf("pending = %d", n)
		}
	})

	cell("error-answer-then-next", MCPClientConfig{}, func(e *r116mcpEnv) {
		e.tr.mu.Lock()
		e.tr.onSend = func(m *MCPMessage) error {
			if m.Method == "tools/call" {
				e.tr.in <- CreateErrorResponse(m.ID, ErrorCodeInternalError, "boom", nil)
			}
			return nil
		}
		e.tr.mu.Unlock()
		if err := e.call(context.Background()); err == nil {
			t.Fatal("error answer produced no error")
		}
		if n := e.c.r116pendingLen(); n != 0 {
			t.Fatalf("pending = %d", n)
		}
		e.answerCalls()
		if err := e.call(context.Background()); err != nil {
			t.Fatalf("next call after an error answer: %v", err)
		}
	})

	cell("send-fails-then-next", MCPClientConfig{}, func(e *r116mcpEnv) {
		e.tr.mu.Lock()
		e.tr.onSend = func(m *MCPMessage) error { return errors.New("write failed") }
		e.tr.mu.Unlock()
		if err := e.call(context.Background()); err == nil {
			t.Fatal("failed send produced no error")
		}
		if n := e.c.r116pendingLen(); n != 0 {
			t.Fatalf("pending = %d after a failed send", n)
		}
		e.answerCalls()
		if err := e.call(context.Background()); err != nil {
			t.Fatalf("next call after a failed send: %v", err)
		}
	})

	cell("peer-eof-mid-call", MCPClientConfig{}, func(e *r116mcpEnv) {
		ch := make(chan error, 1)
		go func() { _, err := e.c.CallTool(context.Background(), "t", nil); ch <- err }()
		e.waitSent(1)
		_ = e.tr.Close() // the peer is gone: Receive returns EOF
		select {
		case err := <-ch:
			if err == nil {
				t.Fatal("call answered after the peer vanished")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("call blocked after peer EOF")
		}
		if err := e.call(context.Background()); err == nil {
			t.Fatal("call after peer EOF succeeded")
		}
		if n := e.c.r116pendingLen(); n != 0 {
			t.Fatalf("pending = %d", n)
		}
	})

	cell("ctx-cancel-mid-call", MCPClientConfig{}, func(e *r116mcpEnv) {
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan error, 1)
		go func() { _, err := e.c.CallTool(ctx, "t", nil); ch <- err }()
		e.waitSent(1)
		cancel()
		select {
		case err := <-ch:
			if err == nil {
				t.Fatal("cancelled call returned nil")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("cancelled call blocked")
		}
		if n := e.c.r116pendingLen(); n != 0 {
			t.Fatalf("pending = %d after cancel", n)
		}
		e.answerCalls()
		if err := e.call(context.Background()); err != nil {
			t.Fatalf("next call after cancel: %v", err)
		}
	})

	cell("deadline-then-late-answer", MCPClientConfig{RequestTimeoutMS: 30}, func(e *r116mcpEnv) {
		start := make(chan *MCPMessage, 1)
		e.tr.mu.Lock()
		e.tr.onSend = func(m *MCPMessage) error {
			if m.Method == "tools/call" {
				select {
				case start <- m:
				default:
				}
			}
			return nil
		}
		e.tr.mu.Unlock()
		if err := e.call(context.Background()); err == nil {
			t.Fatal("timed-out call returned nil")
		}
		late := <-start
		resp, _ := CreateResponse(late.ID, map[string]interface{}{"content": []interface{}{}})
		e.tr.in <- resp // a late answer for a forgotten request must not wedge or crash
		e.answerCalls()
		if err := e.call(context.Background()); err != nil {
			t.Fatalf("next call after a timeout: %v", err)
		}
	})

	cell("close-mid-call", MCPClientConfig{}, func(e *r116mcpEnv) {
		ch := make(chan error, 1)
		go func() { _, err := e.c.CallTool(context.Background(), "t", nil); ch <- err }()
		e.waitSent(1)
		e.closeTwice("close-mid-call")
		select {
		case err := <-ch:
			if err == nil {
				t.Fatal("call answered after Close")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("call blocked after Close")
		}
	})

	cell("duplicate-and-unknown-answers", MCPClientConfig{OnError: func(error) {}}, func(e *r116mcpEnv) {
		e.tr.mu.Lock()
		e.tr.onSend = func(m *MCPMessage) error {
			if m.Method == "tools/call" {
				resp, _ := CreateResponse(m.ID, map[string]interface{}{"content": []interface{}{}})
				e.tr.in <- resp
				e.tr.in <- resp
				bogus, _ := CreateResponse(uint64(99999), map[string]interface{}{})
				e.tr.in <- bogus
			}
			return nil
		}
		e.tr.mu.Unlock()
		for i := 0; i < 3; i++ {
			if err := e.call(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	})

	cell("elicitation-handler-panics", MCPClientConfig{OnError: func(error) {}}, func(e *r116mcpEnv) {
		e.c.OnElicitationRequest(func(context.Context, ElicitationRequest) (ElicitResult, error) {
			panic("caller callback panic")
		})
		req, _ := CreateRequest(uint64(7001), "elicitation/create", map[string]interface{}{"message": "m", "requestedSchema": map[string]interface{}{}})
		e.tr.in <- req
		// The server's request must be answered (with an error), not left
		// hanging, and the process must survive.
		deadline := time.Now().Add(3 * time.Second)
		for {
			e.tr.mu.Lock()
			answered := false
			for _, m := range e.tr.sent {
				if m.ID == uint64(7001) || m.ID == float64(7001) || m.ID == int64(7001) {
					answered = m.Error != nil
				}
			}
			e.tr.mu.Unlock()
			if answered {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("elicitation request left unanswered after the handler panicked")
			}
			time.Sleep(time.Millisecond)
		}
	})

	cell("onerror-panics", MCPClientConfig{OnError: func(error) { panic("onError panic") }}, func(e *r116mcpEnv) {
		bogus, _ := CreateResponse(uint64(99999), map[string]interface{}{})
		e.tr.in <- bogus
		time.Sleep(20 * time.Millisecond)
		e.answerCalls()
		if err := e.call(context.Background()); err != nil {
			t.Fatalf("client wedged after an OnError panic: %v", err)
		}
	})

	cell("nested-call-from-elicitation-handler", MCPClientConfig{}, func(e *r116mcpEnv) {
		e.answerCalls()
		inner := make(chan error, 1)
		e.c.OnElicitationRequest(func(ctx context.Context, _ ElicitationRequest) (ElicitResult, error) {
			_, err := e.c.CallTool(ctx, "t", nil)
			inner <- err
			return ElicitResult{Action: "cancel"}, nil
		})
		req, _ := CreateRequest(uint64(7002), "elicitation/create", map[string]interface{}{"message": "m", "requestedSchema": map[string]interface{}{}})
		e.tr.in <- req
		select {
		case err := <-inner:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("nested call from a handler blocked")
		}
	})
}

// A failed handshake must leave nothing behind.
func TestR116SweepLifecycleMCPConnectFailures(t *testing.T) {
	for _, name := range []string{"initialize-error-answer", "peer-closes-during-handshake", "ctx-cancel-during-handshake", "transport-connect-fails"} {
		t.Run(name, func(t *testing.T) {
			before := r116mcpGoroutines()
			tr := newR116mcpTransport()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			switch name {
			case "initialize-error-answer":
				tr.onSend = func(m *MCPMessage) error {
					if m.ID != nil && m.Method != "" {
						tr.in <- CreateErrorResponse(m.ID, ErrorCodeInternalError, "no", nil)
					}
					return nil
				}
			case "peer-closes-during-handshake":
				tr.onSend = func(m *MCPMessage) error { _ = tr.Close(); return nil }
			case "ctx-cancel-during-handshake":
				var c2 context.CancelFunc
				ctx, c2 = context.WithCancel(context.Background())
				tr.onSend = func(m *MCPMessage) error { c2(); return nil }
			}
			c := NewMCPClient(tr, MCPClientConfig{})
			var err error
			done := make(chan struct{})
			go func() {
				if name == "transport-connect-fails" {
					c = NewMCPClient(&r116failConnect{r116mcpTransport: tr}, MCPClientConfig{})
				}
				err = c.Connect(ctx)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("Connect blocked")
			}
			if err == nil {
				t.Fatal("Connect succeeded")
			}
			// the client is closed: a call fails at once, Close is idempotent
			if _, err := c.CallTool(context.Background(), "t", nil); err == nil {
				t.Fatal("call on a client whose Connect failed succeeded")
			}
			_ = c.Close()
			_ = c.Close()
			if n := c.r116pendingLen(); n != 0 {
				t.Fatalf("pending = %d", n)
			}
			r116mcpWaitNoNew(t, before, name)
		})
	}
}

type r116failConnect struct{ *r116mcpTransport }

func (r116failConnect) Connect(context.Context) error { return errors.New("dial failed") }
