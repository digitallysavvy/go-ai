package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r113sleepsModel: step 1 = two tool calls (or text if toolsFirst false), then text.
type r113sleepsModel struct {
	wfMockModel
	mu       sync.Mutex
	turns    int
	midBlock func() // called after first text chunk of the step number given
	blockOn  int
}

func (m *r113sleepsModel) DoStream(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	m.turns++
	n := m.turns
	m.mu.Unlock()
	if n == m.blockOn && m.midBlock != nil {
		return &r113sleepsBlockStream{ctx: ctx, first: true, cancel: m.midBlock}, nil
	}
	if n == 1 {
		a, b := twoToolCalls[0], twoToolCalls[1]
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &a},
			{Type: provider.ChunkTypeToolCall, ToolCall: &b},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
		}), nil
	}
	return testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeText, Text: "done"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
	}), nil
}

type r113sleepsBlockStream struct {
	ctx    context.Context
	first  bool
	cancel func()
}

func (s *r113sleepsBlockStream) Next() (*provider.StreamChunk, error) {
	if s.first {
		s.first = false
		return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "par"}, nil
	}
	s.cancel()
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}
func (s *r113sleepsBlockStream) Err() error   { return nil }
func (s *r113sleepsBlockStream) Close() error { return nil }

// r113sleepsRun runs a streamed two-tool-call agent to the given abort point
// and returns the call error, the UI part types, the full-stream part types
// and the run error. Each abort point of TS workflow-agent.ts is covered:
// before the first step (no stream, the abort reason), inside the model
// stream, inside a tool call, between steps and after the last step.
func r113sleepsRun(t *testing.T, point string) (callErr error, ui, full []string, runErr error, ran map[string]int) {
	t.Helper()
	for _, wantUI := range []bool{true, false} {
		ctx, cancel := context.WithCancelCause(context.Background())
		cause := errors.New("r113sleeps cause")
		one := 1
		m := &r113sleepsModel{}
		ran = map[string]int{}
		mk := func(name string) types.Tool {
			return types.Tool{Name: name, Parameters: map[string]interface{}{"type": "object"},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					ran[name]++
					if point == "intool" {
						cancel(cause)
					}
					return name, nil
				}}
		}
		w := WorkflowAgent{Model: m, Tools: []types.Tool{mk("first"), mk("second")}, ToolCallConcurrency: &one}
		switch point {
		case "midmodel":
			m.blockOn = 2
			m.midBlock = func() { cancel(cause) }
		case "before":
			cancel(cause)
		case "betweensteps":
			w.OnStepEnd = func(context.Context, ai.OnStepFinishEvent) { cancel(cause) }
		case "afterlast":
			w.OnEnd = func(context.Context, ai.OnFinishEvent) { cancel(cause) }
		}
		a, err := NewWorkflowAgent(w)
		if err != nil {
			t.Fatal(err)
		}
		res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
		if err != nil {
			cancel(nil)
			if !errors.Is(err, cause) {
				t.Fatalf("%s: call error = %v, want the cancellation cause", point, err)
			}
			return err, nil, nil, nil, ran
		}
		if wantUI {
			ch, errc := res.ToUIMessageStream(context.Background())
			for c := range ch {
				ui = append(ui, fmt.Sprint(c["type"]))
			}
			<-errc
		} else {
			for c := range res.Chunks() {
				full = append(full, string(c.Type))
			}
			runErr = res.Err()
		}
		cancel(nil)
	}
	return nil, ui, full, runErr, ran
}

func r113sleepsIsCause(err error) bool { return err != nil && err.Error() == "r113sleeps cause" }

func r113sleepsJoin(p []string) string { return strings.Join(p, " ") }

// TS workflow-agent.ts: an abort before the first step returns no stream and
// writes no part (no finish, no close): stream() rejects with the abort
// reason (Go: the call returns context.Cause).
func TestR113sleepsAbortBeforeFirstStep(t *testing.T) {
	callErr, ui, full, _, _ := r113sleepsRun(t, "before")
	if callErr == nil || len(ui)+len(full) != 0 {
		t.Fatalf("err=%v ui=%v full=%v", callErr, ui, full)
	}
}

// TS closeOutput after an abort inside the model stream: the parts written so
// far, then `finish`, then the writable closes. The call rejects with the
// abort (Go: Err() carries the cause; the UI stream ends with `finish`, never
// an `abort` part).
func TestR113sleepsAbortMidModelStream(t *testing.T) {
	_, ui, full, runErr, _ := r113sleepsRun(t, "midmodel")
	wantUI := "start start-step tool-input-available tool-input-available tool-output-available tool-output-available finish-step start-step text-start text-delta finish"
	if r113sleepsJoin(ui) != wantUI {
		t.Fatalf("ui = %s", r113sleepsJoin(ui))
	}
	if !strings.HasSuffix(r113sleepsJoin(full), "text abort") || !r113sleepsIsCause(runErr) {
		t.Fatalf("full = %v err = %v", full, runErr)
	}
}

// TS "rejects with the abort and finishes the stream" (abort from inside the
// tool): the second tool never runs, the stream ends with `finish`.
func TestR113sleepsAbortInsideToolCall(t *testing.T) {
	_, ui, full, runErr, ran := r113sleepsRun(t, "intool")
	if got := r113sleepsJoin(ui); !strings.HasSuffix(got, "tool-input-available finish") || strings.Contains(got, "abort") {
		t.Fatalf("ui = %s", got)
	}
	if ran["second"] != 0 || !r113sleepsIsCause(runErr) || full[len(full)-1] != "abort" {
		t.Fatalf("ran=%v err=%v full=%v", ran, runErr, full)
	}
}

// TS: an abort noticed between steps ends after the finished step with
// `finish`.
func TestR113sleepsAbortBetweenSteps(t *testing.T) {
	_, ui, _, runErr, _ := r113sleepsRun(t, "betweensteps")
	if got := r113sleepsJoin(ui); !strings.HasSuffix(got, "tool-output-available finish-step finish") || strings.Contains(got, "abort") {
		t.Fatalf("ui = %s", got)
	}
	if !r113sleepsIsCause(runErr) {
		t.Fatalf("err = %v", runErr)
	}
}

// TS: an abort after the last step has finished is not an abort: the stream
// ends with the one `finish` and the call succeeds.
func TestR113sleepsAbortAfterLastStep(t *testing.T) {
	_, ui, _, runErr, _ := r113sleepsRun(t, "afterlast")
	if got := r113sleepsJoin(ui); !strings.HasSuffix(got, "text-end finish-step finish") || strings.Contains(got, "abort") {
		t.Fatalf("ui = %s", got)
	}
	if runErr != nil {
		t.Fatalf("err = %v", runErr)
	}
}
