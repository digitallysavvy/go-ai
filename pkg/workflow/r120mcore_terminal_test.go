package workflow

// Round 120 (migration slice mcore): the transport goroutine of
// WorkflowChatTransport and the time-slice suspend goroutine publish their end
// in the done of their guard.Go, after the fault is recorded. The panic value
// of the caller's callback makes its text only after the consumer got its
// terminal result (or after a bound), so a terminal published before the record
// is seen by the consumer every time.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

type r120mcSlowPanic struct{ consumerDone <-chan struct{} }

func (p r120mcSlowPanic) Error() string {
	select {
	case <-p.consumerDone:
	case <-time.After(2 * time.Second):
	}
	return "r120mcore slow panic value"
}

func TestR120mcoreTransportCallbackFaultIsNeverACleanEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("x-workflow-run-id", "run-x")
		sse := streaming.NewSSEWriter(w)
		writeChunk(t, sse, map[string]interface{}{"type": "finish"})
	}))
	defer srv.Close()
	values := []panicvals.Value{{Name: "slow"}}
	values = append(values, panicvals.All()...)
	for _, pv := range values {
		pv := pv
		t.Run(pv.Name, func(t *testing.T) {
			t.Parallel()
			consumerDone := make(chan struct{})
			var v any = r120mcSlowPanic{consumerDone}
			if pv.Name != "slow" {
				v = pv.V
			}
			tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{
				API: srv.URL,
				OnChatSendMessage: func(*http.Response, ai.ChatTransportSendMessagesRequest) error {
					panic(v)
				},
			})
			got := make(chan error, 1)
			go func() {
				out, errs := tr.SendMessages(context.Background(), ai.ChatTransportSendMessagesRequest{ChatID: "c"})
				for range out {
				}
				err := <-errs
				close(consumerDone)
				got <- err
			}()
			select {
			case err := <-got:
				if err == nil {
					t.Fatal("a callback panicked, the stream closed without an error")
				}
			case <-time.After(60 * time.Second): // failure net only
				t.Fatal("the consumer never got a terminal result (hang)")
			}
		})
	}
}

// A suspend of the harness adapter that panics with a value whose text is made
// late: wait() returns the fault, never a state, whatever the value.
func TestR120mcoreSuspendGateFaultIsNeverASuccess(t *testing.T) {
	for _, mode := range []string{"panic", "goexit"} {
		blockUntil := make(chan struct{})
		consumerDone := make(chan struct{})
		var v any = r120mcSlowPanic{consumerDone}
		a := newFakeHarnessAgent(t, fakeHarnessOptions{
			script: func() []harness.StreamPart {
				return []harness.StreamPart{&harness.StreamStartPart{}, &harness.TextStartPart{ID: "t1"}, &harness.TextDeltaPart{ID: "t1", Delta: "x"}}
			},
			promptDone: func() <-chan struct{} { return blockUntil },
			doSuspendTurn: func(context.Context) (*harness.ContinueTurnState, error) {
				close(blockUntil)
				if mode == "panic" {
					panic(v)
				}
				defer func() {
					select {
					case <-consumerDone:
					case <-time.After(2 * time.Second):
					}
				}()
				runtime.Goexit()
				return nil, nil
			},
		})
		state := CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"})
		res := make(chan error, 1)
		go func() {
			_, err := RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{Agent: a, State: state, TimeSliceSeconds: 0.05, Writable: &collectingWriter{}})
			close(consumerDone)
			res <- err
		}()
		select {
		case err := <-res:
			if err == nil {
				t.Errorf("%s: the suspend faulted, the time slice returned no error", mode)
			}
		case <-time.After(60 * time.Second): // failure net only
			t.Fatalf("%s: hang", mode)
		}
	}
}
