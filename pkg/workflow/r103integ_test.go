package workflow

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r103integFlagModel records GenerateOptions.AllowSystemInMessages per call.
type r103integFlagModel struct {
	r102wfSystemModel
	flagMu sync.Mutex
	flags  []bool
}

func (m *r103integFlagModel) note(opts *provider.GenerateOptions) {
	m.flagMu.Lock()
	m.flags = append(m.flags, opts.AllowSystemInMessages || opts.AllowSystemMessages)
	m.flagMu.Unlock()
}

func (m *r103integFlagModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.note(opts)
	return m.r102wfSystemModel.DoGenerate(ctx, opts)
}

func (m *r103integFlagModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	m.note(opts)
	return m.r102wfSystemModel.DoStream(ctx, opts)
}

// TestR103integStreamStepsCarryAllowSystemToTheModel pins what a model (or a
// middleware) sees on WorkflowAgent steps without the caller's opt-in: every
// streamed step carries AllowSystemInMessages true (TS do-stream-step.ts sends
// every step with allowSystemInMessages: true after the call-level check;
// v0.5.2 passed the caller's false), generate passes the caller's flag. The
// call-level check itself is covered by
// TestR102wfSystemMessagesFromTheCallerNeverReachTheModel.
func TestR103integStreamStepsCarryAllowSystemToTheModel(t *testing.T) {
	for _, stream := range []bool{false, true} {
		model := &r103integFlagModel{}
		model.toolFirst = true
		a, err := NewWorkflowAgent(WorkflowAgent{Model: model, Tools: []types.Tool{{Name: "lookup", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r102wfRun(a, stream, WorkflowStreamOptions{Prompt: "hi"}); err != nil {
			t.Fatal(err)
		}
		model.flagMu.Lock()
		flags := append([]bool(nil), model.flags...)
		model.flagMu.Unlock()
		if len(flags) != 2 {
			t.Fatalf("stream=%v: %d model calls, want 2", stream, len(flags))
		}
		for i, f := range flags {
			if f != stream {
				t.Fatalf("stream=%v: step %d AllowSystemInMessages = %v", stream, i, f)
			}
		}
	}
}
