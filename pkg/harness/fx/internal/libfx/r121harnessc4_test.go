package libfx

import (
	"net/http"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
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

// A caller's response body whose read error faults when the SDK inspects it
// (the end-of-body test of the streamNext host function ran errors.Is on the
// guest goroutine, inside wazero): the guest still ends cleanly and the stream
// fails like any read error.
func TestR121harnessC4StreamNextBodyErrorInspection(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range r121faults() {
		for _, m := range r121methods {
			f, m := f, m
			cells = append(cells, faultcell.Cell{Name: f.Name + "/" + m, Run: func(t *testing.T) {
				url := "https://ai-gateway.vercel.sh/x"
				data := map[uint32][]byte{1024: []byte("GET"), 1040: []byte(url)}
				open := code(
					i32Const(1024), i32Const(3), i32Const(1040), i32Const(int32(len(url))),
					i32Const(1500), i32Const(0), i32Const(1500), i32Const(0),
					call(importIndex(t, "fx", "fx_http_stream_open")), drop)
				poll := func(name string, args ...int32) []byte {
					var b []byte
					for _, a := range args {
						b = append(b, i32Const(a)...)
					}
					return code(b, call(importIndex(t, "fx", name)), drop)
				}
				start := code(open,
					poll("fx_http_stream_status", 1, 2000), poll("fx_http_stream_status", 1, 2000),
					poll("fx_http_stream_next", 1, 3000, 64), poll("fx_http_stream_next", 1, 3000, 64),
					poll("fx_http_stream_next", 1, 3000, 64))
				e := startFake(t, pinnedGuest(start, data), Options{Fetch: func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: r121errBody{err: &r121faultyErr{method: m, fire: f.Fire}}}, nil
				}})
				select {
				case <-e.Done():
				case <-time.After(20 * time.Second):
					t.Fatal("HANG: the engine never ended")
				}
				if err := e.Err(); err != nil {
					t.Fatalf("the engine failed: %v", err)
				}
			}})
		}
	}
	faultcell.RunAll(t, cells)
}
