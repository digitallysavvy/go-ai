//go:build tsportred

package ai

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// ToolResult.Error requires an error in Go. Self keeps the same cycle as the
// TypeScript object, and Error gives the value a Go error representation.
type tsPortCodexUICircularError struct {
	Self *tsPortCodexUICircularError `json:"self"`
}

func (*tsPortCodexUICircularError) Error() string { return "circular tool error" }

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > error text of failed tool calls > uses onError when the tool error cannot be serialized
func TestTSPortCodexUIChunkCircularToolError(t *testing.T) {
	circular := &tsPortCodexUICircularError{}
	circular.Self = circular
	part := provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{
		ToolCallID: "call-1", ToolName: "runtimeTool", Input: map[string]interface{}{"value": "input"},
		Error: circular, Dynamic: true,
	}}
	chunk, ok := ToUIMessageChunk(part, UIMessageStreamResultOptions{})
	require.True(t, ok)
	require.Equal(t, UIMessageChunk{
		"type": "tool-output-error", "toolCallId": "call-1", "dynamic": true, "errorText": "An error occurred.",
	}, chunk)
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > throws for unknown part types
func TestTSPortCodexUIChunkUnknownType(t *testing.T) {
	require.PanicsWithError(t, "Unknown chunk type: unknown", func() {
		ToUIMessageChunk(provider.StreamChunk{Type: "unknown"}, UIMessageStreamResultOptions{})
	})
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-stream.test.ts :: toUIMessageStream > tool error text mismatch warning > does not fail the stream when the tool error cannot be serialized
func TestTSPortCodexUIStreamCircularToolError(t *testing.T) {
	var warningCalls atomic.Int32
	SetLogWarnings(func(LogWarningsOptions) { warningCalls.Add(1) })
	t.Cleanup(func() { SetLogWarnings(nil) })
	circular := &tsPortCodexUICircularError{}
	circular.Self = circular
	startStep := provider.StreamChunk{Type: provider.ChunkTypeStartStep}
	one, two := int64(1), int64(2)
	zeroRate := 0.0
	finishStep := provider.StreamChunk{
		Type:            provider.ChunkTypeFinishStep,
		FinishReason:    types.FinishReasonStop,
		RawFinishReason: "stop",
		Response:        &types.StepResponse{ID: "r", ModelID: "m", Timestamp: time.Unix(0, 0)},
		Usage: &types.Usage{
			InputTokens: &one, OutputTokens: &one, TotalTokens: &two,
			InputDetails: &types.InputTokenDetails{}, OutputDetails: &types.OutputTokenDetails{},
		},
		Performance: &types.StepPerformance{
			InputTokensPerSecond: &zeroRate, OutputTokensPerSecond: &zeroRate, ToolExecutionMs: map[string]int64{},
		},
	}
	input := map[string]interface{}{"value": "valid"}
	parts := []provider.StreamChunk{
		startStep,
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "test-tool", Arguments: input, Dynamic: true}},
		{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "test-tool", Input: input, Error: circular, Dynamic: true}},
		finishStep,
		startStep,
		{Type: provider.ChunkTypeReasoningStart, ID: "r1"},
		{Type: provider.ChunkTypeReasoning, ID: "r1", Reasoning: "thinking", Text: "thinking"},
		{Type: provider.ChunkTypeReasoningEnd, ID: "r1"},
		finishStep,
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	chunks, err := r71streamCollectFrom(t, ctx, testutil.NewMockTextStream(parts), UIMessageStreamResultOptions{})
	assert.NoError(t, err)
	assert.Contains(t, chunks, UIMessageChunk{
		"type": "tool-output-error", "toolCallId": "call-1", "dynamic": true, "errorText": "An error occurred.",
	})
	assert.Zero(t, warningCalls.Load())
}
