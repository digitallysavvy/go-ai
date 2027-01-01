package workflow

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-agent.test.ts. TS mocks
// modelCallIterator and reads what WorkflowAgent hands it; Go has no iterator
// seam, so these ports read the same values where they arrive (model call
// options, the next model call's prompt, the writable and the result), like
// ts_port_core10_agent_test.go whose helpers they reuse.

// wf3AgentRun streams once and returns the result (the writable is discarded).
func wf3AgentRun(t *testing.T, cfg WorkflowAgent, opts WorkflowStreamOptions) *WorkflowStreamResult {
	t.Helper()
	a, err := NewWorkflowAgent(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Messages == nil && opts.Prompt == "" {
		opts.Messages = tsp9bTestPrompt
	}
	if opts.Writable == nil {
		opts.Writable = &tsp9bWritable{}
	}
	return tsp9bStreamRun(t, context.Background(), a, opts)
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareCall > aborts before starting when prepareCall returns an aborted signal
//
// A Go PrepareCall result has no abort signal field; the nearest input cancels
// the run context inside PrepareCall. Asserted as in TS: no model call and
// onAbort called with no steps.
func TestTSPortWf3AgentPrepareCallAbortedSignal(t *testing.T) {
	m := &wfScriptModel{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var aborts [][]types.StepResult
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		cancel()
		return o, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = a.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{},
		OnAbort: func(_ context.Context, steps []types.StepResult) {
			mu.Lock()
			aborts = append(aborts, steps)
			mu.Unlock()
		}})
	mu.Lock()
	defer mu.Unlock()
	if len(m.opts) != 0 {
		t.Fatalf("model calls = %d, want 0", len(m.opts))
	}
	if len(aborts) != 1 || len(aborts[0]) != 0 {
		t.Fatalf("onAbort calls = %v, want one call with no steps", aborts)
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareCall > applies stopWhen, activeTools, and experimental_download
func TestTSPortWf3AgentPrepareCallStopWhenActiveToolsDownload(t *testing.T) {
	first := tsp10TestTool("first", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "first", nil
	})
	second := tsp10TestTool("second", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "second", nil
	})
	var streamStops, preparedStops int
	streamStop := func(ai.StopConditionState) string { streamStops++; return "" }
	preparedStop := func(ai.StopConditionState) string { preparedStops++; return "" }
	streamDownload := func(context.Context, []ai.DownloadRequest) ([]*ai.DownloadResult, error) { return nil, nil }
	preparedDownload := func(context.Context, []ai.DownloadRequest) ([]*ai.DownloadResult, error) { return nil, nil }
	ptr := func(v interface{}) uintptr { return reflect.ValueOf(v).Pointer() }
	var sawStop, sawDownload uintptr
	var sawActive []string
	m := &wfScriptModel{responses: []types.GenerateResult{
		tsp9bToolStep(types.ToolCallContent{ToolCallID: "c1", ToolName: "second", Input: `{}`}),
		{Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop},
	}}
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{first, second},
		PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			if len(o.StopWhen) == 1 {
				sawStop = ptr(o.StopWhen[0])
			}
			sawDownload = ptr(o.ExperimentalDownload)
			sawActive = o.ActiveTools
			return LanguageModelCallOptions{StopWhen: []ai.StopCondition{preparedStop}, ActiveTools: []string{"second"}, ExperimentalDownload: preparedDownload}, nil
		}},
		WorkflowStreamOptions{Prompt: "test", StopWhen: []ai.StopCondition{streamStop}, ActiveTools: []string{"first"}, ExperimentalDownload: streamDownload})
	if sawStop != ptr(streamStop) || sawDownload != ptr(streamDownload) || !reflect.DeepEqual(sawActive, []string{"first"}) {
		t.Fatalf("prepareCall saw stopWhen %v, download %v, activeTools %v; want the stream's values", sawStop, sawDownload, sawActive)
	}
	if got := tsp10ToolNames(m.opts[0]); !reflect.DeepEqual(got, []string{"second"}) {
		t.Fatalf("tools sent to the model = %v, want [second]", got)
	}
	if preparedStops == 0 || streamStops != 0 {
		t.Fatalf("stop conditions evaluated: prepared %d, stream %d; want the prepared one only", preparedStops, streamStops)
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareCall > passes URL-backed image and file parts to model steps without downloading them
func TestTSPortWf3AgentURLPartsReachModelWithoutDownload(t *testing.T) {
	m := &wfScriptModel{}
	// TS hands the download function on to the model step (it is not called
	// before the prompt reaches the step); the step calls it once, for both
	// URLs, and its null results pass the URLs through.
	var mu sync.Mutex
	var batches [][]ai.DownloadRequest
	download := func(_ context.Context, r []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		mu.Lock()
		batches = append(batches, r)
		mu.Unlock()
		return make([]*ai.DownloadResult, len(r)), nil
	}
	msgs := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.ImageContent{URL: "https://example.com/image.png", MimeType: "image/png"},
		types.FileContent{URL: "https://example.com/file.pdf", MediaType: "application/pdf"},
	}}}
	wf3AgentRun(t, WorkflowAgent{Model: m, ExperimentalDownload: download}, WorkflowStreamOptions{Messages: msgs})
	p := m.opts[0].Prompt.Messages
	if len(p) != 1 || len(p[0].Content) != 2 {
		t.Fatalf("prompt = %+v, want one user message with two parts", p)
	}
	// TS converts the image part to a file part with the image's media type.
	img, ok1 := p[0].Content[0].(types.FileContent)
	f, ok2 := p[0].Content[1].(types.FileContent)
	if !ok1 || !ok2 || img.URL != "https://example.com/image.png" || img.FileData.Type != "url" || img.MediaType != "image/png" || len(img.Data) != 0 ||
		f.FileData.Type != "url" || f.URL != "https://example.com/file.pdf" || f.MediaType != "application/pdf" || len(f.Data) != 0 {
		t.Fatalf("prompt parts = %#v, want the image and file URLs unchanged without data", p[0].Content)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(batches) != 1 || len(batches[0]) != 2 || batches[0][0].URL != "https://example.com/image.png" || batches[0][1].URL != "https://example.com/file.pdf" {
		t.Fatalf("download batches = %+v, want one batch with the image and file URLs", batches)
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should pass an aborting timeout signal to locally executed tools
//
// The TS tool sleeps 25 ms and reads signal.aborted afterwards; here the tool
// waits for its context to end (a synctest bubble moves the 10 ms timeout on).
func TestTSPortWf3AgentToolGetsAbortingTimeoutSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var got error
		var cooperative bool
		exec := func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			select {
			case <-ctx.Done():
			case <-time.After(time.Hour):
			}
			mu.Lock()
			got, cooperative = context.Cause(ctx), ctx.Err() != nil
			mu.Unlock()
			return "result", nil
		}
		timeout := 10 * time.Millisecond
		a, err := NewWorkflowAgent(WorkflowAgent{Model: tsp10OneCallModel(`{}`), Tools: []types.Tool{tsp10TestTool("testTool", exec)}})
		if err != nil {
			t.Fatal(err)
		}
		r, _ := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: tsp9bTestPrompt, Timeout: &ai.TimeoutConfig{Total: &timeout}})
		if r != nil {
			_ = r.ConsumeStream()
		}
		mu.Lock()
		defer mu.Unlock()
		if got == nil || !cooperative {
			t.Fatalf("tool context cause = %v, ended = %v; want a timeout that ended the tool's context", got, cooperative)
		}
		var te *ai.TimeoutError
		if !errors.As(got, &te) && !errors.Is(got, context.DeadlineExceeded) {
			t.Fatalf("tool context cause = %#v, want a timeout error", got)
		}
	})
}

// wf3ProviderStep is one tool-calls step made of the given chunks.
func wf3ProviderStep(chunks ...provider.StreamChunk) []provider.StreamChunk {
	return append(chunks, wf2Finish(types.FinishReasonToolCalls))
}

// wf3PromptToolResult finds the tool-result part for a call id anywhere in a
// model prompt (provider-executed results travel in the assistant message, the
// local ones in the tool message).
func wf3PromptToolResult(msgs []types.Message, id string) *types.ToolResultContent {
	for _, m := range msgs {
		for _, p := range m.Content {
			if r, ok := p.(types.ToolResultContent); ok && r.ToolCallID == id {
				return &r
			}
		}
	}
	return nil
}

// wf3WrittenToolResults returns the tool-result parts written to the writable.
func wf3WrittenToolResults(w *tsp9bWritable) []*types.ToolResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []*types.ToolResult
	for _, p := range w.parts {
		if p.Type == provider.ChunkTypeToolResult && p.ToolResult != nil {
			out = append(out, p.ToolResult)
		}
	}
	return out
}

type wf3FatalError struct{ msg string }

func (e wf3FatalError) Error() string     { return e.msg }
func (e wf3FatalError) ErrorName() string { return "FatalError" }

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should convert FatalError to tool error result
//
// Go has no FatalError class; wf3FatalError stands in for it through the
// SDK's ErrorNamer (its name is FatalError), like the TS error.name.
func TestTSPortWf3AgentFatalErrorBecomesToolErrorResult(t *testing.T) {
	m := tsp10OneCallModel(`{}`)
	exec := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return nil, wf3FatalError{"This is a fatal error"}
	}
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tsp10TestTool("testTool", exec)}}, WorkflowStreamOptions{})
	results := tsp10ModelToolResults(t, m)
	if len(results) != 1 || results[0].ToolCallID != "test-call-id" || results[0].ToolName != "testTool" ||
		results[0].Output == nil || results[0].Output.Type != types.ToolResultOutputErrorText || results[0].Output.Value != "FatalError: This is a fatal error" {
		t.Fatalf("model tool results = %+v (output %+v)", results, tsp10Output(results))
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should skip local execution for provider-executed tools
func TestTSPortWf3AgentSkipsLocalExecutionForProviderExecuted(t *testing.T) {
	var executed int
	local := tsp10TestTool("localTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed++
		return nil, nil
	})
	// One more local call keeps the loop going so the continuation is visible.
	m := wf3Model(wf3ProviderStep(wf3ProviderCall("provider-call-id", "WebSearch", `{"query":"test query"}`),
		wf3ProviderResult("provider-call-id", "WebSearch", "Search results for: test query", ""), wf2Call("local-call", "localTool", map[string]interface{}{})), wf2Answer("done"))
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{local, wf3ProviderDef("WebSearch")}}, WorkflowStreamOptions{})
	// The local tool ran for its own call only (once), never for the provider call.
	if executed != 1 {
		t.Fatalf("local tool executions = %d, want 1 (its own call, not the provider-executed one)", executed)
	}
	r := wf3PromptToolResult(m.callOpts()[1].Prompt.Messages, "provider-call-id")
	if r == nil || r.ToolName != "WebSearch" || r.Output == nil || r.Output.Type != types.ToolResultOutputText || r.Output.Value != "Search results for: test query" {
		t.Fatalf("continuation result for the provider call = %+v, want text output", r)
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should defer missing results for provider tools that support them
//
// The TS assertion is iterator.next called with [] (no synthesized result). Go
// has no iterator; the same observable is that the loop continues with the
// call still open (it keeps going while a deferred result is pending, so the
// run is capped at two steps) and nothing is synthesized: no result part, no
// tool message, no warning.
func TestTSPortWf3AgentDefersMissingProviderResult(t *testing.T) {
	logged := portcarrywfCaptureWarnings(t)
	def := wf3ProviderDef("program")
	def.SupportsDeferredResults = true
	m := wf3Model(wf3ProviderStep(wf3ProviderCall("program-call", "program", `{"code":"run()"}`)), wf2Answer("unused"))
	st := wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{def}}, WorkflowStreamOptions{StopWhen: []ai.StopCondition{ai.IsStepCount(2)},
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Run the program."}}}}})
	if len(st.Steps()) != 2 || len(st.Steps()[0].ToolResults) != 0 {
		t.Fatalf("steps = %d, first step tool results = %+v, want 2 steps and no synthesized result", len(st.Steps()), st.Steps()[0].ToolResults)
	}
	p := m.callOpts()[1].Prompt.Messages
	if wf3PromptToolResult(p, "program-call") != nil {
		t.Fatalf("second prompt = %+v, want no result for the open call", p)
	}
	for _, msg := range p {
		if msg.Role == types.RoleTool {
			t.Fatalf("second prompt has a tool message %+v, want none", msg)
		}
	}
	for _, o := range logged() {
		for _, w := range o.Warnings {
			if w.Message != "" {
				t.Fatalf("logged warning %q, want none for a deferred result", w.Message)
			}
		}
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should use toModelOutput for provider-executed tool results while preserving raw output
func TestTSPortWf3AgentToModelOutputForProviderExecutedResult(t *testing.T) {
	raw := map[string]interface{}{"public": "provider result", "secret": "hide me"}
	var executed int
	var gotOpts []types.ToModelOutputOptions
	tl := tsp10TestTool("WebSearch", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed++
		return nil, nil
	})
	tl.Parameters = tsp9bObjectSchema(map[string]interface{}{"query": map[string]interface{}{"type": "string"}})
	tl.ToModelOutput = func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
		gotOpts = append(gotOpts, o)
		return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "model sees: " + o.Output.(map[string]interface{})["public"].(string)}, nil
	}
	m := wf3Model(wf3ProviderStep(wf3ProviderCall("provider-call-id", "WebSearch", `{"query":"test query"}`),
		wf3ProviderResult("provider-call-id", "WebSearch", raw, `{"openai":{"itemId":"provider-result-item"}}`)), wf2Answer("unused"))
	st := wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}}, WorkflowStreamOptions{})
	if executed != 0 {
		t.Fatalf("execute calls = %d, want 0", executed)
	}
	if len(gotOpts) != 1 || gotOpts[0].ToolCallID != "provider-call-id" || !reflect.DeepEqual(gotOpts[0].Input, map[string]interface{}{"query": "test query"}) || !reflect.DeepEqual(gotOpts[0].Output, raw) {
		t.Fatalf("toModelOutput calls = %+v, want one with the call id, input and raw output", gotOpts)
	}
	tr := st.ToolResults()
	if len(tr) != 1 || tr[0].ToolCallID != "provider-call-id" || tr[0].ToolName != "WebSearch" || !reflect.DeepEqual(tr[0].Input, map[string]interface{}{"query": "test query"}) || !reflect.DeepEqual(tr[0].Result, raw) {
		t.Fatalf("result tool results = %+v, want the raw provider output", tr)
	}
	if len(m.callOpts()) != 1 {
		t.Fatalf("model calls = %d, want 1 (no local call to continue)", len(m.callOpts()))
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should handle mixed provider-executed and local tools
//
// TS reads both results from the one list passed to iterator.next; in Go the
// local result is the tool message of the next prompt and the provider result
// stays in the assistant message of that prompt.
func TestTSPortWf3AgentMixedProviderAndLocalTools(t *testing.T) {
	var executed int
	local := tsp10TestTool("localTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed++
		return map[string]interface{}{"local": "result"}, nil
	})
	m := wf3Model(wf3ProviderStep(wf2Call("local-call-id", "localTool", map[string]interface{}{}), wf3ProviderCall("provider-call-id", "WebSearch", `{"query":"test"}`),
		wf3ProviderResult("provider-call-id", "WebSearch", map[string]interface{}{"searchResults": []interface{}{"result1", "result2"}}, "")), wf2Answer("done"))
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{local, wf3ProviderDef("WebSearch")}}, WorkflowStreamOptions{})
	if executed != 1 {
		t.Fatalf("local executions = %d, want 1", executed)
	}
	p := m.callOpts()[1].Prompt.Messages
	l, pr := wf3PromptToolResult(p, "local-call-id"), wf3PromptToolResult(p, "provider-call-id")
	if l == nil || l.ToolName != "localTool" || l.Output == nil || l.Output.Type != types.ToolResultOutputJSON || !reflect.DeepEqual(l.Output.Value, map[string]interface{}{"local": "result"}) {
		t.Fatalf("local result = %+v, want json {local: result}", l)
	}
	if pr == nil || pr.ToolName != "WebSearch" || pr.Output == nil || pr.Output.Type != types.ToolResultOutputJSON ||
		!reflect.DeepEqual(pr.Output.Value, map[string]interface{}{"searchResults": []interface{}{"result1", "result2"}}) {
		t.Fatalf("provider result = %+v, want json {searchResults: [result1 result2]}", pr)
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should handle provider-executed tool errors with isError flag
func TestTSPortWf3AgentProviderExecutedErrorWithIsError(t *testing.T) {
	isErr := true
	res := wf3ProviderResult("provider-call-id", "WebSearch", "Search failed: Rate limit exceeded", "")
	res.ToolResult.IsError = &isErr
	m := wf3Model(wf3ProviderStep(wf3ProviderCall("provider-call-id", "WebSearch", `{"query":"test query"}`), res))
	w := &tsp9bWritable{}
	st := wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3ProviderDef("WebSearch")}}, WorkflowStreamOptions{Writable: w})
	r := wf3PromptToolResult(st.Messages(), "provider-call-id")
	if r == nil || r.Output == nil || r.Output.Type != types.ToolResultOutputErrorJSON || r.Output.Value != "Search failed: Rate limit exceeded" {
		t.Fatalf("conversation result = %+v, want error-json with the text", r)
	}
	var found bool
	for _, tr := range wf3WrittenToolResults(w) {
		if tr.ToolCallID == "provider-call-id" && tr.ToolName == "WebSearch" && tr.Error != nil && tr.Error.Error() == "Search failed: Rate limit exceeded" &&
			reflect.DeepEqual(tr.Input, map[string]interface{}{"query": "test query"}) {
			found = true
		}
	}
	if !found {
		t.Fatalf("written tool results = %+v, want a tool error for provider-call-id with the text and input", wf3WrittenToolResults(w))
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should warn and return empty result when provider-executed tool result is missing
func TestTSPortWf3AgentWarnsAndReturnsEmptyResultForMissingProviderResult(t *testing.T) {
	logged := portcarrywfCaptureWarnings(t)
	m := wf3Model(wf3ProviderStep(wf3ProviderCall("missing-result-id", "WebSearch", `{"query":"test query"}`)))
	st := wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3ProviderDef("WebSearch")}}, WorkflowStreamOptions{})
	var msgs []string
	for _, o := range logged() {
		for _, w := range o.Warnings {
			msgs = append(msgs, w.Message)
		}
	}
	var named, id bool
	for _, s := range msgs {
		named = named || strings.Contains(s, `Provider-executed tool "WebSearch"`)
		id = id || strings.Contains(s, "missing-result-id")
	}
	if !named || !id {
		t.Fatalf("warnings = %q, want one naming Provider-executed tool \"WebSearch\" and one naming missing-result-id", msgs)
	}
	r := wf3PromptToolResult(st.Messages(), "missing-result-id")
	if r == nil || r.ToolName != "WebSearch" || r.Output == nil || r.Output.Type != types.ToolResultOutputText || r.Output.Value != "" {
		t.Fatalf("conversation result = %+v, want an empty text output", r)
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should keep invalid tool calls on the error path without executing them
//
// TS injects an invalid parsed call with a fixed error; here the model emits
// input {cities: ...} for a tool whose schema needs a string city, so the
// validation error text is Go's, asserted by its TS sentence.
func TestTSPortWf3AgentInvalidToolCallStaysOnErrorPath(t *testing.T) {
	var executed int
	tl := tsp10TestTool("testTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed++
		return "should-not-run", nil
	})
	schema := tsp9bObjectSchema(map[string]interface{}{"city": map[string]interface{}{"type": "string"}})
	schema["required"] = []interface{}{"city"}
	tl.Parameters = schema
	m := wf3Model(wf3ProviderStep(wf2Call("invalid-call-id", "testTool", map[string]interface{}{"cities": "San Francisco"})), wf2Answer("done"))
	st := wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}}, WorkflowStreamOptions{})
	if executed != 0 {
		t.Fatalf("executions = %d, want 0", executed)
	}
	r := wf3PromptToolResult(m.callOpts()[1].Prompt.Messages, "invalid-call-id")
	if r == nil || r.ToolName != "testTool" || r.Output == nil || r.Output.Type != types.ToolResultOutputErrorText {
		t.Fatalf("continuation result = %+v, want an error-text result", r)
	}
	if v, _ := r.Output.Value.(string); !strings.Contains(v, "Invalid input for tool testTool") {
		t.Fatalf("error text = %q, want the text \"Invalid input for tool testTool\"", v)
	}
	s0 := st.Steps()[0]
	if len(s0.ToolCalls) != 1 || s0.ToolCalls[0].ID != "invalid-call-id" || s0.ToolCalls[0].ToolName != "testTool" ||
		!reflect.DeepEqual(s0.ToolCalls[0].Arguments, map[string]interface{}{"cities": "San Francisco"}) || len(s0.ToolResults) != 0 {
		t.Fatalf("first step = calls %+v, results %+v; want the invalid call and no results", s0.ToolCalls, s0.ToolResults)
	}
}
