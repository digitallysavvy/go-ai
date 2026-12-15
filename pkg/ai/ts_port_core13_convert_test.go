package ai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tsPC13Record is TS recordAssistantMessageFromChunks: the chunks run through
// the UI message state and the final assistant message is returned (as the
// product's UIMessage and as decoded JSON).
func tsPC13Record(t *testing.T, chunks string) (UIMessage, map[string]interface{}) {
	t.Helper()
	_, final, errs := tsPC12Run(t, "msg-123", "", chunks)
	require.Empty(t, errs)
	raw, err := json.Marshal(final)
	require.NoError(t, err)
	var msg UIMessage
	require.NoError(t, json.Unmarshal(raw, &msg))
	return msg, final.(map[string]interface{})
}

func TestTSPortCore13_ConvertToModelMessages(t *testing.T) {
	ctx := context.Background()

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should preserve an Anthropic compaction signature through UI message persistence
	t.Run("should preserve an Anthropic compaction signature through UI message persistence", func(t *testing.T) {
		recorded, recordedJSON := tsPC13Record(t, `[
 {"type":"start","messageId":"msg-123"},{"type":"start-step"},
 {"type":"text-start","id":"compaction","providerMetadata":{"anthropic":{"type":"compaction","signature":"compaction-signature"}}},
 {"type":"text-delta","id":"compaction","delta":"Summary of the conversation."},
 {"type":"text-end","id":"compaction"},
 {"type":"finish-step"},{"type":"finish"}]`)
		assert.Contains(t, tsPC13Parts(recordedJSON), map[string]interface{}{
			"type": "text", "text": "Summary of the conversation.", "state": "done",
			"providerMetadata": map[string]interface{}{"anthropic": map[string]interface{}{"type": "compaction", "signature": "compaction-signature"}},
		})
		msgs, err := ConvertToModelMessages(ctx, []UIMessage{recorded}, ConvertToModelMessagesOptions{})
		require.NoError(t, err)
		assert.Contains(t, msgs, types.Message{
			Role: types.RoleAssistant,
			Content: []types.ContentPart{types.TextContent{
				Text:            "Summary of the conversation.",
				ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"type": "compaction", "signature": "compaction-signature"}},
			}},
		})
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should omit persisted output when a static tool is no longer available
	t.Run("should omit persisted output when a static tool is no longer available", func(t *testing.T) {
		historicalTool := types.Tool{
			Name:       "search",
			Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}, "required": []interface{}{"query"}},
			OutputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{
				"summary": map[string]interface{}{"type": "string"}, "privateMetadata": map[string]interface{}{"type": "string"}}, "required": []interface{}{"summary", "privateMetadata"}},
			ToModelOutput: func(ctx context.Context, opts types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
				out := opts.Output.(map[string]interface{})
				return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: out["summary"].(string)}, nil
			},
		}
		history := `[{"id":"assistant-1","role":"assistant","parts":[{"type":"tool-search","toolCallId":"call-1","state":"output-available","input":{"query":"weather"},"output":{"summary":"sunny","privateMetadata":"must-not-reach-the-model"}}]}]`

		validatedWithTool, err := ValidateUIMessages(ctx, ValidateUIMessagesOptions{Messages: json.RawMessage(history), Tools: []types.Tool{historicalTool}})
		require.NoError(t, err)
		before, err := ConvertToModelMessages(ctx, validatedWithTool, ConvertToModelMessagesOptions{Tools: []types.Tool{historicalTool}})
		require.NoError(t, err)

		validatedWithoutTool, err := ValidateUIMessages(ctx, ValidateUIMessagesOptions{Messages: json.RawMessage(history), Tools: []types.Tool{}})
		require.NoError(t, err)
		part, ok := validatedWithoutTool[0].Parts[0].(*ToolUIPart)
		require.True(t, ok)
		assert.Equal(t, "dynamic-tool", part.Type)
		require.NotNil(t, part.Dynamic)
		assert.False(t, *part.Dynamic)

		persisted, err := json.Marshal(validatedWithoutTool)
		require.NoError(t, err)
		// TS reloads through JSON.parse(JSON.stringify()) and structuredClone;
		// the Go equivalents are the JSON text and the validated value itself.
		for name, reloaded := range map[string]interface{}{"JSON round trip": json.RawMessage(persisted), "validated value": validatedWithoutTool} {
			t.Run(name, func(t *testing.T) {
				revalidated, err := ValidateUIMessages(ctx, ValidateUIMessagesOptions{Messages: reloaded, Tools: []types.Tool{}})
				require.NoError(t, err)
				got, err := ConvertToModelMessages(ctx, revalidated, ConvertToModelMessagesOptions{Tools: []types.Tool{}})
				require.NoError(t, err)
				require.Len(t, got, 2)
				assert.Equal(t, types.RoleAssistant, got[0].Role)
				require.Len(t, got[0].Content, 1)
				call, ok := got[0].Content[0].(types.ToolCallContent)
				require.True(t, ok, "%T", got[0].Content[0])
				assert.Equal(t, "call-1", call.ToolCallID)
				assert.Equal(t, "search", call.ToolName)
				assert.Equal(t, map[string]interface{}{"query": "weather"}, call.Arguments)
				assert.False(t, call.ProviderExecuted)
				assert.Equal(t, types.RoleTool, got[1].Role)
				require.Len(t, got[1].Content, 1)
				result, ok := got[1].Content[0].(types.ToolResultContent)
				require.True(t, ok, "%T", got[1].Content[0])
				assert.Equal(t, "call-1", result.ToolCallID)
				assert.Equal(t, "search", result.ToolName)
				assert.Equal(t, &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "Tool output omitted because the tool is no longer available."}, result.Output)

				withTool, err := ConvertToModelMessages(ctx, revalidated, ConvertToModelMessagesOptions{Tools: []types.Tool{historicalTool}})
				require.NoError(t, err)
				assert.Equal(t, before, withTool)
			})
		}
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > steering messages > should add a steering message that was received before the first step
	t.Run("should add a steering message that was received before the first step", func(t *testing.T) {
		var msg UIMessage
		require.NoError(t, json.Unmarshal([]byte(`{"id":"1","role":"assistant","parts":[
			{"type":"steering-message","id":"steer-1","parts":[{"type":"text","text":"Use Celsius."}]},
			{"type":"step-start"},
			{"type":"text","text":"It is 20 degrees.","state":"done"}]}`), &msg))
		got, err := ConvertToModelMessages(ctx, []UIMessage{msg}, ConvertToModelMessagesOptions{})
		require.NoError(t, err)
		var roles []types.MessageRole
		for _, m := range got {
			roles = append(roles, m.Role)
		}
		assert.Equal(t, []types.MessageRole{types.RoleUser, types.RoleAssistant}, roles)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when ignoring incomplete tool calls > should preserve transformed approval input through a UI message round trip
	t.Run("should preserve transformed approval input through a UI message round trip", func(t *testing.T) {
		// TS tool: inputSchema z.object({count: z.string().transform(Number)}).
		// Go has no schema transform; the input refinement does the same (see
		// tsPC12CountTool), so the transform itself is not asserted separately.
		tool, refine := tsPC12CountTool()
		_, recordedJSON := tsPC13Record(t, `[
 {"type":"tool-input-available","toolCallId":"count-call","toolName":"count","input":{"count":3}},
 {"type":"tool-approval-request","approvalId":"approval-1","toolCallId":"count-call","inputSchemaInput":{"count":"3"}},
 {"type":"tool-approval-response","approvalId":"approval-1","approved":true}]`)
		persisted, err := json.Marshal(recordedJSON) // TS JSON.parse(JSON.stringify(message))
		require.NoError(t, err)
		validated, err := ValidateUIMessages(ctx, ValidateUIMessagesOptions{
			Messages: json.RawMessage("[" + string(persisted) + "]"), Tools: []types.Tool{tool}, ExperimentalRefineToolInput: refine,
		})
		require.NoError(t, err)
		got, err := ConvertToModelMessages(ctx, validated, ConvertToModelMessagesOptions{Tools: []types.Tool{tool}})
		require.NoError(t, err)
		require.Len(t, got, 2)

		assert.Equal(t, types.RoleAssistant, got[0].Role)
		require.Len(t, got[0].Content, 2)
		call, ok := got[0].Content[0].(types.ToolCallContent)
		require.True(t, ok, "%T", got[0].Content[0])
		assert.Equal(t, "count-call", call.ToolCallID)
		assert.Equal(t, "count", call.ToolName)
		assert.Equal(t, map[string]interface{}{"count": float64(3)}, call.Arguments)
		assert.False(t, call.ProviderExecuted)
		request, ok := got[0].Content[1].(types.ToolApprovalRequestContent)
		require.True(t, ok, "%T", got[0].Content[1])
		assert.Equal(t, "approval-1", request.ApprovalID)
		assert.Equal(t, "count-call", request.ToolCallID)
		assert.False(t, request.IsAutomatic)
		assert.Equal(t, map[string]interface{}{"count": "3"}, request.InputSchemaInput)

		assert.Equal(t, types.RoleTool, got[1].Role)
		require.Len(t, got[1].Content, 1)
		response, ok := got[1].Content[0].(types.ToolApprovalResponseContent)
		require.True(t, ok, "%T", got[1].Content[0])
		assert.Equal(t, "approval-1", response.ApprovalID)
		assert.True(t, response.Approved)
		assert.Empty(t, response.Reason)
		assert.False(t, response.ProviderExecuted)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in assistant messages > should not emit empty assistant message for persistent data written before model stream starts
	t.Run("should not emit empty assistant message for persistent data written before model stream starts", func(t *testing.T) {
		recorded, recordedJSON := tsPC13Record(t, `[
 {"type":"start","messageId":"msg-123"},
 {"type":"data-weather","id":"weather-1","data":{"city":"San Francisco","status":"loading"}},
 {"type":"start-step"},
 {"type":"text-start","id":"text-1"},{"type":"text-delta","id":"text-1","delta":"It is sunny."},{"type":"text-end","id":"text-1"},
 {"type":"finish-step"},{"type":"finish"}]`)
		assert.Equal(t, map[string]interface{}{
			"id": "msg-123", "role": "assistant",
			"parts": []interface{}{
				map[string]interface{}{"type": "data-weather", "id": "weather-1", "data": map[string]interface{}{"city": "San Francisco", "status": "loading"}},
				map[string]interface{}{"type": "step-start"},
				map[string]interface{}{"type": "text", "text": "It is sunny.", "state": "done"},
			},
		}, recordedJSON)
		got, err := ConvertToModelMessages(ctx, []UIMessage{recorded}, ConvertToModelMessagesOptions{})
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "It is sunny."}}}, got[0])
	})
}
