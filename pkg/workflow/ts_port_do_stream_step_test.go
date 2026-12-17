package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS packages/workflow/src/do-stream-step.test.ts. TS tests the durable
// model step doStreamStep on its own; Go has no separate step function: a
// WorkflowAgent stream call runs its model steps inline, so each case runs
// one call (usually of one step) and reads the step's outcome from the
// call's result and the parts written to its Writable.

func dsUsage(in, out int64) *types.Usage { return &types.Usage{InputTokens: &in, OutputTokens: &out} }

// dsStop is TS successfulStream's finish part.
func dsStop(in, out int64) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: dsUsage(in, out)}
}

// dsAPICallError is TS apiCallError: a provider call failure with a status.
func dsAPICallError(status int, headers map[string]string) *providererrors.ProviderError {
	e := providererrors.NewProviderError("mock", status, "", "model call failed with status "+strconv.Itoa(status), nil)
	e.ResponseHeaders = headers
	return e
}

// dsFailing is a model whose every DoStream fails with err; it records the
// virtual time of each call.
type dsFailing struct {
	wfMockModel
	mu    sync.Mutex
	err   func(call int) (provider.TextStream, error)
	times []time.Time
}

func (m *dsFailing) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	m.times = append(m.times, time.Now())
	n := len(m.times)
	m.mu.Unlock()
	return m.err(n)
}

func (m *dsFailing) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.times)
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > resets the current UI step before streaming model output
func TestTSPortDoStreamStepResetsUIStepBeforeModelOutput(t *testing.T) {
	m := &wsModel{stream: wsChunks(
		provider.StreamChunk{Type: provider.ChunkTypeStreamStart},
		provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text-1", Text: "Retried output"},
		provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		dsStop(1, 1),
	)}
	w := &wsWritable{}
	if _, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Prompt: "Retry.", Writable: w}); err != nil {
		t.Fatal(err)
	}
	parts, _ := w.snapshot()
	if len(parts) == 0 || parts[0].Type != ChunkTypeResetStep || parts[0].AttemptID == "" {
		t.Fatalf("first part = %+v, want reset-step with an attempt id", parts)
	}
	found := false
	for _, p := range parts {
		if p.Type == provider.ChunkTypeText && p.ID == "text-1" && p.Text == "Retried output" {
			found = true
		}
	}
	if !found {
		t.Fatalf("parts %v carry no text part \"Retried output\"", wsTypes(parts))
	}
}

// dsURLModel supports every application/pdf URL.
type dsURLModel struct{ wsModel }

func (m *dsURLModel) SupportedURLs() map[string][]string {
	return map[string][]string{"application/pdf": {".*"}}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > uses model URL support when invoking a custom downloader
func TestTSPortDoStreamStepDownloaderSeesModelURLSupport(t *testing.T) {
	const fileURL = "https://example.com/file.pdf"
	var mu sync.Mutex
	var requests []ai.DownloadRequest
	download := ai.DownloadFunction(func(_ context.Context, reqs []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		mu.Lock()
		requests = append(requests, reqs...)
		mu.Unlock()
		return []*ai.DownloadResult{nil}, nil
	})
	var prompt []types.Message
	m := &dsURLModel{wsModel{stream: func(_ context.Context, _ int, o *provider.GenerateOptions) (provider.TextStream, error) {
		prompt = o.Prompt.Messages
		return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}, dsStop(1, 0)}), nil
	}}}
	msgs := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: fileURL, MediaType: "application/pdf"}}}}
	if _, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Messages: msgs, ExperimentalDownload: download}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(requests, []ai.DownloadRequest{{URL: fileURL, IsURLSupportedByModel: true}}) {
		t.Fatalf("download requests = %+v", requests)
	}
	// The model receives the prompt with the URL file part unchanged.
	if len(prompt) != 1 || len(prompt[0].Content) != 1 {
		t.Fatalf("model prompt = %+v", prompt)
	}
	f, ok := prompt[0].Content[0].(types.FileContent)
	if !ok || f.MediaType != "application/pdf" || f.Data != nil || f.FileData.Data != nil || (f.FileData.URL != fileURL && f.URL != fileURL) {
		t.Fatalf("model prompt file part = %#v", prompt[0].Content[0])
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > preserves reasoning text and provider metadata as one content part
func TestTSPortDoStreamStepReasoningIsOneContentPart(t *testing.T) {
	meta := json.RawMessage(`{"anthropic":{"signature":"reasoning-signature"},"openai":{"reasoningEncryptedContent":"encrypted-reasoning"}}`)
	m := &wsModel{stream: wsChunks(
		provider.StreamChunk{Type: provider.ChunkTypeStreamStart},
		provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-1", ProviderMetadata: meta},
		provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: "reasoning-1", Text: "Inspect the configuration."},
		provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-1"},
		dsStop(1, 1),
	)}
	st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	steps := st.Steps()
	if len(steps) != 1 || len(steps[0].Content) != 1 || len(steps[0].Reasoning) != 1 {
		t.Fatalf("step content = %+v reasoning = %+v", steps[0].Content, steps[0].Reasoning)
	}
	r := steps[0].Reasoning[0]
	if r.Text != "Inspect the configuration." || !dsJSONEqual(r.ProviderMetadata, meta) {
		t.Fatalf("reasoning = %+v (metadata %s)", r, r.ProviderMetadata)
	}
	if c, ok := steps[0].Content[0].(types.ReasoningContent); !ok || c.Text != r.Text {
		t.Fatalf("content = %#v", steps[0].Content[0])
	}
}

func dsJSONEqual(a, b json.RawMessage) bool {
	var x, y interface{}
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

// dsSlowStream yields chunks with delay before each (virtual time).
type dsSlowStream struct {
	chunks []provider.StreamChunk
	delay  time.Duration
	i      int
}

func (s *dsSlowStream) Next() (*provider.StreamChunk, error) {
	if s.i >= len(s.chunks) {
		return nil, io.EOF
	}
	time.Sleep(s.delay)
	c := s.chunks[s.i]
	s.i++
	return &c, nil
}
func (s *dsSlowStream) Err() error   { return nil }
func (s *dsSlowStream) Close() error { return nil }

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > preserves measured model call performance
//
// TS advances performance.now by 100 per read; Go measures time.Now, so the
// model waits 100 ms (virtual time) before it answers and before every
// chunk.
func TestTSPortDoStreamStepKeepsMeasuredPerformance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &wsModel{stream: func(context.Context, int, *provider.GenerateOptions) (provider.TextStream, error) {
			time.Sleep(100 * time.Millisecond)
			return &dsSlowStream{delay: 100 * time.Millisecond, chunks: []provider.StreamChunk{
				{Type: provider.ChunkTypeStreamStart},
				{Type: provider.ChunkTypeTextStart, ID: "text-1"},
				{Type: provider.ChunkTypeText, ID: "text-1", Text: "Measured output"},
				{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
				dsStop(10, 20),
			}}, nil
		}}
		st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{})
		if err != nil {
			t.Fatal(err)
		}
		p := st.Steps()[0].Performance
		if p.ResponseTimeMs <= 0 || p.EffectiveOutputTokensPerSecond <= 0 || p.EffectiveTotalTokensPerSecond <= 0 {
			t.Fatalf("performance = %+v", p)
		}
		if p.OutputTokensPerSecond == nil || *p.OutputTokensPerSecond <= 0 || p.InputTokensPerSecond == nil || *p.InputTokensPerSecond <= 0 {
			t.Fatalf("performance = %+v", p)
		}
		if p.TimeToFirstOutputMs == nil || *p.TimeToFirstOutputMs <= 0 {
			t.Fatalf("performance = %+v", p)
		}
	})
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > preserves provider metadata on provider-executed tool results
func TestTSPortDoStreamStepProviderToolResultKeepsMetadata(t *testing.T) {
	meta := json.RawMessage(`{"openai":{"itemId":"provider-result-item"}}`)
	metaMap := map[string]interface{}{"openai": map[string]interface{}{"itemId": "provider-result-item"}}
	call := types.ToolCall{ID: "provider-call", ToolName: "providerTool", RawArguments: "{}", Arguments: map[string]interface{}{}, ProviderExecuted: true, Dynamic: true}
	m := &wsModel{stream: wsChunks(
		provider.StreamChunk{Type: provider.ChunkTypeStreamStart},
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &call},
		provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "provider-call", ToolName: "providerTool", Result: map[string]interface{}{"value": "result"}, ProviderExecuted: true, Dynamic: true, ProviderMetadata: metaMap}},
		provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: dsUsage(1, 1)},
	)}
	st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var got *types.ToolResultContent
	for _, c := range st.Steps()[0].Content {
		if r, ok := c.(types.ToolResultContent); ok && r.ToolCallID == "provider-call" {
			got = &r
		}
	}
	if got == nil {
		t.Fatalf("step content %+v has no provider tool result", st.Steps()[0].Content)
	}
	if got.ToolName != "providerTool" || !reflect.DeepEqual(got.Result, map[string]interface{}{"value": "result"}) || !got.ProviderExecuted || !got.Dynamic || !dsJSONEqual(got.ProviderMetadata, meta) {
		t.Fatalf("provider tool result = %+v (metadata %s)", got, got.ProviderMetadata)
	}
	if got.IsError != nil && *got.IsError {
		t.Fatal("provider tool result is an error")
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > $setting makes $expectedAttempts model attempt(s)
func TestTSPortDoStreamStepRetrySettingAttempts(t *testing.T) {
	two := 2
	zero := 0
	for _, tc := range []struct {
		setting    string
		maxRetries *int
		attempts   int
	}{
		{"zero retries", &zero, 1},
		{"two retries", &two, 3},
		{"the default retry count", nil, 3},
	} {
		t.Run(tc.setting, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &dsFailing{err: func(int) (provider.TextStream, error) { return nil, dsAPICallError(500, nil) }}
				st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{MaxRetries: tc.maxRetries})
				if err == nil {
					err = st.Err()
				}
				if err == nil || !strings.Contains(err.Error(), "model call failed with status 500") {
					t.Fatalf("error = %v", err)
				}
				if m.calls() != tc.attempts {
					t.Fatalf("model attempts = %d, want %d", m.calls(), tc.attempts)
				}
			})
		})
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > retries rate-limit errors
func TestTSPortDoStreamStepRetriesRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		one := 1
		m := &dsFailing{err: func(int) (provider.TextStream, error) { return nil, dsAPICallError(429, nil) }}
		st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{MaxRetries: &one})
		if err == nil {
			err = st.Err()
		}
		if err == nil || !strings.Contains(err.Error(), "model call failed with status 429") {
			t.Fatalf("error = %v", err)
		}
		if m.calls() != 2 {
			t.Fatalf("model attempts = %d, want 2", m.calls())
		}
	})
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > does not retry non-retryable status %i errors
func TestTSPortDoStreamStepNoRetryForNonRetryableStatus(t *testing.T) {
	for _, status := range []int{400, 401, 403} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				two := 2
				failure := dsAPICallError(status, nil)
				m := &dsFailing{err: func(int) (provider.TextStream, error) { return nil, failure }}
				st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{MaxRetries: &two})
				if err == nil {
					err = st.Err()
				}
				var got *providererrors.ProviderError
				if !errors.As(err, &got) || got != failure {
					t.Fatalf("error = %v, want the model's error value", err)
				}
				if m.calls() != 1 {
					t.Fatalf("model attempts = %d, want 1", m.calls())
				}
			})
		})
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > respects retry-after response headers
//
// TS spies on setTimeout(fn, 25); Go asserts the retry starts 25 ms (virtual
// time) after the failed attempt.
func TestTSPortDoStreamStepRespectsRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		one := 1
		m := &dsFailing{err: func(call int) (provider.TextStream, error) {
			if call == 1 {
				return nil, dsAPICallError(429, map[string]string{"retry-after-ms": "25"})
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}, dsStop(1, 0)}), nil
		}}
		st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{MaxRetries: &one})
		if err != nil || st.Err() != nil {
			t.Fatalf("err %v / %v", err, st.Err())
		}
		if st.FinishReason() != types.FinishReasonStop {
			t.Fatalf("finish reason = %q", st.FinishReason())
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if len(m.times) != 2 {
			t.Fatalf("model attempts = %d, want 2", len(m.times))
		}
		if d := m.times[1].Sub(m.times[0]); d != 25*time.Millisecond {
			t.Fatalf("retry delay = %v, want 25ms", d)
		}
	})
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > reports a failed model call as fatal so the workflow runtime does not retry it
//
// Go has no workflow runtime and no FatalError marker: the assertions made
// are the TS ones that apply, the original error value (not a wrapper) and
// one model call.
func TestTSPortDoStreamStepFailedCallIsTheOriginalError(t *testing.T) {
	failure := dsAPICallError(400, nil)
	failure.Message = "bad request"
	m := &dsFailing{err: func(int) (provider.TextStream, error) { return nil, failure }}
	st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{})
	if err == nil {
		err = st.Err()
	}
	var got *providererrors.ProviderError
	if !errors.As(err, &got) || got != failure {
		t.Fatalf("error = %#v, want the original error", err)
	}
	if m.calls() != 1 {
		t.Fatalf("model attempts = %d, want 1", m.calls())
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > tags every written part with the id of the execution and returns it
//
// The step's parts are the ones without a write id; the parts with one are
// the workflow's (here the finish part written at the end of the call,
// which TS writes outside doStreamStep).
func TestTSPortDoStreamStepTagsEveryPartAndReturnsID(t *testing.T) {
	m := &wsModel{stream: wsChunks(provider.StreamChunk{Type: provider.ChunkTypeStreamStart}, dsStop(1, 0))}
	w := &wsWritable{}
	st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Writable: w})
	if err != nil {
		t.Fatal(err)
	}
	id := st.Steps()[0].AttemptID
	if id == "" {
		t.Fatal("step has no AttemptID")
	}
	parts, _ := w.snapshot()
	var stepParts []ModelCallStreamPart
	for _, p := range parts {
		if p.WriteID == "" {
			stepParts = append(stepParts, p)
		}
	}
	if len(stepParts) < 1 {
		t.Fatalf("parts = %v", wsTypes(parts))
	}
	for _, p := range stepParts {
		if p.AttemptID != id {
			t.Fatalf("part %s carries attempt %q, want %q", p.Type, p.AttemptID, id)
		}
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > uses a different id for every execution
func TestTSPortDoStreamStepDifferentIDPerExecution(t *testing.T) {
	run := func() string {
		m := &wsModel{stream: wsChunks(provider.StreamChunk{Type: provider.ChunkTypeStreamStart}, dsStop(1, 0))}
		st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Writable: &wsWritable{}})
		if err != nil {
			t.Fatal(err)
		}
		return st.Steps()[0].AttemptID
	}
	a, b := run(), run()
	if a == "" || a == b {
		t.Fatalf("attempt ids %q, %q", a, b)
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > announces the execution before the model responds
//
// The model waits (with a watchdog) until the Writable got a part before it
// answers: the announcement is written while the model call is in flight,
// and nothing else is.
func TestTSPortDoStreamStepAnnouncesBeforeModelResponds(t *testing.T) {
	w := wsSignalWritable{&wsWritable{}, make(chan struct{}, 64)}
	var atDispatch []ModelCallStreamPart
	m := &wsModel{stream: func(context.Context, int, *provider.GenerateOptions) (provider.TextStream, error) {
		parts, err := w.waitParts(1)
		if err != nil {
			return nil, err
		}
		atDispatch = parts
		return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}, dsStop(1, 0)}), nil
	}}
	if _, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Writable: w}); err != nil {
		t.Fatal(err)
	}
	if len(atDispatch) != 1 || atDispatch[0].Type != ChunkTypeResetStep {
		t.Fatalf("parts written at dispatch = %v, want [reset-step]", wsTypes(atDispatch))
	}
	parts, _ := w.snapshot()
	if parts[0].Type != ChunkTypeResetStep {
		t.Fatalf("first part = %s", parts[0].Type)
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > writes the parts held by the workflow before it announces the execution
//
// TS hands the step a prelude [finish-step w-0, start-step w-1]; in Go the
// workflow holds the parts of a tool step (its tool result, then the step
// boundaries) and the next model step writes them. At that step's dispatch
// the parts after the first step's output are the held ones, then its
// reset-step; the held ones are written as held (no attempt id).
func TestTSPortDoStreamStepWritesHeldPartsBeforeAnnouncing(t *testing.T) {
	w := wsSignalWritable{&wsWritable{}, make(chan struct{}, 64)}
	var atDispatch []ModelCallStreamPart
	inner := wsToolThenText("done")
	m := &wsModel{stream: func(ctx context.Context, call int, o *provider.GenerateOptions) (provider.TextStream, error) {
		if call == 2 {
			parts, err := w.waitParts(6)
			if err != nil {
				return nil, err
			}
			atDispatch = parts
		}
		return inner(ctx, call, o)
	}}
	if _, err := wsRun(t, context.Background(), m, []types.Tool{wsTool()}, WorkflowStreamOptions{Writable: w, WriteIDPrefix: "w"}); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(wsTypes(atDispatch), " ")
	if want := "reset-step tool-call tool-result finish-step start-step reset-step"; got != want {
		t.Fatalf("parts at dispatch = %s, want %s", got, want)
	}
	for i, wantID := range map[int]string{2: "w-0", 3: "w-1", 4: "w-2"} {
		if p := atDispatch[i]; p.WriteID != wantID || p.AttemptID != "" {
			t.Fatalf("held part %d = %+v", i, p)
		}
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > releases the writable when the model call fails
//
// Go's form of the writer lock is the call's writer goroutine: it ends
// (WaitWritable returns) and the Writable is closed once.
func TestTSPortDoStreamStepReleasesWritableOnModelFailure(t *testing.T) {
	zero := 0
	m := &dsFailing{err: func(int) (provider.TextStream, error) { return nil, errors.New("dispatch failed") }}
	w := &wsWritable{}
	st, werr := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Writable: w, MaxRetries: &zero})
	if werr != nil {
		t.Fatalf("WaitWritable = %v", werr)
	}
	if st == nil || st.Err() == nil || !strings.Contains(st.Err().Error(), "dispatch failed") {
		t.Fatalf("call error = %v", st.Err())
	}
	if _, closes := w.snapshot(); closes != 1 {
		t.Fatalf("Close calls = %d", closes)
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > does not return an execution id without a writable
func TestTSPortDoStreamStepNoExecutionIDWithoutWritable(t *testing.T) {
	m := &wsModel{stream: wsChunks(provider.StreamChunk{Type: provider.ChunkTypeStreamStart}, dsStop(1, 0))}
	st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	step := st.Steps()[0]
	raw, _ := json.Marshal(step)
	if step.AttemptID != "" || strings.Contains(string(raw), "attemptId") {
		t.Fatalf("step = %s", raw)
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > does not call the model after the absolute deadline has elapsed
//
// TS timeoutAt is Go's ctx deadline; the call ends as aborted (TS
// {aborted: true}) before any model call.
func TestTSPortDoStreamStepNoModelCallAfterDeadline(t *testing.T) {
	m := &dsFailing{err: func(int) (provider.TextStream, error) { return nil, errors.New("model called") }}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now())
	defer cancel()
	aborted := false
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m})
	st, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go", OnAbort: func(context.Context, []types.StepResult) { aborted = true }})
	if err == nil {
		err = st.ConsumeStream()
	}
	if !errors.Is(err, context.DeadlineExceeded) || !aborted {
		t.Fatalf("error = %v aborted = %v", err, aborted)
	}
	if m.calls() != 0 {
		t.Fatalf("model calls = %d", m.calls())
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > returns an aborted result when the deadline aborts the model call
func TestTSPortDoStreamStepDeadlineAbortsModelCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		m := &dsFailing{err: func(int) (provider.TextStream, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		var mu sync.Mutex
		aborted, errored := false, false
		a, _ := NewWorkflowAgent(WorkflowAgent{Model: m})
		st, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{
			Prompt:  "go",
			OnAbort: func(context.Context, []types.StepResult) { mu.Lock(); aborted = true; mu.Unlock() },
			OnError: func(context.Context, error) { mu.Lock(); errored = true; mu.Unlock() },
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = st.ConsumeStream()
		mu.Lock()
		defer mu.Unlock()
		if !aborted || errored {
			t.Fatalf("aborted %v errored %v (err %v)", aborted, errored, st.Err())
		}
		if m.calls() != 1 {
			t.Fatalf("model calls = %d, want 1", m.calls())
		}
	})
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > returns model stream errors as terminal step data
func TestTSPortDoStreamStepStreamErrorIsTerminal(t *testing.T) {
	terminal := errors.New("terminal model error")
	m := &wsModel{stream: wsChunks(
		provider.StreamChunk{Type: provider.ChunkTypeStreamStart},
		provider.StreamChunk{Type: provider.ChunkTypeError, Err: terminal},
		provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonError, Usage: dsUsage(1, 0)},
	)}
	w := &wsWritable{}
	st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Writable: w})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(st.Err(), terminal) || st.FinishReason() != types.FinishReasonError {
		t.Fatalf("err %v finish %q", st.Err(), st.FinishReason())
	}
	parts, _ := w.snapshot()
	found := false
	for _, p := range parts {
		if p.Type == provider.ChunkTypeError && errors.Is(p.Err, terminal) {
			found = true
		}
	}
	if !found {
		t.Fatalf("parts %v carry no error part with the model's error", wsTypes(parts))
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > returns a no-output error when an incomplete stream contains $name
func TestTSPortDoStreamStepNoOutputErrorForIncompleteStream(t *testing.T) {
	enc := json.RawMessage(`{"openai":{"reasoningEncryptedContent":"encrypted-reasoning"}}`)
	for _, tc := range []struct {
		name  string
		parts []provider.StreamChunk
	}{
		{"stream start only", []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}}},
		{"response metadata only", []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}, {Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "response-1", ModelID: "mock-model"}}}},
		{"bare text start", []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}, {Type: provider.ChunkTypeTextStart, ID: "text-1"}}},
		{"empty encrypted reasoning delta", []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}, {Type: provider.ChunkTypeReasoningStart, ID: "reasoning-1", ProviderMetadata: enc}, {Type: provider.ChunkTypeReasoning, ID: "reasoning-1", Text: "", ProviderMetadata: enc}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := wsRun(t, context.Background(), &wsModel{stream: wsChunks(tc.parts...)}, nil, WorkflowStreamOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var noOutput *ai.NoOutputGeneratedError
			if !errors.As(st.Err(), &noOutput) || noOutput.Error() != "No output generated. The model stream ended without a finish chunk." {
				t.Fatalf("error = %#v", st.Err())
			}
		})
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > retains partial output when the model stream ends without a finish part
func TestTSPortDoStreamStepKeepsPartialOutputWithoutFinish(t *testing.T) {
	m := &wsModel{stream: wsChunks(
		provider.StreamChunk{Type: provider.ChunkTypeStreamStart},
		provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text-1", Text: "partial output"},
	)}
	st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Err() != nil {
		t.Fatalf("error = %v, want none", st.Err())
	}
	steps := st.Steps()
	if len(steps) != 1 || len(steps[0].Content) != 1 {
		t.Fatalf("steps = %+v", steps)
	}
	if c, ok := steps[0].Content[0].(types.TextContent); !ok || c.Text != "partial output" {
		t.Fatalf("content = %#v", steps[0].Content)
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > records tool input lifecycle events for callbacks outside the step
//
// TS records the events in the step result and replays them outside the
// step; Go has no step boundary, so the assertion is the replayed order:
// start, delta, available for the call.
func TestTSPortDoStreamStepToolInputLifecycleEvents(t *testing.T) {
	var mu sync.Mutex
	var events []string
	add := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
	search := types.Tool{
		Name:       "search",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}, "required": []interface{}{"query"}},
		OnInputStart: func(_ context.Context, o types.OnInputStartOptions) error {
			add("start " + o.ToolCallID)
			return nil
		},
		OnInputDelta: func(_ context.Context, o types.OnInputDeltaOptions) error {
			add("delta " + o.ToolCallID + " " + o.InputTextDelta)
			return nil
		},
		OnInputAvailable: func(_ context.Context, o types.OnInputAvailableOptions) error {
			add("available " + o.ToolCallID)
			return nil
		},
	}
	call := types.ToolCall{ID: "call-1", ToolName: "search", RawArguments: `{"query":"docs"}`, Arguments: map[string]interface{}{"query": "docs"}}
	m := &wsModel{stream: func(_ context.Context, n int, _ *provider.GenerateOptions) (provider.TextStream, error) {
		if n > 1 {
			return testutil.NewMockTextStream([]provider.StreamChunk{dsStop(1, 1)}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeStreamStart},
			{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "search"}},
			{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: `{"query":"docs"}`},
			{Type: provider.ChunkTypeToolInputEnd, ID: "call-1"},
			{Type: provider.ChunkTypeToolCall, ToolCall: &call},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: dsUsage(1, 1)},
		}), nil
	}}
	if _, err := wsRun(t, context.Background(), m, []types.Tool{search}, WorkflowStreamOptions{}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"start call-1", `delta call-1 {"query":"docs"}`, "available call-1"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %q, want %q", events, want)
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > withholds tool calls with tool choice none
func TestTSPortDoStreamStepToolChoiceNoneWithholdsToolCalls(t *testing.T) {
	var mu sync.Mutex
	var events []string
	repaired := false
	search := types.Tool{
		Name:       "search",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}, "required": []interface{}{"query"}},
		OnInputStart: func(context.Context, types.OnInputStartOptions) error {
			mu.Lock()
			events = append(events, "start")
			mu.Unlock()
			return nil
		},
		OnInputDelta: func(context.Context, types.OnInputDeltaOptions) error {
			mu.Lock()
			events = append(events, "delta")
			mu.Unlock()
			return nil
		},
		OnInputAvailable: func(context.Context, types.OnInputAvailableOptions) error {
			mu.Lock()
			events = append(events, "available")
			mu.Unlock()
			return nil
		},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, errors.New("executed")
		},
	}
	call := types.ToolCall{ID: "call-1", ToolName: "search", RawArguments: "{}", Arguments: map[string]interface{}{}}
	m := &wsModel{stream: wsChunks(
		provider.StreamChunk{Type: provider.ChunkTypeStreamStart},
		provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "search"}},
		provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: "{}"},
		provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: "call-1"},
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &call},
		provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: dsUsage(1, 1)},
	)}
	w := &wsWritable{}
	st, err := wsRun(t, context.Background(), m, []types.Tool{search}, WorkflowStreamOptions{
		Writable:   w,
		ToolChoice: types.ToolChoice{Type: types.ToolChoiceNone},
		RepairToolCall: func(context.Context, ai.ToolCallRepairOptions) (*types.ToolCall, error) {
			repaired = true
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var violation *ai.ToolChoiceViolationError
	if !errors.As(st.Err(), &violation) || violation.ToolChoice.Type != types.ToolChoiceNone {
		t.Fatalf("error = %#v", st.Err())
	}
	steps := st.Steps()
	if len(steps) != 1 || len(steps[0].ToolCalls) != 0 {
		t.Errorf("step tool calls = %+v", steps[0].ToolCalls)
	}
	mu.Lock()
	ev := append([]string(nil), events...)
	mu.Unlock()
	if len(ev) != 0 || repaired {
		t.Errorf("lifecycle events %v repaired %v", ev, repaired)
	}
	parts, _ := w.snapshot()
	for _, p := range parts {
		if strings.HasPrefix(string(p.Type), "tool-") {
			t.Errorf("tool part written: %v", wsTypes(parts))
			break
		}
	}
}

// wsSignalWritable signals wrote after every recorded part.
type wsSignalWritable struct {
	*wsWritable
	wrote chan struct{}
}

func (w wsSignalWritable) Write(ctx context.Context, p ModelCallStreamPart) error {
	err := w.wsWritable.Write(ctx, p)
	w.wrote <- struct{}{}
	return err
}

// waitParts waits (with a watchdog) until w recorded n parts.
func (w wsSignalWritable) waitParts(n int) ([]ModelCallStreamPart, error) {
	for {
		if parts, _ := w.snapshot(); len(parts) >= n {
			return parts, nil
		}
		select {
		case <-w.wrote:
		case <-time.After(wsWatchdog):
			return nil, errors.New("watchdog: parts not written")
		}
	}
}
