package http

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// An error a caller's RoundTripper, body reader or callback returns may have a
// cause chain that never ends: errors.Is / errors.As / errors.Unwrap loops
// spin on it (or, for a joined tree, overflow the stack). Every exported
// entry point of this package that reads such an error must return, so each
// one is fed every cyclic shape, behind a watchdog.

type cycSelf struct{}

func (e *cycSelf) Error() string { return "self-wrapping" }
func (e *cycSelf) Unwrap() error { return e }

type cycNode struct {
	name string
	next *cycNode
}

func (e *cycNode) Error() string { return "cyclic node " + e.name }
func (e *cycNode) Unwrap() error { return e.next }

type cycJoin struct{ kids []error }

func (e *cycJoin) Error() string   { return "cyclic join" }
func (e *cycJoin) Unwrap() []error { return e.kids }

// cycShapes returns a fresh error of every cyclic shape.
func cycShapes() map[string]error {
	a, b := &cycNode{name: "a"}, &cycNode{name: "b"}
	a.next, b.next = b, a
	j := &cycJoin{}
	j.kids = []error{errors.New("leaf"), j}
	return map[string]error{"self-wrapping": &cycSelf{}, "two-node cycle": a, "joined cycle": j}
}

// cycErrReader fails every read with err.
type cycErrReader struct{ err error }

func (r cycErrReader) Read([]byte) (int, error) { return 0, r.err }

type cycBody struct {
	io.Reader
}

func (cycBody) Close() error { return nil }

func cycClient(rt http.RoundTripper, cfg Config) *Client {
	cfg.BaseURL = "http://example.test"
	cfg.HTTPClient = &http.Client{Transport: rt}
	return NewClient(cfg)
}

// cycCalls are the entry points, each given one cyclic error.
func cycCalls() map[string]func(err error) {
	failingTransport := func(err error) http.RoundTripper {
		return chainRoundTripper(func(*http.Request) (*http.Response, error) { return nil, err })
	}
	failingBody := func(err error) http.RoundTripper {
		return chainRoundTripper(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: cycBody{cycErrReader{err}}}, nil
		})
	}
	get := Request{Method: http.MethodGet, Path: "/"}
	var out map[string]any
	calls := map[string]func(err error){
		"TransportError":         func(err error) { _ = TransportError(err) },
		"TransportErrorCtx live": func(err error) { _ = TransportErrorCtx(context.Background(), err) },
		"TransportErrorCtx done": func(err error) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_ = TransportErrorCtx(ctx, err)
		},
		"IsConnectionFailure":    func(err error) { _ = IsConnectionFailure(err) },
		"NoResponseError":        func(err error) { _, _ = NoResponseError(err) },
		"RejectFetch":            func(err error) { _ = RejectFetch(err) },
		"UnwrapFetchRejection":   func(err error) { _ = UnwrapFetchRejection(err) },
		"FetchRejectionCause":    func(err error) { _, _ = FetchRejectionCause(err) },
		"RejectFetch then Cause": func(err error) { _, _ = FetchRejectionCause(RejectFetch(err)) },
		"SuccessfulResponseFailure": func(err error) {
			_ = SuccessfulResponseFailure(&http.Response{StatusCode: 200, Header: http.Header{}}, err).Error()
		},
		"Do (transport error)": func(err error) { _, _ = cycClient(failingTransport(err), Config{}).Do(context.Background(), get) },
		"DoJSON (transport error)": func(err error) {
			_ = cycClient(failingTransport(err), Config{}).DoJSON(context.Background(), get, &out)
		},
		"DoJSONResponse (transport error)": func(err error) {
			_, _ = cycClient(failingTransport(err), Config{}).DoJSONResponse(context.Background(), get, &out)
		},
		"DoStream (transport error)": func(err error) { _, _ = cycClient(failingTransport(err), Config{}).DoStream(context.Background(), get) },
		"Post (transport error)": func(err error) {
			_, _ = cycClient(failingTransport(err), Config{}).Post(context.Background(), "/", map[string]any{})
		},
		"PostJSON (transport error)": func(err error) {
			_ = cycClient(failingTransport(err), Config{}).PostJSON(context.Background(), "/", map[string]any{}, &out)
		},
		"Get (transport error)": func(err error) { _, _ = cycClient(failingTransport(err), Config{}).Get(context.Background(), "/") },
		"GetJSON (transport error)": func(err error) {
			_ = cycClient(failingTransport(err), Config{}).GetJSON(context.Background(), "/", &out)
		},
		"Do (body read error)":     func(err error) { _, _ = cycClient(failingBody(err), Config{}).Do(context.Background(), get) },
		"DoJSON (body read error)": func(err error) { _ = cycClient(failingBody(err), Config{}).DoJSON(context.Background(), get, &out) },
		"DoJSONResponse (body read error)": func(err error) {
			_, _ = cycClient(failingBody(err), Config{}).DoJSONResponse(context.Background(), get, &out)
		},
		"DoStream (body read error)": func(err error) {
			resp, derr := cycClient(failingBody(err), Config{}).DoStream(context.Background(), get)
			if derr == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		},
		"Do (headers func)": func(err error) {
			_, _ = cycClient(failingTransport(errors.New("unused")), Config{HeadersFunc: func() (map[string]string, error) { return nil, err }}).Do(context.Background(), get)
		},
		"Do (headers func ctx)": func(err error) {
			_, _ = cycClient(failingTransport(errors.New("unused")), Config{HeadersFuncCtx: func(context.Context) (map[string]string, error) { return nil, err }}).Do(context.Background(), get)
		},
		"RequestHeaders (headers func)": func(err error) {
			_, _ = cycClient(failingTransport(errors.New("unused")), Config{HeadersFunc: func() (map[string]string, error) { return nil, err }}).RequestHeaders()
		},
		"multipart upload (content read error)": func(err error) {
			body, _, berr := NewMultipartStreamBody([]MultipartStreamPart{{IsFile: true, Name: "file", Filename: "f", Content: cycErrReader{err}}})
			if berr != nil {
				return
			}
			rt := chainRoundTripper(func(req *http.Request) (*http.Response, error) {
				_, rerr := io.Copy(io.Discard, req.Body)
				return nil, rerr
			})
			_, _ = cycClient(rt, Config{}).Do(context.Background(), Request{Method: http.MethodPost, Path: "/", Body: body})
		},
		"multipart body read": func(err error) {
			body, _, berr := NewMultipartStreamBody([]MultipartStreamPart{{IsFile: true, Name: "file", Filename: "f", Content: cycErrReader{err}}})
			if berr == nil {
				_, _ = io.Copy(io.Discard, body)
				_ = body.Close()
			}
		},
	}
	return calls
}

func TestCyclicErrorsReturnFromEveryEntryPoint(t *testing.T) {
	for callName, call := range cycCalls() {
		for shapeName := range cycShapes() {
			t.Run(callName+"/"+shapeName, func(t *testing.T) {
				err := cycShapes()[shapeName]
				done := make(chan struct{})
				go func() {
					defer close(done)
					defer func() { _ = recover() }() // a fault is not a hang; other tests pin the fault text
					call(err)
				}()
				select {
				case <-done:
				case <-time.After(20 * time.Second):
					t.Fatalf("%s did not return for a %s error", callName, shapeName)
				}
			})
		}
	}
}

// A cyclic cause chain cannot be told from a connection failure: TS
// handleFetchError stops at the cycle and returns the error as is.
func TestTransportErrorReturnsCyclicErrorAsIs(t *testing.T) {
	for name, err := range cycShapes() {
		t.Run(name, func(t *testing.T) {
			got := TransportError(err)
			if got != err {
				t.Fatalf("TransportError = %#v, want the cyclic error as is", got)
			}
			if strings.HasPrefix(fmt.Sprint(got), "Cannot connect") {
				t.Fatalf("wrapped as a connection failure: %v", got)
			}
		})
	}
}
