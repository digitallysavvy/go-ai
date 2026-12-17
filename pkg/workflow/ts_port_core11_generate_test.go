package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of packages/workflow/src/workflow-agent-generate.test.ts. The TS file
// compares WorkflowAgent.generate with ToolLoopAgent.generate on the same
// scripted model; Go compares with ai.GenerateText on a second copy of the
// script.

// tsp11GenModel serves scripted doGenerate responses and fails any stream.
type tsp11GenModel struct {
	wfScriptModel
	urls map[string][]string
}

func (m *tsp11GenModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	return nil, errors.New("generate must not stream")
}

func (m *tsp11GenModel) SupportedURLs() map[string][]string { return m.urls }

func tsp11I64(v int64) *int64 { return &v }

// tsp11Resp is the TS response() fixture: usage with token details, a
// warning, provider metadata, request and response metadata.
func tsp11Resp(finish types.FinishReason, content ...types.ContentPart) types.GenerateResult {
	r := types.GenerateResult{
		Content: content, FinishReason: finish, RawFinishReason: "raw-" + string(finish),
		Usage: types.Usage{InputTokens: tsp11I64(5), OutputTokens: tsp11I64(3), TotalTokens: tsp11I64(8),
			InputDetails:  &types.InputTokenDetails{NoCacheTokens: tsp11I64(2), CacheReadTokens: tsp11I64(3)},
			OutputDetails: &types.OutputTokenDetails{TextTokens: tsp11I64(1), ReasoningTokens: tsp11I64(2)}},
		Warnings:         []types.Warning{{Type: "other", Message: "fixture"}},
		ProviderMetadata: map[string]interface{}{"fixture": map[string]interface{}{"retained": true}},
		RawRequest:       "request-body", RawResponse: "response-body",
		ResponseHeaders:  map[string]string{"x-fixture": "value"},
		ResponseMetadata: &types.ResponseMetadata{ID: "response-id", Timestamp: time.Unix(0, 0), ModelID: "response-model"},
	}
	for _, p := range content {
		if tc, ok := p.(types.ToolCallContent); ok {
			r.ToolCalls = append(r.ToolCalls, types.ToolCall{ID: tc.ToolCallID, ToolName: tc.ToolName, RawArguments: tc.Input, ProviderExecuted: tc.ProviderExecuted})
		}
	}
	return r
}

func tsp11Text(s string) types.ContentPart { return types.TextContent{Text: s} }

var tsp11LookupCall = types.ToolCallContent{ToolCallID: "lookup-1", ToolName: "lookup", Input: `{"city":"London"}`}

func tsp11LookupTool(extra func(*types.Tool)) types.Tool {
	tl := types.Tool{Name: "lookup", Description: "lookup",
		Parameters: schema.NewSimpleJSONSchema(tsp9bObjectSchema(map[string]interface{}{"city": map[string]interface{}{"type": "string"}})),
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return "weather in " + in["city"].(string), nil
		}}
	if extra != nil {
		extra(&tl)
	}
	return tl
}

func tsp11Generate(t *testing.T, m provider.LanguageModel, a WorkflowAgent, opts WorkflowGenerateOptions) (*WorkflowResult, error) {
	t.Helper()
	a.Model = m
	ag, err := NewWorkflowAgent(a)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Prompt == "" && opts.Messages == nil {
		opts.Prompt = "Find the weather."
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return ag.GenerateWithOptions(ctx, opts)
}

func tsp11Core(t *testing.T, m provider.LanguageModel, tools []types.Tool) *ai.GenerateTextResult {
	t.Helper()
	r, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: m, Tools: tools, Prompt: "Find the weather.", StopWhen: []ai.StopCondition{ai.StepCountIs(20)}})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func tsp11Types(parts []types.ContentPart) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p.ContentType())
	}
	return out
}

func TestTSPortCore11_WorkflowAgentGenerate(t *testing.T) {
	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > matches core multi-step results using only doGenerate
	t.Run("matches core multi-step results using only doGenerate", func(t *testing.T) {
		script := func() []types.GenerateResult {
			return []types.GenerateResult{
				tsp11Resp(types.FinishReasonToolCalls, types.ReasoningContent{Text: "thinking", ProviderMetadata: []byte(`{"fixture":{"thought":1}}`)}, tsp11Text("Checking."), tsp11LookupCall),
				tsp11Resp(types.FinishReasonStop, tsp11Text("Sunny.")),
			}
		}
		wm := &tsp11GenModel{wfScriptModel: wfScriptModel{responses: script()}}
		got, err := tsp11Generate(t, wm, WorkflowAgent{Tools: []types.Tool{tsp11LookupTool(nil)}}, WorkflowGenerateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		core := tsp11Core(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: script()}}, []types.Tool{tsp11LookupTool(nil)})
		for name, same := range map[string]bool{
			"text": got.Text == core.Text, "finish reason": got.FinishReason == core.FinishReason, "usage": reflect.DeepEqual(got.Usage, core.TotalUsage),
			"tool results": reflect.DeepEqual(got.ToolResults, tsp11NoApproval(core.ToolResults)), "response messages": reflect.DeepEqual(got.ResponseMessages, core.ResponseMessages),
			"warnings": reflect.DeepEqual(got.Warnings, core.Warnings)} {
			if !same {
				t.Errorf("%s differs from core", name)
			}
		}
		last := got.Steps[len(got.Steps)-1]
		if len(got.Steps) != 2 || last.RawFinishReason != "raw-stop" || last.Text != "Sunny." {
			t.Fatalf("steps = %+v", got.Steps)
		}
		if len(wm.opts) != 2 {
			t.Fatalf("doGenerate calls = %d, want 2", len(wm.opts))
		}
		prompt := wm.opts[1].Prompt.Messages
		if roles := tsp11Roles(prompt); !reflect.DeepEqual(roles, []types.MessageRole{types.RoleUser, types.RoleAssistant, types.RoleTool}) {
			t.Fatalf("second prompt roles = %v", roles)
		}
		if tsp11Types(prompt[1].Content)[0] != "reasoning" || !reflect.DeepEqual(tsp11Types(prompt[1].Content), []string{"reasoning", "text", "tool-call"}) {
			t.Fatalf("assistant parts = %v", tsp11Types(prompt[1].Content))
		}
		// TS: the reasoning part is replayed with its provider metadata as
		// providerOptions.
		if r, ok := prompt[1].Content[0].(types.ReasoningContent); !ok || tsp11JSON(r.ProviderOptions) != `{"fixture":{"thought":1}}` {
			t.Fatalf("replayed reasoning part = %#v", prompt[1].Content[0])
		}
		// The other TS fields: content, toolCalls, rawFinishReason, output,
		// finalStep.
		var content []types.ContentPart
		var calls []types.ToolCall
		for _, s := range got.Steps {
			content = append(content, s.Content...)
			calls = append(calls, s.ToolCalls...)
		}
		if !reflect.DeepEqual(tsp11Types(content), tsp11Types(core.Content)) {
			t.Errorf("content types %v, core %v", tsp11Types(content), tsp11Types(core.Content))
		}
		if len(calls) != len(core.ToolCalls) || len(calls) != 1 || calls[0].ID != core.ToolCalls[0].ID || !reflect.DeepEqual(calls[0].Arguments, core.ToolCalls[0].Arguments) {
			t.Errorf("tool calls %+v, core %+v", calls, core.ToolCalls)
		}
		if last.RawFinishReason != core.RawFinishReason || !reflect.DeepEqual(got.Output, core.Output) {
			t.Errorf("raw finish reason %q / %q, output %#v / %#v", last.RawFinishReason, core.RawFinishReason, got.Output, core.Output)
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves ordered files, sources, reasoning and provider-executed results
	t.Run("preserves ordered files, sources, reasoning and provider-executed results", func(t *testing.T) {
		script := func() []types.GenerateResult {
			return []types.GenerateResult{tsp11Resp(types.FinishReasonStop,
				tsp11Text("Answer"),
				types.GeneratedFileContent{MediaType: "text/plain", Data: []byte("hello")},
				types.SourceContent{SourceType: "url", ID: "source", URL: "https://example.com"},
				types.ToolCallContent{ToolCallID: "server", ToolName: "lookup", Input: `{"city":"London"}`, ProviderExecuted: true},
				types.ReasoningContent{Text: "Reasoning"},
				types.ToolResultContent{ToolCallID: "server", ToolName: "lookup", Result: map[string]interface{}{"found": true}, ProviderExecuted: true},
			)}
		}
		got, err := tsp11Generate(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: script()}}, WorkflowAgent{Tools: []types.Tool{tsp11LookupTool(nil)}}, WorkflowGenerateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		core := tsp11Core(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: script()}}, []types.Tool{tsp11LookupTool(nil)})
		if !reflect.DeepEqual(tsp11Types(got.Steps[0].Content), tsp11Types(core.Content)) {
			t.Fatalf("content types %v, core %v", tsp11Types(got.Steps[0].Content), tsp11Types(core.Content))
		}
		if len(got.Steps[0].Files) != 1 || len(core.Files) != 1 || !reflect.DeepEqual(got.Steps[0].Files[0].Data, core.Files[0].Data) {
			t.Fatalf("files %+v, core %+v", got.Steps[0].Files, core.Files)
		}
		if !reflect.DeepEqual(got.ToolResults, core.ToolResults) || !reflect.DeepEqual(got.ResponseMessages, core.ResponseMessages) {
			t.Fatalf("tool results %+v / %+v; response messages differ", got.ToolResults, core.ToolResults)
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > shares option precedence and tool lifecycle context without stream deltas
	t.Run("shares option precedence and tool lifecycle context without stream deltas", func(t *testing.T) {
		var events []string
		wm := &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{
			tsp11Resp(types.FinishReasonToolCalls, tsp11LookupCall), tsp11Resp(types.FinishReasonStop, tsp11Text("Done"))}}}
		tl := tsp11LookupTool(func(tl *types.Tool) {
			tl.ContextSchema = schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object",
				"properties": map[string]interface{}{"key": map[string]interface{}{"type": "string"}}, "required": []interface{}{"key"}})
			key := func(c interface{}) string { return c.(map[string]interface{})["key"].(string) }
			tl.OnInputStart = func(_ context.Context, o types.OnInputStartOptions) error {
				events = append(events, "start:"+key(o.Context))
				return nil
			}
			tl.OnInputDelta = func(context.Context, types.OnInputDeltaOptions) error {
				events = append(events, "delta")
				return nil
			}
			tl.OnInputAvailable = func(_ context.Context, o types.OnInputAvailableOptions) error {
				events = append(events, "available:"+o.Input["city"].(string)+":"+key(o.Context))
				return nil
			}
			exec := tl.Execute
			tl.Execute = func(ctx context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
				events = append(events, "execute:"+key(o.ToolContext))
				_, _ = exec(ctx, in, o)
				return 42, nil
			}
		})
		t1, t2, t3 := 0.1, 0.2, 0.3
		res, err := tsp11Generate(t, wm, WorkflowAgent{Tools: []types.Tool{tl}, Temperature: &t1,
			PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				o.Temperature = &t2
				return o, nil
			},
			RuntimeContext: map[string]interface{}{"userId": "user"},
			ToolsContext:   map[string]interface{}{"lookup": map[string]interface{}{"key": "lookup-key"}},
			OnEnd:          func(context.Context, ai.OnFinishEvent) { events = append(events, "constructor-end") }},
			WorkflowGenerateOptions{Temperature: &t3, OnEnd: func(context.Context, ai.OnFinishEvent) { events = append(events, "call-end") }})
		if err != nil {
			t.Fatal(err)
		}
		if wm.opts[0].Temperature == nil || *wm.opts[0].Temperature != 0.3 {
			t.Fatalf("temperature = %v, want 0.3", wm.opts[0].Temperature)
		}
		last := res.Steps[len(res.Steps)-1]
		if !reflect.DeepEqual(last.RuntimeContext, map[string]interface{}{"userId": "user"}) {
			t.Fatalf("runtime context = %v", last.RuntimeContext)
		}
		if want := []string{"start:lookup-key", "available:London:lookup-key", "execute:lookup-key", "constructor-end", "call-end"}; !reflect.DeepEqual(events, want) {
			t.Fatalf("events = %v, want %v", events, want)
		}
	})

	userFile := func(url string) []types.Message {
		return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: url, MediaType: "application/pdf"}}}}
	}
	filePart := func(t *testing.T, m *tsp11GenModel, url string) {
		t.Helper()
		prompt := m.opts[0].Prompt.Messages
		if len(prompt) != 1 || len(prompt[0].Content) != 1 {
			t.Fatalf("model prompt = %+v", prompt)
		}
		f, ok := prompt[0].Content[0].(types.FileContent)
		if !ok || f.MediaType != "application/pdf" || f.Data != nil || f.FileData.Data != nil || (f.FileData.URL != url && f.URL != url) {
			t.Fatalf("file part = %#v", prompt[0].Content[0])
		}
	}
	record := func(reqs *[]ai.DownloadRequest) ai.DownloadFunction {
		return func(_ context.Context, r []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
			*reqs = append(*reqs, r...)
			return make([]*ai.DownloadResult, len(r)), nil
		}
	}

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves URL-backed files supported by the generate model without fetching
	//
	// Go: the file URL points at a loopback server that fails the test when
	// it is fetched (TS: the fetch spy throws), with the default download.
	t.Run("preserves URL-backed files supported by the generate model without fetching", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()
		url := srv.URL + "/file.pdf"
		m := &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{tsp11Resp(types.FinishReasonStop, tsp11Text("Done"))}}, urls: map[string][]string{"application/pdf": {".*"}}}
		if _, err := tsp11Generate(t, m, WorkflowAgent{}, WorkflowGenerateOptions{Messages: userFile(url)}); err != nil {
			t.Fatal(err)
		}
		if n := hits.Load(); n != 0 {
			t.Fatalf("supported URL fetched %d times", n)
		}
		filePart(t, m, url)
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > honors a custom pass-through decision for unsupported URLs
	t.Run("honors a custom pass-through decision for unsupported URLs", func(t *testing.T) {
		const url = "https://example.com/file.pdf"
		m := &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{tsp11Resp(types.FinishReasonStop, tsp11Text("Done"))}}}
		var reqs []ai.DownloadRequest
		if _, err := tsp11Generate(t, m, WorkflowAgent{ExperimentalDownload: record(&reqs)}, WorkflowGenerateOptions{Messages: userFile(url)}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(reqs, []ai.DownloadRequest{{URL: url, IsURLSupportedByModel: false}}) {
			t.Fatalf("download requests = %+v", reqs)
		}
		filePart(t, m, url)
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves generated history when prepareStep replaces the conversation
	t.Run("preserves generated history when prepareStep replaces the conversation", func(t *testing.T) {
		m := &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{
			tsp11Resp(types.FinishReasonToolCalls, tsp11LookupCall), tsp11Resp(types.FinishReasonStop, tsp11Text("Done"))}}}
		res, err := tsp11Generate(t, m, WorkflowAgent{Tools: []types.Tool{tsp11LookupTool(nil)},
			PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				if o.StepNumber == 1 {
					o.Messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{tsp11Text("Replacement")}}}
				}
				return o, nil
			}}, WorkflowGenerateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if roles := tsp11Roles(res.ResponseMessages); !reflect.DeepEqual(roles, []types.MessageRole{types.RoleAssistant, types.RoleTool, types.RoleAssistant}) {
			t.Fatalf("response message roles = %v", roles)
		}
		found := false
		for _, p := range res.ResponseMessages[0].Content {
			if c, ok := p.(types.ToolCallContent); ok && c.ToolCallID == "lookup-1" {
				found = true
			}
		}
		if !found {
			t.Fatalf("first response message = %+v", res.ResponseMessages[0])
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > defaults to 20 steps and honors an explicit limit
	t.Run("defaults to 20 steps and honors an explicit limit", func(t *testing.T) {
		script := func() []types.GenerateResult {
			var r []types.GenerateResult
			for i := 0; i < 21; i++ {
				r = append(r, tsp11Resp(types.FinishReasonToolCalls, tsp11LookupCall))
			}
			return r
		}
		res, err := tsp11Generate(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: script()}}, WorkflowAgent{Tools: []types.Tool{tsp11LookupTool(nil)}}, WorkflowGenerateOptions{})
		if err != nil || len(res.Steps) != 20 || res.Output != nil {
			t.Fatalf("steps %d, output %v, err %v", len(res.Steps), res.Output, err)
		}
		limited, err := tsp11Generate(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: script()}}, WorkflowAgent{Tools: []types.Tool{tsp11LookupTool(nil)}},
			WorkflowGenerateOptions{StopWhen: []ai.StopCondition{ai.IsStepCount(2)}})
		if err != nil || len(limited.Steps) != 2 {
			t.Fatalf("limited steps %v, err %v", limited, err)
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > returns client tools and invokes step-end before end without parsing tool-call output
	t.Run("returns client tools and invokes step-end before end without parsing tool-call output", func(t *testing.T) {
		var events []string
		m := &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{tsp11Resp(types.FinishReasonToolCalls, tsp11Text("{"), tsp11LookupCall)}}}
		res, err := tsp11Generate(t, m, WorkflowAgent{Tools: []types.Tool{{Name: "lookup", Parameters: schema.NewSimpleJSONSchema(tsp9bObjectSchema(map[string]interface{}{"city": map[string]interface{}{"type": "string"}}))}},
			Output:    ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{Schema: schema.NewSimpleJSONSchema(tsp9bObjectSchema(map[string]interface{}{"value": map[string]interface{}{"type": "number"}}))}),
			OnStepEnd: func(context.Context, ai.OnStepFinishEvent) { events = append(events, "step") },
			OnEnd:     func(context.Context, ai.OnFinishEvent) { events = append(events, "end") }}, WorkflowGenerateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Steps) != 1 || len(res.Steps[0].ToolCalls) != 1 || len(res.ToolResults) != 0 || res.Output != nil || !reflect.DeepEqual(events, []string{"step", "end"}) {
			t.Fatalf("steps %+v, tool results %v, output %v, events %v", res.Steps, res.ToolResults, res.Output, events)
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > matches core output and response messages for finish reason %s
	t.Run("matches core output and response messages for finish reason", func(t *testing.T) {
		for _, fr := range []types.FinishReason{types.FinishReasonStop, types.FinishReasonLength, types.FinishReasonContentFilter, types.FinishReasonError, types.FinishReasonOther} {
			t.Run(string(fr), func(t *testing.T) {
				script := func() []types.GenerateResult { return []types.GenerateResult{tsp11Resp(fr, tsp11Text("Answer"))} }
				got, err := tsp11Generate(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: script()}}, WorkflowAgent{}, WorkflowGenerateOptions{})
				if err != nil {
					t.Fatal(err)
				}
				core := tsp11Core(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: script()}}, nil)
				if !reflect.DeepEqual(got.Output, core.Output) || !reflect.DeepEqual(got.ResponseMessages, core.ResponseMessages) {
					t.Fatalf("output %#v / %#v; response messages %+v / %+v", got.Output, core.Output, got.ResponseMessages, core.ResponseMessages)
				}
			})
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > rejects model failure %s without firing onEnd
	//
	// Go: only the error case exists (JS can throw undefined or false).
	t.Run("rejects model failure without firing onEnd", func(t *testing.T) {
		boom := errors.New("model failed")
		ends := 0
		_, err := tsp11Generate(t, &tsp11ErrModel{err: boom}, WorkflowAgent{OnEnd: func(context.Context, ai.OnFinishEvent) { ends++ }}, WorkflowGenerateOptions{MaxRetries: new(int)})
		if !errors.Is(err, boom) || ends != 0 {
			t.Fatalf("err %v, onEnd calls %d", err, ends)
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves unknown usage counts and token details
	t.Run("preserves unknown usage counts and token details", func(t *testing.T) {
		r := tsp11Resp(types.FinishReasonStop, tsp11Text("Answer"))
		r.Usage = types.Usage{}
		got, err := tsp11Generate(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{r}}}, WorkflowAgent{}, WorkflowGenerateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		core := tsp11Core(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{r}}}, nil)
		if !reflect.DeepEqual(got.Usage, core.TotalUsage) || got.Usage.TotalTokens != nil || got.Steps[0].Usage.TotalTokens != nil {
			t.Fatalf("usage %+v, core %+v", got.Usage, core.TotalUsage)
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > retains metadata with opt-in bodies and omits them by default
	t.Run("retains metadata with opt-in bodies and omits them by default", func(t *testing.T) {
		script := func() *tsp11GenModel {
			return &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{tsp11Resp(types.FinishReasonStop)}}}
		}
		res, err := tsp11Generate(t, script(), WorkflowAgent{}, WorkflowGenerateOptions{Include: &ai.IncludeOptions{RequestBody: true, ResponseBody: true, RequestMessages: true}})
		if err != nil {
			t.Fatal(err)
		}
		st := res.Steps[0]
		if st.Request.Body != "request-body" || len(st.Request.Messages) != 1 || st.Request.Messages[0].Role != types.RoleUser || tsp11TextOf(st.Request.Messages[0]) != "Find the weather." {
			t.Fatalf("request = %+v", st.Request)
		}
		if st.Response.ID != "response-id" || !st.Response.Timestamp.Equal(time.Unix(0, 0)) || st.Response.ModelID != "response-model" ||
			!reflect.DeepEqual(st.Response.Headers, map[string]string{"x-fixture": "value"}) || st.Response.Body != "response-body" {
			t.Fatalf("response = %+v", st.Response)
		}
		omitted, err := tsp11Generate(t, script(), WorkflowAgent{}, WorkflowGenerateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if omitted.Steps[0].Request.Body != nil || omitted.Steps[0].Response.Body != nil {
			t.Fatalf("bodies kept by default: %+v / %+v", omitted.Steps[0].Request, omitted.Steps[0].Response)
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > uses per-call output overrides
	t.Run("uses per-call output overrides", func(t *testing.T) {
		res, err := tsp11Generate(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{tsp11Resp(types.FinishReasonStop, tsp11Text("Plain"))}}},
			WorkflowAgent{Output: ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{Schema: schema.NewSimpleJSONSchema(tsp9bObjectSchema(map[string]interface{}{"value": map[string]interface{}{"type": "number"}}))})},
			WorkflowGenerateOptions{Output: ai.TextOutput()})
		if err != nil || res.Output != "Plain" {
			t.Fatalf("output %#v, err %v", res.Output, err)
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > retains invalid calls and tool errors, then continues
	t.Run("retains invalid calls and tool errors, then continues", func(t *testing.T) {
		bad := tsp11LookupCall
		bad.Input = `{"city":123}`
		res, err := tsp11Generate(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{
			tsp11Resp(types.FinishReasonToolCalls, bad), tsp11Resp(types.FinishReasonStop, tsp11Text("Done"))}}}, WorkflowAgent{Tools: []types.Tool{tsp11LookupTool(nil)}}, WorkflowGenerateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		first := res.Steps[0].ToolCalls
		if len(first) != 1 || !first[0].Invalid || !first[0].Dynamic {
			t.Fatalf("tool calls = %+v", first)
		}
		var all []types.ContentPart
		for _, s := range res.Steps {
			all = append(all, s.Content...)
		}
		if got := tsp11Types(all); !reflect.DeepEqual(got, []string{"tool-call", "tool-error", "text"}) {
			t.Fatalf("content types = %v", got)
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > rejects an already-aborted invocation before model dispatch
	t.Run("rejects an already-aborted invocation before model dispatch", func(t *testing.T) {
		m := &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{tsp11Resp(types.FinishReasonStop)}}}
		ag, err := NewWorkflowAgent(WorkflowAgent{Model: m})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := ag.GenerateWithOptions(ctx, WorkflowGenerateOptions{Prompt: "p"}); err == nil || len(m.opts) != 0 {
			t.Fatalf("err %v, model calls %d", err, len(m.opts))
		}
	})

	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > preserves an already-aborted constructor signal reason
	//
	// Go: the abort signal is the call's context; its cancel cause is the reason.
	t.Run("preserves an already-aborted constructor signal reason", func(t *testing.T) {
		m := &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{tsp11Resp(types.FinishReasonStop)}}}
		ag, err := NewWorkflowAgent(WorkflowAgent{Model: m})
		if err != nil {
			t.Fatal(err)
		}
		reason := errors.New("cancelled by caller")
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(reason)
		if _, err := ag.GenerateWithOptions(ctx, WorkflowGenerateOptions{Prompt: "p"}); !errors.Is(err, reason) || len(m.opts) != 0 {
			t.Fatalf("err %v, model calls %d", err, len(m.opts))
		}
	})
}

func tsp11JSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// tsp11NoApproval clears the "not-applicable" approval status core stamps on
// tool results; the workflow result leaves it empty (TS has no such field).
func tsp11NoApproval(in []types.ToolResult) []types.ToolResult {
	out := append([]types.ToolResult(nil), in...)
	for i := range out {
		if out[i].ApprovalStatus == "not-applicable" {
			out[i].ApprovalStatus = ""
		}
	}
	return out
}
