package workflow

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Ports of packages/workflow/src/model-call-iterator.test.ts. TS mocks
// doStreamStep and drives modelCallIterator directly; Go has no iterator
// seam, so each port scripts the model's stream and reads the value where it
// arrives (the step result, the callbacks, the next call's prompt).

// wf2SearchSchema is the TS search tool's `{ query: string }` input schema.
var wf2SearchSchema = map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}}

// wf2ReadFileTool is TS readFile: path must be absolute ("path must be
// absolute" is the zod refine message).
func wf2ReadFileTool(onAvailable types.OnInputAvailableFunc) types.Tool {
	return types.Tool{
		Name:       "readFile",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"path": map[string]interface{}{"type": "string"}}, "required": []interface{}{"path"}},
		ValidateInput: func(in interface{}) (interface{}, error) {
			m, _ := in.(map[string]interface{})
			if p, _ := m["path"].(string); !strings.HasPrefix(p, "/") {
				return nil, errors.New("path must be absolute")
			}
			return in, nil
		},
		OnInputAvailable: onAvailable,
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		},
	}
}

func wf2ReadFileStep() []provider.StreamChunk {
	return wf2ToolStep(wf2Call("call-1", "readFile", map[string]interface{}{"path": "etc/hosts"}))
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > validates and normalizes tool input with the original schema
//
// Go: the original schema is the tool's ValidateInput (zod transform and
// coerce have no JSON Schema form). TS also asserts the yield value's
// inputSchemaInput (the raw input); a Go step result has no such field (it
// exists on approval requests only), so that assertion is not made.
func TestTSPortWf2IteratorNormalizesInputWithOriginalSchema(t *testing.T) {
	var mu sync.Mutex
	var available []map[string]interface{}
	var validated []interface{}
	tool := types.Tool{
		Name:       "search",
		Parameters: map[string]interface{}{"type": "object"},
		ValidateInput: func(in interface{}) (interface{}, error) {
			mu.Lock()
			validated = append(validated, in)
			mu.Unlock()
			m := in.(map[string]interface{})
			return map[string]interface{}{"query": strings.ToUpper(m["query"].(string)), "limit": float64(5)}, nil
		},
		OnInputAvailable: func(_ context.Context, o types.OnInputAvailableOptions) error {
			mu.Lock()
			available = append(available, o.Input)
			mu.Unlock()
			return nil
		},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		},
	}
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "search"}},
		{Type: provider.ChunkTypeToolInputEnd, ID: "call-1"},
		wf2Call("call-1", "search", map[string]interface{}{"query": "docs", "limit": "5", "extra": true}),
		wf2Finish(types.FinishReasonToolCalls),
	}}}
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tool}}, WorkflowStreamOptions{})
	want := map[string]interface{}{"query": "DOCS", "limit": float64(5)}
	step := st.Steps()[0]
	if len(step.ToolCalls) != 1 || step.ToolCalls[0].Invalid || !reflect.DeepEqual(step.ToolCalls[0].Arguments, want) {
		t.Fatalf("step tool calls = %+v, want one call with input %v", step.ToolCalls, want)
	}
	mu.Lock()
	defer mu.Unlock()
	// TS inputSchemaInput: the validator gets the raw model input.
	raw := map[string]interface{}{"query": "docs", "limit": "5", "extra": true}
	if len(validated) == 0 || !reflect.DeepEqual(validated[0], raw) {
		t.Fatalf("ValidateInput first input = %v, want the raw input %v", validated, raw)
	}
	if len(available) != 1 || !reflect.DeepEqual(available[0], want) {
		t.Fatalf("onInputAvailable inputs = %v, want [%v]", available, want)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > marks tool input rejected by the original schema as invalid
func TestTSPortWf2IteratorMarksRejectedInputInvalid(t *testing.T) {
	m := &wf2Model{steps: [][]provider.StreamChunk{wf2ReadFileStep()}}
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf2ReadFileTool(nil)}}, WorkflowStreamOptions{})
	calls := st.Steps()[0].ToolCalls
	if len(calls) != 1 || !calls[0].Invalid || calls[0].ToolName != "readFile" {
		t.Fatalf("step tool calls = %+v, want one invalid readFile call", calls)
	}
	var bad *ai.InvalidToolInputError
	if !errors.As(calls[0].Error, &bad) {
		t.Fatalf("call error = %v (%T), want *ai.InvalidToolInputError (AI_InvalidToolInputError)", calls[0].Error, calls[0].Error)
	}
}

// wf2RepairRecorder counts repairToolCall calls and keeps their options.
type wf2RepairRecorder struct {
	mu      sync.Mutex
	options []ai.ToolCallRepairOptions
	fix     func(ai.ToolCallRepairOptions) *types.ToolCall
}

func (r *wf2RepairRecorder) repair(_ context.Context, o ai.ToolCallRepairOptions) (*types.ToolCall, error) {
	r.mu.Lock()
	r.options = append(r.options, o)
	r.mu.Unlock()
	return r.fix(o), nil
}

func wf2FixPath(o ai.ToolCallRepairOptions) *types.ToolCall {
	c := o.ToolCall
	c.RawArguments = `{"path":"/etc/hosts"}`
	c.Arguments = nil
	return &c
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > repairs tool input rejected by the original schema
func TestTSPortWf2IteratorRepairsRejectedInput(t *testing.T) {
	rec := &wf2RepairRecorder{fix: wf2FixPath}
	m := &wf2Model{steps: [][]provider.StreamChunk{wf2ReadFileStep()}}
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf2ReadFileTool(nil)}, RepairToolCall: rec.repair}, WorkflowStreamOptions{})
	if len(rec.options) != 1 {
		t.Fatalf("repairToolCall calls = %d, want 1", len(rec.options))
	}
	var bad *ai.InvalidToolInputError
	if !errors.As(rec.options[0].Error, &bad) {
		t.Fatalf("repair error = %v (%T), want *ai.InvalidToolInputError", rec.options[0].Error, rec.options[0].Error)
	}
	calls := st.Steps()[0].ToolCalls
	if len(calls) != 1 || calls[0].Invalid || !reflect.DeepEqual(calls[0].Arguments, map[string]interface{}{"path": "/etc/hosts"}) {
		t.Fatalf("step tool calls = %+v, want one valid call with path /etc/hosts", calls)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > calls repairToolCall with step-safe tools for original-schema failures
//
// Go has no function identity: "tools are rebuilt inside the step, not passed
// through from the workflow" (options.tools.readFile not toBe readFile) is
// not asserted. The input schema accessor and the error's tool input are.
func TestTSPortWf2IteratorRepairGetsStepSafeTools(t *testing.T) {
	rec := &wf2RepairRecorder{fix: wf2FixPath}
	m := &wf2Model{steps: [][]provider.StreamChunk{wf2ReadFileStep()}}
	wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf2ReadFileTool(nil)}, RepairToolCall: rec.repair}, WorkflowStreamOptions{})
	if len(rec.options) != 1 {
		t.Fatalf("repairToolCall calls = %d, want 1", len(rec.options))
	}
	o := rec.options[0]
	found := false
	for _, tool := range o.Tools {
		found = found || tool.Name == "readFile"
	}
	if !found {
		t.Fatalf("repair tools = %+v, want readFile among them", o.Tools)
	}
	sch, err := o.InputSchema("readFile")
	if err != nil || sch["type"] != "object" {
		t.Fatalf("InputSchema(readFile) = %v, %v; want an object schema", sch, err)
	}
	var bad *ai.InvalidToolInputError
	if !errors.As(o.Error, &bad) || bad.ToolInput != `{"path":"etc/hosts"}` {
		t.Fatalf("error = %#v, want toolInput {\"path\":\"etc/hosts\"}", o.Error)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > does not repair a tool call a second time after the model step repaired it
//
// TS repairs inside the model step and the iterator must not repeat it. Go
// repairs once, where the call is parsed, so the whole run calls the repair
// function exactly once and the unchanged call stays invalid.
func TestTSPortWf2IteratorDoesNotRepairTwice(t *testing.T) {
	rec := &wf2RepairRecorder{fix: func(o ai.ToolCallRepairOptions) *types.ToolCall { c := o.ToolCall; return &c }}
	m := &wf2Model{steps: [][]provider.StreamChunk{wf2ReadFileStep()}}
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf2ReadFileTool(nil)}, RepairToolCall: rec.repair}, WorkflowStreamOptions{})
	if len(rec.options) != 1 {
		t.Fatalf("repairToolCall calls = %d, want exactly 1 for the whole run", len(rec.options))
	}
	if calls := st.Steps()[0].ToolCalls; len(calls) != 1 || !calls[0].Invalid {
		t.Fatalf("step tool calls = %+v, want one invalid call", calls)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > does not make rejected tool input available to lifecycle callbacks
func TestTSPortWf2IteratorRejectedInputSkipsOnInputAvailable(t *testing.T) {
	var mu sync.Mutex
	n := 0
	tool := wf2ReadFileTool(func(context.Context, types.OnInputAvailableOptions) error {
		mu.Lock()
		n++
		mu.Unlock()
		return nil
	})
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "readFile"}},
		{Type: provider.ChunkTypeToolInputEnd, ID: "call-1"},
		wf2Call("call-1", "readFile", map[string]interface{}{"path": "etc/hosts"}),
		wf2Finish(types.FinishReasonToolCalls),
	}}}
	wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tool}}, WorkflowStreamOptions{})
	mu.Lock()
	defer mu.Unlock()
	if n != 0 {
		t.Fatalf("onInputAvailable ran %d times for rejected input, want 0", n)
	}
}

func wf2ContextTool(onStart types.OnInputStartFunc, ctxSchema map[string]interface{}) types.Tool {
	return types.Tool{
		Name:          "search",
		Parameters:    wf2SearchSchema,
		ContextSchema: schema.NewSimpleJSONSchema(ctxSchema),
		OnInputStart:  onStart,
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		},
	}
}

func wf2SearchStep() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "search"}},
		{Type: provider.ChunkTypeToolInputEnd, ID: "call-1"},
		wf2Call("call-1", "search", map[string]interface{}{"query": "docs"}),
		wf2Finish(types.FinishReasonToolCalls),
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > validates and normalizes tool context before input callbacks
func TestTSPortWf2IteratorNormalizesToolContextBeforeCallbacks(t *testing.T) {
	var mu sync.Mutex
	var got []interface{}
	tool := wf2ContextTool(func(_ context.Context, o types.OnInputStartOptions) error {
		mu.Lock()
		got = append(got, o.Context)
		mu.Unlock()
		return nil
	}, map[string]interface{}{"type": "object", "properties": map[string]interface{}{"requestId": map[string]interface{}{"type": "string", "default": "generated-request"}}})
	m := &wf2Model{steps: [][]provider.StreamChunk{wf2SearchStep()}}
	wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{tool}, ToolsContext: map[string]interface{}{"search": map[string]interface{}{}}}, WorkflowStreamOptions{})
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || !reflect.DeepEqual(got[0], map[string]interface{}{"requestId": "generated-request"}) {
		t.Fatalf("onInputStart contexts = %v, want [{requestId: generated-request}]", got)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > rejects invalid tool context before input callbacks run
func TestTSPortWf2IteratorRejectsInvalidToolContextBeforeCallbacks(t *testing.T) {
	var mu sync.Mutex
	n := 0
	tool := wf2ContextTool(func(context.Context, types.OnInputStartOptions) error {
		mu.Lock()
		n++
		mu.Unlock()
		return nil
	}, map[string]interface{}{"type": "object", "properties": map[string]interface{}{"requestId": map[string]interface{}{"type": "string"}}, "required": []interface{}{"requestId"}})
	m := &wf2Model{steps: [][]provider.StreamChunk{wf2SearchStep()}}
	_, err := wf2Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{tool}, ToolsContext: map[string]interface{}{"search": map[string]interface{}{"requestId": float64(123)}}}, WorkflowStreamOptions{})
	if err == nil {
		t.Fatal("run succeeded, want an invalid tool context error")
	}
	mu.Lock()
	defer mu.Unlock()
	if n != 0 {
		t.Fatalf("onInputStart ran %d times with an invalid context, want 0", n)
	}
}

// wf2ToolNames are the tools a continuation test needs: each returns {result: success}.
func wf2Tools(names ...string) []types.Tool {
	var out []types.Tool
	for _, n := range names {
		out = append(out, wf2OKTool(n))
	}
	return out
}

// wf2SecondPrompt runs the agent over the scripted steps and returns the
// prompt of the model's second call (TS: the prompt doStreamStep gets after
// iterator.next(toolResults)).
func wf2SecondPrompt(t *testing.T, steps [][]provider.StreamChunk, tools []types.Tool) []types.Message {
	t.Helper()
	m := &wf2Model{steps: steps}
	wf2MustRun(t, WorkflowAgent{Model: m, Tools: tools}, WorkflowStreamOptions{})
	return wf2NthPrompt(t, m, 2)
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > conversation prompt > passes initial instructions and messages to prepareStep
func TestTSPortWf2IteratorPrepareStepGetsInitialInputs(t *testing.T) {
	var mu sync.Mutex
	var seen []LanguageModelCallOptions
	m := &wf2Model{}
	msgs := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "initial message"}}}}
	wf2MustRun(t, WorkflowAgent{Model: m, Instructions: "initial instructions",
		PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			mu.Lock()
			seen = append(seen, o)
			mu.Unlock()
			return o, nil
		}}, WorkflowStreamOptions{Messages: msgs})
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0].InitialInstructions != "initial instructions" || !reflect.DeepEqual(seen[0].InitialMessages, msgs) {
		t.Fatalf("PrepareStep inputs = %+v, want initial instructions and initial messages %+v", seen, msgs)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > conversation prompt > preserves assistant text alongside tool calls for the next step
//
// The tool result TS hands iterator.next is a text output; Go produces the
// result from the tool's execute (a JSON output), so the tool message is
// checked by call id, name and the result the tool returned.
func TestTSPortWf2IteratorKeepsAssistantTextWithToolCalls(t *testing.T) {
	prompt := wf2SecondPrompt(t, [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeTextStart, ID: "t1"},
		{Type: provider.ChunkTypeText, ID: "t1", Text: "I found the answer before calling the tool."},
		{Type: provider.ChunkTypeTextEnd, ID: "t1"},
		wf2Call("call-1", "testTool", map[string]interface{}{"query": "test"}),
		wf2Finish(types.FinishReasonToolCalls),
	}}, wf2Tools("testTool"))
	if len(prompt) != 3 || prompt[0].Role != types.RoleUser || prompt[1].Role != types.RoleAssistant || prompt[2].Role != types.RoleTool {
		t.Fatalf("prompt roles = %s, want user, assistant, tool", r76integRoles(prompt))
	}
	r75carryAssertContent(t, "user", prompt[0], `[{"type":"text","text":"test"}]`)
	r75carryAssertContent(t, "assistant", prompt[1], `[
		{"type":"text","text":"I found the answer before calling the tool."},
		{"type":"tool-call","toolCallId":"call-1","toolName":"testTool","input":{"query":"test"}}
	]`)
	r75carryAssertContent(t, "tool", prompt[2], `[{"type":"tool-result","toolCallId":"call-1","toolName":"testTool","output":{"type":"json","value":{"result":"success"}}}]`)
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > conversation prompt > interleaves provider-executed results while keeping client results in a tool message
//
// TS passes the provider result to iterator.next without a content position,
// so it lands right after its call. A Go stream gives a streamed provider
// result its emission position; here the stream emits it right after its call,
// the order TS asserts. The case's client-result-from-next input has no Go
// form: the client result comes from the tool's execute.
func TestTSPortWf2IteratorInterleavesProviderResult(t *testing.T) {
	tools := []types.Tool{
		{Name: "providerTool", Parameters: map[string]interface{}{"type": "object"}, ProviderExecuted: true},
		wf2OKTool("clientTool"),
	}
	pc := wf2Call("provider-call", "providerTool", map[string]interface{}{"query": "docs"})
	pc.ToolCall.ProviderExecuted = true
	prompt := wf2SecondPrompt(t, [][]provider.StreamChunk{wf2ToolStep(
		pc,
		provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "provider-call", ToolName: "providerTool", Result: []interface{}{map[string]interface{}{"toolName": "clientTool"}}, ProviderExecuted: true}},
		wf2Call("client-call", "clientTool", map[string]interface{}{"id": float64(1)}),
	)}, tools)
	if len(prompt) != 3 {
		t.Fatalf("prompt roles = %s, want user, assistant, tool", r76integRoles(prompt))
	}
	r75carryAssertContent(t, "assistant", prompt[1], `[
		{"type":"tool-call","toolCallId":"provider-call","toolName":"providerTool","input":{"query":"docs"},"providerExecuted":true},
		{"type":"tool-result","toolCallId":"provider-call","toolName":"providerTool","output":{"type":"json","value":[{"toolName":"clientTool"}]}},
		{"type":"tool-call","toolCallId":"client-call","toolName":"clientTool","input":{"id":1}}
	]`)
	r75carryAssertContent(t, "tool", prompt[2], `[{"type":"tool-result","toolCallId":"client-call","toolName":"clientTool","output":{"type":"json","value":{"result":"success"}}}]`)
}

func wf2FileChunk(text string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{MediaType: "text/plain", Data: []byte(text)}}
}

func wf2Source() *types.SourceContent {
	return &types.SourceContent{SourceType: "url", ID: "source-1", URL: "https://example.com/source", Title: "Example source"}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > conversation prompt > preserves generated files in the assistant message history
//
// TS reads the iterator's prompt-form message ({type: 'data', data}); a
// finished Go run reports its response messages, where the file part is
// {data, mediaType} (the prompt form is asserted in the file-order cases).
func TestTSPortWf2IteratorKeepsGeneratedFiles(t *testing.T) {
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeTextStart, ID: "t1"},
		{Type: provider.ChunkTypeText, ID: "t1", Text: "Download the generated file."},
		{Type: provider.ChunkTypeTextEnd, ID: "t1"},
		wf2FileChunk("file-content"),
		wf2Finish(types.FinishReasonStop),
	}}}
	st := wf2MustRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{})
	step := st.Steps()[0]
	if len(step.Files) != 1 || base64.StdEncoding.EncodeToString(step.Files[0].Data) != "ZmlsZS1jb250ZW50" {
		t.Fatalf("step files = %+v, want one file with base64 ZmlsZS1jb250ZW50", step.Files)
	}
	msgs := st.Messages()
	last := msgs[len(msgs)-1]
	if last.Role != types.RoleAssistant {
		t.Fatalf("last message = %+v, want assistant", last)
	}
	r75carryAssertContent(t, "assistant", last, `[
		{"type":"text","text":"Download the generated file."},
		{"type":"file","data":"ZmlsZS1jb250ZW50","mediaType":"text/plain"}
	]`)
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > conversation prompt > preserves sources in step results without adding them to message history
func TestTSPortWf2IteratorKeepsSourcesOutOfHistory(t *testing.T) {
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeTextStart, ID: "t1"},
		{Type: provider.ChunkTypeText, ID: "t1", Text: "Answer with a source."},
		{Type: provider.ChunkTypeTextEnd, ID: "t1"},
		{Type: provider.ChunkTypeSource, SourceContent: wf2Source()},
		wf2Finish(types.FinishReasonStop),
	}}}
	st := wf2MustRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{})
	step := st.Steps()[0]
	if len(step.Sources) != 1 || !reflect.DeepEqual(step.Sources[0], *wf2Source()) {
		t.Fatalf("step sources = %+v, want [%+v]", step.Sources, *wf2Source())
	}
	inContent := false
	for _, c := range step.Content {
		if s, ok := c.(types.SourceContent); ok && reflect.DeepEqual(s, *wf2Source()) {
			inContent = true
		}
	}
	if !inContent {
		t.Fatalf("step content %+v has no source", step.Content)
	}
	msgs := st.Messages()
	r75carryAssertContent(t, "assistant", msgs[len(msgs)-1], `[{"type":"text","text":"Answer with a source."}]`)
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > conversation prompt > preserves file and text order in a subsequent tool-call turn
func TestTSPortWf2IteratorFileBeforeTextOrder(t *testing.T) {
	prompt := wf2SecondPrompt(t, [][]provider.StreamChunk{{
		wf2FileChunk("file-before-text"),
		{Type: provider.ChunkTypeTextStart, ID: "t1"},
		{Type: provider.ChunkTypeText, ID: "t1", Text: "Use this file."},
		{Type: provider.ChunkTypeTextEnd, ID: "t1"},
		wf2Call("call-1", "testTool", map[string]interface{}{"query": "test"}),
		wf2Finish(types.FinishReasonToolCalls),
	}}, wf2Tools("testTool"))
	r75carryAssertContent(t, "assistant", wf2Assistant(t, prompt), `[
		{"type":"file","fileData":{"type":"data","data":"ZmlsZS1iZWZvcmUtdGV4dA=="},"data":"ZmlsZS1iZWZvcmUtdGV4dA==","mimeType":"text/plain","mediaType":"text/plain"},
		{"type":"text","text":"Use this file."},
		{"type":"tool-call","toolCallId":"call-1","toolName":"testTool","input":{"query":"test"}}
	]`)
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > conversation prompt > omits empty text from file-bearing tool-call message history
//
// TS also asserts the yielded step content keeps the empty text part
// (file, {text: ”}, tool-call) next to the history that omits it.
func TestTSPortWf2IteratorOmitsEmptyTextFromHistory(t *testing.T) {
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		wf2FileChunk("file-content"),
		{Type: provider.ChunkTypeTextStart, ID: "t1"},
		{Type: provider.ChunkTypeText, ID: "t1", Text: ""},
		{Type: provider.ChunkTypeTextEnd, ID: "t1"},
		wf2Call("call-1", "testTool", map[string]interface{}{"query": "test"}),
		wf2Finish(types.FinishReasonToolCalls),
	}}}
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: wf2Tools("testTool")}, WorkflowStreamOptions{})
	r75carryAssertContent(t, "next prompt", wf2Assistant(t, wf2NthPrompt(t, m, 2)), `[
		{"type":"file","fileData":{"type":"data","data":"ZmlsZS1jb250ZW50"},"data":"ZmlsZS1jb250ZW50","mimeType":"text/plain","mediaType":"text/plain"},
		{"type":"tool-call","toolCallId":"call-1","toolName":"testTool","input":{"query":"test"}}
	]`)
	r75carryAssertContent(t, "step response", st.Steps()[0].Response.Messages[0], `[
		{"type":"file","data":"ZmlsZS1jb250ZW50","mediaType":"text/plain"},
		{"type":"tool-call","toolCallId":"call-1","toolName":"testTool","input":{"query":"test"}}
	]`)
	var kinds []string
	for _, c := range st.Steps()[0].Content {
		kinds = append(kinds, c.ContentType())
	}
	if len(kinds) < 3 || !reflect.DeepEqual(kinds[:3], []string{"file", "text", "tool-call"}) {
		t.Fatalf("step content kinds = %v, want [file text tool-call ...] (the empty text stays in the step; the tool result follows)", kinds)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > providerMetadata to providerOptions mapping > preserves text provider metadata in assistant continuation messages
func TestTSPortWf2IteratorTextProviderMetadataBecomesProviderOptions(t *testing.T) {
	meta := json.RawMessage(`{"openai":{"itemId":"message-1","phase":"final_answer"}}`)
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeTextStart, ID: "t1", ProviderMetadata: meta},
		{Type: provider.ChunkTypeText, ID: "t1", Text: "An answer."},
		{Type: provider.ChunkTypeTextEnd, ID: "t1", ProviderMetadata: meta},
		wf2Finish(types.FinishReasonStop),
	}}}
	st := wf2MustRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{})
	content := st.Steps()[0].Content
	if len(content) != 1 {
		t.Fatalf("step content = %+v, want one text part", content)
	}
	if tc, ok := content[0].(types.TextContent); !ok || tc.Text != "An answer." || !jsonEqualString(t, tc.ProviderMetadata, string(meta)) {
		t.Fatalf("step content[0] = %#v, want text %q with providerMetadata %s", content[0], "An answer.", meta)
	}
	msgs := st.Messages()
	if len(msgs) != 2 || msgs[0].Role != types.RoleUser {
		t.Fatalf("final messages = %s, want the prompt then the assistant message", r76integRoles(msgs))
	}
	r75carryAssertContent(t, "assistant", msgs[1], `[{"type":"text","text":"An answer.","providerOptions":{"openai":{"itemId":"message-1","phase":"final_answer"}}}]`)
}

func jsonEqualString(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var g, w interface{}
	return json.Unmarshal(got, &g) == nil && json.Unmarshal([]byte(want), &w) == nil && reflect.DeepEqual(g, w)
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > providerMetadata to providerOptions mapping > replays reasoning and provider metadata with tool calls in emission order
func TestTSPortWf2IteratorReplaysReasoningAndMetadataInOrder(t *testing.T) {
	meta := json.RawMessage(`{"anthropic":{"signature":"reasoning-signature"},"openai":{"reasoningEncryptedContent":"encrypted-reasoning"}}`)
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeReasoningStart, ID: "r1"},
		{Type: provider.ChunkTypeReasoning, ID: "r1", Reasoning: "Inspect the configuration first."},
		{Type: provider.ChunkTypeReasoningEnd, ID: "r1", ProviderMetadata: meta},
		{Type: provider.ChunkTypeTextStart, ID: "t1"},
		{Type: provider.ChunkTypeText, ID: "t1", Text: "I will inspect the configuration."},
		{Type: provider.ChunkTypeTextEnd, ID: "t1"},
		wf2CallMeta("call-1", "testTool", map[string]interface{}{"query": "test"}, map[string]interface{}{"openai": map[string]interface{}{"itemId": "function-call-item", "reasoningEncryptedContent": "encrypted-reasoning"}}),
		wf2Finish(types.FinishReasonToolCalls),
	}}}
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: wf2Tools("testTool")}, WorkflowStreamOptions{})
	reasoning := st.Steps()[0].Reasoning
	if len(reasoning) != 1 || reasoning[0].Text != "Inspect the configuration first." || !jsonEqualString(t, reasoning[0].ProviderMetadata, string(meta)) {
		t.Fatalf("step reasoning = %+v, want the text with providerMetadata %s", reasoning, meta)
	}
	r75carryAssertContent(t, "assistant", wf2Assistant(t, wf2NthPrompt(t, m, 2)), `[
		{"type":"reasoning","text":"Inspect the configuration first.","providerOptions":{"anthropic":{"signature":"reasoning-signature"},"openai":{"reasoningEncryptedContent":"encrypted-reasoning"}}},
		{"type":"text","text":"I will inspect the configuration."},
		{"type":"tool-call","toolCallId":"call-1","toolName":"testTool","input":{"query":"test"},"providerOptions":{"openai":{"itemId":"function-call-item","reasoningEncryptedContent":"encrypted-reasoning"}}}
	]`)
}

// toolCallProviderOptions runs one step of tool calls and returns each tool
// call part's providerOptions in the next prompt, by call id (a part with no
// providerOptions maps to nil).
func wf2ToolCallOptions(t *testing.T, calls []provider.StreamChunk, tools []types.Tool) map[string]map[string]interface{} {
	t.Helper()
	prompt := wf2SecondPrompt(t, [][]provider.StreamChunk{wf2ToolStep(calls...)}, tools)
	got := map[string]map[string]interface{}{}
	for _, p := range wf2Assistant(t, prompt).Content {
		if c, ok := p.(types.ToolCallContent); ok {
			got[c.ToolCallID] = c.ProviderOptions
		}
	}
	return got
}

func wf2Meta(provider, key, value string) map[string]interface{} {
	return map[string]interface{}{provider: map[string]interface{}{key: value}}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > providerMetadata to providerOptions mapping > should preserve providerMetadata as providerOptions in tool-call messages
func TestTSPortWf2IteratorToolCallMetadataBecomesProviderOptions(t *testing.T) {
	meta := wf2Meta("google", "thoughtSignature", "sig_abc123_test_signature")
	got := wf2ToolCallOptions(t, []provider.StreamChunk{wf2CallMeta("call-1", "testTool", map[string]interface{}{"query": "test"}, meta)}, wf2Tools("testTool"))
	if len(got) != 1 || !reflect.DeepEqual(got["call-1"], meta) {
		t.Fatalf("tool-call providerOptions = %v, want call-1: %v", got, meta)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > providerMetadata to providerOptions mapping > should not add providerOptions when providerMetadata is undefined
func TestTSPortWf2IteratorToolCallWithoutMetadataHasNoProviderOptions(t *testing.T) {
	got := wf2ToolCallOptions(t, []provider.StreamChunk{wf2Call("call-1", "testTool", map[string]interface{}{"query": "test"})}, wf2Tools("testTool"))
	if opts, ok := got["call-1"]; !ok || opts != nil {
		t.Fatalf("tool-call providerOptions = %v (present %v), want the call without providerOptions", opts, ok)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > providerMetadata to providerOptions mapping > should preserve providerMetadata for multiple parallel tool calls
func TestTSPortWf2IteratorParallelToolCallsKeepOwnMetadata(t *testing.T) {
	w, n := wf2Meta("google", "thoughtSignature", "sig_weather_123"), wf2Meta("google", "thoughtSignature", "sig_news_456")
	got := wf2ToolCallOptions(t, []provider.StreamChunk{
		wf2CallMeta("call-1", "weatherTool", map[string]interface{}{"city": "NYC"}, w),
		wf2CallMeta("call-2", "newsTool", map[string]interface{}{"topic": "tech"}, n),
	}, wf2Tools("weatherTool", "newsTool"))
	if len(got) != 2 || !reflect.DeepEqual(got["call-1"], w) || !reflect.DeepEqual(got["call-2"], n) {
		t.Fatalf("tool-call providerOptions = %v, want call-1: %v, call-2: %v", got, w, n)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > providerMetadata to providerOptions mapping > should handle mixed tool calls with and without providerMetadata
func TestTSPortWf2IteratorMixedToolCallsWithAndWithoutMetadata(t *testing.T) {
	meta := wf2Meta("vertex", "thoughtSignature", "sig_vertex_789")
	got := wf2ToolCallOptions(t, []provider.StreamChunk{
		wf2CallMeta("call-1", "toolWithMeta", map[string]interface{}{}, meta),
		wf2Call("call-2", "toolWithoutMeta", map[string]interface{}{}),
	}, wf2Tools("toolWithMeta", "toolWithoutMeta"))
	if len(got) != 2 || !reflect.DeepEqual(got["call-1"], meta) || got["call-2"] != nil {
		t.Fatalf("tool-call providerOptions = %v, want call-1: %v and none for call-2", got, meta)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > providerMetadata to providerOptions mapping > preserves OpenAI itemId in tool-call provider metadata
func TestTSPortWf2IteratorKeepsOpenAIItemID(t *testing.T) {
	meta := wf2Meta("openai", "itemId", "fc_0402bf2d292dd7ed00697a35fb10e0819ab0098545c4d0d7f5")
	got := wf2ToolCallOptions(t, []provider.StreamChunk{wf2CallMeta("call-1", "testTool", map[string]interface{}{"query": "test"}, meta)}, wf2Tools("testTool"))
	if len(got) != 1 || !reflect.DeepEqual(got["call-1"], meta) {
		t.Fatalf("tool-call providerOptions = %v, want call-1: %v", got, meta)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > providerMetadata to providerOptions mapping > preserves all OpenAI tool-call provider metadata fields
func TestTSPortWf2IteratorKeepsAllOpenAIMetadataFields(t *testing.T) {
	meta := map[string]interface{}{"openai": map[string]interface{}{"itemId": "fc_0402bf2d292dd7ed00697a35fb10e0819ab0098545c4d0d7f5", "someOtherField": "should-be-preserved"}}
	got := wf2ToolCallOptions(t, []provider.StreamChunk{wf2CallMeta("call-1", "testTool", map[string]interface{}{"query": "test"}, meta)}, wf2Tools("testTool"))
	if len(got) != 1 || !reflect.DeepEqual(got["call-1"], meta) {
		t.Fatalf("tool-call providerOptions = %v, want call-1: %v", got, meta)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > providerMetadata to providerOptions mapping > preserves mixed provider metadata on tool calls
func TestTSPortWf2IteratorKeepsMixedProviderMetadata(t *testing.T) {
	meta := map[string]interface{}{
		"google": map[string]interface{}{"thoughtSignature": "sig_gemini_preserved"},
		"openai": map[string]interface{}{"itemId": "fc_should_be_preserved"},
	}
	got := wf2ToolCallOptions(t, []provider.StreamChunk{wf2CallMeta("call-1", "testTool", map[string]interface{}{"query": "test"}, meta)}, wf2Tools("testTool"))
	if len(got) != 1 || !reflect.DeepEqual(got["call-1"], meta) {
		t.Fatalf("tool-call providerOptions = %v, want call-1: %v", got, meta)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > runtimeContext and toolsContext > applies current contexts to the reconstructed step and yield value
//
// TS also asserts doStreamStep is not given runtimeContext (contexts are not
// serialized across the step boundary); Go has no step boundary, so only the
// step's contexts are asserted.
func TestTSPortWf2IteratorStepCarriesCurrentContexts(t *testing.T) {
	runtimeContext := map[string]interface{}{"tenantId": "tenant_123"}
	toolsContext := map[string]interface{}{"weather": map[string]interface{}{"unit": "celsius"}}
	m := &wf2Model{}
	st := wf2MustRun(t, WorkflowAgent{Model: m, RuntimeContext: runtimeContext, ToolsContext: toolsContext}, WorkflowStreamOptions{})
	steps := st.Steps()
	if len(steps) != 1 || steps[0].StepNumber != 0 || !reflect.DeepEqual(steps[0].RuntimeContext, runtimeContext) || !reflect.DeepEqual(steps[0].ToolsContext, toolsContext) {
		t.Fatalf("steps = %+v, want step 0 with runtime context %v and tools context %v", steps, runtimeContext, toolsContext)
	}
}

// wf2TelemetryRec records the runtime context of every step start, the order
// of the step and model-call events, and the model-call end metadata.
type wf2TelemetryRec struct {
	telemetry.NoopTelemetryIntegration
	mu       sync.Mutex
	events   []string
	contexts []map[string]interface{}
	endMeta  []map[string]interface{}
}

func (r *wf2TelemetryRec) log(name string) {
	r.mu.Lock()
	r.events = append(r.events, name)
	r.mu.Unlock()
}

func (r *wf2TelemetryRec) OnStepStart(ctx context.Context, e telemetry.TelemetryStepStartEvent) context.Context {
	r.mu.Lock()
	r.events = append(r.events, "onStepStart")
	r.contexts = append(r.contexts, e.RuntimeContext)
	r.mu.Unlock()
	return ctx
}

func (r *wf2TelemetryRec) OnLanguageModelCallStart(ctx context.Context, _ telemetry.LanguageModelCallStartEvent) context.Context {
	r.log("onLanguageModelCallStart")
	return ctx
}

func (r *wf2TelemetryRec) OnLanguageModelCallEnd(_ context.Context, e telemetry.LanguageModelCallEndEvent) {
	r.mu.Lock()
	r.events = append(r.events, "onLanguageModelCallEnd")
	r.endMeta = append(r.endMeta, e.ProviderMetadata)
	r.mu.Unlock()
}

func wf2Telemetry(rec *wf2TelemetryRec, include map[string]bool) *telemetry.Options {
	return &telemetry.Options{IsEnabled: telemetry.Bool(true), IncludeRuntimeContext: include, Integrations: []telemetry.TelemetryIntegration{rec}}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > telemetry > filters runtime context before passing it to the model step (include=%s)
func TestTSPortWf2IteratorFiltersRuntimeContextForTelemetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		include map[string]bool
		want    map[string]interface{}
	}{
		{"undefined", nil, map[string]interface{}{}},
		{"false", map[string]bool{"requestId": false, "secret": false}, map[string]interface{}{}},
		{"true", map[string]bool{"requestId": true, "secret": false}, map[string]interface{}{"requestId": "request-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &wf2TelemetryRec{}
			runtimeContext := map[string]interface{}{"requestId": "request-1", "secret": "private"}
			wf2MustRun(t, WorkflowAgent{Model: &wf2Model{}, RuntimeContext: runtimeContext, Telemetry: wf2Telemetry(rec, tc.include)}, WorkflowStreamOptions{})
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if len(rec.contexts) != 1 || len(rec.contexts[0]) != len(tc.want) || (len(tc.want) > 0 && !reflect.DeepEqual(rec.contexts[0], tc.want)) {
				t.Fatalf("step runtime contexts = %v, want [%v]", rec.contexts, tc.want)
			}
			if !reflect.DeepEqual(runtimeContext, map[string]interface{}{"requestId": "request-1", "secret": "private"}) {
				t.Fatalf("the caller's runtime context changed: %v", runtimeContext)
			}
		})
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > telemetry > uses runtime context updated by prepareStep for model-step telemetry
func TestTSPortWf2IteratorTelemetryUsesPrepareStepRuntimeContext(t *testing.T) {
	rec := &wf2TelemetryRec{}
	wf2MustRun(t, WorkflowAgent{Model: &wf2Model{}, RuntimeContext: map[string]interface{}{"requestId": "initial"},
		PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			o.RuntimeContext = map[string]interface{}{"requestId": "updated", "secret": "private"}
			return o, nil
		},
		Telemetry: wf2Telemetry(rec, map[string]bool{"requestId": true})}, WorkflowStreamOptions{})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.contexts) != 1 || !reflect.DeepEqual(rec.contexts[0], map[string]interface{}{"requestId": "updated"}) {
		t.Fatalf("step runtime contexts = %v, want [{requestId: updated}]", rec.contexts)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > telemetry > should expose provider metadata on model-call end
func TestTSPortWf2IteratorModelCallEndExposesProviderMetadata(t *testing.T) {
	rec := &wf2TelemetryRec{}
	meta := json.RawMessage(`{"gateway":{"generationId":"generation-id"}}`)
	m := &wf2Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeTextStart, ID: "t"},
		{Type: provider.ChunkTypeText, ID: "t", Text: "done"},
		{Type: provider.ChunkTypeTextEnd, ID: "t"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, ProviderMetadata: meta},
	}}}
	wf2MustRun(t, WorkflowAgent{Model: m, Telemetry: wf2Telemetry(rec, nil)}, WorkflowStreamOptions{})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	want := map[string]interface{}{"gateway": map[string]interface{}{"generationId": "generation-id"}}
	if len(rec.endMeta) != 1 || !reflect.DeepEqual(rec.endMeta[0], want) {
		t.Fatalf("model-call end provider metadata = %v, want [%v]", rec.endMeta, want)
	}
}

// wf2FailingModel fails every DoStream with err.
type wf2FailingModel struct {
	wfMockModel
	err error
}

func (m *wf2FailingModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	return nil, m.err
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > telemetry > records the model-call start when the model step fails
//
// TS fixes the clock at 5000 ms and asserts both events carry it; Go events
// have no timestamp field, so the order and the absence of a model-call end
// are asserted.
func TestTSPortWf2IteratorRecordsModelCallStartWhenStepFails(t *testing.T) {
	rec := &wf2TelemetryRec{}
	_, err := wf2Run(t, WorkflowAgent{Model: &wf2FailingModel{err: errors.New("rejected")}, Telemetry: wf2Telemetry(rec, nil)}, WorkflowStreamOptions{})
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("run error = %v, want one that carries %q", err, "rejected")
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if !reflect.DeepEqual(rec.events, []string{"onStepStart", "onLanguageModelCallStart"}) {
		t.Fatalf("telemetry events = %v, want [onStepStart onLanguageModelCallStart]", rec.events)
	}
}

// wf2CtxModel records the context of every DoStream call and answers with the
// scripted steps; block makes a call wait for its context to end.
type wf2CtxModel struct {
	wf2Model
	ctxs    []context.Context
	block   chan struct{}
	reached chan struct{}
}

func (m *wf2CtxModel) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	m.ctxs = append(m.ctxs, ctx)
	m.mu.Unlock()
	if m.block != nil {
		close(m.reached)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return m.wf2Model.DoStream(ctx, o)
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > generation settings > passes the absolute timeout deadline across the step boundary
//
// Go has no step boundary to serialize a deadline across; the deadline is the
// model call's context deadline. It is the absolute time the run started plus
// the total timeout, the same for every step (virtual time, so exact).
func TestTSPortWf2IteratorPassesAbsoluteTimeoutDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		total := 5 * time.Second
		m := &wf2CtxModel{wf2Model: wf2Model{steps: [][]provider.StreamChunk{wf2ToolStep(wf2Call("call-1", "testTool", map[string]interface{}{}))}}}
		start := time.Now()
		wf2MustRun(t, WorkflowAgent{Model: m, Tools: wf2Tools("testTool")}, WorkflowStreamOptions{Timeout: &ai.TimeoutConfig{Total: &total}})
		m.mu.Lock()
		defer m.mu.Unlock()
		if len(m.ctxs) != 2 {
			t.Fatalf("model calls = %d, want 2", len(m.ctxs))
		}
		for i, c := range m.ctxs {
			if d, ok := c.Deadline(); !ok || !d.Equal(start.Add(total)) {
				t.Fatalf("call %d deadline = %v (set %v), want %v", i+1, d, ok, start.Add(total))
			}
		}
	})
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > generation settings > returns an aborted result without reporting an error
//
// TS compares the iterator's done value ({aborted: true, messages: prompt}); a
// Go run reports the abort through OnAbort and the context error, so the
// asserted result is: the abort callback ran once and onError never did.
func TestTSPortWf2IteratorAbortedStepDoesNotReportError(t *testing.T) {
	m := &wf2CtxModel{block: make(chan struct{}), reached: make(chan struct{})}
	var mu sync.Mutex
	aborts, errs := 0, 0
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m,
		OnAbort: func(context.Context, []types.StepResult) { mu.Lock(); aborts++; mu.Unlock() },
		OnError: func(context.Context, error) { mu.Lock(); errs++; mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	runCtx, stop := context.WithCancel(ctx)
	st, err := a.StreamWithOptions(runCtx, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.reached:
	case <-ctx.Done():
		t.Fatal("the model call was not reached")
	}
	stop()
	if err := st.ConsumeStream(); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want none or context.Canceled", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if aborts != 1 || errs != 0 {
		t.Fatalf("OnAbort ran %d times and OnError %d times, want 1 and 0", aborts, errs)
	}
}

// TS: packages/workflow/src/model-call-iterator.test.ts :: modelCallIterator > reports measured stream performance in step results and callbacks
//
// TS injects the performance object and compares it exactly (responseTimeMs
// 600 and so on); Go measures the stream itself, so the values come from a
// stream that waits 100 ms (virtual time) before every chunk. Asserted: the
// step result and the step-end callback carry the same performance, with
// stepTimeMs equal to responseTimeMs and an empty toolExecutionMs.
func TestTSPortWf2IteratorReportsMeasuredPerformance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var ended []types.StepPerformance
		m := &wsModel{stream: func(context.Context, int, *provider.GenerateOptions) (provider.TextStream, error) {
			return &dsSlowStream{delay: 100 * time.Millisecond, chunks: []provider.StreamChunk{
				{Type: provider.ChunkTypeTextStart, ID: "t"},
				{Type: provider.ChunkTypeText, ID: "t", Text: "Meas"},
				{Type: provider.ChunkTypeText, ID: "t", Text: "ured"},
				{Type: provider.ChunkTypeTextEnd, ID: "t"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: dsUsage(10, 5)},
			}}, nil
		}}
		st := wf2MustRun(t, WorkflowAgent{Model: m, OnStepEnd: func(_ context.Context, e ai.OnStepFinishEvent) {
			mu.Lock()
			ended = append(ended, e.Performance)
			mu.Unlock()
		}}, WorkflowStreamOptions{})
		p := st.Steps()[0].Performance
		if p.ResponseTimeMs <= 0 || p.StepTimeMs != p.ResponseTimeMs || p.ToolExecutionMs == nil || len(p.ToolExecutionMs) != 0 {
			t.Fatalf("step performance = %+v, want responseTimeMs > 0, stepTimeMs == responseTimeMs and an empty toolExecutionMs", p)
		}
		if p.OutputTokensPerSecond == nil || p.InputTokensPerSecond == nil || p.TimeToFirstOutputMs == nil || p.TimeBetweenOutputChunksMs == nil {
			t.Fatalf("step performance = %+v, want the measured streaming fields", p)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(ended) != 1 || !reflect.DeepEqual(ended[0], p) {
			t.Fatalf("step-end performance = %+v, want %+v", ended, p)
		}
	})
}
