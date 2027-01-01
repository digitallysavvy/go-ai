package workflow

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of packages/workflow/src/do-generate-step.test.ts. TS tests the
// durable model step doGenerateStep on its own; Go runs the same work inline
// in a WorkflowAgent generate call, so each case runs one Generate call and
// reads the outcome from the call's result, error and the model's requests.

// wf2GenModel answers every DoGenerate through fn (call numbers start at 1)
// and records the options of each call.
type wf2GenModel struct {
	wfMockModel
	mu    sync.Mutex
	fn    func(n int, o *provider.GenerateOptions) (*types.GenerateResult, error)
	calls []*provider.GenerateOptions
	urls  map[string][]string
}

func (m *wf2GenModel) DoGenerate(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.mu.Lock()
	m.calls = append(m.calls, o)
	n := len(m.calls)
	m.mu.Unlock()
	return m.fn(n, o)
}

func (m *wf2GenModel) SupportedURLs() map[string][]string { return m.urls }

func (m *wf2GenModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

func wf2Answered(text string) func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
	return func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return &types.GenerateResult{Text: text, Content: []types.ContentPart{types.TextContent{Text: text}}, FinishReason: types.FinishReasonStop}, nil
	}
}

func wf2Generate(ctx context.Context, cfg WorkflowAgent, opts WorkflowGenerateOptions) (*WorkflowResult, error) {
	a, err := NewWorkflowAgent(cfg)
	if err != nil {
		return nil, err
	}
	if opts.Prompt == "" && opts.Messages == nil {
		opts.Messages = tsp9bTestPrompt
	}
	return a.GenerateWithOptions(ctx, opts)
}

// TS: packages/workflow/src/do-generate-step.test.ts :: doGenerateStep > rejects an expired deadline without dispatching the model
//
// Go carries the deadline in the call context; an already expired one ends
// the call with a deadline error before the model is dispatched.
func TestTSPortWf2DoGenerateExpiredDeadlineSkipsModel(t *testing.T) {
	m := &wf2GenModel{fn: wf2Answered("Answer")}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Millisecond))
	defer cancel()
	_, err := wf2Generate(ctx, WorkflowAgent{Model: m}, WorkflowGenerateOptions{})
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want a deadline exceeded error", err)
	}
	if n := m.callCount(); n != 0 {
		t.Fatalf("model calls = %d, want 0", n)
	}
}

// TS: packages/workflow/src/do-generate-step.test.ts :: doGenerateStep > uses SDK retries for retryable failures
func TestTSPortWf2DoGenerateRetriesRetryableFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &wf2GenModel{fn: func(n int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			if n == 1 {
				return nil, dsAPICallError(503, nil)
			}
			return wf2Answered("Answer")(n, o)
		}}
		one := 1
		res, err := wf2Generate(context.Background(), WorkflowAgent{Model: m, MaxRetries: &one}, WorkflowGenerateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if n := m.callCount(); n != 2 {
			t.Fatalf("model calls = %d, want 2", n)
		}
		if got := res.Steps[len(res.Steps)-1].FinishReason; got != types.FinishReasonStop {
			t.Fatalf("finish reason = %q, want stop", got)
		}
	})
}

// TS: packages/workflow/src/do-generate-step.test.ts :: doGenerateStep > checks the absolute deadline again before retry dispatch
//
// TS moves the Date.now clock inside the failed call; Go's clock is virtual:
// the first call outlives the 500 ms total timeout and then fails with a
// retryable 503 (retry-after 0). The model must not be dispatched again.
func TestTSPortWf2DoGenerateChecksDeadlineBeforeRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &wf2GenModel{fn: func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			time.Sleep(time.Second)
			return nil, dsAPICallError(503, map[string]string{"retry-after": "0"})
		}}
		one := 1
		total := 500 * time.Millisecond
		_, err := wf2Generate(context.Background(), WorkflowAgent{Model: m, MaxRetries: &one}, WorkflowGenerateOptions{Timeout: &ai.TimeoutConfig{Total: &total}})
		if err == nil {
			t.Fatal("run succeeded, want a terminal error")
		}
		if n := m.callCount(); n != 1 {
			t.Fatalf("model calls = %d, want 1 (no dispatch after the deadline)", n)
		}
	})
}

func wf2LookupTool(onStart types.OnInputStartFunc, onAvailable types.OnInputAvailableFunc) types.Tool {
	return types.Tool{Name: "lookup", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}},
		OnInputStart: onStart, OnInputAvailable: onAvailable}
}

// wf2BadCall is a model answer with one tool call whose input "{" is not JSON.
func wf2BadCall(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
	call := types.ToolCall{ID: "call", ToolName: "lookup", RawArguments: "{"}
	return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call", ToolName: "lookup", Input: "{"}}, FinishReason: types.FinishReasonToolCalls}, nil
}

func wf2RepairCity(o ai.ToolCallRepairOptions) *types.ToolCall {
	c := o.ToolCall
	c.RawArguments = `{"city":"London"}`
	c.Arguments = nil
	return &c
}

// TS: packages/workflow/src/do-generate-step.test.ts :: doGenerateStep > parses repaired inputs inside the step and returns callback replay data
func TestTSPortWf2DoGenerateParsesRepairedInputAndReplaysCallbacks(t *testing.T) {
	var mu sync.Mutex
	var events []string
	rec := &wf2RepairRecorder{fix: wf2RepairCity}
	tool := wf2LookupTool(
		func(_ context.Context, o types.OnInputStartOptions) error {
			mu.Lock()
			events = append(events, "start:"+o.ToolCallID)
			mu.Unlock()
			return nil
		},
		func(_ context.Context, o types.OnInputAvailableOptions) error {
			mu.Lock()
			events = append(events, "available:"+o.ToolCallID)
			mu.Unlock()
			return nil
		})
	m := &wf2GenModel{fn: func(n int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		if n == 1 {
			return wf2BadCall(n, o)
		}
		return wf2Answered("done")(n, o)
	}}
	res, err := wf2Generate(context.Background(), WorkflowAgent{Model: m, Tools: []types.Tool{tool}, RepairToolCall: rec.repair}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.options) != 1 {
		t.Fatalf("repairToolCall calls = %d, want 1", len(rec.options))
	}
	calls := res.Steps[0].ToolCalls
	if len(calls) != 1 || calls[0].Invalid || !reflect.DeepEqual(calls[0].Arguments, map[string]interface{}{"city": "London"}) {
		t.Fatalf("step tool calls = %+v, want one call with input {city: London}", calls)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(events, []string{"start:call", "available:call"}) {
		t.Fatalf("input callbacks = %v, want [start:call available:call]", events)
	}
}

// TS: packages/workflow/src/do-generate-step.test.ts :: doGenerateStep > honors a custom pass-through decision for $name URLs
func TestTSPortWf2DoGenerateCustomDownloadPassThrough(t *testing.T) {
	const fileURL = "https://example.com/file.pdf"
	for _, tc := range []struct {
		name      string
		urls      map[string][]string
		supported bool
	}{
		{"unsupported", map[string][]string{}, false},
		{"supported", map[string][]string{"application/pdf": {".*"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var requests []ai.DownloadRequest
			download := ai.DownloadFunction(func(_ context.Context, reqs []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
				mu.Lock()
				requests = append(requests, reqs...)
				mu.Unlock()
				return []*ai.DownloadResult{nil}, nil
			})
			m := &wf2GenModel{fn: wf2Answered("Answer"), urls: tc.urls}
			msgs := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: fileURL, MediaType: "application/pdf"}}}}
			res, err := wf2Generate(context.Background(), WorkflowAgent{Model: m, ExperimentalDownload: download}, WorkflowGenerateOptions{Messages: msgs})
			if err != nil {
				t.Fatal(err)
			}
			if got := res.Steps[0].FinishReason; got != types.FinishReasonStop {
				t.Fatalf("finish reason = %q, want stop", got)
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(requests, []ai.DownloadRequest{{URL: fileURL, IsURLSupportedByModel: tc.supported}}) {
				t.Fatalf("download requests = %+v, want one for %s with isUrlSupportedByModel %v", requests, fileURL, tc.supported)
			}
			prompt := m.calls[0].Prompt.Messages
			f, ok := prompt[0].Content[0].(types.FileContent)
			if len(prompt) != 1 || !ok || f.MediaType != "application/pdf" || f.Data != nil || (f.FileData.URL != fileURL && f.URL != fileURL) {
				t.Fatalf("model prompt = %#v, want the URL file part unchanged", prompt)
			}
		})
	}
}

// TS: packages/workflow/src/do-generate-step.test.ts :: doGenerateStep > keeps URL attachments in repair callback messages after model prompt conversion
func TestTSPortWf2DoGenerateRepairMessagesKeepURLAttachments(t *testing.T) {
	const fileURL = "https://example.com/file.pdf"
	rec := &wf2RepairRecorder{fix: wf2RepairCity}
	download := ai.DownloadFunction(func(context.Context, []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		return []*ai.DownloadResult{{Data: []byte{1, 2, 3}, MediaType: "application/pdf"}}, nil
	})
	m := &wf2GenModel{fn: func(n int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		if n == 1 {
			return wf2BadCall(n, o)
		}
		return wf2Answered("done")(n, o)
	}}
	msgs := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: fileURL, MediaType: "application/pdf"}}}}
	if _, err := wf2Generate(context.Background(), WorkflowAgent{Model: m, Tools: []types.Tool{wf2LookupTool(nil, nil)}, RepairToolCall: rec.repair, ExperimentalDownload: download}, WorkflowGenerateOptions{Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	sent, ok := m.calls[0].Prompt.Messages[0].Content[0].(types.FileContent)
	if !ok || !reflect.DeepEqual(sent.Data, []byte{1, 2, 3}) && !reflect.DeepEqual(sent.FileData.Data, []byte{1, 2, 3}) {
		t.Fatalf("model prompt file part = %#v, want the downloaded bytes 1,2,3", m.calls[0].Prompt.Messages[0].Content[0])
	}
	if len(rec.options) != 1 {
		t.Fatalf("repairToolCall calls = %d, want 1", len(rec.options))
	}
	got := rec.options[0].Messages
	if len(got) != 1 {
		t.Fatalf("repair messages = %+v, want the original user message", got)
	}
	f, ok := got[0].Content[0].(types.FileContent)
	if !ok || f.MediaType != "application/pdf" || f.Data != nil || (f.FileData.URL != fileURL && f.URL != fileURL) {
		t.Fatalf("repair message file part = %#v, want the URL attachment %s", got[0].Content[0], fileURL)
	}
}

// TS: packages/workflow/src/do-generate-step.test.ts :: doGenerateStep > enforces tool choice %s
func TestTSPortWf2DoGenerateEnforcesToolChoice(t *testing.T) {
	for _, tc := range []struct {
		name   string
		choice types.ToolChoice
	}{
		{"required", types.ToolChoice{Type: types.ToolChoiceRequired}},
		{"tool", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "lookup"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &wf2GenModel{fn: wf2Answered("Answer")}
			_, err := wf2Generate(context.Background(), WorkflowAgent{Model: m}, WorkflowGenerateOptions{ToolChoice: tc.choice})
			var v *ai.ToolChoiceViolationError
			if !errors.As(err, &v) || v.ToolChoice != tc.choice {
				t.Fatalf("error = %v (%T), want *ai.ToolChoiceViolationError for %+v", err, err, tc.choice)
			}
		})
	}
}

// TS: packages/workflow/src/do-generate-step.test.ts :: doGenerateStep > rejects tool calls with tool choice none without repairing them
func TestTSPortWf2DoGenerateToolChoiceNoneSkipsRepair(t *testing.T) {
	rec := &wf2RepairRecorder{fix: wf2RepairCity}
	m := &wf2GenModel{fn: func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
		call := types.ToolCall{ID: "call-1", ToolName: "lookup", RawArguments: "invalid json"}
		return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call-1", ToolName: "lookup", Input: "invalid json"}}, FinishReason: types.FinishReasonToolCalls}, nil
	}}
	tool := types.Tool{Name: "lookup", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}, "required": []interface{}{"query"}}}
	_, err := wf2Generate(context.Background(), WorkflowAgent{Model: m, Tools: []types.Tool{tool}, RepairToolCall: rec.repair}, WorkflowGenerateOptions{ToolChoice: types.ToolChoice{Type: types.ToolChoiceNone}})
	var v *ai.ToolChoiceViolationError
	if !errors.As(err, &v) || v.ToolChoice.Type != types.ToolChoiceNone {
		t.Fatalf("error = %v (%T), want *ai.ToolChoiceViolationError with toolChoice none", err, err)
	}
	if len(rec.options) != 0 {
		t.Fatalf("repairToolCall calls = %d, want 0", len(rec.options))
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > defers tool-call and tool-error chunks of self-validating tools
//
// TS defers the self-validating tool's chunks out of the model step so the
// workflow's writer, which has the original schema, is their sole emitter
// (call-1 gets no parts from the step). Go has no step boundary: one writer
// emits every tool's parts. The Go observable is that each call's tool-call
// part and its error result (a tool-result part; TS names it tool-error) are
// written exactly once, for the self-validating tool as for the plain one.
func TestTSPortWf2DoStreamDefersChunksOfSelfValidatingTools(t *testing.T) {
	inputSchema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}}
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "validated", RawArguments: `{"value":`}},
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-2", ToolName: "plain", RawArguments: `{"value":`}},
		wf2Finish(types.FinishReasonToolCalls),
	}}}
	w := &tsp9bWritable{}
	tools := []types.Tool{
		{Name: "validated", Parameters: wf2OwnSchema{inputSchema}},
		{Name: "plain", Parameters: inputSchema},
	}
	_, _ = wf2Run(t, WorkflowAgent{Model: m, Tools: tools}, WorkflowStreamOptions{Writable: w})
	forTool := func(id string) []string {
		var out []string
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, p := range w.parts {
			if p.ToolCall != nil && p.ToolCall.ID == id || p.ToolResult != nil && p.ToolResult.ToolCallID == id || p.ID == id {
				out = append(out, string(p.Type))
			}
		}
		return out
	}
	want := []string{"tool-call", "tool-result"}
	if got := forTool("call-2"); !reflect.DeepEqual(got, want) {
		t.Errorf("parts written for the plain tool = %v, want %v (TS: tool-call, tool-error)", got, want)
	}
	if got := forTool("call-1"); !reflect.DeepEqual(got, want) {
		t.Errorf("parts written for the self-validating tool = %v, want %v, each written once", got, want)
	}
}

// wf2OwnSchema is an input schema with its own validator.
type wf2OwnSchema struct{ schema map[string]interface{} }

func (s wf2OwnSchema) Validator() schema.Validator { return wf2OwnValidator(s) }

type wf2OwnValidator struct{ schema map[string]interface{} }

func (wf2OwnValidator) Validate(interface{}) error           { return nil }
func (v wf2OwnValidator) JSONSchema() map[string]interface{} { return v.schema }
