package ai

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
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
