package workflow

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Shared helpers of the ts_port_wf2_* files. TS tests of the durable model
// step and the model-call iterator mock doStreamStep; Go has no such seam, so
// a port scripts the model's stream per call and reads the same values where
// they arrive in Go: the next call's prompt, the callbacks, the step result.

// wf2Model answers the nth DoStream call with steps[n-1] (text "done" when the
// script is exhausted) and records every call's options.
type wf2Model struct {
	wfMockModel
	mu    sync.Mutex
	steps [][]provider.StreamChunk
	calls []*provider.GenerateOptions
}

func (m *wf2Model) DoStream(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	m.calls = append(m.calls, o)
	n := len(m.calls)
	m.mu.Unlock()
	if n > len(m.steps) {
		return testutil.NewMockTextStream(wf2Answer("done")), nil
	}
	return testutil.NewMockTextStream(m.steps[n-1]), nil
}

func (m *wf2Model) callOpts() []*provider.GenerateOptions {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*provider.GenerateOptions(nil), m.calls...)
}

// wf2Answer is a finished text-only step.
func wf2Answer(text string) []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "t"},
		{Type: provider.ChunkTypeText, ID: "t", Text: text},
		{Type: provider.ChunkTypeTextEnd, ID: "t"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
	}
}

func wf2Finish(reason types.FinishReason) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: reason}
}

// wf2Call is a streamed tool call with parsed arguments.
func wf2Call(id, name string, args map[string]interface{}) provider.StreamChunk {
	raw, _ := json.Marshal(args)
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: name, Arguments: args, RawArguments: string(raw)}}
}

// wf2CallMeta is wf2Call with provider metadata.
func wf2CallMeta(id, name string, args map[string]interface{}, meta map[string]interface{}) provider.StreamChunk {
	c := wf2Call(id, name, args)
	c.ToolCall.ProviderMetadata = meta
	return c
}

// wf2ToolStep is a step that ends in tool calls.
func wf2ToolStep(parts ...provider.StreamChunk) []provider.StreamChunk {
	return append(append([]provider.StreamChunk(nil), parts...), wf2Finish(types.FinishReasonToolCalls))
}

func wf2OKTool(name string) types.Tool {
	return types.Tool{Name: name, Description: "A test tool", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"result": "success"}, nil
		}}
}

// wf2Run builds an agent from cfg (Model set to m when nil), runs one stream
// call to its end and returns the result and the run's error.
func wf2Run(t *testing.T, cfg WorkflowAgent, opts WorkflowStreamOptions) (*WorkflowStreamResult, error) {
	t.Helper()
	a, err := NewWorkflowAgent(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Prompt == "" && opts.Messages == nil {
		opts.Messages = tsp9bTestPrompt
	}
	if opts.Writable == nil {
		opts.Writable = &tsp9bWritable{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := a.StreamWithOptions(ctx, opts)
	if err != nil {
		return nil, err
	}
	if err := st.ConsumeStream(); err != nil {
		return st, err
	}
	return st, st.WaitWritable(ctx)
}

// wf2MustRun is wf2Run that fails the test on an error.
func wf2MustRun(t *testing.T, cfg WorkflowAgent, opts WorkflowStreamOptions) *WorkflowStreamResult {
	t.Helper()
	st, err := wf2Run(t, cfg, opts)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return st
}

// wf2Assistant is the first assistant message of a prompt.
func wf2Assistant(t *testing.T, prompt []types.Message) types.Message {
	t.Helper()
	for _, m := range prompt {
		if m.Role == types.RoleAssistant {
			return m
		}
	}
	t.Fatalf("no assistant message in %+v", prompt)
	return types.Message{}
}

// wf2NthPrompt is the prompt of the model's nth call (1-based).
func wf2NthPrompt(t *testing.T, m *wf2Model, n int) []types.Message {
	t.Helper()
	c := m.callOpts()
	if len(c) < n {
		t.Fatalf("model calls = %d, want at least %d", len(c), n)
	}
	return c[n-1].Prompt.Messages
}
