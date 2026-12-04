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

// Differential: for a non-panicking error the text is exactly err.Error();
// for a panicking, Goexit-ing or typed-nil one it is the constant text, which
// repeats nothing the error held (a credential in its fields or message).
func TestR118infraChunkErrorTextDifferential(t *testing.T) {
	secret := "sk-" + strings.Repeat("A1b2", 6)
	texts := []string{"", "x", "boom: " + secret, "line1\nline2", "héllo ☃", strings.Repeat("long ", 2000)}
	n := 0
	for _, tx := range texts {
		errs := []error{r118gxErr{text: tx}, errors.New(tx), fmt.Errorf("wrap: %w", errors.New(tx))}
		for _, e := range errs {
			if got, want := chunkErrorText(e), e.Error(); got != want {
				t.Errorf("non-panicking error: %q, want err.Error() %q", got, want)
			}
			n++
		}
	}
	for _, mode := range []string{"panic", "goexit"} {
		got := chunkErrorText(r118gxErr{mode: mode, text: secret})
		if got != chunkErrorTextUnavailable || strings.Contains(got, secret) || strings.Contains(got, "r118") {
			t.Errorf("%s: text %q", mode, got)
		}
		n++
	}
	var nilErr *r118gxNilErr
	if got := chunkErrorText(nilErr); got != chunkErrorTextUnavailable {
		t.Errorf("typed nil: %q", got)
	}
	t.Logf("%d cases", n)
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
			if !strings.Contains(text, chunkErrorTextUnavailable) {
				t.Errorf("%s/%s: chunks %v do not carry the unavailable text", name, mode, got)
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
		out2, errs2 := tr.ReconnectToStream(context.Background(), ai.ChatTransportReconnectToStreamRequest{ChatID: "c"})
		_, _ = out2, errs2 // the reconnect path shares recoverTransportPanic; no callback runs before the GET, covered by the helper test below
	}
}

func TestR118infraRecoverTransportPanicHelper(t *testing.T) {
	for _, c := range []struct {
		name     string
		run      func(errs chan<- error)
		wantErr  bool
		contains string
	}{
		{"completed", func(errs chan<- error) {
			completed := false
			func() { defer recoverTransportPanic(errs, &completed); completed = true }()
		}, false, ""},
		{"panic", func(errs chan<- error) {
			completed := false
			func() { defer recoverTransportPanic(errs, &completed); panic("x") }()
		}, true, "panicked"},
	} {
		errs := make(chan error, 1)
		c.run(errs)
		select {
		case err := <-errs:
			if !c.wantErr || !strings.Contains(err.Error(), c.contains) {
				t.Errorf("%s: %v", c.name, err)
			}
		default:
			if c.wantErr {
				t.Errorf("%s: no error", c.name)
			}
		}
	}
	// Goexit needs its own goroutine
	errs := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		completed := false
		defer recoverTransportPanic(errs, &completed)
		runtime.Goexit()
	}()
	<-done
	if err := <-errs; !strings.Contains(err.Error(), "ended its goroutine") {
		t.Errorf("goexit: %v", err)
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
