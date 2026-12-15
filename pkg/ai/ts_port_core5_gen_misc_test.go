package ai

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of generate-text.test.ts cases that had no Go test yet (round 5).

type tsp5ModelCallCtxKey struct{}

// tsp5ModelCallCtxIntegration is the Go form of TS integrations
// .executeLanguageModelCall: the context it returns from
// OnLanguageModelCallStart is the one the model call runs in.
type tsp5ModelCallCtxIntegration struct {
	telemetry.NoopTelemetryIntegration
}

func (tsp5ModelCallCtxIntegration) OnLanguageModelCallStart(ctx context.Context, e telemetry.LanguageModelCallStartEvent) context.Context {
	return context.WithValue(ctx, tsp5ModelCallCtxKey{}, e.CallID)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > telemetry model-call context > should execute doGenerate inside executeLanguageModelCall context
func TestTSPortCore5_GenDoGenerateRunsInTelemetryModelCallContext(t *testing.T) {
	var captured interface{}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: &testutil.MockLanguageModel{ModelName: "mock-model-id", ProviderName: "mock-provider", DoGenerateFunc: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
			captured = ctx.Value(tsp5ModelCallCtxKey{})
			return r87cgenResult(r87cgenText("done")), nil
		}},
		Telemetry: &TelemetrySettings{IsEnabled: boolPtr(true), Integrations: []telemetry.TelemetryIntegration{tsp5ModelCallCtxIntegration{}}},
		Prompt:    "prompt", Internal: r87cgenIDs(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if captured != "test-telemetry-call-id" {
		t.Fatalf("model call context value = %v, want test-telemetry-call-id", captured)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > tools with custom schema > should contain tool calls
func TestTSPortCore5_GenToolsWithCustomSchema(t *testing.T) {
	custom := func(field string) map[string]interface{} {
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{field: map[string]interface{}{"type": "string"}}, "required": []interface{}{field}, "additionalProperties": false}
	}
	model := r87cgenModel(func(_ int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		r87cgenCheck(t, "tools", r87cgenToolsView(t, o.Tools), `[{"type":"function","name":"tool1","inputSchema":{"additionalProperties":false,"properties":{"value":{"type":"string"}},"required":["value"],"type":"object"}},{"type":"function","name":"tool2","inputSchema":{"additionalProperties":false,"properties":{"somethingElse":{"type":"string"}},"required":["somethingElse"],"type":"object"}}]`)
		r87cgenCheck(t, "toolChoice", r87cgenRaw(t, o.ToolChoice), `{"type":"required"}`)
		r87cgenCheck(t, "prompt", r87cgenPromptView(t, o.Prompt), `[{"role":"user","content":[{"type":"text","text":"test-input"}]}]`)
		return r87cgenResult(r87cgenCall("call-1", "tool1", `{ "value": "value" }`)), nil
	})
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: model, Prompt: "test-input", ToolChoice: types.RequiredToolChoice(),
		Tools:    []types.Tool{{Name: "tool1", Parameters: custom("value")}, {Name: "tool2", Parameters: custom("somethingElse")}},
		Internal: &InternalOptions{GenerateID: func() string { return "test-id" }, GenerateCallID: func() string { return "test-telemetry-call-id" }},
	})
	if err != nil {
		t.Fatal(err)
	}
	r87cgenCheck(t, "toolCalls", r87cgenToolCallsView(t, res.ToolCalls), `[{"input":{"value":"value"},"toolCallId":"call-1","toolName":"tool1","type":"tool-call"}]`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.toolCalls > should refine tool input before tool execution, outputs, and callbacks
func TestTSPortCore5_GenRefineToolInputBeforeExecutionOutputsAndCallbacks(t *testing.T) {
	var mu sync.Mutex
	var callEnds []LanguageModelCallEndEvent
	var starts []OnToolCallStartEvent
	var executed []map[string]interface{}
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			r := r87cgenToolCalls(r87cgenCall("call-1", "tool1", `{ "value": " raw " }`))
			return r, nil
		}),
		Tools: []types.Tool{r87cgenTool("tool1", func(in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			executed = append(executed, in)
			mu.Unlock()
			return "result:" + in["value"].(string), nil
		}, "value")},
		ExperimentalRefineToolInput: map[string]ToolInputRefiner{"tool1": func(_ context.Context, o ToolInputRefinementOptions) (map[string]interface{}, error) {
			return map[string]interface{}{"value": strings.TrimSpace(o.ToolCall.Arguments["value"].(string))}, nil
		}},
		OnLanguageModelCallEnd: func(_ context.Context, e LanguageModelCallEndEvent) { callEnds = append(callEnds, e) },
		OnToolExecutionStart:   func(_ context.Context, e OnToolCallStartEvent) { starts = append(starts, e) },
		Prompt:                 "test-input",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"value": "raw"}
	if len(executed) != 1 || !reflect.DeepEqual(executed[0], want) {
		t.Errorf("execute inputs = %v, want [%v]", executed, want)
	}
	if !reflect.DeepEqual(res.ToolCalls[0].Arguments, want) {
		t.Errorf("toolCalls[0].input = %v", res.ToolCalls[0].Arguments)
	}
	if !reflect.DeepEqual(res.ToolResults[0].Input, want) {
		t.Errorf("toolResults[0].input = %v", res.ToolResults[0].Input)
	}
	if len(callEnds) < 1 {
		t.Fatal("no model call end event")
	}
	r87cgenCheck(t, "model call end content", r87cgenContentView(t, callEnds[0].Content[:1]), `[{"input":{"value":"raw"},"toolCallId":"call-1","toolName":"tool1","type":"tool-call"}]`)
	if len(starts) < 1 || !reflect.DeepEqual(starts[0].ToolCall.Arguments, want) {
		t.Errorf("tool execution start events = %+v", starts)
	}
}

func tsp5TwoStepRun(t *testing.T) (*GenerateTextResult, OnFinishEvent) {
	t.Helper()
	tool := r87cgenTool("tool1", func(map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) { return "result1", nil }, "value")
	tool.Title = "Tool One"
	var onFinish OnFinishEvent
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(n int, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenTwoStepResponse(n)
		}),
		Tools: []types.Tool{tool}, Prompt: "test-input",
		Internal:      &InternalOptions{GenerateID: func() string { return "test-call-id" }, GenerateCallID: func() string { return "test-telemetry-call-id" }},
		OnFinishEvent: func(_ context.Context, e OnFinishEvent) { onFinish = e },
		StopWhen:      []StopCondition{IsStepCount(3)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return res, onFinish
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.stopWhen > 2 steps: initial, tool-result > callbacks > onFinish should send correct information
func TestTSPortCore5_GenStopWhenOnFinishEvent(t *testing.T) {
	_, e := tsp5TwoStepRun(t)
	if e.CallID != "test-telemetry-call-id" || e.FinishReason != types.FinishReasonStop || e.RawFinishReason != "stop" || e.StepNumber != 1 || e.StoppedBy != StoppedBy("model") || e.Text != "Hello, world!" ||
		e.Model.Provider != "mock-provider" || e.Model.ModelID != "mock-model-id" {
		t.Errorf("onFinish scalars = %+v", e)
	}
	r87cgenCheck(t, "content", r87cgenContentView(t, e.Content), `[{"input":{"value":"value"},"title":"Tool One","toolCallId":"call-1","toolName":"tool1","type":"tool-call"},{"dynamic":false,"input":{"value":"value"},"output":"result1","toolCallId":"call-1","toolName":"tool1","type":"tool-result"},{"text":"Hello, world!","type":"text"}]`)
	if len(e.DynamicToolCalls) != 0 || len(e.DynamicToolResults) != 0 || len(e.Files) != 0 || len(e.Sources) != 0 || len(e.Reasoning) != 0 || e.ReasoningText != "" || e.ProviderMetadata != nil {
		t.Errorf("onFinish empty collections = %+v", e)
	}
	r87cgenCheck(t, "staticToolCalls", r87cgenToolCallsView(t, e.StaticToolCalls), `[{"input":{"value":"value"},"title":"Tool One","toolCallId":"call-1","toolName":"tool1","type":"tool-call"}]`)
	r87cgenCheck(t, "staticToolResults", r87cgenToolResultsView(t, e.StaticToolResults), `[{"dynamic":false,"input":{"value":"value"},"output":"result1","toolCallId":"call-1","toolName":"tool1","type":"tool-result"}]`)
	r87cgenCheck(t, "toolCalls", r87cgenToolCallsView(t, e.ToolCalls), `[{"input":{"value":"value"},"title":"Tool One","toolCallId":"call-1","toolName":"tool1","type":"tool-call"}]`)
	r87cgenCheck(t, "toolResults", r87cgenToolResultsView(t, e.ToolResults), `[{"dynamic":false,"input":{"value":"value"},"output":"result1","toolCallId":"call-1","toolName":"tool1","type":"tool-result"}]`)
	r87cgenCheck(t, "responseMessages", r87cgenMessagesView(t, e.ResponseMessages), r87cgenTwoStepMessages)
	r87cgenCheck(t, "steps", r87cgenStepsView(t, e.Steps), "["+r87cgenSprintf(r87cgenTwoStepStep0, `"title":"Tool One",`, "{}")+","+r87cgenSprintf(r87cgenTwoStepStep1, "{}")+"]")
	r87cgenCheck(t, "finalStep", r87cgenStepView(t, e.FinalStep), r87cgenSprintf(r87cgenTwoStepStep1, "{}"))
	if e.Response.ID != "test-id-2-from-model" || e.Response.ModelID != "test-response-model-id" || e.Response.Timestamp.UnixMilli() != 10000 ||
		!reflect.DeepEqual(e.Response.Headers, map[string]string{"custom-response-header": "response-header-value"}) {
		t.Errorf("onFinish response = %+v", e.Response)
	}
	if e.Request.Body != nil || e.Request.Messages != nil {
		t.Errorf("onFinish request = %+v", e.Request)
	}
	if rc, ok := e.RuntimeContext.(map[string]interface{}); e.RuntimeContext != nil && (!ok || len(rc) != 0) {
		t.Errorf("onFinish runtimeContext = %v, want {}", e.RuntimeContext)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.stopWhen > 2 steps: initial, tool-result > onFinishResult should expose deprecated AI SDK 6 final-step properties
func TestTSPortCore5_GenStopWhenOnFinishDeprecatedFinalStepProperties(t *testing.T) {
	res, e := tsp5TwoStepRun(t)
	f := res.FinalStep
	if !reflect.DeepEqual(e.Reasoning, f.Reasoning) || e.ReasoningText != f.ReasoningText || !reflect.DeepEqual(e.ProviderMetadata, f.ProviderMetadata) {
		t.Errorf("reasoning / providerMetadata differ from the final step: %+v", e)
	}
	if e.Request.Body != f.Request.Body || !reflect.DeepEqual(e.Request.Messages, f.Request.Messages) || e.Request.URL != f.Request.URL {
		t.Errorf("request %+v != final step request %+v", e.Request, f.Request)
	}
	if e.Response.ID != f.Response.ID || e.Response.ModelID != f.Response.ModelID || !e.Response.Timestamp.Equal(f.Response.Timestamp) || !reflect.DeepEqual(e.Response.Headers, f.Response.Headers) {
		t.Errorf("response %+v != final step response %+v", e.Response, f.Response)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.stopWhen > 2 stop conditions > stopConditionCalls should be called for each stop condition
func TestTSPortCore5_GenStopConditionCallsSnapshot(t *testing.T) {
	type call struct {
		number int
		steps  []types.StepResult
	}
	var calls []call
	tool := r87cgenTool("tool1", func(map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) { return "result1", nil }, "value")
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(n int, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenTwoStepResponse(n)
		}),
		Tools: []types.Tool{tool}, Prompt: "test-input",
		Internal: &InternalOptions{GenerateID: func() string { return "test-call-id" }, GenerateCallID: func() string { return "test-telemetry-call-id" }},
		StopWhen: []StopCondition{
			func(s StopConditionState) string { calls = append(calls, call{0, s.Steps}); return "" },
			func(s StopConditionState) string { calls = append(calls, call{1, s.Steps}); return "stop" },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].number != 0 || calls[1].number != 1 {
		t.Fatalf("stop condition calls = %+v", calls)
	}
	want := "[" + r87cgenSprintf(r87cgenTwoStepStep0, "", "{}") + "]"
	for _, c := range calls {
		r87cgenCheck(t, "steps seen by stop condition", r87cgenStepsView(t, c.steps), want)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.repairToolCall > should use the repaired tool call
func TestTSPortCore5_GenRepairToolCallIsUsed(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenResult(r87cgenCall("call-1", "tool1", `{ "value": broken`)), nil
		}),
		Tools: []types.Tool{r87cgenTool("tool1", func(in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return "result-" + in["value"].(string), nil
		}, "value")},
		Prompt: "test-input",
		RepairToolCall: func(_ context.Context, o ToolCallRepairOptions) (*types.ToolCall, error) {
			c := o.ToolCall
			c.RawArguments = `{ "value": "repaired" }`
			return &c, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "call-1" || res.ToolCalls[0].ToolName != "tool1" || !reflect.DeepEqual(res.ToolCalls[0].Arguments, map[string]interface{}{"value": "repaired"}) {
		t.Errorf("toolCalls = %+v", res.ToolCalls)
	}
	if len(res.ToolResults) != 1 || res.ToolResults[0].Result != "result-repaired" {
		t.Errorf("toolResults = %+v", res.ToolResults)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.activeTools > should filter available tools to only the ones in activeTools
func TestTSPortCore5_GenActiveToolsFilterModelTools(t *testing.T) {
	var tools []types.Tool
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(_ int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			tools = o.Tools
			return r87cgenResult(r87cgenText("Hello, world!")), nil
		}),
		Tools: []types.Tool{
			r87cgenTool("tool1", func(map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) { return "result1", nil }, "value"),
			r87cgenTool("tool2", func(map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) { return "result2", nil }, "value"),
		},
		Prompt: "test-input", ActiveTools: []string{"tool1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	r87cgenCheck(t, "tools", r87cgenToolsView(t, tools), `[{"type":"function","name":"tool1","inputSchema":`+r87cgenTool1Schema+`}]`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > provider-executed tools > should not call execute for provider-executed tool calls
func TestTSPortCore5_GenProviderExecutedToolIsNotExecuted(t *testing.T) {
	executed := false
	tool := r87cgenTool("providerTool", func(map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed = true
		return "should-not-execute", nil
	}, "value")
	call := r87cgenCall("call-1", "providerTool", `{ "value": "test" }`)
	call.ProviderExecuted = true
	r := r87cgenResult(call, types.ToolResultContent{ToolCallID: "call-1", ToolName: "providerTool", ProviderExecuted: true, Result: map[string]interface{}{"example": "example"}})
	r.ToolCalls[0].ProviderExecuted = true
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) { return r, nil }),
		Tools: []types.Tool{tool}, Prompt: "test-input",
	})
	if err != nil {
		t.Fatal(err)
	}
	if executed {
		t.Error("the client executed a provider-executed tool call")
	}
	want := `[{"input":{"value":"test"},"providerExecuted":true,"toolCallId":"call-1","toolName":"providerTool","type":"tool-call"},{"dynamic":false,"input":{"value":"test"},"output":{"example":"example"},"providerExecuted":true,"toolCallId":"call-1","toolName":"providerTool","type":"tool-result"}]`
	r87cgenCheck(t, "content", r87cgenContentView(t, res.Content), want)
	r87cgenCheck(t, "toolResults", r87cgenToolResultsView(t, res.ToolResults), `[{"dynamic":false,"input":{"value":"test"},"output":{"example":"example"},"providerExecuted":true,"toolCallId":"call-1","toolName":"providerTool","type":"tool-result"}]`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > prepareStep with model switch and image URLs > should use the prepareStep model supportedUrls for download decision
func TestTSPortCore5_GenPrepareStepModelSupportedURLsForDownload(t *testing.T) {
	var mu sync.Mutex
	var calls []map[string]interface{}
	var downloads []DownloadRequest
	textModel := func(name string, supported map[string][]string) *supportedURLMockModel {
		return &supportedURLMockModel{supported: supported, MockLanguageModel: &testutil.MockLanguageModel{ProviderName: name, ModelName: name,
			DoGenerateFunc: func(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
				mu.Lock()
				defer mu.Unlock()
				c := r87cstreambCallOptions(t, o)
				// TS headers are {"user-agent": "ai/0.0.0-test"}; Go sends ai/<version>.
				if ua := o.Headers["user-agent"]; len(ua) < 3 || ua[:3] != "ai/" {
					t.Errorf("user-agent header = %q, want ai/<version>", ua)
				}
				delete(c, "headers")
				calls = append(calls, c)
				return r87cgenResult(r87cgenText("response from " + name)), nil
			}}}
	}
	with := textModel("with-image-url-support", map[string][]string{"image/*": {`^https?://.*$`}})
	without := textModel("without-image-url-support", map[string][]string{})
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: with,
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
			types.TextContent{Text: "Describe this image"}, types.ImageContent{URL: "https://example.com/test.jpg"}}}},
		PrepareStep: func(context.Context, PrepareStepOptions) PrepareStepOptions {
			return PrepareStepOptions{Model: without}
		},
		ExperimentalDownload: func(_ context.Context, reqs []DownloadRequest) ([]*DownloadResult, error) {
			mu.Lock()
			defer mu.Unlock()
			downloads = append(downloads, reqs...)
			out := make([]*DownloadResult, len(reqs))
			for i, d := range reqs {
				if !d.IsURLSupportedByModel {
					out[i] = &DownloadResult{Data: []byte{1, 2, 3, 4}, MediaType: "image/png"}
				}
			}
			return out, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	r87cstreambAssert(t, "downloads", downloads, `[{"IsURLSupportedByModel":false,"URL":"https://example.com/test.jpg"}]`)
	r87cstreambAssert(t, "languageModelCalls", calls, `[{"includeRawChunks":false,"prompt":[{"content":[{"text":"Describe this image","type":"text"},
		{"data":{"data":"AQIDBA==","type":"data"},"mediaType":"image/png","type":"file"}],"role":"user"}],"toolChoice":{"type":"auto"}}]`)
	if res.Text != "response from without-image-url-support" {
		t.Fatalf("text = %q", res.Text)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > object output > should set responseFormat to json and send schema as part of the responseFormat
func TestTSPortCore5_GenObjectOutputResponseFormat(t *testing.T) {
	var got map[string]interface{}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(_ int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			got = r87cstreambCallOptions(t, o)
			if ua := o.Headers["user-agent"]; len(ua) < 3 || ua[:3] != "ai/" {
				t.Errorf("user-agent header = %q, want ai/<version>", ua)
			}
			delete(got, "headers") // TS ai/0.0.0-test; Go ai/<version>
			return r87cgenResult(r87cgenText(`{ "value": "test-value" }`)), nil
		}),
		Prompt: "prompt", Output: r87cstreambValueOutput(),
	})
	if err != nil {
		t.Fatal(err)
	}
	r87cstreambAssert(t, "callOptions", got, `{"includeRawChunks":false,
		"prompt":[{"content":[{"text":"prompt","type":"text"}],"role":"user"}],
		"responseFormat":{"schema":{"$schema":"http://json-schema.org/draft-07/schema#","additionalProperties":false,"properties":{"value":{"type":"string"}},"required":["value"],"type":"object"},"type":"json"},
		"toolChoice":{"type":"auto"}}`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > object output > should pass custom schema keywords such as propertyOrdering to the model
func TestTSPortCore5_GenObjectOutputCustomSchemaKeywords(t *testing.T) {
	var format *provider.ResponseFormat
	custom := map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#", "type": "object",
		"properties":           map[string]interface{}{"zebra": map[string]interface{}{"type": "string"}, "apple": map[string]interface{}{"type": "string"}},
		"required":             []interface{}{"zebra", "apple"},
		"additionalProperties": false, "propertyOrdering": []interface{}{"apple", "zebra"},
	}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(_ int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			format = o.ResponseFormat
			return r87cgenResult(r87cgenText(`{ "apple": "red", "zebra": "striped" }`)), nil
		}),
		Prompt: "prompt",
		Output: ObjectOutput[map[string]interface{}](ObjectOutputOptions{Schema: schema.NewSimpleJSONSchema(custom)}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if format == nil || format.Type != "json" {
		t.Fatalf("responseFormat = %+v", format)
	}
	r87cstreambAssert(t, "schema", format.Schema, `{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"zebra":{"type":"string"},"apple":{"type":"string"}},"required":["zebra","apple"],"additionalProperties":false,"propertyOrdering":["apple","zebra"]}`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > provider-selected structured output > should not reuse an earlier step selection when the final selection is %j
func TestTSPortCore5_GenStructuredOutputDoesNotReuseEarlierSelection(t *testing.T) {
	final := `{"value":"final"}`
	for name, sel := range map[string]*string{"undefined": nil, `"{\"value\":\"final\"}"`: &final} {
		t.Run(name, func(t *testing.T) {
			earlier := `{"value":"earlier"}`
			first := r87cgenToolCalls(r87cgenText(earlier), r87cgenCall("call-1", "testTool", "{}"))
			first.StructuredOutputText = &earlier
			second := r87cgenResult(r87cgenText(final))
			second.StructuredOutputText = sel
			res, err := GenerateText(context.Background(), GenerateTextOptions{
				Model:  tsp4TwoStepModel(first, second).model(t),
				Prompt: "prompt", Output: r87cstreambValueOutput(),
				Tools: []types.Tool{{Name: "testTool", Parameters: r87cgenSchema(), Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return "tool result", nil
				}}},
				StopWhen: []StopCondition{IsStepCount(2)},
			})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(res.Output, map[string]interface{}{"value": "final"}) || res.Text != final || len(res.Steps) != 2 || res.Steps[0].Text != earlier ||
				len(res.ToolResults) != 1 || res.ToolResults[0].Result != "tool result" {
				t.Errorf("output %#v text %q steps %d step0 %q toolResults %+v", res.Output, res.Text, len(res.Steps), res.Steps[0].Text, res.ToolResults)
			}
		})
	}
}

func tsp5ToolErrorRun(t *testing.T) *GenerateTextResult {
	t.Helper()
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenResult(r87cgenCall("call-1", "tool1", `{ "value": "value" }`)), nil
		}),
		Tools: []types.Tool{r87cgenTool("tool1", func(map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, errors.New("test error")
		}, "value")},
		Prompt: "test-input",
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > tool execution errors > should add tool error part to the content
func TestTSPortCore5_GenToolExecutionErrorContent(t *testing.T) {
	res := tsp5ToolErrorRun(t)
	if len(res.Content) != 2 {
		t.Fatalf("content = %#v", res.Content)
	}
	r87cgenCheck(t, "tool call", r87cgenContentView(t, res.Content[:1]), `[{"input":{"value":"value"},"toolCallId":"call-1","toolName":"tool1","type":"tool-call"}]`)
	e, ok := res.Content[1].(types.ToolErrorContent)
	if !ok || e.ToolCallID != "call-1" || e.ToolName != "tool1" || e.Dynamic || !reflect.DeepEqual(e.Input, map[string]interface{}{"value": "value"}) {
		t.Fatalf("content[1] = %#v", res.Content[1])
	}
	// TS error is the Error object [Error: test error].
	if err, ok := e.Error.(error); !ok || err.Error() != "test error" {
		if e.Error != "test error" {
			t.Errorf("tool error = %#v, want test error", e.Error)
		}
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > tool execution errors > should include error result in response messages
func TestTSPortCore5_GenToolExecutionErrorResponseMessages(t *testing.T) {
	res := tsp5ToolErrorRun(t)
	// TS stringifies the thrown Error as "Error: test error".
	r87cgenCheck(t, "responseMessages", r87cgenMessagesView(t, res.ResponseMessages), `[{"content":[{"input":{"value":"value"},"toolCallId":"call-1","toolName":"tool1","type":"tool-call"}],"role":"assistant"},{"content":[{"output":{"type":"error-text","value":"Error: test error"},"toolCallId":"call-1","toolName":"tool1","type":"tool-result"}],"role":"tool"}]`)
}

func tsp5InvalidToolCallRun(t *testing.T) (*GenerateTextResult, *bool) {
	t.Helper()
	executed := new(bool)
	r := r87cgenToolCalls(r87cgenCall("call-1", "cityAttractions", `{ "cities": "San Francisco" }`))
	r.Usage = r87cgenUsage(10, 20)
	tool := r87cgenTool("cityAttractions", func(map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		*executed = true
		return nil, nil
	}, "city")
	tool.ToolApproval = types.ToolApprovalStatusUserApproval
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) { return r, nil }),
		Tools:  []types.Tool{tool},
		Prompt: "What are the tourist attractions in San Francisco?",
	})
	if err != nil {
		t.Fatal(err)
	}
	return res, executed
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > invalid tool calls > single invalid tool call > should not request approval or execute the invalid tool call
func TestTSPortCore5_GenInvalidToolCallNoApprovalNoExecution(t *testing.T) {
	res, executed := tsp5InvalidToolCallRun(t)
	for _, p := range res.Content {
		if _, ok := p.(types.ToolApprovalRequestContent); ok {
			t.Errorf("content has an approval request: %#v", p)
		}
	}
	if *executed {
		t.Error("the invalid tool call was executed")
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > invalid tool calls > single invalid tool call > should add tool error part to the content
func TestTSPortCore5_GenInvalidToolCallErrorContent(t *testing.T) {
	res, _ := tsp5InvalidToolCallRun(t)
	if len(res.Content) != 2 {
		t.Fatalf("content = %#v", res.Content)
	}
	call, ok := res.Content[0].(types.ToolCallContent)
	if !ok || !call.Dynamic || !call.Invalid || call.ToolCallID != "call-1" || call.ToolName != "cityAttractions" {
		t.Errorf("content[0] = %#v, want a dynamic invalid tool call", res.Content[0])
	}
	e, ok := res.Content[1].(types.ToolErrorContent)
	if !ok || !e.Dynamic || e.ToolCallID != "call-1" || e.ToolName != "cityAttractions" || !reflect.DeepEqual(e.Input, map[string]interface{}{"cities": "San Francisco"}) {
		t.Fatalf("content[1] = %#v, want a dynamic tool error with the raw input", res.Content[1])
	}
	// Go idiom: the validation detail text is the schema validator's, not the
	// Zod issue dump TS embeds; the error name and message prefix are TS's.
	if s, _ := e.Error.(string); !strings.HasPrefix(s, "AI_InvalidToolInputError: Invalid input for tool cityAttractions: ") {
		t.Errorf("tool error = %#v", e.Error)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > invalid tool calls > single invalid tool call > should include error result in response messages
func TestTSPortCore5_GenInvalidToolCallResponseMessages(t *testing.T) {
	res, _ := tsp5InvalidToolCallRun(t)
	msgs := r87cgenMessagesView(t, res.ResponseMessages)
	if len(msgs) != 2 {
		t.Fatalf("responseMessages = %v", msgs)
	}
	raw, _ := json.Marshal(msgs)
	var got []map[string]interface{}
	_ = json.Unmarshal(raw, &got)
	tr := got[1]["content"].([]interface{})[0].(map[string]interface{})
	out := tr["output"].(map[string]interface{})
	val, _ := out["value"].(string)
	if got[0]["role"] != "assistant" || got[1]["role"] != "tool" || tr["toolCallId"] != "call-1" || tr["toolName"] != "cityAttractions" || tr["type"] != "tool-result" ||
		out["type"] != "error-text" || !strings.HasPrefix(val, "AI_InvalidToolInputError: Invalid input for tool cityAttractions: ") {
		t.Errorf("tool message = %v", got[1])
	}
	call := got[0]["content"].([]interface{})[0].(map[string]interface{})
	if !reflect.DeepEqual(call["input"], map[string]interface{}{"cities": "San Francisco"}) || call["toolCallId"] != "call-1" || call["type"] != "tool-call" {
		t.Errorf("assistant message = %v", got[0])
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > tools with preliminary results > single tool with preliminary results > should only include final tool result in content
func TestTSPortCore5_GenPreliminaryOnlyFinalResultInContent(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			r := r87cgenToolCalls(r87cgenCall("call-1", "cityAttractions", `{ "city": "San Francisco" }`))
			r.Usage = r87cgenUsage(10, 20)
			return r, nil
		}),
		Prompt:   "test-input",
		Internal: &InternalOptions{GenerateID: func() string { return "test-id" }, GenerateCallID: func() string { return "test-telemetry-call-id" }},
		Tools:    []types.Tool{cityAttractionsTool()},
	})
	if err != nil {
		t.Fatal(err)
	}
	r87cgenCheck(t, "content", r87cgenContentView(t, res.Content), `[{"input":{"city":"San Francisco"},"toolCallId":"call-1","toolName":"cityAttractions","type":"tool-call"},{"dynamic":false,"input":{"city":"San Francisco"},"output":{"status":"success","temperature":72,"text":"The weather in San Francisco is 72°F"},"toolCallId":"call-1","toolName":"cityAttractions","type":"tool-result"}]`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > context > should pass sandbox to prepareStep
func TestTSPortCore5_GenSandboxPassedToPrepareStep(t *testing.T) {
	sandbox := &struct{ description string }{"test sandbox"}
	var captured interface{}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:               r87cgenHello("Hello, world!"),
		ExperimentalSandbox: sandbox,
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			captured = s.ExperimentalSandbox
			return PrepareStepOptions{}
		},
		Prompt: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if captured != interface{}(sandbox) {
		t.Fatalf("prepareStep sandbox = %v, want the configured one", captured)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > context > should send runtimeContext in onFinish callback
func TestTSPortCore5_GenRuntimeContextInOnFinish(t *testing.T) {
	var got interface{}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:          r87cgenHello("Hello, world!"),
		RuntimeContext: map[string]interface{}{"context": "test"},
		Prompt:         "test-input",
		OnFinishEvent:  func(_ context.Context, e OnFinishEvent) { got = e.RuntimeContext },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]interface{}{"context": "test"}) {
		t.Fatalf("onFinish runtimeContext = %#v", got)
	}
}
