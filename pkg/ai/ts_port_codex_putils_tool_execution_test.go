package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
)

const codexPutilsToolWatchdog = 5 * time.Second

type codexPutilsToolResult struct {
	preliminary bool
	value       any
}

func codexPutilsToolRun(t *testing.T, definition types.Tool, callID string, input map[string]any, toolContext any, want []codexPutilsToolResult) {
	t.Helper()
	model := uiModel(
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: callID, ToolName: definition.Name, Arguments: input}},
		provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
	)
	ctx, cancel := context.WithTimeout(t.Context(), codexPutilsToolWatchdog)
	defer cancel()
	result, err := StreamText(ctx, StreamTextOptions{
		Model: model, Prompt: "test-input", Tools: []types.Tool{definition}, StopWhen: []StopCondition{StepCountIs(1)},
		ToolsContext: map[string]any{definition.Name: toolContext},
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := result.Stream()
	var got []codexPutilsToolResult
	for {
		part, err := stream.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if part.Type == provider.ChunkTypeToolResult {
			got = append(got, codexPutilsToolResult{preliminary: part.ToolResult.Preliminary, value: part.ToolResult.Result})
		}
	}
	if err := result.Err(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tool outputs = %#v, want %#v", got, want)
	}
}

func codexPutilsWeatherTool() types.Tool {
	return types.Tool{
		Name:       "weather",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}},
		Execute: func(_ context.Context, input map[string]any, opts types.ToolExecutionOptions) (any, error) {
			return map[string]any{"city": input["city"], "requestId": opts.ToolContext.(map[string]any)["requestId"]}, nil
		},
	}
}

type codexPutilsCalculator struct{ prefix string }

func (c *codexPutilsCalculator) execute(_ context.Context, input map[string]any, _ types.ToolExecutionOptions) (any, error) {
	return map[string]any{"id": c.prefix, "sum": input["a"].(float64) + input["b"].(float64)}, nil
}

// TS: packages/provider-utils/src/types/executable-tool.test.ts :: isExecutableTool > allows executable tools to be passed to executeTool after narrowing
func TestCodexPutilsPublicExecutableNarrowing(t *testing.T) {
	weather := codexPutilsWeatherTool()
	executable, ok := tool.RequireExecutableTool(&weather)
	if !ok {
		t.Fatal("expected executable weather tool")
	}
	codexPutilsToolRun(t, *executable, "tool-call-1", map[string]any{"city": "Berlin"}, map[string]any{"requestId": "req-1"}, []codexPutilsToolResult{{value: map[string]any{"city": "Berlin", "requestId": "req-1"}}})
}

// TS: packages/provider-utils/src/types/execute-tool.test.ts :: executeTool > preserves `this` for a class-based tool.execute
func TestCodexPutilsPublicToolMethodReceiver(t *testing.T) {
	calculator := &codexPutilsCalculator{prefix: "calc"}
	definition := types.Tool{Name: "calculator", Parameters: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "number"}, "b": map[string]any{"type": "number"}}, "required": []string{"a", "b"}}, Execute: calculator.execute}
	codexPutilsToolRun(t, definition, "tool-call-1", map[string]any{"a": float64(1), "b": float64(2)}, nil, []codexPutilsToolResult{{value: map[string]any{"id": "calc", "sum": float64(3)}}})
}

// TS: packages/provider-utils/src/types/execute-tool.test.ts :: executeTool > yields a single final output for non-streaming tools
func TestCodexPutilsPublicToolSingleFinal(t *testing.T) {
	codexPutilsToolRun(t, codexPutilsWeatherTool(), "tool-call-1", map[string]any{"city": "Berlin"}, map[string]any{"requestId": "req-1"}, []codexPutilsToolResult{{value: map[string]any{"city": "Berlin", "requestId": "req-1"}}})
}

// TS: packages/provider-utils/src/types/execute-tool.test.ts :: executeTool > yields streamed values as preliminary output and repeats the last one as final
func TestCodexPutilsPublicToolPreliminaryAndFinal(t *testing.T) {
	weather := codexPutilsWeatherTool()
	weather.Execute = types.StreamingExecutor(func(_ context.Context, input map[string]any, opts types.ToolExecutionOptions) iter.Seq2[any, error] {
		return func(yield func(any, error) bool) {
			for i := 1; i <= 2; i++ {
				if !yield(fmt.Sprintf("%s:%s:%d", input["city"], opts.ToolContext.(map[string]any)["requestId"], i), nil) {
					return
				}
			}
		}
	})
	codexPutilsToolRun(t, weather, "tool-call-2", map[string]any{"city": "Berlin"}, map[string]any{"requestId": "req-2"}, []codexPutilsToolResult{{preliminary: true, value: "Berlin:req-2:1"}, {preliminary: true, value: "Berlin:req-2:2"}, {value: "Berlin:req-2:2"}})
}
