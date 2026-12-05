package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Round 118 transport (carry-in from the callback lint: an interface call whose
// method name also has a concrete method in package mcp is not followed). The
// Transport interface calls reachable from an SDK goroutine are
// client.go receiveSafe (Receive, from receiveLoop) and sendReply (Send, from
// handleRequest). Cells: every server-request shape x panic of Send, every
// elicitation handler / OnError panic x shape; the panic is routed (OnError or
// the connection-lost path) and never escapes.
func TestR118transportServerRequestPanicCells(t *testing.T) {
	requests := []struct {
		name string
		msg  *MCPMessage
		elic bool // register a handler
	}{
		{"ping", &MCPMessage{JSONRpc: "2.0", ID: 1, Method: "ping"}, false},
		{"unknown-method", &MCPMessage{JSONRpc: "2.0", ID: 2, Method: "sampling/createMessage"}, false},
		{"elicitation-no-handler", &MCPMessage{JSONRpc: "2.0", ID: 3, Method: "elicitation/create", Params: json.RawMessage(`{"message":"m","requestedSchema":{}}`)}, false},
		{"elicitation-invalid-params", &MCPMessage{JSONRpc: "2.0", ID: 4, Method: "elicitation/create", Params: json.RawMessage(`"nope"`)}, true},
		{"elicitation-ok", &MCPMessage{JSONRpc: "2.0", ID: 5, Method: "elicitation/create", Params: json.RawMessage(`{"message":"m","requestedSchema":{"type":"object"}}`)}, true},
	}
	hooks := []string{"send", "onerror", "send+onerror", "handler", "handler+send", "handler+onerror"}
	cells := 0
	for _, pv := range r117crprovPanicValues {
		for _, rq := range requests {
			for _, hk := range hooks {
				pv, rq, hk := pv, rq, hk
				t.Run(pv.name+"/"+rq.name+"/"+hk, func(t *testing.T) {
					sink := &r117crprovErrSink{}
					tr := &r117crprovPanicTransport{}
					if strings.Contains(hk, "send") {
						tr.onSend = func() { panic(pv.v) }
					}
					cfg := MCPClientConfig{OnError: sink.add}
					if strings.Contains(hk, "onerror") {
						cfg.OnError = func(err error) { sink.add(err); panic(pv.v) }
					}
					c := NewMCPClient(tr, cfg)
					if rq.elic {
						c.OnElicitationRequest(func(context.Context, ElicitationRequest) (ElicitResult, error) {
							if strings.Contains(hk, "handler") {
								panic(pv.v)
							}
							return ElicitResult{Action: "accept"}, nil
						})
					}
					r117crprovNoPanic(t, "handleRequest", func() { c.handleRequest(rq.msg) })
					// a Send panic must be reported (OnError sees it), unless OnError itself panics (then dropped)
					if strings.Contains(hk, "send") && !strings.Contains(hk, "onerror") && !strings.Contains(sink.joined(), "panicked") {
						t.Errorf("Send panic not reported: %q", sink.joined())
					}
				})
				cells++
			}
		}
	}
	t.Logf("%d cells", cells)
}

// receiveLoop: a Receive panic ends the loop, reports, and marks the
// connection lost (a goroutine-level run, not a synchronous call).
func TestR118transportReceiveLoopPanicMarksConnLost(t *testing.T) {
	for _, pv := range r117crprovPanicValues {
		sink := &r117crprovErrSink{}
		tr := &r117crprovPanicTransport{onReceive: func() { panic(pv.v) }}
		c := NewMCPClient(tr, MCPClientConfig{OnError: func(err error) { sink.add(err); panic("onerror too") }})
		done := make(chan struct{})
		go func() { defer close(done); c.receiveLoop() }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: receiveLoop did not end", pv.name)
		}
		select {
		case <-c.connLost:
		default:
			t.Errorf("%s: connection not marked lost", pv.name)
		}
		if !strings.Contains(sink.joined(), "panicked") {
			t.Errorf("%s: not reported: %q", pv.name, sink.joined())
		}
	}
}
