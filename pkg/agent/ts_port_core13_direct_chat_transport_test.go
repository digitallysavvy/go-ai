package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS DirectChatTransport.sendMessages is validateUIMessagesForAgent ->
// convertToModelMessages -> agent.stream -> toUIMessageStream. Go has no
// DirectChatTransport class; CreateAgentUIStreamFromUIMessages is the same
// pipeline, so these ports call it with the TS case's own messages. Not made:
// the TS transport class (chatId / messageId / trigger arguments, the
// reconnectToStream method).

// tsPC13DirectModel streams the TS beforeEach model (text "Hello", ", ",
// "world!", then finish) and records the prompt messages of each call.
func tsPC13DirectModel(chunks []provider.StreamChunk) (*functionalAgentLanguageModel, func() [][]types.Message) {
	var mu sync.Mutex
	var prompts [][]types.Message
	model := &functionalAgentLanguageModel{
		doStream: func(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
			mu.Lock()
			prompts = append(prompts, append([]types.Message(nil), opts.Prompt.Messages...))
			mu.Unlock()
			return testutil.NewMockTextStream(chunks), nil
		},
	}
	return model, func() [][]types.Message {
		mu.Lock()
		defer mu.Unlock()
		return append([][]types.Message(nil), prompts...)
	}
}

func tsPC13HelloWorldChunks() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeStreamStart},
		{Type: provider.ChunkTypeTextStart, ID: "1"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
		{Type: provider.ChunkTypeText, ID: "1", Text: ", "},
		{Type: provider.ChunkTypeText, ID: "1", Text: "world!"},
		{Type: provider.ChunkTypeTextEnd, ID: "1"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
	}
}

func TestTSPortCore13_DirectChatTransportSendMessages(t *testing.T) {
	ctx := context.Background()

	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should stream text response from agent
	t.Run("should stream text response from agent", func(t *testing.T) {
		model, _ := tsPC13DirectModel(tsPC13HelloWorldChunks())
		a := NewToolLoopAgent(AgentConfig{Model: model})
		chunks, errs, err := CreateAgentUIStreamFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
			UIMessages: json.RawMessage(`[{"id":"msg-1","role":"user","parts":[{"type":"text","text":"Hello!"}]}]`),
		})
		require.NoError(t, err)
		got := drainUIChunks(t, chunks, errs)

		var textChunks int
		var deltas []string
		for _, c := range got {
			switch c["type"] {
			case "text-start", "text-delta", "text-end":
				textChunks++
			}
			if c["type"] == "text-delta" {
				deltas = append(deltas, c["delta"].(string))
			}
		}
		assert.Greater(t, textChunks, 0)
		assert.Equal(t, []string{"Hello", ", ", "world!"}, deltas)
	})

	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should convert UI messages to model messages correctly
	t.Run("should convert UI messages to model messages correctly", func(t *testing.T) {
		model, prompts := tsPC13DirectModel(tsPC13HelloWorldChunks())
		a := NewToolLoopAgent(AgentConfig{Model: model})
		chunks, errs, err := CreateAgentUIStreamFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
			UIMessages: json.RawMessage(`[
				{"id":"msg-1","role":"user","parts":[{"type":"text","text":"First message"}]},
				{"id":"msg-2","role":"assistant","parts":[{"type":"text","text":"Assistant reply"}]},
				{"id":"msg-3","role":"user","parts":[{"type":"text","text":"Second message"}]}]`),
		})
		require.NoError(t, err)
		drainUIChunks(t, chunks, errs)

		calls := prompts()
		require.Len(t, calls, 1)
		want := []struct {
			role types.MessageRole
			text string
		}{{types.RoleUser, "First message"}, {types.RoleAssistant, "Assistant reply"}, {types.RoleUser, "Second message"}}
		require.Len(t, calls[0], len(want))
		for i, w := range want {
			assert.Equal(t, w.role, calls[0][i].Role)
			require.Len(t, calls[0][i].Content, 1)
			assert.Equal(t, types.TextContent{Text: w.text}, calls[0][i].Content[0])
		}
	})

	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should throw error for invalid messages
	t.Run("should throw error for invalid messages", func(t *testing.T) {
		model, prompts := tsPC13DirectModel(tsPC13HelloWorldChunks())
		a := NewToolLoopAgent(AgentConfig{Model: model})
		_, _, err := CreateAgentUIStreamFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
			// TS: the message has no id.
			UIMessages: json.RawMessage(`[{"role":"user","parts":[{"type":"text","text":"Hello!"}]}]`),
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "[0].id: ")
		assert.Empty(t, prompts(), "no model call for invalid messages")
	})

	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should reject stale terminal input for a currently available tool
	t.Run("should reject stale terminal input for a currently available tool", func(t *testing.T) {
		model, prompts := tsPC13DirectModel(tsPC13HelloWorldChunks())
		a := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{currentTestTool()}})
		_, _, err := CreateAgentUIStreamFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
			UIMessages: json.RawMessage(`[{"id":"assistant-1","role":"assistant","parts":[{"type":"tool-current","toolCallId":"call-1","state":"output-available","input":{"previous":"value"},"output":{"result":"done"}}]}]`),
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Type validation failed for messages[0].parts[0].input")
		assert.Empty(t, prompts())
	})

	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should continue with terminal tool history without exposing output when tools are omitted
	t.Run("should continue with terminal tool history without exposing output when tools are omitted", func(t *testing.T) {
		model, prompts := tsPC13DirectModel(tsPC13HelloWorldChunks())
		a := NewToolLoopAgent(AgentConfig{Model: model})
		chunks, errs, err := CreateAgentUIStreamFromUIMessages(ctx, a, CreateAgentUIStreamFromUIMessagesOptions{
			UIMessages: json.RawMessage(`[
				{"id":"assistant-1","role":"assistant","parts":[{"type":"tool-removed","toolCallId":"call-1","state":"output-available","input":{"previous":"value"},"output":{"result":"done"}}]},
				{"id":"user-1","role":"user","parts":[{"type":"text","text":"continue"}]}]`),
		})
		require.NoError(t, err)
		drainUIChunks(t, chunks, errs)

		calls := prompts()
		require.Len(t, calls, 1)
		require.Len(t, calls[0], 3)
		assert.Equal(t, types.RoleAssistant, calls[0][0].Role)
		require.Len(t, calls[0][0].Content, 1)
		call, ok := calls[0][0].Content[0].(types.ToolCallContent)
		require.True(t, ok, "%T", calls[0][0].Content[0])
		assert.Equal(t, "call-1", call.ToolCallID)
		assert.Equal(t, "removed", call.ToolName)
		assert.Equal(t, map[string]interface{}{"previous": "value"}, call.Arguments)

		assert.Equal(t, types.RoleTool, calls[0][1].Role)
		require.Len(t, calls[0][1].Content, 1)
		result, ok := calls[0][1].Content[0].(types.ToolResultContent)
		require.True(t, ok, "%T", calls[0][1].Content[0])
		assert.Equal(t, "call-1", result.ToolCallID)
		assert.Equal(t, "removed", result.ToolName)
		assert.Equal(t, &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "Tool output omitted because the tool is no longer available."}, result.Output)

		assert.Equal(t, types.RoleUser, calls[0][2].Role)
		require.Len(t, calls[0][2].Content, 1)
		assert.Equal(t, types.TextContent{Text: "continue"}, calls[0][2].Content[0])
		assert.False(t, strings.Contains(callsText(calls[0]), `"result":"done"`), "the persisted output must not reach the model")
	})
}

func callsText(messages []types.Message) string {
	data, _ := json.Marshal(messages)
	return string(data)
}
