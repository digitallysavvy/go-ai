package workflow

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// tsp11Model replays one scripted stream per DoStream call and records the
// options of every call (TS mocks modelCallIterator; Go reads the next model
// call's prompt where TS reads iterator.next's argument).
type tsp11Model struct {
	wfMockModel
	mu    sync.Mutex
	steps [][]provider.StreamChunk
	calls []*provider.GenerateOptions
}

func (m *tsp11Model) DoStream(_ context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := len(m.calls)
	m.calls = append(m.calls, opts)
	if i >= len(m.steps) {
		i = len(m.steps) - 1
	}
	return testutil.NewMockTextStream(m.steps[i]), nil
}

func tsp11Finish(reason types.FinishReason) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: reason}
}

func tsp11Done() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "t"}, {Type: provider.ChunkTypeText, ID: "t", Text: "done"}, {Type: provider.ChunkTypeTextEnd, ID: "t"},
		tsp11Finish(types.FinishReasonStop),
	}
}

func tsp11Call(id, name, raw string, providerExecuted bool) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: name, RawArguments: raw, ProviderExecuted: providerExecuted}}
}

// tsp11DynamicCall is a provider-executed call of a tool the caller did not
// define (TS passes such a call to the loop as is; Go's parse step accepts it
// as a dynamic provider-executed call, as TS parseToolCall does).
func tsp11DynamicCall(id, name, raw string) provider.StreamChunk {
	c := tsp11Call(id, name, raw, true)
	c.ToolCall.Dynamic = true
	return c
}

func tsp11Result(id, name string, result interface{}) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: id, ToolName: name, Result: result, ProviderExecuted: true}}
}

// tsp11AllToolResults collects the tool-result parts of every message of a
// model call's prompt (provider-executed results live in the assistant
// message, local ones in the tool message).
func tsp11AllToolResults(prompt []types.Message) []types.ToolResultContent {
	var out []types.ToolResultContent
	for _, m := range prompt {
		for _, p := range m.Content {
			if r, ok := p.(types.ToolResultContent); ok {
				out = append(out, r)
			}
		}
	}
	return out
}

func tsp11Run(t *testing.T, a WorkflowAgent, opts WorkflowStreamOptions) (*WorkflowStreamResult, *tsp9bWritable) {
	t.Helper()
	ag, err := NewWorkflowAgent(a)
	if err != nil {
		t.Fatal(err)
	}
	w := &tsp9bWritable{}
	opts.Writable = w
	if opts.Messages == nil && opts.Prompt == "" {
		opts.Messages = tsp9bTestPrompt
	}
	return tsp9bStreamRun(t, context.Background(), ag, opts), w
}

func TestTSPortCore11_WorkflowAgentProviderExecutedTools(t *testing.T) {
	localCalls := 0
	local := types.Tool{Name: "localTool", Description: "A local tool", Parameters: tsp9bObjectSchema(map[string]interface{}{}),
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			localCalls++
			return map[string]interface{}{"local": "result"}, nil
		}}
	// Go: a step whose calls are all provider-executed and answered does not
	// continue the loop (TS mocks the iterator into a second step); the
	// results the model would see are those of the result's conversation.
	results := func(r *WorkflowStreamResult) []types.ToolResultContent {
		return tsp11AllToolResults(r.Messages())
	}

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should skip local execution for provider-executed tools
	t.Run("should skip local execution for provider-executed tools", func(t *testing.T) {
		localCalls = 0
		m := &tsp11Model{steps: [][]provider.StreamChunk{
			{tsp11DynamicCall("provider-call-id", "WebSearch", `{"query":"test query"}`), tsp11Result("provider-call-id", "WebSearch", "Search results for: test query"), tsp11Finish(types.FinishReasonToolCalls)},
			tsp11Done()}}
		r, _ := tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{local}}, WorkflowStreamOptions{})
		if localCalls != 0 {
			t.Fatalf("local tool ran %d times", localCalls)
		}
		res := results(r)
		if len(res) != 1 || res[0].ToolCallID != "provider-call-id" || res[0].ToolName != "WebSearch" ||
			res[0].Output == nil || res[0].Output.Type != types.ToolResultOutputText || res[0].Output.Value != "Search results for: test query" {
			t.Fatalf("second call tool results = %+v", res)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should defer missing results for provider tools that support them
	t.Run("should defer missing results for provider tools that support them", func(t *testing.T) {
		m := &tsp11Model{steps: [][]provider.StreamChunk{
			{tsp11Call("program-call", "program", `{"code":"run()"}`, true), tsp11Finish(types.FinishReasonToolCalls)},
			append([]provider.StreamChunk{tsp11Result("program-call", "program", map[string]interface{}{"status": "ok"})}, tsp11Done()...)}}
		var warned []string
		ai.SetLogWarnings(func(o ai.LogWarningsOptions) {
			for _, w := range o.Warnings {
				warned = append(warned, w.Message)
			}
		})
		t.Cleanup(func() { ai.SetLogWarnings(nil) })
		_, _ = tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{{Name: "program", ProviderExecuted: true, SupportsDeferredResults: true,
			Parameters: tsp9bObjectSchema(map[string]interface{}{"code": map[string]interface{}{"type": "string"}})}}}, WorkflowStreamOptions{})
		// TS iterator.next([]): the loop continues with no tool results for
		// the pending call; the second model call is that continuation.
		if len(m.calls) != 2 {
			t.Fatalf("model calls = %d, want 2 (the loop continues for the deferred call)", len(m.calls))
		}
		if res := tsp11AllToolResults(m.calls[1].Prompt.Messages); len(res) != 0 {
			t.Fatalf("the continuation prompt carries tool results %+v, want none", res)
		}
		if len(warned) != 0 {
			t.Fatalf("warnings = %v, want none for a deferred provider tool", warned)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should use toModelOutput for provider-executed tool results while preserving raw output
	t.Run("should use toModelOutput for provider-executed tool results while preserving raw output", func(t *testing.T) {
		raw := map[string]interface{}{"public": "provider result", "secret": "hide me"}
		input := map[string]interface{}{"query": "test query"}
		var seen []types.ToModelOutputOptions
		tl := types.Tool{Name: "WebSearch", Description: "A provider-executed tool",
			Parameters: tsp9bObjectSchema(map[string]interface{}{"query": map[string]interface{}{"type": "string"}}),
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				t.Error("execute ran for a provider-executed call")
				return nil, nil
			},
			ToModelOutput: func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
				seen = append(seen, o)
				return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "model sees: " + o.Output.(map[string]interface{})["public"].(string)}, nil
			}}
		result := tsp11Result("provider-call-id", "WebSearch", raw)
		result.ToolResult.ProviderMetadata = map[string]interface{}{"openai": map[string]interface{}{"itemId": "provider-result-item"}}
		m := &tsp11Model{steps: [][]provider.StreamChunk{
			{tsp11Call("provider-call-id", "WebSearch", `{"query":"test query"}`, true), result, tsp11Finish(types.FinishReasonToolCalls)},
			tsp11Done()}}
		r, _ := tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}}, WorkflowStreamOptions{})
		if len(seen) != 1 || seen[0].ToolCallID != "provider-call-id" || !reflect.DeepEqual(seen[0].Input, input) || !reflect.DeepEqual(seen[0].Output, raw) {
			t.Fatalf("toModelOutput calls = %+v", seen)
		}
		res := results(r)
		if len(res) != 1 || res[0].ToolCallID != "provider-call-id" || res[0].ToolName != "WebSearch" ||
			res[0].Output == nil || res[0].Output.Type != types.ToolResultOutputText || res[0].Output.Value != "model sees: provider result" {
			t.Fatalf("second call tool results = %+v", res)
		}
		if !reflect.DeepEqual(res[0].ProviderOptions, map[string]interface{}{"openai": map[string]interface{}{"itemId": "provider-result-item"}}) {
			t.Fatalf("provider options = %+v (metadata %s)", res[0].ProviderOptions, res[0].ProviderMetadata)
		}
		steps := r.Steps()
		if len(steps) == 0 || len(steps[0].ToolResults) != 1 {
			t.Fatalf("steps = %+v", steps)
		}
		tr := steps[0].ToolResults[0]
		if tr.ToolCallID != "provider-call-id" || tr.ToolName != "WebSearch" || !reflect.DeepEqual(tr.Input, input) || !reflect.DeepEqual(tr.Result, raw) {
			t.Fatalf("step tool result = %+v", tr)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should handle mixed provider-executed and local tools
	t.Run("should handle mixed provider-executed and local tools", func(t *testing.T) {
		localCalls = 0
		providerResult := map[string]interface{}{"searchResults": []interface{}{"result1", "result2"}}
		m := &tsp11Model{steps: [][]provider.StreamChunk{
			{tsp11Call("local-call-id", "localTool", `{}`, false), tsp11DynamicCall("provider-call-id", "WebSearch", `{"query":"test"}`),
				tsp11Result("provider-call-id", "WebSearch", providerResult), tsp11Finish(types.FinishReasonToolCalls)},
			tsp11Done()}}
		r, _ := tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{local}}, WorkflowStreamOptions{})
		if localCalls != 1 {
			t.Fatalf("local tool ran %d times, want 1", localCalls)
		}
		res := results(r)
		if len(res) != 2 {
			t.Fatalf("second call tool results = %+v", res)
		}
		byID := map[string]types.ToolResultContent{}
		for _, r := range res {
			byID[r.ToolCallID] = r
		}
		l, p := byID["local-call-id"], byID["provider-call-id"]
		if l.ToolName != "localTool" || l.Output == nil || l.Output.Type != types.ToolResultOutputJSON || !reflect.DeepEqual(l.Output.Value, map[string]interface{}{"local": "result"}) {
			t.Fatalf("local result = %+v", l)
		}
		if p.ToolName != "WebSearch" || p.Output == nil || p.Output.Type != types.ToolResultOutputJSON || !reflect.DeepEqual(p.Output.Value, providerResult) {
			t.Fatalf("provider result = %+v", p)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should handle provider-executed tool errors with isError flag
	t.Run("should handle provider-executed tool errors with isError flag", func(t *testing.T) {
		isErr := true
		failed := tsp11Result("provider-call-id", "WebSearch", "Search failed: Rate limit exceeded")
		failed.ToolResult.IsError = &isErr
		failed.ToolResult.Error = errors.New("Search failed: Rate limit exceeded")
		m := &tsp11Model{steps: [][]provider.StreamChunk{
			{tsp11DynamicCall("provider-call-id", "WebSearch", `{"query":"test query"}`), failed, tsp11Finish(types.FinishReasonToolCalls)},
			tsp11Done()}}
		r, w := tsp11Run(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{})
		res := results(r)
		if len(res) != 1 || res[0].ToolCallID != "provider-call-id" || res[0].ToolName != "WebSearch" ||
			res[0].Output == nil || res[0].Output.Type != types.ToolResultOutputErrorJSON || res[0].Output.Value != "Search failed: Rate limit exceeded" {
			t.Fatalf("second call tool results = %+v (output %+v)", res, tsp10Output(res))
		}
		found := false
		for _, p := range w.parts {
			if p.Type == provider.ChunkTypeToolResult && p.ToolResult != nil && p.ToolResult.Error != nil && p.ToolResult.ToolCallID == "provider-call-id" &&
				p.ToolResult.ToolName == "WebSearch" && tsp10ErrText(p) == "Search failed: Rate limit exceeded" {
				found = true
			}
		}
		if !found {
			t.Fatalf("writable has no tool-error for the provider call: %+v", w.parts)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should warn and return empty result when provider-executed tool result is missing
	t.Run("should warn and return empty result when provider-executed tool result is missing", func(t *testing.T) {
		var mu sync.Mutex
		var warned []string
		ai.SetLogWarnings(func(o ai.LogWarningsOptions) {
			mu.Lock()
			defer mu.Unlock()
			for _, w := range o.Warnings {
				warned = append(warned, w.Message)
			}
		})
		t.Cleanup(func() { ai.SetLogWarnings(nil) })
		m := &tsp11Model{steps: [][]provider.StreamChunk{
			{tsp11DynamicCall("missing-result-id", "WebSearch", `{"query":"test query"}`), tsp11Finish(types.FinishReasonToolCalls)},
			tsp11Done()}}
		r, _ := tsp11Run(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{})
		mu.Lock()
		defer mu.Unlock()
		var named, withID bool
		for _, w := range warned {
			named = named || strings.Contains(w, `Provider-executed tool "WebSearch"`)
			withID = withID || strings.Contains(w, "missing-result-id")
		}
		if !named || !withID {
			t.Fatalf("warnings = %v; steps %+v; msgs %+v", warned, r.Steps(), r.Messages())
		}
		res := results(r)
		if len(res) != 1 || res[0].ToolCallID != "missing-result-id" || res[0].ToolName != "WebSearch" ||
			res[0].Output == nil || res[0].Output.Type != types.ToolResultOutputText || res[0].Output.Value != "" {
			t.Fatalf("second call tool results = %+v (output %+v)", res, tsp10Output(res))
		}
	})
}
