package ai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of the stream-text.test.ts 'context' block. Go idioms: TS
// experimental_sandbox is ExperimentalSandbox (pointer identity replaces
// toBe); TS toolsContext / runtimeContext are plain maps.

func tsp3ContextToolCall(id, input string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: "t1", RawArguments: input, Arguments: map[string]interface{}{"value": input}}}
}

func tsp3ContextFinish(reason types.FinishReason, raw string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: reason, RawFinishReason: raw, Usage: r72streamTestUsage}
}

func tsp3HelloStep() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "1"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
		{Type: provider.ChunkTypeTextEnd, ID: "1"},
		tsp3ContextFinish(types.FinishReasonStop, "stop"),
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > context > should send context to tool execution
func TestTSPortCore3_ContextToolExecution(t *testing.T) {
	var recorded interface{}
	tool := types.Tool{Name: "t1", Parameters: r71streamValueSchema,
		ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"context": map[string]interface{}{"type": "string"}}, "required": []interface{}{"context"}}),
		Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			recorded = o.ToolContext
			return map[string]interface{}{"value": "test-result"}, nil
		}}
	steps := []provider.StreamChunk{
		{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "web_search", ProviderExecuted: true, ProviderExecutedSet: true}},
		{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: `{ "value": "value" }`},
		{Type: provider.ChunkTypeToolInputEnd, ToolCall: &types.ToolCall{ID: "call-1"}},
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "t1", RawArguments: `{ "value": "value" }`, Arguments: map[string]interface{}{"value": "value"}}},
		tsp3ContextFinish(types.FinishReasonStop, "stop"),
	}
	r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, steps), Tools: []types.Tool{tool}, Prompt: "test-input",
		ToolsContext: map[string]interface{}{"t1": map[string]interface{}{"context": "test"}}})
	if !reflect.DeepEqual(recorded, map[string]interface{}{"context": "test"}) {
		t.Fatalf("tool context = %#v, want {context: test}", recorded)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > context > should pass sandbox to tool execution
func TestTSPortCore3_ContextSandboxToolExecution(t *testing.T) {
	sandbox := &r78genSandbox{name: "test sandbox"}
	var got interface{}
	tool := types.Tool{Name: "t1", Parameters: r71streamValueSchema, Execute: func(_ context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		got = o.ExperimentalSandbox
		return in, nil
	}}
	steps := []provider.StreamChunk{tsp3ContextToolCall("call-1", `{ "value": "value" }`), tsp3ContextFinish(types.FinishReasonStop, "stop")}
	r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, steps), Tools: []types.Tool{tool}, ExperimentalSandbox: sandbox, Prompt: "test-input"})
	if got != interface{}(sandbox) {
		t.Fatalf("tool sandbox = %v, want the call's sandbox", got)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > context > should pass runtimeContext to prepareStep
func TestTSPortCore3_ContextRuntimeContextPrepareStep(t *testing.T) {
	var captured interface{}
	r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, tsp3HelloStep()), Prompt: "test",
		RuntimeContext: map[string]interface{}{"myData": "test-value"},
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			captured = s.RuntimeContext
			return PrepareStepOptions{}
		}})
	if !reflect.DeepEqual(captured, map[string]interface{}{"myData": "test-value"}) {
		t.Fatalf("prepareStep runtimeContext = %#v", captured)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > context > should pass sandbox to prepareStep
func TestTSPortCore3_ContextSandboxPrepareStep(t *testing.T) {
	sandbox := &r78genSandbox{name: "test sandbox"}
	var captured interface{}
	r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, tsp3HelloStep()), Prompt: "test", ExperimentalSandbox: sandbox,
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			captured = s.ExperimentalSandbox
			return PrepareStepOptions{}
		}})
	if captured != interface{}(sandbox) {
		t.Fatalf("prepareStep sandbox = %v", captured)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > context > should use sandbox returned from prepareStep for that step only
func TestTSPortCore3_ContextStepSandboxForThatStepOnly(t *testing.T) {
	sandbox, stepSandbox := &r78genSandbox{name: "default sandbox"}, &r78genSandbox{name: "step sandbox"}
	var recorded []interface{}
	tool := types.Tool{Name: "t1", Parameters: r71streamValueSchema, Execute: func(_ context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		recorded = append(recorded, o.ExperimentalSandbox)
		return in, nil
	}}
	model := r71streamModel(nil,
		[]provider.StreamChunk{tsp3ContextToolCall("call-1", `{ "value": "first" }`), tsp3ContextFinish(types.FinishReasonToolCalls, "")},
		[]provider.StreamChunk{tsp3ContextToolCall("call-2", `{ "value": "second" }`), tsp3ContextFinish(types.FinishReasonToolCalls, "")},
		[]provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "done"}, {Type: provider.ChunkTypeTextEnd, ID: "1"}, tsp3ContextFinish(types.FinishReasonStop, "stop")})
	r71streamRun(t, StreamTextOptions{Model: model, Tools: []types.Tool{tool}, ExperimentalSandbox: sandbox, Prompt: "test-input", StopWhen: []StopCondition{StepCountIs(3)},
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			if s.StepNumber == 0 {
				return PrepareStepOptions{ExperimentalSandbox: stepSandbox}
			}
			return PrepareStepOptions{}
		}})
	if len(recorded) != 2 || recorded[0] != interface{}(stepSandbox) || recorded[1] != interface{}(sandbox) {
		t.Fatalf("tool sandboxes = %v, want [step sandbox, default sandbox]", recorded)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > context > should send runtimeContext in onFinish callback
func TestTSPortCore3_ContextRuntimeContextOnFinish(t *testing.T) {
	var got interface{}
	r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, tsp3HelloStep()), Prompt: "test-input",
		RuntimeContext: map[string]interface{}{"context": "test"},
		OnEndEvent:     func(_ context.Context, e OnFinishEvent) { got = e.RuntimeContext }})
	if !reflect.DeepEqual(got, map[string]interface{}{"context": "test"}) {
		t.Fatalf("onFinish runtimeContext = %#v", got)
	}
}
