package libfx

import (
	"context"
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// r121faultyErr is an error returned by caller code (a response body, a tool)
// whose methods fault on demand: the SDK inspects caller errors (errors.Is /
// errors.As / Unwrap / Error) and must survive each.
type r121faultyErr struct {
	method string
	fire   func()
}

func (e *r121faultyErr) hit(m string) {
	if e.method == m {
		e.fire()
	}
}
func (e *r121faultyErr) Error() string { e.hit("Error"); return "caller error" }
func (e *r121faultyErr) Is(error) bool { e.hit("Is"); return false }
func (e *r121faultyErr) As(any) bool   { e.hit("As"); return false }
func (e *r121faultyErr) Unwrap() error { e.hit("Unwrap"); return nil }

type r121errBody struct{ err error }

func (b r121errBody) Read([]byte) (int, error) { return 0, b.err }
func (b r121errBody) Close() error             { return nil }

func r121faults() []faultcell.Fault {
	out := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		out = append(out, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	return out
}

var r121methods = []string{"Error", "Is", "As", "Unwrap"}

// guestCall places one host call of the pinned "fx" module in a fake guest.
func r121guestCall(t *testing.T, name string, args ...int32) []byte {
	var b []byte
	for _, a := range args {
		b = append(b, i32Const(a)...)
	}
	return code(b, call(importIndex(t, "fx", name)), drop)
}

func r121waitEnd(t *testing.T, e *Engine) {
	t.Helper()
	select {
	case <-e.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("HANG: the engine never ended")
	}
}

// Every place the runtime reads an error returned by caller code (errors.Is,
// errors.As, Unwrap, Error) survives each fault kind of each of those methods:
// the process stays up, nothing hangs, no goroutine is left, and the failure is
// the call's own (a failed stream, a failed tool call), never the end of the
// engine.
var r121sites = map[string]func(t *testing.T, bad error){
	// the end-of-body test of the streamNext host function (it ran errors.Is
	// inside wazero on the guest goroutine, where a fault aborted the engine)
	"stream-next-body-error": func(t *testing.T, bad error) {
		url := "https://ai-gateway.vercel.sh/x"
		data := map[uint32][]byte{1024: []byte("GET"), 1040: []byte(url)}
		start := code(
			r121guestCall(t, "fx_http_stream_open", 1024, 3, 1040, int32(len(url)), 1500, 0, 1500, 0),
			r121guestCall(t, "fx_http_stream_status", 1, 2000), r121guestCall(t, "fx_http_stream_status", 1, 2000),
			r121guestCall(t, "fx_http_stream_next", 1, 3000, 64), r121guestCall(t, "fx_http_stream_next", 1, 3000, 64),
			r121guestCall(t, "fx_http_stream_next", 1, 3000, 64))
		e := startFake(t, pinnedGuest(start, data), Options{Fetch: func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: r121errBody{err: bad}}, nil
		}})
		r121waitEnd(t, e)
		if err := e.Err(); err != nil {
			t.Fatalf("the engine failed: %v", err)
		}
	},
	// the error text of the core's tool_call request (Options.ExecuteTool)
	"core-request-tool-error": func(t *testing.T, bad error) {
		line := `{"jsonrpc":"2.0","id":7,"method":"libfx/tool_call","params":{"name":"t","input":{},"toolCallId":"c"}}` + "\n"
		wasm := pinnedGuest(code(fdCall(t, "fd_write", 1, 1032, 1104), fdCall(t, "fd_read", 0, 1024, 1100)), lineData(line))
		snap := gosnap.Take()
		var ran sync.WaitGroup
		ran.Add(1)
		e := startFake(t, wasm, Options{ExecuteTool: func(context.Context, string, json.RawMessage, string) (ToolResult, error) {
			defer ran.Done()
			return ToolResult{}, bad
		}})
		ran.Wait()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = e.Close(ctx)
		r121waitEnd(t, e)
		testwait.Recv(t, e.dispatched)
		// the request goroutine ends after its reply: wait for it before reading the error
		snap.Settled(t)
		if err := e.Err(); err != nil && strings.Contains(err.Error(), "core request") {
			t.Fatalf("the failed tool ended the engine: %v", err)
		}
	},
	// Agent.executeHostTool: the error of the tool's Execute
	"agent-host-tool-error": func(t *testing.T, bad error) {
		a := &Agent{tools: map[string]Tool{"t": {Name: "t", Execute: func(context.Context, json.RawMessage) (any, error) { return nil, bad }}}}
		turn := newBareTurn()
		turn.agent = a
		a.active = turn
		var res ToolResult
		var err error
		done := make(chan struct{})
		go func() {
			defer close(done)
			res, err = a.executeHostTool(context.Background(), "t", json.RawMessage("{}"), "c")
		}()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("HANG: executeHostTool did not return")
		}
		if err != nil || !res.IsError || res.Content == "" {
			t.Fatalf("result = %+v, %v; want a failed tool result with a message", res, err)
		}
	},
}

func TestR121harnessC4CallerErrorMatrix(t *testing.T) {
	var cells []faultcell.Cell
	for site, run := range r121sites {
		for _, f := range r121faults() {
			for _, m := range r121methods {
				site, run, f, m := site, run, f, m
				cells = append(cells, faultcell.Cell{Name: site + "/" + f.Name + "/" + m, Run: func(t *testing.T) {
					run(t, &r121faultyErr{method: m, fire: f.Fire})
				}})
			}
		}
	}
	faultcell.RunAll(t, cells)
}

// A caller tool error whose Error blocks holds the failed tool call only until
// the call's context ends: executeHostTool returns at once with a message.
func TestR121harnessL2BlockedToolErrorIsReleasedByContext(t *testing.T) {
	snap := gosnap.Take()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	a := &Agent{tools: map[string]Tool{"t": {Name: "t", Execute: func(context.Context, json.RawMessage) (any, error) {
		return nil, r121blockErr{entered, release}
	}}}}
	turn := newBareTurn()
	turn.agent = a
	a.active = turn
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan ToolResult, 1)
	go func() {
		res, _ := a.executeHostTool(ctx, "t", json.RawMessage("{}"), "c")
		got <- res
	}()
	testwait.Recv(t, entered)
	cancel()
	res, _ := testwait.Recv(t, got)
	if !res.IsError || res.Content == "" {
		t.Fatalf("result = %+v", res)
	}
	close(release)
	snap.Settled(t)
}

type r121blockErr struct{ entered, release chan struct{} }

func (e r121blockErr) Error() string {
	select {
	case e.entered <- struct{}{}:
	default:
	}
	<-e.release
	return "blocked"
}
