package workflow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// Round 118, class sweep of W1: caller code on a goroutine the SDK starts must
// be routed for runtime.Goexit as well as for panic (recover does not stop
// Goexit: the goroutine ends, and a stream that waits on it hangs or closes as
// if it had finished).

type r118gxErr struct{ mode, text string }

func (e r118gxErr) Error() string {
	switch e.mode {
	case "panic":
		panic("r118 Error panic")
	case "goexit":
		runtime.Goexit()
	}
	return e.text
}

type r118gxNilErr struct{ s *string }

func (e *r118gxNilErr) Error() string { return *e.s }

func TestWorkflowUIErrorFormatting(t *testing.T) {
	const masked = "An error occurred."
	secret := "sk-" + "FAKE" + strings.Repeat("A1b2", 6)
	for _, message := range []string{"", "x", "boom: " + secret, "line1\nline2", "héllo ☃", strings.Repeat("long ", 2000)} {
		for _, err := range []error{r118gxErr{text: message}, errors.New(message), fmt.Errorf("wrap: %w", errors.New(message))} {
			part := ModelCallStreamPart{Type: provider.ChunkTypeError, Err: err}
			chunk, ok := ToUIMessageChunk(part)
			if !ok || chunk["errorText"] != masked {
				t.Fatalf("stream error = %v, want masked text", chunk)
			}
			chunk, ok = ToUIMessageChunkWithOptions(part, ToUIMessageChunkOptions{OnError: func(e error) string { return e.Error() }})
			if !ok || chunk["errorText"] != err.Error() {
				t.Fatalf("formatted stream error = %v, want %q", chunk, err.Error())
			}
		}
	}
	for _, err := range []error{r118gxErr{mode: "panic", text: secret}, r118gxErr{mode: "goexit", text: secret}, (*r118gxNilErr)(nil)} {
		part := ModelCallStreamPart{Type: provider.ChunkTypeError, Err: err}
		for _, opts := range []ToUIMessageChunkOptions{{}, {OnError: func(e error) string { return e.Error() }}} {
			chunk, ok := ToUIMessageChunkWithOptions(part, opts)
			if !ok || chunk["errorText"] != masked {
				t.Fatalf("faulting stream error = %v, want masked text", chunk)
			}
		}
	}
}

// Pipe over every part that carries a caller error, for panic and Goexit: the
// pipe ends (a hang is the failure) with the chunk that says so.
func TestR118infraPipeEndsForGoexitInCallerError(t *testing.T) {
	cells := map[string]func(e error) provider.StreamChunk{
		"stream-error": func(e error) provider.StreamChunk { return provider.StreamChunk{Type: provider.ChunkTypeError, Err: e} },
		"invalid-call": func(e error) provider.StreamChunk {
			return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c", ToolName: "t", Invalid: true, Error: e}}
		},
		"tool-result": func(e error) provider.StreamChunk {
			return provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "c", Error: e}}
		},
	}
	for name, mk := range cells {
		for _, mode := range []string{"panic", "goexit"} {
			tr, err := CreateModelCallToUIChunkTransform()
			if err != nil {
				t.Fatal(err)
			}
			in := make(chan ModelCallStreamPart, 1)
			in <- mk(r118gxErr{mode: mode})
			close(in)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan []ai.UIMessageChunk, 1)
			go func() {
				var got []ai.UIMessageChunk
				for c := range tr.Pipe(ctx, in) {
					got = append(got, c)
				}
				done <- got
			}()
			got := <-done // a hang here is the defect (the test binary's timeout reports it)
			cancel()
			text := fmt.Sprint(got)
			if !strings.Contains(text, "An error occurred.") {
				t.Errorf("%s/%s: chunks %v do not carry the masked text", name, mode, got)
			}
			if got[len(got)-1]["type"] != "finish" {
				t.Errorf("%s/%s: the pipe did not flush (last %v)", name, mode, got[len(got)-1])
			}
		}
	}
}

// A callback of the chat transport that panics or calls Goexit ends the stream
// with an error (never a clean close that looks like a finished stream).
func TestR118infraTransportCallbackGoexitEndsWithError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("x-workflow-run-id", "run-x")
		sse := streaming.NewSSEWriter(w)
		writeChunk(t, sse, map[string]interface{}{"type": "finish"})
	}))
	defer srv.Close()
	for _, mode := range []string{"panic", "goexit"} {
		tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{
			API: srv.URL,
			OnChatSendMessage: func(*http.Response, ai.ChatTransportSendMessagesRequest) error {
				if mode == "panic" {
					panic("r118 callback")
				}
				runtime.Goexit()
				return nil
			},
		})
		out, errs := tr.SendMessages(context.Background(), ai.ChatTransportSendMessagesRequest{ChatID: "c"})
		if _, err := collectChunks(out, errs, 5*time.Second); err == nil {
			t.Errorf("%s: the stream closed without an error", mode)
		}
	}
}

func TestR118infraTransportDoneRecordsTheFaultBeforeTheChannelsClose(t *testing.T) {
	// A normal end closes both channels with no error; a panic and a Goexit
	// of a callback put an error in errs before it closes.
	for _, c := range []struct {
		name     string
		body     func()
		wantErr  bool
		contains string
	}{
		{"completed", func() {}, false, ""},
		{"panic", func() { panic("x") }, true, "panicked"},
		{"goexit", func() { runtime.Goexit() }, true, "ended its goroutine"},
	} {
		out := make(chan ai.UIMessageChunk)
		errs := make(chan error, 1)
		guard.Go("workflow chat transport", c.body, func(f *guard.Fault) { finishTransportStream(f, out, errs) })
		<-out // closed after the fault is recorded
		err, open := <-errs
		switch {
		case c.wantErr && (!open || err == nil || !strings.Contains(err.Error(), c.contains)):
			t.Errorf("%s: err = %v (open %v)", c.name, err, open)
		case !c.wantErr && open:
			t.Errorf("%s: err = %v, want a clean close", c.name, err)
		}
	}
}

// The time-slice suspend of a harness adapter that calls Goexit: the slice
// returns an error instead of waiting forever or reporting a suspended state.
func TestR118infraHarnessSuspendGoexitIsAnError(t *testing.T) {
	blockUntil := make(chan struct{})
	a := newFakeHarnessAgent(t, fakeHarnessOptions{
		script: func() []harness.StreamPart {
			return []harness.StreamPart{&harness.StreamStartPart{}, &harness.TextStartPart{ID: "t1"}, &harness.TextDeltaPart{ID: "t1", Delta: "x"}}
		},
		promptDone: func() <-chan struct{} { return blockUntil },
		doSuspendTurn: func(context.Context) (*harness.ContinueTurnState, error) {
			close(blockUntil)
			runtime.Goexit()
			return nil, nil
		},
	})
	state := CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"})
	res := make(chan error, 1)
	go func() {
		_, err := RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{Agent: a, State: state, TimeSliceSeconds: 0.05, Writable: &collectingWriter{}})
		res <- err
	}()
	if err := <-res; err == nil || !strings.Contains(err.Error(), "ended its goroutine") {
		t.Errorf("RunHarnessAgentTimeSlice err = %v, want the suspend Goexit error", err)
	}
}
