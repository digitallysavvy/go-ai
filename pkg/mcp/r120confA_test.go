package mcp

import (
	"context"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// confA: a POST response body of the caller's SSEClient whose Read and / or
// Close fault (every fault kind). End to end through Send: the body is closed
// exactly once, the transport's Close returns (the background slot and the
// request-context release are given back), and a fault is reported through
// OnError exactly once (the reader's, else the Close's).
type r120confABody struct {
	readFault, closeFault func()
	closes                *atomic.Int32
	closed                chan struct{}
	reads                 atomic.Int32
}

func (b *r120confABody) Read(p []byte) (int, error) {
	if b.reads.Add(1) == 1 {
		return copy(p, ": keep-alive\n\n"), nil
	}
	if b.readFault != nil {
		b.readFault()
	}
	return 0, io.EOF
}

func (b *r120confABody) Close() error {
	if b.closes.Add(1) == 1 {
		close(b.closed)
	}
	if b.closeFault != nil {
		b.closeFault()
	}
	return nil
}

type r120confAClient struct{ mk func() io.ReadCloser }

func (c r120confAClient) Do(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet {
		return &http.Response{StatusCode: http.StatusMethodNotAllowed, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: c.mk()}, nil
}

func TestR120confAPOSTResponseBodyFaultMatrix(t *testing.T) {
	type fk struct {
		name string
		fire func()
	}
	kinds := []fk{{"none", nil}, {"panic-string", func() { panic("boom") }}, {"goexit", runtime.Goexit}}
	for _, pv := range panicvals.All() {
		v := pv.V
		kinds = append(kinds, fk{"panic-" + pv.Name, func() { panic(v) }})
	}
	cells := 0
	for _, rf := range kinds {
		for _, cf := range kinds {
			cells++
			t.Run(rf.name+"/"+cf.name, func(t *testing.T) {
				t.Parallel()
				var closes atomic.Int32
				var mu sync.Mutex
				var reported int
				firstReport := make(chan struct{})
				body := &r120confABody{readFault: rf.fire, closeFault: cf.fire, closes: &closes, closed: make(chan struct{})}
				tr := NewHTTPTransport(HTTPTransportConfig{
					URL:       "http://localhost:9999/mcp",
					SSEClient: r120confAClient{mk: func() io.ReadCloser { return body }},
					OnError: func(error) {
						mu.Lock()
						reported++
						if reported == 1 {
							close(firstReport)
						}
						mu.Unlock()
					},
				})
				if err := tr.Connect(context.Background()); err != nil {
					t.Fatal(err)
				}
				msg, _ := CreateRequest(1, "ping", nil)
				if err := tr.Send(context.Background(), msg); err != nil {
					t.Fatal(err)
				}
				// the reader ran to its end (its done closes the body) before Close:
				// the fault of Read / Close must exist when the transport closes
				select {
				case <-body.closed:
				case <-time.After(60 * time.Second): // failure net only
					t.Fatal("HANG: the body was never closed")
				}
				// body.closed is closed when the body's Close STARTS, before its
				// fault is thrown and reported; the transport drops a callback that
				// would run once its Close has begun (by design), so a Close that
				// races the report loses it. Close only after the report (the
				// reader's own end: it reports, then marks itself done).
				if rf.fire != nil || cf.fire != nil {
					select {
					case <-firstReport:
					case <-time.After(60 * time.Second): // failure net only
						t.Fatal("HANG: the fault was never reported")
					}
				}
				done := make(chan struct{})
				go func() { _ = tr.Close(); close(done) }()
				select {
				case <-done:
				case <-time.After(60 * time.Second): // failure net only
					t.Fatal("HANG: Close did not return (a slot or the release was not given back)")
				}
				if closes.Load() != 1 {
					t.Fatalf("Body.Close calls = %d, want 1", closes.Load())
				}
				mu.Lock()
				defer mu.Unlock()
				want := 0
				if rf.fire != nil || cf.fire != nil {
					want = 1
				}
				if reported != want {
					t.Fatalf("OnError reported %d times, want %d (a fault must be reported)", reported, want)
				}
			})
		}
	}
	t.Logf("cells: %d", cells)
}
