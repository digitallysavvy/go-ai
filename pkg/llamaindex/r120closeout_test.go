package llamaindex

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Round 120 closeout: the stream goroutine runs under guard.Go. A callback
// that panics (any value) or ends the goroutine (runtime.Goexit) fails the
// stream with one error that is on the error channel BEFORE the channels
// close, never a clean end, never a hang.
func TestR120closeoutLlamaindexCallbackFaultErrorsTheStream(t *testing.T) {
	faults := map[string]func(){
		"panic-string": func() { panic("boom text") },
		"panic-nil":    func() { panic(nil) }, //nolint:govet
		"goexit":       func() { runtime.Goexit() },
	}
	sites := map[string]func(fire func()) *StreamCallbacks{
		"OnStart": func(fire func()) *StreamCallbacks {
			return &StreamCallbacks{OnStart: func() error { fire(); return nil }}
		},
		"OnToken": func(fire func()) *StreamCallbacks {
			return &StreamCallbacks{OnToken: func(string) error { fire(); return nil }}
		},
		"OnFinal": func(fire func()) *StreamCallbacks {
			return &StreamCallbacks{OnFinal: func(string) error { fire(); return nil }}
		},
	}
	for sname, mk := range sites {
		for fname, fire := range faults {
			t.Run(sname+"/"+fname, func(t *testing.T) {
				t.Parallel()
				in := make(chan EngineResponse, 2)
				in <- EngineResponse{Delta: "hi"}
				close(in)
				out, errs := ToUIMessageStream(context.Background(), in, mk(fire))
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
				// out is closed after errs: the error is already there.
				var got error
				select {
				case got = <-errs:
				case <-end:
					t.Fatal("HANG: no terminal state on errs")
				}
				if got == nil {
					t.Fatal("the stream ended cleanly after a callback fault")
				}
				want := "callback"
				if fname == "goexit" {
					want = "runtime.Goexit"
				}
				if !strings.Contains(got.Error(), want) {
					t.Fatalf("error = %q", got)
				}
			})
		}
	}
}
