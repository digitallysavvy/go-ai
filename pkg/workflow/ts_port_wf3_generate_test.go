package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of packages/workflow/src/workflow-agent-generate.test.ts. TS compares
// WorkflowAgent.generate with ToolLoopAgent.generate on one scripted response
// list; the expected values here are the ones the TS fixtures state.

const wf3GenPrompt = "Find the weather."

func wf3Resp(reason types.FinishReason, parts ...types.ContentPart) *types.GenerateResult {
	in, noCache, cacheRead, out, txt, rsn := int64(5), int64(2), int64(3), int64(3), int64(1), int64(2)
	r := &types.GenerateResult{Content: parts, FinishReason: reason,
		Usage: types.Usage{InputTokens: &in, InputDetails: &types.InputTokenDetails{NoCacheTokens: &noCache, CacheReadTokens: &cacheRead}, OutputTokens: &out, OutputDetails: &types.OutputTokenDetails{TextTokens: &txt, ReasoningTokens: &rsn}}}
	for _, p := range parts {
		switch v := p.(type) {
		case types.TextContent:
			r.Text += v.Text
		case types.ToolCallContent:
			r.ToolCalls = append(r.ToolCalls, types.ToolCall{ID: v.ToolCallID, ToolName: v.ToolName, RawArguments: v.Input, Arguments: v.Arguments, ProviderExecuted: v.ProviderExecuted})
		}
	}
	return r
}

func wf3LookupCall(input string) types.ToolCallContent {
	c := types.ToolCallContent{ToolCallID: "lookup-1", ToolName: "lookup", Input: input}
	if input == `{"city":"London"}` {
		c.Arguments = map[string]interface{}{"city": "London"}
	} else {
		c.Arguments = map[string]interface{}{"city": 123.0}
	}
	return c
}

func wf3LookupTool() types.Tool {
	return types.Tool{Name: "lookup", Description: "l",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}},
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return "weather in " + in["city"].(string), nil
		}}
}

func wf3Seq(rs ...*types.GenerateResult) *wf2GenModel {
	return &wf2GenModel{fn: func(n int, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
		if n > len(rs) {
			return nil, errors.New("too many model calls")
		}
		return rs[n-1], nil
	}}
}

func wf3Gen(t *testing.T, cfg WorkflowAgent, opts WorkflowGenerateOptions) (*WorkflowResult, error) {
	t.Helper()
	if opts.Prompt == "" && opts.Messages == nil {
		opts.Prompt = wf3GenPrompt
	}
	return wf2Generate(context.Background(), cfg, opts)
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > matches core multi-step results using only doGenerate
func TestTSPortWf3GenerateMultiStepUsesOnlyDoGenerate(t *testing.T) {
	m := wf3Seq(
		wf3Resp(types.FinishReasonToolCalls, types.ReasoningContent{Text: "thinking", ProviderMetadata: json.RawMessage(`{"fixture":{"thought":1}}`)}, types.TextContent{Text: "Checking."}, wf3LookupCall(`{"city":"London"}`)),
		wf3Resp(types.FinishReasonStop, types.TextContent{Text: "Sunny."}))
	res, err := wf3Gen(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3LookupTool()}}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if m.callCount() != 2 || len(res.Steps) != 2 || res.Text != "Sunny." || res.FinishReason != types.FinishReasonStop {
		t.Fatalf("model calls = %d, steps = %d, text = %q, finish = %q; want 2, 2, Sunny., stop", m.callCount(), len(res.Steps), res.Text, res.FinishReason)
	}
	if tu := res.Usage; tu.InputTokens == nil || *tu.InputTokens != 10 || tu.OutputTokens == nil || *tu.OutputTokens != 6 {
		t.Fatalf("usage = %+v, want 10 in, 6 out (two steps)", tu)
	}
	if got := wf3PartKinds(res.ResponseMessages[0]); !reflect.DeepEqual(got, []string{"reasoning:thinking", "text:Checking.", "tool-call:lookup-1"}) {
		t.Fatalf("first response message parts = %v", got)
	}
	// The first step's content keeps the model order and gains the tool result.
	if got := wf3ContentKinds(res.Steps[0].Content); !reflect.DeepEqual(got, []string{"other", "text", "tool-call:lookup-1", "tool-result:lookup-1"}) {
		t.Fatalf("first step content = %v", got)
	}
	if len(res.Steps[0].ToolResults) != 1 || res.Steps[0].ToolResults[0].Result != "weather in London" {
		t.Fatalf("first step tool results = %+v, want weather in London", res.Steps[0].ToolResults)
	}
	p := m.calls[1].Prompt.Messages
	if len(p) != 3 || p[0].Role != types.RoleUser || p[1].Role != types.RoleAssistant || p[2].Role != types.RoleTool {
		t.Fatalf("second prompt = %+v, want user, assistant, tool", p)
	}
	if got := wf3PartKinds(p[1]); !reflect.DeepEqual(got, []string{"reasoning:thinking", "text:Checking.", "tool-call:lookup-1"}) {
		t.Fatalf("second prompt assistant parts = %v", got)
	}
	if r, ok := p[1].Content[0].(types.ReasoningContent); !ok || !reflect.DeepEqual(r.ProviderOptions, map[string]interface{}{"fixture": map[string]interface{}{"thought": 1.0}}) {
		t.Fatalf("reasoning part = %+v, want providerOptions {fixture:{thought:1}}", p[1].Content[0])
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves ordered files, sources, reasoning and provider-executed results
func TestTSPortWf3GeneratePreservesOrderedContent(t *testing.T) {
	call := types.ToolCallContent{ToolCallID: "server", ToolName: "lookup", Input: `{"city":"London"}`, Arguments: map[string]interface{}{"city": "London"}, ProviderExecuted: true}
	m := wf3Seq(wf3Resp(types.FinishReasonStop,
		types.TextContent{Text: "Answer"},
		types.GeneratedFileContent{MediaType: "text/plain", Data: []byte("hello")},
		types.SourceContent{SourceType: "url", ID: "source", URL: "https://example.com"},
		call,
		types.ReasoningContent{Text: "Reasoning"},
		types.ToolResultContent{ToolCallID: "server", ToolName: "lookup", Result: map[string]interface{}{"found": true}, ProviderExecuted: true}))
	res, err := wf3Gen(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3LookupTool()}}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s := res.Steps[0]
	want := []string{"text", "file", "source", "tool-call", "reasoning", "tool-result"}
	var got []string
	for _, p := range s.Content {
		switch p.(type) {
		case types.TextContent:
			got = append(got, "text")
		case types.GeneratedFileContent:
			got = append(got, "file")
		case types.SourceContent:
			got = append(got, "source")
		case types.ToolCallContent:
			got = append(got, "tool-call")
		case types.ReasoningContent:
			got = append(got, "reasoning")
		case types.ToolResultContent:
			got = append(got, "tool-result")
		default:
			got = append(got, "other")
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("content order = %v, want %v", got, want)
	}
	if len(s.Files) != 1 || string(s.Files[0].Data) != "hello" {
		t.Fatalf("files = %+v, want one file with data hello (base64 aGVsbG8=)", s.Files)
	}
	if len(s.ToolResults) != 1 || s.ToolResults[0].ToolCallID != "server" || !reflect.DeepEqual(s.ToolResults[0].Result, map[string]interface{}{"found": true}) {
		t.Fatalf("tool results = %+v, want the provider-executed result", s.ToolResults)
	}
	if n := len(res.ResponseMessages); n != 1 || res.ResponseMessages[0].Role != types.RoleAssistant {
		t.Fatalf("response messages = %+v, want one assistant message", res.ResponseMessages)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > shares option precedence and tool lifecycle context without stream deltas
func TestTSPortWf3GenerateOptionPrecedenceAndToolLifecycle(t *testing.T) {
	var mu sync.Mutex
	var events []string
	add := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
	m := wf3Seq(wf3Resp(types.FinishReasonToolCalls, wf3LookupCall(`{"city":"London"}`)), wf3Resp(types.FinishReasonStop, types.TextContent{Text: "Done"}))
	tl := wf3LookupTool()
	tl.OnInputStart = func(_ context.Context, o types.OnInputStartOptions) error {
		add("start:" + o.Context.(map[string]interface{})["key"].(string))
		return nil
	}
	tl.OnInputDelta = func(context.Context, types.OnInputDeltaOptions) error { add("delta"); return nil }
	tl.OnInputAvailable = func(_ context.Context, o types.OnInputAvailableOptions) error {
		add("available:" + o.Input["city"].(string) + ":" + o.Context.(map[string]interface{})["key"].(string))
		return nil
	}
	tl.Execute = func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		add("execute:" + o.ToolContext.(map[string]interface{})["key"].(string))
		return 42.0, nil
	}
	t1, t2, t3 := 0.1, 0.2, 0.3
	res, err := wf3Gen(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}, Temperature: &t1,
		PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			o.Temperature = &t2
			return o, nil
		},
		RuntimeContext: map[string]interface{}{"userId": "user"},
		ToolsContext:   map[string]interface{}{"lookup": map[string]interface{}{"key": "lookup-key"}},
		OnEnd:          func(context.Context, ai.OnFinishEvent) { add("constructor-end") }},
		WorkflowGenerateOptions{Temperature: &t3, OnEnd: func(context.Context, ai.OnFinishEvent) { add("call-end") }})
	if err != nil {
		t.Fatal(err)
	}
	if o := m.calls[0]; o.Temperature == nil || *o.Temperature != 0.3 {
		t.Fatalf("model temperature = %v, want 0.3", o.Temperature)
	}
	if !reflect.DeepEqual(res.Steps[1].RuntimeContext, map[string]interface{}{"userId": "user"}) {
		t.Fatalf("final step runtimeContext = %#v, want {userId: user}", res.Steps[1].RuntimeContext)
	}
	want := []string{"start:lookup-key", "available:London:lookup-key", "execute:lookup-key", "constructor-end", "call-end"}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

func wf3FileMsg(url string) []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: url, MediaType: "application/pdf"}}}}
}

func wf3FileOf(t *testing.T, o *provider.GenerateOptions) types.FileContent {
	t.Helper()
	p := o.Prompt.Messages
	if len(p) != 1 || len(p[0].Content) != 1 {
		t.Fatalf("model prompt = %#v, want one user message with one part", p)
	}
	f, ok := p[0].Content[0].(types.FileContent)
	if !ok {
		t.Fatalf("prompt part = %#v, want a file part", p[0].Content[0])
	}
	return f
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > downloads URL-backed files that the generate model does not support
//
// TS spies on the global fetch. Go's default downloader refuses loopback
// addresses (SSRF guard), so the download is supplied through
// ExperimentalDownload; the default downloader itself is not exercised. The
// asserted part: an unsupported URL is requested once, flagged as not
// supported, and the file part reaches the model as inline data.
func TestTSPortWf3GenerateDownloadsUnsupportedURLFiles(t *testing.T) {
	const url = "https://example.com/file.pdf"
	var mu sync.Mutex
	var requests []ai.DownloadRequest
	download := ai.DownloadFunction(func(_ context.Context, reqs []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		mu.Lock()
		requests = append(requests, reqs...)
		mu.Unlock()
		return []*ai.DownloadResult{{Data: []byte{1, 2, 3}, MediaType: "application/pdf"}}, nil
	})
	m := &wf2GenModel{fn: wf2Answered("Done")}
	if _, err := wf3Gen(t, WorkflowAgent{Model: m, ExperimentalDownload: download}, WorkflowGenerateOptions{Messages: wf3FileMsg(url)}); err != nil {
		t.Fatalf("generate: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(requests, []ai.DownloadRequest{{URL: url, IsURLSupportedByModel: false}}) {
		t.Fatalf("download requests = %+v, want one for %s", requests, url)
	}
	f := wf3FileOf(t, m.calls[0])
	if !reflect.DeepEqual(f.Data, []byte{1, 2, 3}) || f.MediaType != "application/pdf" {
		t.Fatalf("file part = %+v, want inline data [1 2 3] of application/pdf", f)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves URL-backed files supported by the generate model without fetching
func TestTSPortWf3GeneratePreservesSupportedURLFiles(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
	}))
	defer srv.Close()
	url := srv.URL + "/file.pdf"
	m := &wf2GenModel{fn: wf2Answered("Done"), urls: map[string][]string{"application/pdf": {".*"}}}
	if _, err := wf3Gen(t, WorkflowAgent{Model: m}, WorkflowGenerateOptions{Messages: wf3FileMsg(url)}); err != nil {
		t.Fatalf("generate: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("downloads = %d, want 0 for a supported URL", hits)
	}
	f := wf3FileOf(t, m.calls[0])
	if f.Data != nil || (f.URL != url && f.FileData.URL != url) || f.MediaType != "application/pdf" {
		t.Fatalf("file part = %+v, want the URL kept with application/pdf", f)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > honors a custom pass-through decision for unsupported URLs
func TestTSPortWf3GenerateCustomDownloadPassThrough(t *testing.T) {
	const url = "https://example.com/file.pdf"
	var mu sync.Mutex
	var requests []ai.DownloadRequest
	download := ai.DownloadFunction(func(_ context.Context, reqs []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		mu.Lock()
		requests = append(requests, reqs...)
		mu.Unlock()
		return []*ai.DownloadResult{nil}, nil
	})
	m := &wf2GenModel{fn: wf2Answered("Done")}
	if _, err := wf3Gen(t, WorkflowAgent{Model: m, ExperimentalDownload: download}, WorkflowGenerateOptions{Messages: wf3FileMsg(url)}); err != nil {
		t.Fatalf("generate: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(requests, []ai.DownloadRequest{{URL: url, IsURLSupportedByModel: false}}) {
		t.Fatalf("download requests = %+v, want one for %s, not supported by the model", requests, url)
	}
	f := wf3FileOf(t, m.calls[0])
	if f.Data != nil || (f.URL != url && f.FileData.URL != url) || f.MediaType != "application/pdf" {
		t.Fatalf("file part = %+v, want the URL kept with application/pdf", f)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves generated history when prepareStep replaces the conversation
func TestTSPortWf3GenerateHistorySurvivesPrepareStepReplacement(t *testing.T) {
	m := wf3Seq(wf3Resp(types.FinishReasonToolCalls, wf3LookupCall(`{"city":"London"}`)), wf3Resp(types.FinishReasonStop, types.TextContent{Text: "Done"}))
	res, err := wf3Gen(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3LookupTool()},
		PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			if o.StepNumber == 1 {
				o.Messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Replacement"}}}}
			}
			return o, nil
		}}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var roles []types.MessageRole
	for _, msg := range res.ResponseMessages {
		roles = append(roles, msg.Role)
	}
	if !reflect.DeepEqual(roles, []types.MessageRole{types.RoleAssistant, types.RoleTool, types.RoleAssistant}) {
		t.Fatalf("response message roles = %v, want assistant, tool, assistant", roles)
	}
	if got := wf3PartKinds(res.ResponseMessages[0]); !reflect.DeepEqual(got, []string{"tool-call:lookup-1"}) {
		t.Fatalf("first response message parts = %v, want the lookup-1 call", got)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > defaults to 20 steps and honors an explicit limit
func TestTSPortWf3GenerateDefaultsTo20StepsAndHonorsLimit(t *testing.T) {
	rs := make([]*types.GenerateResult, 21)
	for i := range rs {
		rs[i] = wf3Resp(types.FinishReasonToolCalls, wf3LookupCall(`{"city":"London"}`))
	}
	res, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(rs...), Tools: []types.Tool{wf3LookupTool()}}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Steps) != 20 {
		t.Fatalf("steps = %d, want 20", len(res.Steps))
	}
	if res.Output != nil {
		t.Fatalf("output = %#v, want no output (TS throws NoOutputGeneratedError on access)", res.Output)
	}
	lim, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(rs...), Tools: []types.Tool{wf3LookupTool()}}, WorkflowGenerateOptions{StopWhen: []ai.StopCondition{ai.IsStepCount(2)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(lim.Steps) != 2 {
		t.Fatalf("limited steps = %d, want 2", len(lim.Steps))
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > retains invalid calls and tool errors, then continues
func TestTSPortWf3GenerateRetainsInvalidCallAndToolError(t *testing.T) {
	m := wf3Seq(wf3Resp(types.FinishReasonToolCalls, wf3LookupCall(`{"city":123}`)), wf3Resp(types.FinishReasonStop, types.TextContent{Text: "Done"}))
	res, err := wf3Gen(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3LookupTool()}}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s0 := res.Steps[0]
	if len(s0.ToolCalls) != 1 || !s0.ToolCalls[0].Invalid {
		t.Fatalf("step 0 tool calls = %+v, want one invalid call", s0.ToolCalls)
	}
	var kinds []string
	for _, s := range res.Steps {
		kinds = append(kinds, wf3ContentKinds(s.Content)...)
	}
	if want := []string{"tool-call:lookup-1", "tool-error:lookup-1", "text"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("content = %v, want %v", kinds, want)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > rejects an already-aborted invocation before model dispatch
func TestTSPortWf3GenerateRejectsAbortedInvocation(t *testing.T) {
	m := wf3Seq(wf3Resp(types.FinishReasonStop))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := wf2Generate(ctx, WorkflowAgent{Model: m}, WorkflowGenerateOptions{Prompt: wf3GenPrompt})
	if err == nil {
		t.Fatal("generate returned no error for a cancelled context")
	}
	if m.callCount() != 0 {
		t.Fatalf("model calls = %d, want 0", m.callCount())
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves an already-aborted constructor signal reason
//
// A Go caller's signal is its context; the reason is the cancellation cause.
func TestTSPortWf3GeneratePreservesAbortCause(t *testing.T) {
	m := wf3Seq(wf3Resp(types.FinishReasonStop))
	reason := errors.New("cancelled by caller")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(reason)
	_, err := wf2Generate(ctx, WorkflowAgent{Model: m}, WorkflowGenerateOptions{Prompt: wf3GenPrompt})
	if err == nil || !errors.Is(err, reason) && !errors.Is(err, context.Canceled) {
		t.Fatalf("generate error = %v, want the cancellation", err)
	}
	if !errors.Is(err, reason) {
		t.Fatalf("generate error = %v, want it to wrap the cancellation cause %v", err, reason)
	}
	if m.callCount() != 0 {
		t.Fatalf("model calls = %d, want 0", m.callCount())
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > returns client tools and invokes step-end before end without parsing tool-call output
func TestTSPortWf3GenerateClientToolsStepEndBeforeEnd(t *testing.T) {
	var mu sync.Mutex
	var events []string
	add := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
	tl := types.Tool{Name: "lookup", Description: "l", Parameters: wf3LookupTool().Parameters}
	m := wf3Seq(wf3Resp(types.FinishReasonToolCalls, types.TextContent{Text: "{"}, wf3LookupCall(`{"city":"London"}`)))
	res, err := wf3Gen(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl},
		OnStepEnd: func(context.Context, ai.OnStepFinishEvent) { add("step") },
		OnEnd:     func(context.Context, ai.OnFinishEvent) { add("end") }}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Steps[0].ToolCalls) != 1 || len(res.Steps[0].ToolResults) != 0 {
		t.Fatalf("tool calls = %d, results = %d, want 1 and 0", len(res.Steps[0].ToolCalls), len(res.Steps[0].ToolResults))
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(events, []string{"step", "end"}) {
		t.Fatalf("events = %v, want [step end]", events)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > matches core output and response messages for finish reason %s
func TestTSPortWf3GenerateFinishReasonsKeepContent(t *testing.T) {
	for _, fr := range []types.FinishReason{types.FinishReasonStop, types.FinishReasonLength, types.FinishReasonContentFilter, types.FinishReasonError, types.FinishReasonOther} {
		t.Run(string(fr), func(t *testing.T) {
			res, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(wf3Resp(fr, types.TextContent{Text: "Answer"}))}, WorkflowGenerateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if res.FinishReason != fr || res.Text != "Answer" || len(res.ResponseMessages) != 1 || !reflect.DeepEqual(wf3PartKinds(res.ResponseMessages[0]), []string{"text:Answer"}) {
				t.Fatalf("finish = %q, text = %q, messages = %+v; want %q, Answer and one assistant message", res.FinishReason, res.Text, res.ResponseMessages, fr)
			}
		})
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > rejects model failure %s without firing onEnd
//
// The TS rows that throw undefined and false are split into na-proposed rows
// (type-level: a Go model call reports failure with a non-nil error value).
func TestTSPortWf3GenerateModelFailureSkipsOnEnd(t *testing.T) {
	boom := errors.New("model failed")
	var mu sync.Mutex
	ends := 0
	zero := 0
	m := &wf2GenModel{fn: func(int, *provider.GenerateOptions) (*types.GenerateResult, error) { return nil, boom }}
	_, err := wf3Gen(t, WorkflowAgent{Model: m, OnEnd: func(context.Context, ai.OnFinishEvent) { mu.Lock(); ends++; mu.Unlock() }}, WorkflowGenerateOptions{MaxRetries: &zero})
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want the model error", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if ends != 0 {
		t.Fatalf("onEnd calls = %d, want 0", ends)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves unknown usage counts and token details
func TestTSPortWf3GenerateUnknownUsageStaysUnset(t *testing.T) {
	r := wf3Resp(types.FinishReasonStop, types.TextContent{Text: "Answer"})
	r.Usage = types.Usage{}
	res, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(r)}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	u := res.Usage
	if u.InputTokens != nil || u.OutputTokens != nil || u.TotalTokens != nil || u.InputDetails != nil || u.OutputDetails != nil {
		t.Fatalf("usage = %+v, want every count and detail unset", u)
	}
}

// wf3ValueSchema is the TS z.object({ value: z.number() }) as a JSON schema
// whose validator also records each validation (the output parse) in events.
type wf3ValueSchema struct {
	inner  schema.Validator
	record func()
}

func wf3NewValueSchema(record func()) wf3ValueSchema {
	return wf3ValueSchema{record: record, inner: schema.NewJSONSchema(map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "number"}},
		"required": []interface{}{"value"}, "additionalProperties": false})}
}

func (s wf3ValueSchema) Validator() schema.Validator {
	return wf3RecordingValidator{Validator: s.inner, record: s.record}
}

type wf3RecordingValidator struct {
	schema.Validator
	record func()
}

func (v wf3RecordingValidator) Validate(data interface{}) error {
	if v.record != nil {
		v.record()
	}
	return v.Validator.Validate(data)
}

// The empty-stop half of the TS case "parses empty stop output and runs onEnd
// before parsing" (its order half is the red test
// TestTSPortWf3GenerateEmptyStopOutputParsesAfterOnEnd).
func TestTSPortWf3GenerateEmptyStopOutputIsEmptyString(t *testing.T) {
	ends := 0
	res, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(wf3Resp(types.FinishReasonStop)), Output: ai.TextOutput(),
		OnEnd: func(context.Context, ai.OnFinishEvent) { ends++ }}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "" || ends != 1 {
		t.Fatalf("output = %#v, onEnd calls = %d; want the empty string and 1", res.Output, ends)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > runs onEnd before an output parse failure
func TestTSPortWf3GenerateOnEndRunsBeforeOutputParseFailure(t *testing.T) {
	var mu sync.Mutex
	ends := 0
	out := ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{Schema: wf3NewValueSchema(nil)})
	_, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(wf3Resp(types.FinishReasonStop, types.TextContent{Text: "{"})), Output: out,
		OnEnd: func(context.Context, ai.OnFinishEvent) { mu.Lock(); ends++; mu.Unlock() }}, WorkflowGenerateOptions{})
	if err == nil {
		t.Fatal("generate succeeded, want the output parse error")
	}
	mu.Lock()
	defer mu.Unlock()
	if ends != 1 {
		t.Fatalf("onEnd calls = %d, want 1", ends)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > retains metadata with opt-in bodies and omits them by default
func TestTSPortWf3GenerateRetainsMetadataWithOptInBodies(t *testing.T) {
	resp := func() *types.GenerateResult {
		r := wf3Resp(types.FinishReasonStop)
		r.RawRequest = "request-body"
		r.RawResponse = "response-body"
		r.ResponseMetadata = &types.ResponseMetadata{ID: "response-id", Timestamp: time.Unix(0, 0).UTC(), ModelID: "response-model", Headers: map[string]string{"x-fixture": "value"}}
		r.ResponseHeaders = map[string]string{"x-fixture": "value"}
		return r
	}
	res, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(resp())}, WorkflowGenerateOptions{Include: &ai.IncludeOptions{RequestBody: true, ResponseBody: true, RequestMessages: true}})
	if err != nil {
		t.Fatal(err)
	}
	last := res.Steps[len(res.Steps)-1]
	if last.Request.Body != "request-body" || len(last.Request.Messages) != 1 || last.Request.Messages[0].Role != types.RoleUser ||
		wf3Text(t, last.Request.Messages[0]) != wf3GenPrompt {
		t.Fatalf("request = %+v, want body request-body and the one user message %q", last.Request, wf3GenPrompt)
	}
	r := last.Response
	if r.ID != "response-id" || !r.Timestamp.Equal(time.Unix(0, 0)) || r.ModelID != "response-model" ||
		!reflect.DeepEqual(r.Headers, map[string]string{"x-fixture": "value"}) || r.Body != "response-body" {
		t.Fatalf("response = %+v, want id response-id, timestamp 0, model response-model, header x-fixture and body response-body", r)
	}
	omitted, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(resp())}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	o := omitted.Steps[len(omitted.Steps)-1]
	if o.Request.Body != nil || o.Response.Body != nil {
		t.Fatalf("default request body %#v / response body %#v, want both unset", o.Request.Body, o.Response.Body)
	}
}

// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > uses per-call output overrides
func TestTSPortWf3GenerateUsesPerCallOutputOverride(t *testing.T) {
	out := ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{Schema: wf3NewValueSchema(nil)})
	res, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(wf3Resp(types.FinishReasonStop, types.TextContent{Text: "Plain"})), Output: out},
		WorkflowGenerateOptions{Output: ai.TextOutput()})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "Plain" {
		t.Fatalf("output = %#v, want Plain", res.Output)
	}
}
