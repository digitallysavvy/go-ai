package workflow

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-agent-async-generator-tools.test.ts.
// The ToolLoopAgent side of each TS comparison is the literal value TS asserts
// for it (the expected tool message, the tool-error text "Error: boom").

// wf2GenTool is the weather tool whose executor runs body.
func wf2GenTool(body iter.Seq2[interface{}, error]) types.Tool {
	tool := portcarrywfWeatherTool(nil)
	tool.Execute = types.StreamingExecutor(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
		return body
	})
	return tool
}

// wf2GenRun runs the weather agent and returns the first step and the tool
// messages of the second model request.
func wf2GenRun(t *testing.T, mode string, tool types.Tool) (types.StepResult, []types.Message) {
	t.Helper()
	steps, calls := wf2RefineRun(t, mode, WorkflowAgent{Tools: []types.Tool{tool}}, WorkflowStreamOptions{})
	var tools []types.Message
	for _, m := range calls[1].Prompt.Messages {
		if m.Role == types.RoleTool {
			tools = append(tools, m)
		}
	}
	return steps[0], tools
}

func wf2WeatherJSONMessage(value string) string {
	return `[{"type":"tool-result","toolCallId":"weather-call","toolName":"weather","output":{"type":"json","value":` + value + `}}]`
}

func wf2ThrowsAfterYield(yield func(interface{}, error) bool) {
	if yield(map[string]interface{}{"status": "loading"}, nil) {
		yield(nil, errors.New("boom"))
	}
}

func wf2CheckThrown(t *testing.T, mode string) {
	t.Helper()
	step, tools := wf2GenRun(t, mode, wf2GenTool(wf2ThrowsAfterYield))
	if got := strings.Join(portcarrywfContentKinds(step.Content), ","); got != "tool-call,tool-error" {
		t.Fatalf("%s step content = %s, want tool-call,tool-error", mode, got)
	}
	var errPart types.ToolErrorContent
	for _, c := range step.Content {
		switch e := c.(type) {
		case types.ToolErrorContent:
			errPart = e
		case *types.ToolErrorContent:
			errPart = *e
		}
	}
	if errPart.ToolCallID != "weather-call" || errPart.ToolName != "weather" || !strings.Contains(fmt.Sprint(errPart.Error), "boom") {
		t.Fatalf("%s tool-error = %+v, want weather-call / weather with the error boom", mode, errPart)
	}
	if len(tools) != 1 {
		t.Fatalf("%s tool messages = %d, want 1", mode, len(tools))
	}
	r75carryAssertContent(t, mode+" tool message", tools[0], `[{"type":"tool-result","toolCallId":"weather-call","toolName":"weather","output":{"type":"error-text","value":"Error: boom"}}]`)
}

// TS: packages/workflow/src/workflow-agent-async-generator-tools.test.ts :: WorkflowAgent async generator tools > matches ToolLoopAgent for a generator that throws after yielding
//
// TS compares the tool-error part as String(error) ("Error: boom"); a Go tool
// error part carries the error value, so its message is asserted; the
// model-visible error-text is TS getErrorMessage: "Error: boom".
func TestTSPortWf2GeneratorThrowsAfterYieldingGenerate(t *testing.T) { wf2CheckThrown(t, "generate") }

// TS: packages/workflow/src/workflow-agent-async-generator-tools.test.ts :: WorkflowAgent async generator tools > matches ToolLoopAgent in stream() for a generator that throws after yielding
func TestTSPortWf2GeneratorThrowsAfterYieldingStream(t *testing.T) { wf2CheckThrown(t, "stream") }

func wf2CheckYieldsNothing(t *testing.T, mode string) {
	t.Helper()
	step, tools := wf2GenRun(t, mode, wf2GenTool(func(func(interface{}, error) bool) {}))
	if len(step.ToolResults) != 1 || step.ToolResults[0].Result != nil {
		t.Fatalf("%s tool results = %+v, want one with no output", mode, step.ToolResults)
	}
	if len(tools) != 1 {
		t.Fatalf("%s tool messages = %d, want 1", mode, len(tools))
	}
	r75carryAssertContent(t, mode+" tool message", tools[0], wf2WeatherJSONMessage("null"))
}

// TS: packages/workflow/src/workflow-agent-async-generator-tools.test.ts :: WorkflowAgent async generator tools > matches ToolLoopAgent for a generator that yields nothing
func TestTSPortWf2GeneratorYieldsNothingGenerate(t *testing.T) { wf2CheckYieldsNothing(t, "generate") }

// TS: packages/workflow/src/workflow-agent-async-generator-tools.test.ts :: WorkflowAgent async generator tools > matches ToolLoopAgent in stream() for a generator that yields nothing
func TestTSPortWf2GeneratorYieldsNothingStream(t *testing.T) { wf2CheckYieldsNothing(t, "stream") }

func wf2CheckFunctionTool(t *testing.T, tool types.Tool) {
	t.Helper()
	for _, mode := range []string{"generate", "stream"} {
		step, tools := wf2GenRun(t, mode, tool)
		if len(step.ToolResults) != 1 || !reflect.DeepEqual(step.ToolResults[0].Result, map[string]interface{}{"temperature": 18}) {
			t.Fatalf("%s tool results = %+v, want one with output {temperature: 18}", mode, step.ToolResults)
		}
		if len(tools) != 1 {
			t.Fatalf("%s tool messages = %d, want 1", mode, len(tools))
		}
		r75carryAssertContent(t, mode+" tool message", tools[0], wf2WeatherJSONMessage(`{"temperature":18}`))
	}
}

// TS: packages/workflow/src/workflow-agent-async-generator-tools.test.ts :: WorkflowAgent async generator tools > keeps the result of an async function tool
//
// A Go function has no async form; the result arrives from another goroutine.
func TestTSPortWf2KeepsResultOfAsyncFunctionTool(t *testing.T) {
	tool := portcarrywfWeatherTool(nil)
	tool.Execute = func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		ch := make(chan interface{}, 1)
		go func() { ch <- map[string]interface{}{"temperature": 18} }()
		select {
		case v := <-ch:
			return v, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	wf2CheckFunctionTool(t, tool)
}

// TS: packages/workflow/src/workflow-agent-async-generator-tools.test.ts :: WorkflowAgent async generator tools > keeps the result of a synchronous function tool
func TestTSPortWf2KeepsResultOfSynchronousFunctionTool(t *testing.T) {
	tool := portcarrywfWeatherTool(nil)
	tool.Execute = func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"temperature": 18}, nil
	}
	wf2CheckFunctionTool(t, tool)
}

func wf2LastYield(yield func(interface{}, error) bool) {
	_ = yield(map[string]interface{}{"status": "loading"}, nil) && yield(map[string]interface{}{"temperature": 18}, nil)
}

// TS: packages/workflow/src/workflow-agent-async-generator-tools.test.ts :: WorkflowAgent async generator tools > reports the last yielded value to onToolExecutionEnd
func TestTSPortWf2GeneratorEndEventHasLastYieldedValue(t *testing.T) {
	var mu sync.Mutex
	var ends []ai.OnToolCallFinishEvent
	_, _ = wf2Run(t, WorkflowAgent{Model: portcarrywfWeatherSteps(), Tools: []types.Tool{wf2GenTool(wf2LastYield)}}, WorkflowStreamOptions{
		Prompt: "What is the weather in London?",
		OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) {
			mu.Lock()
			ends = append(ends, e)
			mu.Unlock()
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 1 {
		t.Fatalf("tool end events = %d, want 1", len(ends))
	}
	e := ends[0]
	if e.ToolCall.ID != "weather-call" || e.ToolCall.ToolName != "weather" || e.ToolOutput.Error != nil || !reflect.DeepEqual(e.ToolOutput.Result, map[string]interface{}{"temperature": 18}) {
		t.Fatalf("tool end event = %+v, want weather-call / weather, success, output {temperature: 18}", e)
	}
}
