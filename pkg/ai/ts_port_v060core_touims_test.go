package ai

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/ui-message-stream/to-ui-message-stream.test.ts :: toUIMessageStream > tool error text mismatch warning > does not warn for provider-executed tool errors
func TestTSPortV060CoreToUIStreamNoWarningForProviderExecutedToolErrors(t *testing.T) {
	var mu sync.Mutex
	var messages []string
	SetLogWarnings(func(options LogWarningsOptions) {
		for _, w := range options.Warnings {
			if strings.Contains(w.Message, "differs from the error text the model received") {
				mu.Lock()
				messages = append(messages, w.Message)
				mu.Unlock()
			}
		}
	})
	t.Cleanup(func() { SetLogWarnings(nil) })
	startStep := provider.StreamChunk{Type: provider.ChunkTypeStartStep}
	finishStep := provider.StreamChunk{Type: provider.ChunkTypeFinishStep, FinishReason: types.FinishReasonStop}
	parts := []provider.StreamChunk{
		startStep,
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "test-tool", Arguments: map[string]interface{}{"value": "valid"}, Dynamic: true, ProviderExecuted: true}},
		{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "test-tool", Input: map[string]interface{}{"value": "valid"}, Error: errors.New("provider error"), Dynamic: true, ProviderExecuted: true}},
		finishStep,
		startStep,
		{Type: provider.ChunkTypeReasoningStart, ID: "r1"},
		{Type: provider.ChunkTypeReasoning, ID: "r1", Reasoning: "thinking", Text: "thinking"},
		{Type: provider.ChunkTypeReasoningEnd, ID: "r1"},
		finishStep,
	}
	chunks, errs := ToUIMessageStream(context.Background(), testutil.NewMockTextStream(parts), UIMessageStreamResultOptions{})
	for range chunks {
	}
	for range errs {
	}
	mu.Lock()
	defer mu.Unlock()
	if len(messages) != 0 {
		t.Fatalf("warnings = %v, want none", messages)
	}
}
