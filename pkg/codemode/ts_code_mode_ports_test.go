package codemode

import (
	"context"
	"encoding/json"
	"iter"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Round 19 ports of TS code-mode cases that had no Go test of the same
// assertions. Schemas are the JSON a zod object renders to, keys in the TS
// declaration order.

func tsPortSchema(t *testing.T, raw string) *schema.OrderedSchema {
	t.Helper()
	s, err := schema.NewOrderedSchema([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TS: packages/code-mode/src/approval-continuation.test.ts :: code-mode approval continuations > supports callback approval without interrupting
func TestTSCodeModeCallbackApprovalWithoutInterrupting(t *testing.T) {
	var executed atomic.Int32
	tools := ToolSet{"sensitive": {
		Name:          "sensitive",
		Parameters:    map[string]interface{}{"type": "object", "required": []interface{}{"value"}, "properties": map[string]interface{}{"value": map[string]interface{}{"type": "number"}}},
		NeedsApproval: true,
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			executed.Add(1)
			return input["value"].(float64) * 2, nil
		},
	}}
	got, err := RunCodeMode(context.Background(), RunInput{
		JS:    "return await tools.sensitive({ value: 2 });",
		Tools: tools,
		Options: &Options{Approval: &ApprovalOptions{
			OnApprovalRequired: func(context.Context, ApprovalRequest) (ApprovalDecision, error) { return Approved(), nil },
		}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertDeepEqual(t, got, float64(4))
	if n := executed.Load(); n != 1 {
		t.Fatalf("execute called %d times, want 1", n)
	}
}

// TS: packages/code-mode/src/exceptions.test.ts :: exceptions and serialization > omits undefined object properties from host tool outputs
//
// Go idiom: a nil map value is JSON null, so the TS `undefined` property is
// an unset (nil pointer, omitempty) struct field, which encoding/json omits
// the way JSON.stringify omits undefined.
// TS: packages/code-mode/src/exceptions.test.ts :: exceptions and serialization > omits undefined object properties from host tool outputs
func TestTSCodeModeOmitsUnsetPropertiesFromHostToolOutputs(t *testing.T) {
	type concept struct {
		Name                  string  `json:"name"`
		RecommendedNextAction *string `json:"recommendedNextAction,omitempty"`
	}
	open := "open"
	tools := ToolSet{"catalog": {
		Name:       "catalog",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return struct {
				Concepts []concept `json:"concepts"`
			}{[]concept{{"first", &open}, {"second", nil}}}, nil
		},
	}}
	got, err := RunCodeMode(context.Background(), RunInput{JS: "return await tools.catalog({});", Tools: tools})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertDeepEqual(t, got, map[string]interface{}{"concepts": []interface{}{
		map[string]interface{}{"name": "first", "recommendedNextAction": "open"},
		map[string]interface{}{"name": "second"},
	}})
}

// TS: packages/code-mode/src/tool-invocation.test.ts :: AI SDK tool bridge > exports a serializable direct tool call marker
func TestTSCodeModeDirectToolCallMarker(t *testing.T) {
	if ai.DirectToolCall != "AI_SDK_DIRECT_TOOL_CALL" {
		t.Fatalf("DirectToolCall = %q", ai.DirectToolCall)
	}
	raw, err := json.Marshal(ai.DirectToolCall)
	if err != nil || string(raw) != `"AI_SDK_DIRECT_TOOL_CALL"` {
		t.Fatalf("json = %s, %v", raw, err)
	}
}

// TS: packages/code-mode/src/tool-invocation.test.ts :: AI SDK tool bridge > calls an AI SDK tool with validated input
func TestTSCodeModeCallsToolWithValidatedInput(t *testing.T) {
	var calls atomic.Int32
	tools := ToolSet{"add": {
		Name: "add",
		Parameters: map[string]interface{}{
			"type": "object", "required": []interface{}{"a", "b"},
			"properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}, "b": map[string]interface{}{"type": "number"}},
		},
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			calls.Add(1)
			return map[string]interface{}{"sum": input["a"].(float64) + input["b"].(float64)}, nil
		},
	}}
	got, err := RunCodeMode(context.Background(), RunInput{JS: "return await tools.add({ a: 1, b: 2 });", Tools: tools})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertDeepEqual(t, got, map[string]interface{}{"sum": float64(3)})
	if calls.Load() != 1 {
		t.Fatalf("add called %d times, want once", calls.Load())
	}
}

// TS: packages/code-mode/src/tool-invocation.test.ts :: AI SDK tool bridge > uses the final output from async iterable tools
//
// Go idiom: an async generator tool is types.StreamingExecutor (an iter.Seq2).
// TS: packages/code-mode/src/tool-invocation.test.ts :: AI SDK tool bridge > uses the final output from async iterable tools
func TestTSCodeModeUsesFinalOutputFromStreamingTools(t *testing.T) {
	tools := ToolSet{"stream": {
		Name:       "stream",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: types.StreamingExecutor(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
			return func(yield func(interface{}, error) bool) {
				if !yield(map[string]interface{}{"step": 1}, nil) {
					return
				}
				yield(map[string]interface{}{"step": 2}, nil)
			}
		}),
	}}
	got, err := RunCodeMode(context.Background(), RunInput{JS: "return await tools.stream({});", Tools: tools})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertDeepEqual(t, got, map[string]interface{}{"step": float64(2)})
}

func tsPortAddTool() types.Tool {
	return types.Tool{
		Name: "add",
		Parameters: map[string]interface{}{
			"type": "object", "required": []interface{}{"a", "b"},
			"properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}, "b": map[string]interface{}{"type": "number"}},
		},
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"sum": input["a"].(float64) + input["b"].(float64)}, nil
		},
	}
}

// TS: packages/code-mode/src/tool-invocation.test.ts :: AI SDK tool bridge > late-binds host tools through generateText
func TestTSCodeModeLateBindsHostToolsThroughGenerateText(t *testing.T) {
	codeMode := CodeModeTool(ToolCallerOptions{})
	codeMode.Name = "code_mode" // TS: the key the test registers the tool under
	add := tsPortAddTool()
	model := &testutil.MockLanguageModel{}
	model.DoGenerateFunc = func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
		var names []string
		for _, tl := range opts.Tools {
			names = append(names, tl.Name)
		}
		if strings.Join(names, ",") != "code_mode" {
			t.Errorf("model tools = %v, want [code_mode]", names)
		}
		return &types.GenerateResult{
			FinishReason: types.FinishReasonToolCalls,
			ToolCalls: []types.ToolCall{{
				ID: "code-call", ToolName: "code_mode",
				Arguments: map[string]interface{}{"js": "return await tools.add({ a: 4, b: 6 });"},
			}},
		}, nil
	}
	result, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:                   model,
		Prompt:                  "Add the numbers.",
		Tools:                   []types.Tool{codeMode, add},
		ExperimentalToolCallers: ai.ExperimentalToolCallers{"add": {codeMode.Name}},
		StopWhen:                []ai.StopCondition{ai.IsStepCount(1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ToolResults) == 0 {
		t.Fatalf("no tool results")
	}
	assertDeepEqual(t, result.ToolResults[0].Result, map[string]interface{}{"sum": float64(10)})
}

// TS: packages/code-mode/src/tool-invocation.test.ts :: AI SDK tool bridge > announces changed tools in conversation while keeping the model tool stable
func TestTSCodeModeAnnouncesChangedToolsInConversation(t *testing.T) {
	var descriptions []string
	var prompts []string
	model := &testutil.MockLanguageModel{}
	model.DoGenerateFunc = func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
		descriptions = append(descriptions, opts.Tools[0].Description)
		prompts = append(prompts, marshalPromptForTest(t, opts.Prompt))
		return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
	}
	codeMode := CodeModeTool(ToolCallerOptions{ToolDiscovery: ToolDiscoveryConversation})
	lookup := types.Tool{
		Name: "lookup", Description: "Look up a record.",
		Parameters: tsPortSchema(t, `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`),
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"id": input["id"]}, nil
		},
	}
	first, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: model, Prompt: "Look up record one.",
		Tools:                   []types.Tool{codeMode, lookup},
		ExperimentalToolCallers: ai.ExperimentalToolCallers{"lookup": {codeMode.Name}},
		StopWhen:                []ai.StopCondition{ai.IsStepCount(1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	lookup2 := types.Tool{
		Name: "lookup", Description: "Look up a record by id and region.",
		Parameters: tsPortSchema(t, `{"type":"object","properties":{"id":{"type":"string"},"region":{"type":"string"}},"required":["id","region"]}`),
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"id": input["id"], "region": input["region"]}, nil
		},
	}
	user := func(s string) types.Message {
		return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: s}}}
	}
	messages := append([]types.Message{user("Look up record one.")}, first.ResponseMessages...)
	messages = append(messages, user("Look up record two in us-east."))
	if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: model, Messages: messages,
		Tools:                   []types.Tool{codeMode, lookup2},
		ExperimentalToolCallers: ai.ExperimentalToolCallers{"lookup": {codeMode.Name}},
		StopWhen:                []ai.StopCondition{ai.IsStepCount(1)},
	}); err != nil {
		t.Fatal(err)
	}
	if len(descriptions) != 2 || len(prompts) != 2 {
		t.Fatalf("model calls = %d", len(descriptions))
	}
	if descriptions[0] != descriptions[1] {
		t.Errorf("model tool description changed between calls:\n%q\n%q", descriptions[0], descriptions[1])
	}
	if strings.Contains(descriptions[0], "lookup") {
		t.Errorf("model tool description mentions lookup: %q", descriptions[0])
	}
	if !strings.Contains(prompts[0], "Code mode capability update.") || !strings.Contains(prompts[0], "lookup: (input: { id: string; })") {
		t.Errorf("first prompt lacks the capability update: %s", prompts[0])
	}
	if n := strings.Count(prompts[1], "Code mode capability update"); n != 1 {
		t.Errorf("second prompt has %d capability updates, want 1", n)
	}
	if !strings.Contains(prompts[1], "lookup: (input: { id: string; region: string; })") {
		t.Errorf("second prompt lacks the changed lookup signature: %s", prompts[1])
	}
}

// TS: packages/code-mode/src/tool-prompt.test.ts :: code mode prompt > includes TypeScript signatures and examples for provided tools
//
// The tools are an ordered slice and the schemas ordered, so the catalog
// follows TS declaration order (a Go map has none).
// TS: packages/code-mode/src/tool-prompt.test.ts :: code mode prompt > includes TypeScript signatures and examples for provided tools
func TestTSCodeModePromptIncludesSignaturesAndExamples(t *testing.T) {
	search := types.Tool{
		Name:         "search",
		Description:  "Search indexed documents.",
		Parameters:   tsPortSchema(t, `{"type":"object","properties":{"query":{"type":"string","description":"Search query"},"limit":{"type":"integer"},"mode":{"type":"string","enum":["web","files"]}},"required":["query","mode"]}`),
		OutputSchema: tsPortSchema(t, `{"type":"object","properties":{"results":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"title":{"type":"string"},"score":{"type":"number"}},"required":["id","title","score"]}}},"required":["results"]}`),
		InputExamples: []types.ToolInputExample{{
			Input: map[string]interface{}{"query": "incident response notes", "limit": 5, "mode": "files"},
		}},
		Execute: noopExecute,
	}
	summarize := types.Tool{
		Name:         "summarize",
		Description:  "Summarize text.",
		Parameters:   tsPortSchema(t, `{"type":"object","properties":{"text":{"type":"string"},"bullets":{"type":"boolean"}},"required":["text"]}`),
		OutputSchema: tsPortSchema(t, `{"type":"object","properties":{"summary":{"type":"string"},"bullets":{"type":"array","items":{"type":"string"}}},"required":["summary"]}`),
		Execute:      noopExecute,
	}
	got := createCodeModeToolWithDiscovery([]types.Tool{search, summarize}, Options{}, ToolDiscoveryDescription).Description
	want := disabledFetchPrefix + "\n" +
		"```ts\n" +
		"declare const tools: {\n" +
		"  /** Search indexed documents. */\n" +
		"  search: (input: {\n" +
		"    /** Search query */\n" +
		"    query: string;\n" +
		"    limit?: number;\n" +
		"    mode: \"web\" | \"files\";\n" +
		"  }) => Promise<{ results: { id: string; title: string; score: number; }[]; }>;\n" +
		"  /** Summarize text. */\n" +
		"  summarize: (input: { text: string; bullets?: boolean; }) => Promise<{ summary: string; bullets?: string[]; }>;\n" +
		"};\n" +
		"```\n" +
		"\n" +
		"Tool call examples:\n" +
		"```ts\n" +
		"const [search, summarize] = await Promise.all([\n" +
		"  tools.search({\"query\":\"incident response notes\",\"limit\":5,\"mode\":\"files\"}),\n" +
		"  tools.summarize({\"text\":\"string\",\"bullets\":true}),\n" +
		"]);\n" +
		"return {\n" +
		"  search: { results: search.results },\n" +
		"  summarize: { summary: summarize.summary },\n" +
		"};\n" +
		"```"
	if got != want {
		t.Fatalf("mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	assertWordCountAtMost(t, got, 140)
}

// TS: packages/code-mode/src/tool-prompt.test.ts :: code mode prompt > renders bracket access examples for tool names that are not valid identifiers
func TestTSCodeModePromptBracketAccessForNonIdentifierNames(t *testing.T) {
	tool := types.Tool{
		Name:         "web-search",
		Parameters:   tsPortSchema(t, `{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`),
		OutputSchema: tsPortSchema(t, `{"type":"object","properties":{"urls":{"type":"array","items":{"type":"string"}}},"required":["urls"]}`),
		Execute:      noopExecute,
	}
	got := createCodeModeToolWithDiscovery([]types.Tool{tool}, Options{}, ToolDiscoveryDescription).Description
	want := disabledFetchPrefix + "\n" +
		"```ts\n" +
		"declare const tools: {\n" +
		"  \"web-search\": (input: { q: string; }) => Promise<{ urls: string[]; }>;\n" +
		"};\n" +
		"```\n" +
		"\n" +
		"Tool call examples:\n" +
		"```ts\n" +
		"const result = await tools[\"web-search\"]({\"q\":\"string\"});\n" +
		"return { urls: result.urls };\n" +
		"```"
	if got != want {
		t.Fatalf("mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	assertWordCountAtMost(t, got, 90)
}

// TS: packages/code-mode/src/tool-prompt.test.ts :: code mode prompt > renders nested JSON-schema shapes for non-Zod tools
func TestTSCodeModePromptNestedJSONSchemaShapes(t *testing.T) {
	tool := types.Tool{
		Name:         "report",
		Parameters:   tsPortSchema(t, `{"type":"object","required":["items","metadata"],"properties":{"items":{"type":"array","items":{"type":"object","required":["id"],"properties":{"id":{"type":"string"},"score":{"type":"number"}}}},"metadata":{"type":"object","additionalProperties":{"type":"string"}}}}`),
		OutputSchema: tsPortSchema(t, `{"type":"object","required":["accepted","ids"],"properties":{"accepted":{"type":"boolean"},"ids":{"type":"array","items":{"type":"string"}}}}`),
		Execute:      noopExecute,
	}
	got := createCodeModeToolWithDiscovery([]types.Tool{tool}, Options{}, ToolDiscoveryDescription).Description
	want := disabledFetchPrefix + "\n" +
		"```ts\n" +
		"declare const tools: {\n" +
		"  report: (input: { items: { id: string; score?: number; }[]; metadata: Record<string, string>; }) => Promise<{ accepted: boolean; ids: string[]; }>;\n" +
		"};\n" +
		"```\n" +
		"\n" +
		"Tool call examples:\n" +
		"```ts\n" +
		"const result = await tools.report({\"items\":[{\"id\":\"string\",\"score\":1}],\"metadata\":{}});\n" +
		"return { accepted: result.accepted };\n" +
		"```"
	if got != want {
		t.Fatalf("mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	assertWordCountAtMost(t, got, 100)
}
