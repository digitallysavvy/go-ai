package http

import (
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

type r120redContent struct {
	read, close func()
	started     chan struct{}
}

func (c *r120redContent) Read(p []byte) (int, error) {
	if c.started != nil {
		select {
		case <-c.started:
		default:
			close(c.started)
		}
	}
	if c.read != nil {
		c.read()
	}
	return 0, io.EOF
}

func (c *r120redContent) Close() error {
	if c.close != nil {
		c.close()
	}
	return nil
}

// Round 120 (class sweep): a file part's Content is the caller's io.Reader /
// io.Closer. Its Read runs on the body's writer goroutine and its Close on
// whichever goroutine tears the upload down (the HTTP transport calls Body.Close
// on its own). A panic of any value or runtime.Goexit in either must not end the
// process: a Read fault is the body's read error, a Close fault is survived and
// the other parts still close.
func TestR120redMultipartContentFaults(t *testing.T) {
	kinds := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, k := range kinds {
		k := k
		cells = append(cells, faultcell.Cell{Name: "read-" + k.Name, Run: func(t *testing.T) {
			body, _, err := NewMultipartStreamBody([]MultipartStreamPart{{IsFile: true, Name: "f", Content: &r120redContent{read: k.Fire}}})
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.ReadAll(body)
			if err == nil || (!strings.Contains(err.Error(), "panicked") && !strings.Contains(err.Error(), "Goexit")) {
				t.Fatalf("ReadAll error = %v, want the fault of the content reader", err)
			}
			_ = body.Close()
		}})
		cells = append(cells, faultcell.Cell{Name: "close-" + k.Name, Run: func(t *testing.T) {
			second := &r120redContent{}
			closed := 0
			second.close = func() { closed++ }
			first := &r120redContent{close: k.Fire, started: make(chan struct{})}
			body, _, err := NewMultipartStreamBody([]MultipartStreamPart{
				{IsFile: true, Name: "a", Content: first}, {IsFile: true, Name: "b", Content: second},
			})
			if err != nil {
				t.Fatal(err)
			}
			_ = body.Close() // before the upload completed: every part is released
			done := make(chan struct{})
			go func() { defer close(done); _ = body.Close() }() // the transport's goroutine
			<-done
			if closed != 1 {
				t.Fatalf("the second part was closed %d times, want once (a fault of the first Close must not skip it)", closed)
			}
		}})
	}
	faultcell.RunAll(t, cells)
}
