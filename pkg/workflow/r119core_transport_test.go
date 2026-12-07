package workflow

// Round 119 core: generated matrix over the chat transport's caller callbacks.
// Site (OnChatSendMessage, OnChatEnd, PrepareSendMessagesRequest,
// PrepareReconnectToStreamRequest) x fault (none, panic, runtime.Goexit, error
// return) x entry (SendMessages, ReconnectToStream). Contracts: both channels
// close (no hang); a panic and a Goexit give the same chunks and an error each
// (never a clean close that looks like a finished stream); the callback runs at
// most once per call; no goroutine is left.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

func TestR119coreTransportCallbackFaultMatrix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("x-workflow-run-id", "run-r119")
		sse := streaming.NewSSEWriter(w)
		writeChunk(t, sse, map[string]interface{}{"type": "start"})
		writeChunk(t, sse, map[string]interface{}{"type": "finish"})
	}))
	defer srv.Close()
	fault := func(kind string, calls *atomic.Int32) error {
		calls.Add(1)
		switch kind {
		case "panic":
			panic("r119 callback panic")
		case "goexit":
			runtime.Goexit()
		case "error":
			return errors.New("r119 callback error")
		}
		return nil
	}
	cells := 0
	for _, site := range []string{"OnChatSendMessage", "OnChatEnd", "PrepareSendMessagesRequest", "PrepareReconnectToStreamRequest"} {
		for _, entry := range []string{"SendMessages", "ReconnectToStream"} {
			type result struct {
				chunks string
				err    bool
				calls  int32
			}
			results := map[string]result{}
			for _, kind := range []string{"none", "panic", "goexit", "error"} {
				cells++
				snap := gosnap.Take()
				var calls atomic.Int32
				opts := WorkflowChatTransportOptions{API: srv.URL}
				switch site {
				case "OnChatSendMessage":
					opts.OnChatSendMessage = func(*http.Response, ai.ChatTransportSendMessagesRequest) error { return fault(kind, &calls) }
				case "OnChatEnd":
					opts.OnChatEnd = func(WorkflowChatTransportEndEvent) error { return fault(kind, &calls) }
				case "PrepareSendMessagesRequest":
					opts.PrepareSendMessagesRequest = func(ai.ChatTransportSendMessagesRequest) (PreparedChatRequest, error) {
						if err := fault(kind, &calls); err != nil {
							return PreparedChatRequest{}, err
						}
						return PreparedChatRequest{API: srv.URL}, nil
					}
				case "PrepareReconnectToStreamRequest":
					opts.PrepareReconnectToStreamRequest = func(WorkflowChatTransportReconnectContext) (PreparedChatRequest, error) {
						if err := fault(kind, &calls); err != nil {
							return PreparedChatRequest{}, err
						}
						return PreparedChatRequest{API: srv.URL}, nil
					}
				}
				tr := NewWorkflowChatTransport(opts)
				var out <-chan ai.UIMessageChunk
				var errs <-chan error
				if entry == "SendMessages" {
					out, errs = tr.SendMessages(context.Background(), ai.ChatTransportSendMessagesRequest{ChatID: "c"})
				} else {
					out, errs = tr.ReconnectToStream(context.Background(), ai.ChatTransportReconnectToStreamRequest{ChatID: "c"})
				}
				var types []string
				var sawErr bool
				deadline := time.After(10 * time.Second)
				for out != nil || errs != nil {
					select {
					case c, ok := <-out:
						if !ok {
							out = nil
						} else {
							types = append(types, fmt.Sprint(c["type"]))
						}
					case e, ok := <-errs:
						if !ok {
							errs = nil
						} else if e != nil {
							sawErr = true
						}
					case <-deadline:
						t.Fatalf("%s/%s/%s: the channels never closed", site, entry, kind)
					}
				}
				results[kind] = result{fmt.Sprint(types), sawErr, calls.Load()}
				if left := snap.Wait(5 * time.Second); len(left) > 0 {
					t.Errorf("%s/%s/%s: %d goroutine(s) left:\n%s", site, entry, kind, len(left), left[0])
				}
			}
			t.Logf("%-32s %-18s none=%v panic=%v goexit=%v error=%v", site, entry, results["none"], results["panic"], results["goexit"], results["error"])
			if results["panic"] != results["goexit"] {
				t.Errorf("%s/%s: panic %+v and Goexit %+v differ", site, entry, results["panic"], results["goexit"])
			}
			if results["none"].err {
				t.Errorf("%s/%s: the fault-free run ended with an error", site, entry)
			}
			applies := (site == "OnChatSendMessage" || site == "PrepareSendMessagesRequest") == (entry == "SendMessages") || site == "OnChatEnd"
			if site == "PrepareReconnectToStreamRequest" && entry == "ReconnectToStream" {
				applies = true
			}
			if applies {
				for _, k := range []string{"panic", "goexit", "error"} {
					if !results[k].err {
						t.Errorf("%s/%s/%s: ended without an error", site, entry, k)
					}
					if results[k].calls != 1 {
						t.Errorf("%s/%s/%s: callback ran %d times, want 1", site, entry, k, results[k].calls)
					}
				}
			}
		}
	}
	t.Logf("%d cells", cells)
}

// Round 119 sweep: a consumer that reads the chunk channel to its end first
// and looks at the error channel only afterwards (arriving late) still gets
// the error of a faulted callback: the error is queued before either channel
// closes. Callbacks fault after the last real chunk (OnChatEnd) or before any.
func TestR119coreTransportLateConsumerSeesTheFault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("x-workflow-run-id", "run-r119")
		sse := streaming.NewSSEWriter(w)
		writeChunk(t, sse, map[string]interface{}{"type": "start"})
		writeChunk(t, sse, map[string]interface{}{"type": "finish"})
	}))
	defer srv.Close()
	cells := 0
	for _, kind := range []string{"panic", "goexit"} {
		for _, entry := range []string{"SendMessages", "ReconnectToStream"} {
			cells++
			fault := func() error {
				if kind == "panic" {
					panic("r119")
				}
				runtime.Goexit()
				return nil
			}
			tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: srv.URL, OnChatEnd: func(WorkflowChatTransportEndEvent) error { return fault() }})
			var out <-chan ai.UIMessageChunk
			var errs <-chan error
			if entry == "SendMessages" {
				out, errs = tr.SendMessages(context.Background(), ai.ChatTransportSendMessagesRequest{ChatID: "c"})
			} else {
				out, errs = tr.ReconnectToStream(context.Background(), ai.ChatTransportReconnectToStreamRequest{ChatID: "c"})
			}
			for range out { // to the clean-looking end of the chunks
			}
			select {
			case err := <-errs:
				if err == nil {
					t.Errorf("%s/%s: the error channel closed with no error after a faulted callback", kind, entry)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s/%s: no error and no close", kind, entry)
			}
		}
	}
	t.Logf("%d cells", cells)
}
