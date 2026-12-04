package mcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// Round 118 caller sweep, pkg/mcp. Class: caller-supplied code that runs on a
// goroutine the SDK started, where a fault (panic of any value, runtime.Goexit,
// a block past cancellation) is not routed. Every cell runs in a child process
// (faultcell): an unrouted fault kills the child or hangs it, which is the
// cell's failure. Routing contract: the fault becomes the call's error (when
// there is a call waiting), then the type's OnError (once), never a hang and no
// goroutine left (gosnap, checked by faultcell).

type r118csBad struct{}

func (r118csBad) Error() string  { panic("r118cs: Error of the panic value panics") }
func (r118csBad) String() string { panic("r118cs: String of the panic value panics") }

type r118csFault struct {
	name string
	do   func()
}

var r118csFaults = []r118csFault{
	{"panic-error", func() { panic(errors.New("r118cs boom")) }},
	{"panic-nil", func() { panic(nil) }},
	{"panic-badvalue", func() { panic(r118csBad{}) }},
	{"goexit", func() { runtime.Goexit() }},
}

// r118csIsFault: the text of a routed fault.
func r118csIsFault(s string) bool {
	return strings.Contains(s, "panicked") || strings.Contains(s, "runtime.Goexit") || strings.Contains(s, "ended its goroutine")
}

func r118csFaultCount(s *r117crprovErrSink) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.errs {
		if r118csIsFault(e.Error()) {
			n++
		}
	}
	return n
}

// r118csWaitFaults polls until the sink holds want fault reports (never a
// fixed sleep as the synchronisation: the watchdog only bounds a failure).
func r118csWaitFaults(t *testing.T, s *r117crprovErrSink, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for r118csFaultCount(s) < want && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	// a short settle to see a duplicate report (exactly once)
	time.Sleep(50 * time.Millisecond)
	if got := r118csFaultCount(s); got != want {
		t.Fatalf("OnError got %d fault report(s), want %d: %q", got, want, s.joined())
	}
}

func r118csWithin(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatalf("HANG: %s did not return", what)
	}
}

// ---- Transport that faults ------------------------------------------------

type r118csTransport struct {
	mockTransport
	fault    func() // Receive: called on the first call
	sendFlt  func() // Send: called on every reply
	sendErr  error
	requests chan *MCPMessage
	sentMu   sync.Mutex
	replies  []*MCPMessage
}

func (p *r118csTransport) Connect(context.Context) error { return nil }
func (p *r118csTransport) Close() error                  { return nil }
func (p *r118csTransport) IsConnected() bool             { return true }

func (p *r118csTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	if p.fault != nil {
		f := p.fault
		p.fault = nil
		f()
	}
	if p.requests != nil {
		select {
		case m := <-p.requests:
			return m, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (p *r118csTransport) Send(ctx context.Context, m *MCPMessage) error {
	p.sentMu.Lock()
	p.replies = append(p.replies, m)
	p.sentMu.Unlock()
	if m.Method == "" && m.ID != nil && p.sendFlt != nil {
		p.sendFlt()
	}
	return p.sendErr
}

func (p *r118csTransport) replyCount() int {
	p.sentMu.Lock()
	defer p.sentMu.Unlock()
	n := 0
	for _, m := range p.replies {
		if m.Method == "" && m.ID != nil {
			n++
		}
	}
	return n
}

// ---- receiveLoop: Transport.Receive, OnError ------------------------------

func TestR118callersweepMCPClientReceiveLoopCells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range r118csFaults {
		for _, onerr := range []string{"ok", "faults"} {
			f, onerr := f, onerr
			cells = append(cells, faultcell.Cell{Name: "receive/" + f.name + "/onerror-" + onerr, Run: func(t *testing.T) {
				sink := &r117crprovErrSink{}
				tr := &r118csTransport{fault: f.do}
				cfg := MCPClientConfig{OnError: sink.add}
				if onerr == "faults" {
					cfg.OnError = func(err error) { sink.add(err); panic("r118cs OnError panics too") }
				}
				c := NewMCPClient(tr, cfg)
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				var err error
				r118csWithin(t, "Connect", func() { err = c.Connect(ctx) })
				if err == nil {
					t.Fatal("Connect succeeded although the receive goroutine died")
				}
				if ctx.Err() != nil {
					t.Fatalf("HANG: Connect waited for its deadline instead of failing: %v", err)
				}
				// the Receive fault is reported through OnError exactly once
				r118csWaitFaults(t, sink, 1)
				_ = c.Close()
			}})
		}
	}
	faultcell.RunAll(t, cells)
}

// ---- handleRequest: Transport.Send, the elicitation handler, OnError ------

func TestR118callersweepMCPClientServerRequestCells(t *testing.T) {
	var cells []faultcell.Cell
	shapes := []string{"ping", "elicitation"}
	sites := []string{"send", "handler", "onerror"}
	for _, f := range r118csFaults {
		for _, shape := range shapes {
			for _, site := range sites {
				if shape == "ping" && site == "handler" {
					continue
				}
				f, shape, site := f, shape, site
				cells = append(cells, faultcell.Cell{Name: "request/" + shape + "/" + site + "/" + f.name, Run: func(t *testing.T) {
					sink := &r117crprovErrSink{}
					msg := &MCPMessage{JSONRpc: "2.0", ID: 9, Method: "ping"}
					if shape == "elicitation" {
						msg = &MCPMessage{JSONRpc: "2.0", ID: 9, Method: "elicitation/create", Params: []byte(`{"message":"m","requestedSchema":{"type":"object"}}`)}
					}
					tr := &r118csTransport{requests: make(chan *MCPMessage, 1)}
					tr.requests <- msg
					cfg := MCPClientConfig{OnError: sink.add}
					if site == "send" {
						tr.sendFlt = f.do
					}
					if site == "onerror" {
						// OnError is reached through a failing Send (an error return)
						tr.sendErr = errors.New("r118cs send failed")
						cfg.OnError = func(err error) { sink.add(err); f.do() }
					}
					c := NewMCPClient(tr, cfg)
					if shape == "elicitation" {
						c.OnElicitationRequest(func(context.Context, ElicitationRequest) (ElicitResult, error) {
							if site == "handler" {
								f.do()
							}
							return ElicitResult{Action: "accept"}, nil
						})
					}
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					c.ctx, c.cancel = ctx, cancel
					go c.receiveLoop()
					switch site {
					case "send", "handler":
						// the fault is the server request's error: it reaches OnError once
						// (and a handler fault answers the server with an error reply)
						r118csWaitFaults(t, sink, 1)
						if site == "handler" {
							deadline := time.Now().Add(10 * time.Second)
							for tr.replyCount() == 0 && time.Now().Before(deadline) {
								time.Sleep(5 * time.Millisecond)
							}
							if tr.replyCount() == 0 {
								t.Fatal("the server request was never answered after a handler fault")
							}
						}
					case "onerror":
						// OnError faults while reporting a Send error: the process lives, no hang
						deadline := time.Now().Add(10 * time.Second)
						for tr.replyCount() == 0 && time.Now().Before(deadline) {
							time.Sleep(5 * time.Millisecond)
						}
						if tr.replyCount() == 0 {
							t.Fatal("no reply sent")
						}
					}
					cancel()
					_ = c.Close()
				}})
			}
		}
	}
	faultcell.RunAll(t, cells)
}

var _ = io.EOF
var _ = http.StatusOK
var _ atomic.Int32

// ---- waitForElicitation (the handler runs on a goroutine of its own) -------

func TestR118callersweepMCPWaitForElicitationCells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range r118csFaults {
		for _, cancelAt := range []string{"never", "before"} {
			f, cancelAt := f, cancelAt
			cells = append(cells, faultcell.Cell{Name: "elicit/" + f.name + "/cancel-" + cancelAt, Run: func(t *testing.T) {
				c := NewMCPClient(&r118csTransport{}, MCPClientConfig{})
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				if cancelAt == "before" {
					cancel()
				}
				var err error
				r118csWithin(t, "waitForElicitation", func() {
					_, err = c.waitForElicitation(ctx, func(context.Context, ElicitationRequest) (ElicitResult, error) {
						f.do()
						return ElicitResult{Action: "accept"}, nil
					}, ElicitationRequest{})
				})
				if err == nil {
					t.Fatal("no error for a faulting handler")
				}
				if cancelAt == "never" {
					if ctx.Err() != nil {
						t.Fatalf("HANG: waited for the deadline: %v", err)
					}
					if !r118csIsFault(err.Error()) && !strings.Contains(err.Error(), "r118cs") && !strings.Contains(err.Error(), "nil") && !strings.Contains(err.Error(), "String of the panic") {
						t.Fatalf("the error does not carry the fault: %v", err)
					}
				}
				_ = c.Close()
			}})
		}
	}
	faultcell.RunAll(t, cells)
}

// ---- HTTP transport: SSE response of a POST, inbound SSE GET --------------

// r118csBody is a response body of the caller's SSEClient that faults.
type r118csBody struct {
	readFault  func() // Read: on the first Read (nil: none)
	afterEvent bool   // fault on the second Read (after one event)
	closeFault func() // Close
	data       string
	reads      atomic.Int32
	blockRead  bool // Read blocks until Close
	closed     chan struct{}
	closeOnce  sync.Once
	faultOnce  atomic.Bool
	reading    chan struct{}
	readingOne sync.Once
	off        int
}

func newR118csBody(data string) *r118csBody {
	return &r118csBody{data: data, closed: make(chan struct{}), reading: make(chan struct{})}
}

func (b *r118csBody) Read(p []byte) (int, error) {
	n := b.reads.Add(1)
	b.readingOne.Do(func() { close(b.reading) })
	if b.readFault != nil && ((!b.afterEvent && n == 1) || (b.afterEvent && n == 2)) {
		b.readFault()
	}
	if b.off < len(b.data) {
		c := copy(p, b.data[b.off:])
		b.off += c
		return c, nil
	}
	if b.blockRead {
		<-b.closed
	}
	return 0, io.EOF
}

func (b *r118csBody) Close() error {
	b.closeOnce.Do(func() { close(b.closed) })
	if b.closeFault != nil && b.faultOnce.CompareAndSwap(false, true) {
		b.closeFault() // the first Close only: a later Close on the caller's goroutine is not the cell
	}
	return nil
}

type r118csSSEClient struct {
	mu   sync.Mutex
	post func() *r118csBody // POST response
	get  func() *r118csBody // inbound GET response
}

func (c *r118csSSEClient) Do(req *http.Request) (*http.Response, error) {
	var b *r118csBody
	if req.Method == http.MethodPost {
		b = c.post()
	} else if c.get != nil {
		b = c.get()
	}
	if b == nil {
		return &http.Response{StatusCode: http.StatusMethodNotAllowed, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: b}, nil
}

const r118csEvent = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/x\"}\n\n"

// A POST whose response is an event stream: the body is read (and closed) on a
// goroutine the transport starts. A fault of Read or Close is reported through
// OnError once; the transport closes; nothing is left running.
func TestR118callersweepMCPHTTPPostSSECells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range r118csFaults {
		for _, site := range []string{"read", "read-after-event", "close"} {
			for _, cancelAt := range []string{"never", "after-send"} {
				if site != "close" && cancelAt == "after-send" {
					continue
				}
				f, site, cancelAt := f, site, cancelAt
				cells = append(cells, faultcell.Cell{Name: "postsse/" + site + "/" + f.name + "/cancel-" + cancelAt, Run: func(t *testing.T) {
					sink := &r117crprovErrSink{}
					body := newR118csBody(r118csEvent)
					switch site {
					case "read", "read-after-event":
						body.readFault = f.do
						body.afterEvent = site == "read-after-event"
					case "close":
						body.closeFault = f.do
						body.blockRead = cancelAt == "after-send"
						body.data = ""
						if cancelAt == "never" {
							body.data = r118csEvent
						}
					}
					tr := NewHTTPTransport(HTTPTransportConfig{
						URL: "http://localhost:9999/mcp", InitialProtocolVersion: LatestLegacyProtocolVersion,
						SSEClient: &r118csSSEClient{post: func() *r118csBody { return body }},
						OnError:   sink.add,
					})
					tr.connected = true
					msg, _ := CreateRequest(7, "tools/list", nil)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					var err error
					r118csWithin(t, "Send", func() { err = tr.Send(ctx, msg) })
					if err != nil {
						t.Fatalf("Send: %v", err)
					}
					if site == "close" && cancelAt == "after-send" {
						<-body.reading
						cancel() // closeBodyWhenDone's AfterFunc runs Close on a goroutine of its own
					}
					r118csWaitFaults(t, sink, 1)
					r118csWithin(t, "Close", func() { _ = tr.Close() })
				}})
			}
		}
	}
	faultcell.RunAll(t, cells)
}

// The standing inbound SSE GET: Read and Close of the body of the caller's
// SSEClient, with Close of the transport as the cancel.
func TestR118callersweepMCPHTTPInboundSSECells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range r118csFaults {
		for _, site := range []string{"read", "read-after-event", "close-on-transport-close"} {
			f, site := f, site
			cells = append(cells, faultcell.Cell{Name: "inbound/" + site + "/" + f.name, Run: func(t *testing.T) {
				sink := &r117crprovErrSink{}
				body := newR118csBody(r118csEvent)
				switch site {
				case "read", "read-after-event":
					body.readFault = f.do
					body.afterEvent = site == "read-after-event"
				case "close-on-transport-close":
					body.closeFault = f.do
					body.blockRead = true
				}
				var gets atomic.Int32
				sse := &r118csSSEClient{get: func() *r118csBody {
					if gets.Add(1) == 1 {
						return body
					}
					return nil
				}}
				tr := NewHTTPTransport(HTTPTransportConfig{
					URL: "http://localhost:9999/mcp", InitialProtocolVersion: LatestLegacyProtocolVersion,
					SSEClient: sse, OnError: sink.add,
				})
				if err := tr.Connect(context.Background()); err != nil {
					t.Fatal(err)
				}
				if site == "close-on-transport-close" {
					<-body.reading
					r118csWithin(t, "Close", func() { _ = tr.Close() })
					r118csWaitFaults(t, sink, 1)
					return
				}
				r118csWaitFaults(t, sink, 1)
				r118csWithin(t, "Close", func() { _ = tr.Close() })
			}})
		}
	}
	faultcell.RunAll(t, cells)
}

// The legacy SSE transport: the reader goroutine reads and closes the body of
// the caller's SSEClient. Before the endpoint event a fault is Connect's
// error; after it, an OnError report.
func TestR118callersweepMCPSSETransportCells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range r118csFaults {
		for _, site := range []string{"read-before-endpoint", "read-after-endpoint", "close-at-end"} {
			f, site := f, site
			cells = append(cells, faultcell.Cell{Name: "sse/" + site + "/" + f.name, Run: func(t *testing.T) {
				sink := &r117crprovErrSink{}
				body := newR118csBody("event: endpoint\ndata: /messages\n\n")
				switch site {
				case "read-before-endpoint":
					body.readFault = f.do
				case "read-after-endpoint":
					body.readFault, body.afterEvent = f.do, true
				case "close-at-end":
					body.closeFault = f.do
				}
				tr := NewSSETransport(SSETransportConfig{
					URL:       "http://localhost:9999/sse",
					SSEClient: &r118csSSEClient{get: func() *r118csBody { return body }},
					OnError:   sink.add,
				})
				var err error
				r118csWithin(t, "Connect", func() { err = tr.Connect(context.Background()) })
				if site == "read-before-endpoint" {
					if err == nil || !r118csIsFault(err.Error()) && !strings.Contains(err.Error(), "failed to read") {
						t.Fatalf("Connect error = %v, want the fault", err)
					}
				} else if err != nil {
					t.Fatalf("Connect: %v", err)
				}
				switch site {
				case "read-before-endpoint":
					r118csWaitFaults(t, sink, 1) // Connect reports its failure through OnError
				default:
					r118csWaitFaults(t, sink, 1)
				}
				r118csWithin(t, "Close", func() { _ = tr.Close() })
			}})
		}
	}
	faultcell.RunAll(t, cells)
}

// Second pass over the fixes: the body faults in Read AND in Close (two faults
// on one goroutine, the second while the first unwinds), with the request
// cancelled: nothing escapes, at least one report reaches OnError, no hang.
func TestR118callersweepMCPHTTPPostSSEReadAndCloseFaultCells(t *testing.T) {
	var cells []faultcell.Cell
	for _, rf := range r118csFaults {
		for _, cf := range r118csFaults {
			rf, cf := rf, cf
			cells = append(cells, faultcell.Cell{Name: "postsse/read-and-close/" + rf.name + "+" + cf.name, Run: func(t *testing.T) {
				sink := &r117crprovErrSink{}
				body := newR118csBody(r118csEvent)
				body.readFault, body.closeFault = rf.do, cf.do
				tr := NewHTTPTransport(HTTPTransportConfig{
					URL: "http://localhost:9999/mcp", InitialProtocolVersion: LatestLegacyProtocolVersion,
					SSEClient: &r118csSSEClient{post: func() *r118csBody { return body }}, OnError: sink.add,
				})
				tr.connected = true
				msg, _ := CreateRequest(7, "tools/list", nil)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var err error
				r118csWithin(t, "Send", func() { err = tr.Send(ctx, msg) })
				if err != nil {
					t.Fatal(err)
				}
				deadline := time.Now().Add(10 * time.Second)
				for r118csFaultCount(sink) == 0 && time.Now().Before(deadline) {
					time.Sleep(5 * time.Millisecond)
				}
				if r118csFaultCount(sink) == 0 {
					t.Fatalf("no fault reported: %q", sink.joined())
				}
				r118csWithin(t, "Close", func() { _ = tr.Close() })
			}})
		}
	}
	faultcell.RunAll(t, cells)
}
