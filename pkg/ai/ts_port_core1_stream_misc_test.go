package ai

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tsPortCore1LogWarnings(t *testing.T) (*sync.Mutex, *[]LogWarningsOptions) {
	t.Helper()
	setupLogWarnings(t)
	var mu sync.Mutex
	var calls []LogWarningsOptions
	SetLogWarnings(func(o LogWarningsOptions) {
		mu.Lock()
		calls = append(calls, o)
		mu.Unlock()
	})
	return &mu, &calls
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > logWarnings > should call logWarnings with warnings from a single step
func TestTSPortCore1_StreamLogWarningsSingleStep(t *testing.T) {
	for name, warnings := range map[string][]types.Warning{
		"warnings": {
			{Type: "other", Message: "Setting is not supported"},
			{Type: "unsupported", Feature: "temperature", Details: "Temperature parameter not supported"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			mu, calls := tsPortCore1LogWarnings(t)
			step := append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: warnings}}, r87cstreambText("1", "Hello", ", ", "world!")...)
			step = append(step, r87cstreambFinish(types.FinishReasonStop, "stop"))
			r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, step), Prompt: "prompt"})
			mu.Lock()
			defer mu.Unlock()
			if len(*calls) != 1 {
				t.Fatalf("logWarnings calls = %d, want 1", len(*calls))
			}
			c := (*calls)[0]
			if !reflect.DeepEqual(c.Warnings, warnings) || c.Provider != "mock-provider" || c.Model != "mock-model-id" {
				t.Fatalf("logWarnings call = %+v, want warnings %+v for mock-provider/mock-model-id", c, warnings)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > logWarnings > should call logWarnings once for each step with warnings from that step
func TestTSPortCore1_StreamLogWarningsOncePerStep(t *testing.T) {
	mu, calls := tsPortCore1LogWarnings(t)
	warning1 := types.Warning{Type: "other", Message: "Warning from step 1"}
	warning2 := types.Warning{Type: "other", Message: "Warning from step 2"}
	r71streamRun(t, StreamTextOptions{
		Model: r71streamModel(nil,
			[]provider.StreamChunk{
				{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{warning1}},
				r87cstreambMeta("id-0"),
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "testTool", RawArguments: `{ "value": "test" }`}},
				r87cstreambFinish(types.FinishReasonToolCalls, ""),
			},
			append(append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{warning2}}, r87cstreambMeta("id-1")},
				r87cstreambText("1", "Final response")...), r87cstreambFinish(types.FinishReasonStop, "stop"))),
		Tools: []types.Tool{{Name: "testTool", Parameters: r71streamValueSchema, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		}}},
		StopWhen: []StopCondition{IsStepCount(3)}, Prompt: "prompt",
	})
	want := []LogWarningsOptions{
		{Warnings: []types.Warning{warning1}, Provider: "mock-provider", Model: "mock-model-id"},
		{Warnings: []types.Warning{warning2}, Provider: "mock-provider", Model: "mock-model-id"},
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("logWarnings calls = %+v, want %+v", *calls, want)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.reasoning > should pass reasoning to model doStream call
func TestTSPortCore1_StreamReasoningPassedToModel(t *testing.T) {
	var calls []*provider.GenerateOptions
	level := types.ReasoningHigh
	r71streamRun(t, StreamTextOptions{Model: r87cstreamCapture(&calls, r73streamTextStep("test")...),
		Prompt: "test-input", Reasoning: &level})
	if len(calls) != 1 || calls[0].Reasoning == nil || *calls[0].Reasoning != "high" {
		t.Fatalf("doStream calls = %d, reasoning = %v", len(calls), calls)
	}
}
