package workflow

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-agent-boundaries.integration.test.ts.
// TS runs each case as a durable workflow run and reads the model-step list
// and a trace stream of the run. Go runs the same generate() call in process:
// the model's own call count stands for the trace stream, the deadline is the
// call's Timeout, and the retry delay is the shared SDK delay on a virtual
// clock. Cases about step lists of a durable run are noted per case.

// wf2Boundary503 is the retryable fixture failure; the delay is the
// retry-after-ms header the TS fixture sets.
func wf2Boundary503(delayMs string) error {
	return dsAPICallError(503, map[string]string{"retry-after-ms": delayMs})
}

// TS: packages/workflow/src/workflow-agent-boundaries.integration.test.ts :: generate runtime boundaries > expires before model dispatch
//
// TS passes timeout -1 and expects a TimeoutError with no model dispatch; Go's
// error is a deadline-exceeded error. The durable step list is not asserted.
func TestTSPortWf2BoundaryExpiresBeforeModelDispatch(t *testing.T) {
	m := &wf2GenModel{fn: wf2Answered("Recovered.")}
	expired := -time.Millisecond
	_, err := wf2Generate(context.Background(), WorkflowAgent{Model: m}, WorkflowGenerateOptions{Prompt: "Test generation.", Timeout: &ai.TimeoutConfig{Total: &expired}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want a deadline exceeded error", err)
	}
	if n := m.callCount(); n != 0 {
		t.Fatalf("model calls = %d, want 0", n)
	}
}

// TS: packages/workflow/src/workflow-agent-boundaries.integration.test.ts :: generate runtime boundaries > retries the SDK call within one Workflow step attempt
//
// The model fails twice with a retryable 503 (retry-after-ms 0) and then
// answers; maxRetries is 2. Go has no step attempts, so the three model calls
// are the asserted trace.
func TestTSPortWf2BoundaryRetriesWithinOneAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &wf2GenModel{fn: func(n int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			if n < 3 {
				return nil, wf2Boundary503("0")
			}
			return wf2Answered("Recovered.")(n, o)
		}}
		two := 2
		res, err := wf2Generate(context.Background(), WorkflowAgent{Model: m, MaxRetries: &two}, WorkflowGenerateOptions{Prompt: "Test generation."})
		if err != nil {
			t.Fatal(err)
		}
		if res.Text != "Recovered." {
			t.Fatalf("text = %q, want Recovered.", res.Text)
		}
		if n := m.callCount(); n != 3 {
			t.Fatalf("model calls = %d, want 3", n)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-boundaries.integration.test.ts :: generate runtime boundaries > does not dispatch a retry beyond the absolute deadline
//
// The failure asks for a 10 s retry delay and the call has a 5 s deadline: the
// delay ends in an abort when the deadline fires and no second call is made.
func TestTSPortWf2BoundaryNoRetryBeyondDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &wf2GenModel{fn: func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return nil, wf2Boundary503("10000")
		}}
		two := 2
		total := 5 * time.Second
		_, err := wf2Generate(context.Background(), WorkflowAgent{Model: m, MaxRetries: &two}, WorkflowGenerateOptions{Prompt: "Test generation.", Timeout: &ai.TimeoutConfig{Total: &total}})
		if err == nil || (!errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled)) {
			t.Fatalf("error = %v, want an abort or deadline error", err)
		}
		if n := m.callCount(); n != 1 {
			t.Fatalf("model calls = %d, want 1", n)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-boundaries.integration.test.ts :: generate runtime boundaries > does not retry provider aborts at either retry layer
//
// Go has one retry layer (the SDK's); a provider abort (context.Canceled) is
// not retried even with retries left.
func TestTSPortWf2BoundaryDoesNotRetryProviderAbort(t *testing.T) {
	m := &wf2GenModel{fn: func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return nil, context.Canceled
	}}
	two := 2
	_, err := wf2Generate(context.Background(), WorkflowAgent{Model: m, MaxRetries: &two}, WorkflowGenerateOptions{Prompt: "Test generation."})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if n := m.callCount(); n != 1 {
		t.Fatalf("model calls = %d, want 1", n)
	}
}

// wf2WaitTool is the TS "wait" tool: it waits on gate (the TS hook) and
// returns its value; it also stops with the call context.
func wf2WaitTool(gate <-chan struct{}) types.Tool {
	return types.Tool{Name: "wait", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			select {
			case <-gate:
				return "continue", nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
}

// wf2WaitModel answers the first call with the wait tool call and later calls
// with text.
func wf2WaitModel() *wf2GenModel {
	return &wf2GenModel{fn: func(n int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		if n == 1 {
			call := types.ToolCall{ID: "wait-call", ToolName: "wait", Arguments: map[string]interface{}{}}
			return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "wait-call", ToolName: "wait", Arguments: map[string]interface{}{}}}, FinishReason: types.FinishReasonToolCalls}, nil
		}
		return wf2Answered("Recovered.")(n, o)
	}}
}

// TS: packages/workflow/src/workflow-agent-boundaries.integration.test.ts :: generate runtime boundaries > keeps a hook suspended past the model deadline and blocks model dispatch after resume
//
// There is no durable suspension in Go. The call stays blocked in the tool
// past the 5 s deadline; once the tool finishes (the hook's resume) the call
// ends with a deadline error and the model is not dispatched again.
func TestTSPortWf2BoundaryToolPastDeadlineBlocksModelDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		m := wf2WaitModel()
		tool := types.Tool{Name: "wait", Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				// The hook is not bound to the deadline.
				<-gate
				return "continue", nil
			}}
		total := 5 * time.Second
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tool}})
		if err != nil {
			t.Fatal(err)
		}
		type outcome struct{ err error }
		done := make(chan outcome, 1)
		go func() {
			_, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "Wait for the user.", Timeout: &ai.TimeoutConfig{Total: &total}})
			done <- outcome{err}
		}()
		time.Sleep(total + 50*time.Millisecond)
		synctest.Wait()
		select {
		case o := <-done:
			t.Fatalf("call ended while the tool was suspended: %v", o.err)
		default:
		}
		if n := m.callCount(); n != 1 {
			t.Fatalf("model calls while suspended = %d, want 1", n)
		}
		close(gate)
		o := <-done
		if !errors.Is(o.err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want a deadline exceeded error", o.err)
		}
		if n := m.callCount(); n != 1 {
			t.Fatalf("model calls after resume = %d, want 1 (no dispatch past the deadline)", n)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-boundaries.integration.test.ts :: generate runtime boundaries > supports cancelling the workflow run while a tool waits on a hook
//
// Cancelling the Go call's context while the tool waits ends the call with a
// cancellation and makes no further model call. The TS run status and step
// list are durable-run state.
func TestTSPortWf2BoundaryCancelWhileToolWaits(t *testing.T) {
	started := make(chan struct{})
	gate := make(chan struct{})
	m := wf2WaitModel()
	tool := wf2WaitTool(gate)
	exec := tool.Execute
	tool.Execute = func(ctx context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		close(started)
		return exec(ctx, in, o)
	}
	ctx, cancel := context.WithTimeout(context.Background(), wf2ConcWatchdog)
	defer cancel()
	cctx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tool}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := a.GenerateWithOptions(cctx, WorkflowGenerateOptions{Prompt: "Wait for the user."})
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("watchdog: the tool never started")
	}
	cancelRun()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-ctx.Done():
		t.Fatal("watchdog: the call did not end after the cancel")
	}
	if n := m.callCount(); n != 1 {
		t.Fatalf("model calls = %d, want 1", n)
	}
}

// TS: packages/workflow/src/workflow-agent-boundaries.integration.test.ts :: generate runtime boundaries > returns selected rich result fields after suspension (include: %s)
//
// The result of generate() is read as it is (Go values need no serialisation
// across a suspension); the rich fixture's fields and the include switches
// are asserted.
func TestTSPortWf2BoundaryRichResultFields(t *testing.T) {
	for _, include := range []bool{true, false} {
		name := "include=false"
		if include {
			name = "include=true"
		}
		t.Run(name, func(t *testing.T) {
			ts := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
			in, out, reasoning, total := int64(3), int64(2), int64(1), int64(5)
			m := &wf2GenModel{fn: func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{
					Text: "Answer.",
					Content: []types.ContentPart{
						types.ReasoningContent{Text: "Reasoning."},
						types.TextContent{Text: "Answer."},
						types.GeneratedFileContent{MediaType: "text/plain", Data: []byte("hi")},
						types.SourceContent{SourceType: "url", ID: "source", URL: "https://example.com/source"},
					},
					FinishReason:     types.FinishReasonStop,
					RawFinishReason:  "end_turn",
					Usage:            types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total, InputDetails: &types.InputTokenDetails{CacheReadTokens: wf2I64(1)}, OutputDetails: &types.OutputTokenDetails{ReasoningTokens: &reasoning}},
					Warnings:         []types.Warning{{Type: "other", Message: "fixture warning"}},
					ProviderMetadata: map[string]interface{}{"fixture": map[string]interface{}{"calls": 1}},
					RawRequest:       "request body",
					RawResponse:      map[string]interface{}{"fixture": "response"},
					ResponseMetadata: &types.ResponseMetadata{ID: "boundary-response", Timestamp: ts, ModelID: "response-model", Headers: map[string]string{"x-fixture": "yes"}, Body: map[string]interface{}{"fixture": "response"}},
				}, nil
			}}
			res, err := wf2Generate(context.Background(), WorkflowAgent{Model: m}, WorkflowGenerateOptions{
				Prompt:  "Return rich content.",
				Include: &ai.IncludeOptions{RequestBody: include, ResponseBody: include, RequestMessages: include},
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != "Answer." || res.Output != nil && res.Output != "Answer." {
				t.Fatalf("text %q output %v, want Answer.", res.Text, res.Output)
			}
			final := res.Steps[len(res.Steps)-1]
			var kinds []string
			for _, c := range final.Content {
				kinds = append(kinds, c.ContentType())
			}
			if !reflect.DeepEqual(kinds, []string{"reasoning", "text", "file", "source"}) {
				t.Fatalf("content types = %v, want reasoning, text, file, source", kinds)
			}
			if len(final.Files) != 1 || base64.StdEncoding.EncodeToString(final.Files[0].Data) != "aGk=" || final.Files[0].MediaType != "text/plain" {
				t.Fatalf("files = %+v, want one text/plain file with base64 aGk=", final.Files)
			}
			if len(final.Sources) != 1 || final.Sources[0].ID != "source" || final.Sources[0].URL != "https://example.com/source" {
				t.Fatalf("sources = %+v", final.Sources)
			}
			if len(res.Warnings) != 1 || res.Warnings[0].Message != "fixture warning" || res.Warnings[0].Type != "other" {
				t.Fatalf("warnings = %+v", res.Warnings)
			}
			r := final.Response
			if r.ID != "boundary-response" || !r.Timestamp.Equal(ts) || r.ModelID != "response-model" || r.Headers["x-fixture"] != "yes" {
				t.Fatalf("response = %+v", r)
			}
			u := res.Usage
			if u.InputTokens == nil || *u.InputTokens != 3 || u.OutputTokens == nil || *u.OutputTokens != 2 || u.TotalTokens == nil || *u.TotalTokens != 5 ||
				u.InputDetails == nil || u.InputDetails.CacheReadTokens == nil || *u.InputDetails.CacheReadTokens != 1 ||
				u.OutputDetails == nil || u.OutputDetails.ReasoningTokens == nil || *u.OutputDetails.ReasoningTokens != 1 {
				t.Fatalf("usage = %+v", u)
			}
			if !reflect.DeepEqual(final.ProviderMetadata, map[string]interface{}{"fixture": map[string]interface{}{"calls": 1}}) {
				t.Fatalf("provider metadata = %v", final.ProviderMetadata)
			}
			if include {
				if final.Request.Body != "request body" {
					t.Fatalf("request body = %v, want request body", final.Request.Body)
				}
				if len(final.Request.Messages) != 1 || final.Request.Messages[0].Role != types.RoleUser {
					t.Fatalf("request messages = %+v, want the one user message", final.Request.Messages)
				}
				if !reflect.DeepEqual(r.Body, map[string]interface{}{"fixture": "response"}) {
					t.Fatalf("response body = %v", r.Body)
				}
			} else if final.Request.Body != nil || final.Request.Messages != nil || r.Body != nil {
				t.Fatalf("request body %v, request messages %v, response body %v; want all omitted", final.Request.Body, final.Request.Messages, r.Body)
			}
			if len(res.ResponseMessages) != 1 {
				t.Fatalf("response messages = %d, want 1", len(res.ResponseMessages))
			}
		})
	}
}

func wf2I64(v int64) *int64 { return &v }
