package workflow

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-agent-tool-input-hooks.test.ts. The
// ToolLoopAgent side of each TS comparison is the literal list TS asserts for
// it (coreCalls).

type wf2HookCall struct {
	Hook  string
	Input map[string]interface{}
}

// wf2HookRun streams the turns with the weather tool whose input callbacks are
// recorded, and returns the recorded callbacks.
func wf2HookRun(t *testing.T, turns ...[]provider.StreamChunk) []wf2HookCall {
	t.Helper()
	var mu sync.Mutex
	var calls []wf2HookCall
	rec := func(c wf2HookCall) {
		mu.Lock()
		calls = append(calls, c)
		mu.Unlock()
	}
	tool := portcarrywfWeatherTool(nil)
	tool.OnInputStart = func(context.Context, types.OnInputStartOptions) error {
		rec(wf2HookCall{Hook: "onInputStart"})
		return nil
	}
	tool.OnInputDelta = func(context.Context, types.OnInputDeltaOptions) error {
		rec(wf2HookCall{Hook: "onInputDelta"})
		return nil
	}
	tool.OnInputAvailable = func(_ context.Context, o types.OnInputAvailableOptions) error {
		rec(wf2HookCall{"onInputAvailable", o.Input})
		return nil
	}
	wf2MustRun(t, WorkflowAgent{Model: portcarrywfModel(turns...), Tools: []types.Tool{tool}}, WorkflowStreamOptions{Prompt: "What is the weather in London?"})
	mu.Lock()
	defer mu.Unlock()
	return append([]wf2HookCall(nil), calls...)
}

func wf2HookWant(t *testing.T, got, want []wf2HookCall) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("input callbacks = %+v, want %+v", got, want)
	}
}

func wf2Msg(text string) []provider.StreamChunk { return portcarrywfTextStep(text) }

// TS: packages/workflow/src/workflow-agent-tool-input-hooks.test.ts :: WorkflowAgent tool input callbacks in stream() > calls onInputAvailable when the tool call arrives without streamed input
func TestTSPortWf2HooksInputAvailableWithoutStreamedInput(t *testing.T) {
	got := wf2HookRun(t,
		portcarrywfToolStep(portcarrywfCall("weather-call", "weather", map[string]interface{}{"city": "London"})),
		wf2Msg("It is 18C."))
	wf2HookWant(t, got, []wf2HookCall{{"onInputAvailable", map[string]interface{}{"city": "London"}}})
}

// TS: packages/workflow/src/workflow-agent-tool-input-hooks.test.ts :: WorkflowAgent tool input callbacks in stream() > calls every tool input callback once when the input is streamed
func TestTSPortWf2HooksEveryCallbackOnceWhenStreamed(t *testing.T) {
	got := wf2HookRun(t,
		portcarrywfToolStep(
			provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ID: "weather-call", ToolCall: &types.ToolCall{ID: "weather-call", ToolName: "weather"}},
			provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: "weather-call", Text: `{"city":`},
			provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: "weather-call", Text: `"London"}`},
			provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: "weather-call", ToolCall: &types.ToolCall{ID: "weather-call"}},
			portcarrywfCall("weather-call", "weather", map[string]interface{}{"city": "London"}),
		),
		wf2Msg("It is 18C."))
	wf2HookWant(t, got, []wf2HookCall{{Hook: "onInputStart"}, {Hook: "onInputDelta"}, {Hook: "onInputDelta"}, {"onInputAvailable", map[string]interface{}{"city": "London"}}})
}

// TS: packages/workflow/src/workflow-agent-tool-input-hooks.test.ts :: WorkflowAgent tool input callbacks in stream() > calls onInputAvailable for each of several tool calls without streamed input
func TestTSPortWf2HooksInputAvailableForSeveralCalls(t *testing.T) {
	got := wf2HookRun(t,
		portcarrywfToolStep(
			portcarrywfCall("weather-1", "weather", map[string]interface{}{"city": "London"}),
			portcarrywfCall("weather-2", "weather", map[string]interface{}{"city": "Paris"}),
		),
		wf2Msg("It is 18C in London and 21C in Paris."))
	wf2HookWant(t, got, []wf2HookCall{
		{"onInputAvailable", map[string]interface{}{"city": "London"}},
		{"onInputAvailable", map[string]interface{}{"city": "Paris"}},
	})
}

// TS: packages/workflow/src/workflow-agent-tool-input-hooks.test.ts :: WorkflowAgent tool input callbacks in stream() > skips onInputAvailable when the input does not match the schema
func TestTSPortWf2HooksSkipInputAvailableForSchemaMismatch(t *testing.T) {
	got := wf2HookRun(t,
		portcarrywfToolStep(portcarrywfCall("weather-call", "weather", map[string]interface{}{"city": 42.0})),
		wf2Msg("I could not look that up."))
	wf2HookWant(t, got, nil)
}

// TS: packages/workflow/src/workflow-agent-tool-input-hooks.test.ts :: WorkflowAgent tool input callbacks in stream() > skips onInputAvailable for a tool call to an unknown tool
func TestTSPortWf2HooksSkipInputAvailableForUnknownTool(t *testing.T) {
	got := wf2HookRun(t,
		portcarrywfToolStep(portcarrywfCall("unknown-call", "missing", map[string]interface{}{"city": "London"})),
		wf2Msg("I could not look that up."))
	wf2HookWant(t, got, nil)
}

// TS: packages/workflow/src/workflow-agent-tool-input-hooks.test.ts :: WorkflowAgent tool input callbacks in stream() > calls onInputAvailable for a provider-executed tool call
func TestTSPortWf2HooksInputAvailableForProviderExecutedCall(t *testing.T) {
	got := wf2HookRun(t,
		portcarrywfToolStep(
			provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "weather-call", ToolName: "weather", Arguments: map[string]interface{}{"city": "London"}, ProviderExecuted: true}},
			provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "weather-call", ToolName: "weather", Result: map[string]interface{}{"temperature": 18}, ProviderExecuted: true}},
		),
		wf2Msg("It is 18C."))
	wf2HookWant(t, got, []wf2HookCall{{"onInputAvailable", map[string]interface{}{"city": "London"}}})
}
