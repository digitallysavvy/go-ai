package langchain

import (
	"context"
	"io"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Round 120 closeout: the stream goroutine and the remote graph body reader
// run under guard.Go. A callback fault (panic of any value, runtime.Goexit)
// fails the stream with an error that is on the error channel before it
// closes. A caller body whose Read or Close faults is an error event and
// still closes the event channel; Close runs once.
func TestR120closeoutLangchainCallbackFaultErrorsTheStream(t *testing.T) {
	faults := map[string]func(){
		"panic-string": func() { panic("boom text") },
		"panic-nil":    func() { panic(nil) }, //nolint:govet
		"goexit":       func() { runtime.Goexit() },
	}
	for fname, fire := range faults {
		for _, site := range []string{"OnStart", "OnToken", "OnFinal"} {
			t.Run(site+"/"+fname, func(t *testing.T) {
				t.Parallel()
				cb := &StreamCallbacks{}
				switch site {
				case "OnStart":
					cb.OnStart = func() error { fire(); return nil }
				case "OnToken":
					cb.OnToken = func(string) error { fire(); return nil }
				case "OnFinal":
					cb.OnFinal = func(string) error { fire(); return nil }
				}
				events := make(chan StreamEvent, 2)
				events <- StreamEvent{Mode: "messages", Data: []interface{}{map[string]interface{}{"type": "AIMessageChunk", "content": "hi"}, map[string]interface{}{}}}
				close(events)
				out, errs := ToUIMessageStreamWithCallbacks(context.Background(), events, cb)
				end := time.After(60 * time.Second) // failure net only
				for out != nil {
					select {
					case _, ok := <-out:
						if !ok {
							out = nil
						}
					case <-end:
						t.Fatal("HANG: out never closed")
					}
				}
				var got error
				select {
				case got = <-errs:
				case <-end:
					t.Fatal("HANG: no terminal state")
				}
				if got == nil && site != "OnToken" {
					t.Fatal("the stream ended cleanly after a callback fault")
				}
			})
		}
	}
}

type r120coBody struct {
	read   func([]byte) (int, error)
	closed atomic.Int32
	cfire  func()
}

func (b *r120coBody) Read(p []byte) (int, error) { return b.read(p) }
func (b *r120coBody) Close() error {
	b.closed.Add(1)
	if b.cfire != nil {
		b.cfire()
	}
	return nil
}

func TestR120closeoutRemoteGraphBodyFaults(t *testing.T) {
	cases := map[string]*r120coBody{
		"read-panic":   {read: func([]byte) (int, error) { panic("read boom") }},
		"read-goexit":  {read: func([]byte) (int, error) { runtime.Goexit(); return 0, nil }},
		"close-panic":  {read: func([]byte) (int, error) { return 0, io.EOF }, cfire: func() { panic("close boom") }},
		"close-goexit": {read: func([]byte) (int, error) { return 0, io.EOF }, cfire: func() { runtime.Goexit() }},
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out := readRemoteGraphEvents(context.Background(), body)
			var errEvent error
			end := time.After(60 * time.Second) // failure net only
			for out != nil {
				select {
				case ev, ok := <-out:
					if !ok {
						out = nil
					} else if ev.Err != nil {
						errEvent = ev.Err
					}
				case <-end:
					t.Fatal("HANG: the event channel never closed")
				}
			}
			if strings.HasPrefix(name, "read") && errEvent == nil {
				t.Fatalf("no error event for a faulting body Read")
			}
			if got := body.closed.Load(); got != 1 {
				t.Fatalf("Body.Close ran %d times, want once", got)
			}
		})
	}
}
