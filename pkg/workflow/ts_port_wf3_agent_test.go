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
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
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

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareCall > applies stopWhen, activeTools, and experimental_download
// (its directive is on TestTSPortCore11_WorkflowAgentPrepareCallStopActiveDownload, ts_port_core11_agent_test.go).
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

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareCall > passes URL-backed image and file parts to model steps without downloading them
// (its directive is on TestTSPortCore11_WorkflowAgentURLPartsNotDownloaded, ts_port_core11_agent_test.go).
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

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should pass an aborting timeout signal to locally executed tools
// (its directive is on TestTSPortCore11_WorkflowAgentToolGetsTimeoutSignal, ts_port_core11_agent_test.go).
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
		if !errors.As(got, &te) {
			t.Fatalf("tool context cause = %#v, want an *ai.TimeoutError (TS reason.name TimeoutError)", got)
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

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should skip local execution for provider-executed tools
// (its directive is on TestTSPortCore11_WorkflowAgentProviderExecutedTools, ts_port_core11_provider_tools_test.go).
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

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should defer missing results for provider tools that support them
// (its directive is on TestTSPortCore11_WorkflowAgentProviderExecutedTools, ts_port_core11_provider_tools_test.go).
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

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should use toModelOutput for provider-executed tool results while preserving raw output
// (its directive is on TestTSPortCore11_WorkflowAgentProviderExecutedTools, ts_port_core11_provider_tools_test.go).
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
	// TS: the tool-result handed to the model carries the toModelOutput text
	// and the provider result's providerOptions, not the raw output.
	cr := wf3PromptToolResult(st.Messages(), "provider-call-id")
	if cr == nil || cr.ToolName != "WebSearch" || cr.Output == nil || cr.Output.Type != types.ToolResultOutputText || cr.Output.Value != "model sees: provider result" ||
		!reflect.DeepEqual(cr.ProviderOptions, map[string]interface{}{"openai": map[string]interface{}{"itemId": "provider-result-item"}}) {
		t.Fatalf("conversation tool result = %+v, want text output %q and providerOptions {openai:{itemId:provider-result-item}}", cr, "model sees: provider result")
	}
	tr := st.ToolResults()
	if len(tr) != 1 || tr[0].ToolCallID != "provider-call-id" || tr[0].ToolName != "WebSearch" || !reflect.DeepEqual(tr[0].Input, map[string]interface{}{"query": "test query"}) || !reflect.DeepEqual(tr[0].Result, raw) {
		t.Fatalf("result tool results = %+v, want the raw provider output", tr)
	}
	if len(m.callOpts()) != 1 {
		t.Fatalf("model calls = %d, want 1 (no local call to continue)", len(m.callOpts()))
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should handle mixed provider-executed and local tools
// (its directive is on TestTSPortCore11_WorkflowAgentProviderExecutedTools, ts_port_core11_provider_tools_test.go).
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

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should handle provider-executed tool errors with isError flag
// (its directive is on TestTSPortCore11_WorkflowAgentProviderExecutedTools, ts_port_core11_provider_tools_test.go).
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

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should warn and return empty result when provider-executed tool result is missing
// (its directive is on TestTSPortCore11_WorkflowAgentProviderExecutedTools, ts_port_core11_provider_tools_test.go).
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

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should keep invalid tool calls on the error path without executing them
// (its directive is on TestTSPortCore11_WorkflowAgentInvalidToolCall, ts_port_core11_agent_test.go).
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
	w := &tsp9bWritable{}
	st := wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}}, WorkflowStreamOptions{Writable: w})
	if executed != 0 {
		t.Fatalf("executions = %d, want 0", executed)
	}
	// TS pins the writes [finish-step, start-step, finish] of a mocked
	// iterator that yields the invalid call. In Go the model step writes the
	// invalid call's error result itself (split #writes); what is asserted
	// here is that no execution result is written for the call.
	if wr := wf3WrittenToolResults(w); len(wr) != 1 || !wr[0].InvalidToolCall || wr[0].Result != nil || wr[0].Error == nil {
		t.Fatalf("tool-result parts written = %+v, want only the invalid call's error result", wr)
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

func wf3Roles(ms []types.Message) []types.MessageRole {
	var out []types.MessageRole
	for _, m := range ms {
		out = append(out, m.Role)
	}
	return out
}

// wf3TextTool is a tool that records the conversation it is given.
func wf3TextTool(name string, rec func(id string, o types.ToolExecutionOptions), result interface{}) types.Tool {
	tl := tsp10TestTool(name, func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		rec(o.ToolCallID, o)
		return result, nil
	})
	return tl
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution with messages > should pass conversation messages to tool execute function
// (its directive is on TestTSPortCore11_WorkflowAgentToolMessages, ts_port_core11_agent_test.go).
//
// TS injects the conversation; Go builds it from the run: the tool gets the
// conversation without the assistant message that holds the current call.
func TestTSPortWf3AgentToolGetsConversationMessages(t *testing.T) {
	var got []types.Message
	var id string
	tl := wf3TextTool("testTool", func(i string, o types.ToolExecutionOptions) { id, got = i, o.Messages }, map[string]interface{}{"result": "success"})
	m := wf3Model(wf3ProviderStep(wf2Call("test-call-id", "testTool", map[string]interface{}{"query": "weather"})), wf2Answer("done"))
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}}, WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the weather?"}}}}})
	if id != "test-call-id" || len(got) != 1 || got[0].Role != types.RoleUser || wf3Text(t, got[0]) != "What is the weather?" {
		t.Fatalf("tool call id %q, messages %+v; want test-call-id and only the user message", id, got)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution with messages > should pass messages to multiple tools in parallel execution
// (its directive is on TestTSPortCore11_WorkflowAgentToolMessages, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentParallelToolsGetSameMessages(t *testing.T) {
	var mu sync.Mutex
	seen := map[string][]types.Message{}
	rec := func(name string) func(string, types.ToolExecutionOptions) {
		return func(_ string, o types.ToolExecutionOptions) { mu.Lock(); seen[name] = o.Messages; mu.Unlock() }
	}
	m := wf3Model(wf3ProviderStep(wf2Call("weather-call", "weatherTool", map[string]interface{}{"city": "NYC"}), wf2Call("news-call", "newsTool", map[string]interface{}{"topic": "tech"})), wf2Answer("done"))
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3TextTool("weatherTool", rec("weatherTool"), map[string]interface{}{"temp": 72.0}), wf3TextTool("newsTool", rec("newsTool"), map[string]interface{}{"headlines": []interface{}{"News 1"}})}},
		WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Weather and news please"}}}}})
	mu.Lock()
	defer mu.Unlock()
	for _, name := range []string{"weatherTool", "newsTool"} {
		if g := seen[name]; len(g) != 1 || g[0].Role != types.RoleUser || wf3Text(t, g[0]) != "Weather and news please" {
			t.Fatalf("%s messages = %+v, want only the user message", name, g)
		}
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution with messages > should pass updated messages on subsequent tool call rounds
// (its directive is on TestTSPortCore11_WorkflowAgentToolMessages, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentToolGetsGrowingMessagesPerRound(t *testing.T) {
	var rounds [][]types.Message
	tl := wf3TextTool("searchTool", func(_ string, o types.ToolExecutionOptions) { rounds = append(rounds, o.Messages) }, map[string]interface{}{"found": true})
	m := wf3Model(wf3ProviderStep(wf2Call("search-1", "searchTool", map[string]interface{}{"query": "cats"})), wf3ProviderStep(wf2Call("search-2", "searchTool", map[string]interface{}{"query": "dogs"})), wf2Answer("done"))
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}}, WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Search for cats"}}}}})
	if len(rounds) != 2 {
		t.Fatalf("tool rounds = %d, want 2", len(rounds))
	}
	if !reflect.DeepEqual(wf3Roles(rounds[0]), []types.MessageRole{types.RoleUser}) || !reflect.DeepEqual(wf3Roles(rounds[1]), []types.MessageRole{types.RoleUser, types.RoleAssistant, types.RoleTool}) {
		t.Fatalf("message roles per round = %v, %v; want [user] then [user assistant tool]", wf3Roles(rounds[0]), wf3Roles(rounds[1]))
	}
	if r := wf3PromptToolResult(rounds[1], "search-1"); r == nil || r.ToolName != "searchTool" {
		t.Fatalf("round 2 messages = %+v, want the result of search-1 and not the search-2 call", rounds[1])
	}
	if len(rounds[1]) <= len(rounds[0]) {
		t.Fatalf("round lengths = %d, %d; want growth", len(rounds[0]), len(rounds[1]))
	}
}

// prepareStep ports. TS mocks the iterator and only checks that prepareStep was
// handed on; Go ports observe the hook where the loop calls it. A Go hook
// returns the options it wants (an unchanged copy is TS's empty object).

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should pass prepareStep callback to modelCallIterator
// (its directive is on TestTSPortCore11_WorkflowAgentPrepareStep, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentPrepareStepIsCalledForTheStep(t *testing.T) {
	var calls int
	wf3AgentRun(t, WorkflowAgent{Model: &wfScriptModel{}}, WorkflowStreamOptions{PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		calls++
		return o, nil
	}})
	if calls != 1 {
		t.Fatalf("prepareStep calls = %d, want 1", calls)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should pass stream instructions and initial messages to prepareStep
// (its directive is on TestTSPortCore11_WorkflowAgentPrepareStep, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentStreamInstructionsReachPrepareStepAndPrompt(t *testing.T) {
	m := &wfScriptModel{}
	var sys string
	var msgs []types.Message
	wf3AgentRun(t, WorkflowAgent{Model: m, Instructions: "constructor instructions"}, WorkflowStreamOptions{Instructions: "stream instructions",
		PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			sys, msgs = o.System, o.Messages
			return o, nil
		}})
	if sys != "stream instructions" || len(msgs) != 1 || msgs[0].Role != types.RoleUser || wf3Text(t, msgs[0]) != "test" {
		t.Fatalf("prepareStep saw system %q, messages %+v; want the stream instructions and the user message", sys, msgs)
	}
	if p := m.opts[0].Prompt; p.System != "stream instructions" || len(p.Messages) != 1 || p.Messages[0].Role != types.RoleUser {
		t.Fatalf("model prompt = %+v, want the stream instructions as system and the user message", p)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should allow prepareStep to modify messages
// (its directive is on TestTSPortCore11_WorkflowAgentPrepareStep, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentPrepareStepModifiesMessages(t *testing.T) {
	m := &wfScriptModel{}
	injected := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "injected message"}}}
	wf3AgentRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		o.Messages = append(append([]types.Message{}, o.Messages...), injected)
		return o, nil
	}})
	p := m.opts[0].Prompt.Messages
	if len(p) != 2 || wf3Text(t, p[0]) != "test" || wf3Text(t, p[1]) != "injected message" {
		t.Fatalf("model prompt = %+v, want the user message and the injected one", p)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should allow prepareStep to change model dynamically
// (its directive is on TestTSPortCore11_WorkflowAgentPrepareStep, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentPrepareStepChangesModelDynamically(t *testing.T) {
	first := wf3Model(wf3ProviderStep(wf2Call("c1", "testTool", map[string]interface{}{})))
	second := wf3Model(wf2Answer("from second"))
	tl := tsp10TestTool("testTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	})
	wf3AgentRun(t, WorkflowAgent{Model: first, Tools: []types.Tool{tl}}, WorkflowStreamOptions{PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		if o.StepNumber > 0 {
			o.Model = second
			return o, nil
		}
		return o, nil
	}})
	if len(first.callOpts()) != 1 || len(second.callOpts()) != 1 {
		t.Fatalf("model calls: first %d, second %d; want 1 and 1", len(first.callOpts()), len(second.callOpts()))
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should provide step information to prepareStep callback
// (its directive is on TestTSPortCore11_WorkflowAgentPrepareStep, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentPrepareStepGetsStepInformation(t *testing.T) {
	m := &wfScriptModel{}
	type info struct {
		model interface{}
		step  int
		steps int
		msgs  int
	}
	var calls []info
	wf3AgentRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		calls = append(calls, info{o.Model, o.StepNumber, len(o.PreviousSteps), len(o.Messages)})
		return o, nil
	}})
	if len(calls) != 1 || calls[0].model == nil || calls[0].step != 0 || calls[0].steps != 0 || calls[0].msgs != 1 {
		t.Fatalf("prepareStep calls = %+v, want one call with a model, step 0, no steps and one message", calls)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should keep onError handling at the WorkflowAgent boundary
// (its directive is on TestTSPortCore11_WorkflowAgentOnErrorAtBoundary, ts_port_core11_agent_test.go).
//
// TS asserts the callback is not handed on to the (mocked) iterator; the Go
// observable is that a model failure reaches onError exactly once.
func TestTSPortWf3AgentOnErrorHandledOnceAtAgentBoundary(t *testing.T) {
	boom := errors.New("model exploded")
	var mu sync.Mutex
	var errs []error
	a, err := NewWorkflowAgent(WorkflowAgent{Model: &wf2FailingModel{err: boom}, MaxRetries: wf2Int(0)})
	if err != nil {
		t.Fatal(err)
	}
	r, serr := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{},
		OnError: func(_ context.Context, e error) { mu.Lock(); errs = append(errs, e); mu.Unlock() }})
	if serr == nil && r != nil {
		serr = r.ConsumeStream()
	}
	if !errors.Is(serr, boom) {
		t.Fatalf("stream error = %v, want the model error", serr)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(errs) != 1 || !errors.Is(errs[0], boom) {
		t.Fatalf("onError calls = %v, want exactly one with the model error", errs)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should convert tool execution error to error-text result instead of failing stream
// (its directive is on TestTSPortCore11_WorkflowAgentCallbacks, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentToolErrorBecomesErrorTextResult(t *testing.T) {
	m := tsp10OneCallModel(`{}`)
	tl := tsp10TestTool("failingTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return nil, errors.New("Tool execution failed")
	})
	m.responses[0] = tsp9bToolStep(types.ToolCallContent{ToolCallID: "test-call-id", ToolName: "failingTool", Input: `{}`})
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}}, WorkflowStreamOptions{})
	r := tsp10ModelToolResults(t, m)
	if len(r) != 1 || r[0].ToolCallID != "test-call-id" || r[0].ToolName != "failingTool" || r[0].Output == nil ||
		r[0].Output.Type != types.ToolResultOutputErrorText || r[0].Output.Value != "Error: Tool execution failed" {
		t.Fatalf("tool results = %+v (output %+v), want error-text \"Error: Tool execution failed\"", r, tsp10Output(r))
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should call onFinish with steps and messages when streaming completes
// (its directive is on TestTSPortCore11_WorkflowAgentCallbacks, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentOnFinishGetsStepsMessagesAndContexts(t *testing.T) {
	var ev ai.OnFinishEvent
	var n int
	wf3AgentRun(t, WorkflowAgent{Model: &wfScriptModel{}, RuntimeContext: map[string]interface{}{"a": 1.0}, ToolsContext: map[string]interface{}{}},
		WorkflowStreamOptions{OnFinish: func(_ context.Context, e ai.OnFinishEvent) { ev = e; n++ }})
	if n != 1 || len(ev.Steps) != 1 || len(ev.Messages) == 0 || ev.RuntimeContext == nil || ev.ToolsContext == nil {
		t.Fatalf("onFinish calls = %d, steps = %d, messages = %d, runtimeContext %#v, toolsContext %#v; want 1, 1 step, messages and both contexts", n, len(ev.Steps), len(ev.Messages), ev.RuntimeContext, ev.ToolsContext)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should classify timeout errors as aborts
// (its directive is on TestTSPortCore11_WorkflowAgentCallbacks, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentTimeoutErrorIsAnAbort(t *testing.T) {
	timeoutErr := ai.NewToolTimeoutError(time.Second, context.DeadlineExceeded)
	var mu sync.Mutex
	var aborts [][]types.StepResult
	var errs, finishes int
	a, err := NewWorkflowAgent(WorkflowAgent{Model: &wf2FailingModel{err: timeoutErr}, MaxRetries: wf2Int(0)})
	if err != nil {
		t.Fatal(err)
	}
	r, serr := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{},
		OnAbort:  func(_ context.Context, s []types.StepResult) { mu.Lock(); aborts = append(aborts, s); mu.Unlock() },
		OnError:  func(context.Context, error) { mu.Lock(); errs++; mu.Unlock() },
		OnFinish: func(context.Context, ai.OnFinishEvent) { mu.Lock(); finishes++; mu.Unlock() }})
	if serr == nil && r != nil {
		serr = r.ConsumeStream()
	}
	if !errors.Is(serr, timeoutErr) {
		t.Fatalf("stream error = %v, want the timeout error", serr)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(aborts) != 1 || len(aborts[0]) != 0 || errs != 0 || finishes != 0 {
		t.Fatalf("onAbort = %v, onError calls = %d, onFinish calls = %d; want one abort with no steps and no error or finish", aborts, errs, finishes)
	}
}

// wf3StartStep and wf3EndStep read the deprecated StepNumber of the tool events:
// the TS cases assert stepNumber on them.
func wf3StartStep(e ai.OnToolCallStartEvent) int { return e.StepNumber } //nolint:staticcheck // TS asserts stepNumber

func wf3EndStep(e ai.OnToolCallFinishEvent) int { return e.StepNumber } //nolint:staticcheck // TS asserts stepNumber

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should pass stepNumber to onToolExecutionStart and use discriminated union in onToolExecutionEnd
// (its directive is on TestTSPortCore11_WorkflowAgentCallbacks, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentToolCallbacksCarryStepNumberAndSuccess(t *testing.T) {
	var start ai.OnToolCallStartEvent
	var end ai.OnToolCallFinishEvent
	tl := tsp10TestTool("testTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"result": "ok"}, nil
	})
	m := wf3Model(wf3ProviderStep(wf2Call("call-1", "testTool", map[string]interface{}{})), wf2Answer("done"))
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl},
		OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { start = e },
		OnToolExecutionEnd:   func(_ context.Context, e ai.OnToolCallFinishEvent) { end = e }}, WorkflowStreamOptions{})
	if wf3StartStep(start) != 0 || start.ToolCall.ID != "call-1" || start.ToolCall.ToolName != "testTool" {
		t.Fatalf("start event = step %d, call %+v; want step 0 and call-1 testTool", wf3StartStep(start), start.ToolCall)
	}
	if wf3EndStep(end) != 0 || end.ToolOutput.Error != nil || !reflect.DeepEqual(end.ToolOutput.Result, map[string]interface{}{"result": "ok"}) || end.ToolExecutionMs < 0 ||
		end.ToolCall.ID != "call-1" || end.ToolCall.ToolName != "testTool" {
		t.Fatalf("end event = step %d, error %v, result %#v, call %+v; want step 0, success with output {result: ok}", wf3EndStep(end), end.ToolOutput.Error, end.ToolOutput.Result, end.ToolCall)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should pass success: false in onToolExecutionEnd when tool errors
// (its directive is on TestTSPortCore11_WorkflowAgentCallbacks, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentToolEndCarriesFailure(t *testing.T) {
	var end ai.OnToolCallFinishEvent
	tl := tsp10TestTool("failTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return nil, errors.New("tool failed")
	})
	m := wf3Model(wf3ProviderStep(wf2Call("call-1", "failTool", map[string]interface{}{})), wf2Answer("done"))
	wf3AgentRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}, OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) { end = e }}, WorkflowStreamOptions{})
	// TS error is the string "Error: tool failed"; Go carries the error value.
	if wf3EndStep(end) != 0 || end.ToolOutput.Error == nil || end.ToolOutput.Error.Error() != "tool failed" || end.ToolExecutionMs < 0 {
		t.Fatalf("end event = step %d, error %v, duration %d; want step 0 and the error \"tool failed\"", wf3EndStep(end), end.ToolOutput.Error, end.ToolExecutionMs)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should pass steps to onStepStart callback
// (its directive is on TestTSPortCore11_WorkflowAgentCallbacks, ts_port_core11_agent_test.go).
//
// TS asserts the callback is handed to the mocked iterator; the Go observable is
// that the step-start callback fires for the step, with no earlier steps.
func TestTSPortWf3AgentOnStepStartFiresWithSteps(t *testing.T) {
	var evs []ai.OnStepStartEvent
	wf3AgentRun(t, WorkflowAgent{Model: &wfScriptModel{}, OnStepStart: func(_ context.Context, e ai.OnStepStartEvent) { evs = append(evs, e) }}, WorkflowStreamOptions{})
	if len(evs) != 1 || evs[0].StepNumber != 0 || len(evs[0].Steps) != 0 {
		t.Fatalf("onStepStart events = %+v, want one for step 0 with no earlier steps", evs)
	}
}

// wf3ContextTool records the context its execute receives.
func wf3ContextTool(got *interface{}, ctxSchema schema.Schema) types.Tool {
	tl := tsp10TestTool("weather", func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		*got = o.ToolContext
		return map[string]interface{}{"result": "ok"}, nil
	})
	tl.Description = "Get weather"
	tl.ContextSchema = ctxSchema
	return tl
}

func wf3WeatherCallModel() *wf2Model {
	return wf3Model(wf3ProviderStep(wf2Call("call-1", "weather", map[string]interface{}{})), wf2Answer("done"))
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > runtimeContext and toolsContext > should pass per-tool toolsContext entry as the tool execute context
// (its directive is on TestTSPortCore11_WorkflowAgentContexts, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentToolGetsItsToolsContextEntry(t *testing.T) {
	var got interface{}
	want := map[string]interface{}{"weatherApiKey": "secret-key", "defaultUnit": "celsius"}
	wf3AgentRun(t, WorkflowAgent{Model: wf3WeatherCallModel(), Tools: []types.Tool{wf3ContextTool(&got, nil)}}, WorkflowStreamOptions{ToolsContext: map[string]interface{}{"weather": want}})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tool context = %#v, want %#v", got, want)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > runtimeContext and toolsContext > should pass undefined context when no toolsContext entry exists
// (its directive is on TestTSPortCore11_WorkflowAgentContexts, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentToolContextIsNilWithoutEntry(t *testing.T) {
	var got interface{} = "sentinel"
	wf3AgentRun(t, WorkflowAgent{Model: wf3WeatherCallModel(), Tools: []types.Tool{wf3ContextTool(&got, nil)}}, WorkflowStreamOptions{})
	if got != nil {
		t.Fatalf("tool context = %#v, want nil", got)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > runtimeContext and toolsContext > should validate %s per-tool context against contextSchema
// (its directive is on TestTSPortCore11_WorkflowAgentContexts, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentValidatesPerToolContextAgainstSchema(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  map[string]interface{}
	}{{"invalid", map[string]interface{}{"weather": map[string]interface{}{}}}, {"missing", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			var got interface{}
			cs := schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"apiKey": map[string]interface{}{"type": "string"}}, "required": []interface{}{"apiKey"}})
			a, err := NewWorkflowAgent(WorkflowAgent{Model: wf3WeatherCallModel(), Tools: []types.Tool{wf3ContextTool(&got, cs)}})
			if err != nil {
				t.Fatal(err)
			}
			r, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}, ToolsContext: tc.ctx})
			if err == nil && r != nil {
				err = r.ConsumeStream()
				if err == nil {
					err = r.Err()
				}
			}
			if err == nil {
				t.Fatal("stream succeeded, want a context validation error")
			}
			if got != nil {
				t.Fatalf("tool executed with context %#v, want it rejected before execution", got)
			}
		})
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > runtimeContext and toolsContext > should pass runtimeContext to onFinish
// (its directive is on TestTSPortCore11_WorkflowAgentContexts, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentOnFinishGetsRuntimeAndToolsContext(t *testing.T) {
	var ev ai.OnFinishEvent
	rc := map[string]interface{}{"tenantId": "tenant_123"}
	tc := map[string]interface{}{"weather": map[string]interface{}{"unit": "fahrenheit"}}
	wf3AgentRun(t, WorkflowAgent{Model: &wfScriptModel{}, OnFinish: func(_ context.Context, e ai.OnFinishEvent) { ev = e }}, WorkflowStreamOptions{RuntimeContext: rc, ToolsContext: tc})
	if !reflect.DeepEqual(ev.RuntimeContext, rc) || !reflect.DeepEqual(ev.ToolsContext, tc) {
		t.Fatalf("onFinish runtimeContext = %#v, toolsContext = %#v; want %#v and %#v", ev.RuntimeContext, ev.ToolsContext, rc, tc)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > stream result > should return messages and steps in result
// (its directive is on TestTSPortCore11_WorkflowAgentStreamResult, ts_port_core11_agent_test.go).
func TestTSPortWf3AgentResultHasMessagesAndSteps(t *testing.T) {
	st := wf3AgentRun(t, WorkflowAgent{Model: wf3Model(wf2Answer("Hello"))}, WorkflowStreamOptions{})
	msgs := st.Messages()
	if len(msgs) != 2 || msgs[0].Role != types.RoleUser || msgs[1].Role != types.RoleAssistant || wf3Text(t, msgs[1]) != "Hello" {
		t.Fatalf("messages = %+v, want the user message and the assistant reply Hello", msgs)
	}
	if len(st.Steps()) != 1 || st.Steps()[0].Text != "Hello" || st.Steps()[0].FinishReason != types.FinishReasonStop {
		t.Fatalf("steps = %+v, want one stop step with text Hello", st.Steps())
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prompt parameter > should accept an array of messages as prompt
//
// Go's Prompt is a string; the array form is Messages, so this is the nearest input.
func TestTSPortWf3AgentAcceptsMessagesArrayAsPrompt(t *testing.T) {
	m := &wfScriptModel{}
	wf3AgentRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the weather?"}}}}})
	if len(m.opts) != 1 || len(m.opts[0].Prompt.Messages) != 1 || wf3Text(t, m.opts[0].Prompt.Messages[0]) != "What is the weather?" {
		t.Fatalf("model prompt = %+v, want the one user message", m.opts)
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > allowSystemInMessages > should reject system messages in prompt by default
//
// Go's Prompt is a string; the array form is Messages, so this is the nearest input.
func TestTSPortWf3AgentRejectsSystemMessagesInPromptByDefault(t *testing.T) {
	m := &wfScriptModel{}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
	if err != nil {
		t.Fatal(err)
	}
	withSystem := []types.Message{wf3SystemMsg("You are a helpful assistant."), {Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the weather?"}}}}
	r, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: withSystem, Writable: &tsp9bWritable{}})
	if err == nil && r != nil {
		err = r.ConsumeStream()
		if err == nil {
			err = r.Err()
		}
	}
	if !providererrors.IsInvalidPromptError(err) || len(m.opts) != 0 {
		t.Fatalf("error = %T %v, model calls = %d; want InvalidPromptError and no model call", err, err, len(m.opts))
	}
}
