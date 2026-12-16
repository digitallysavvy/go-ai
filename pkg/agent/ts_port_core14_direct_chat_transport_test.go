package agent

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The five DirectChatTransport.sendMessages cases that core-13 left open, run
// through agent.CreateAgentUIStreamFromUIMessages (the same pipeline as
// sendMessages; Go has no transport class, so the chatId / messageId / trigger
// arguments of sendMessages and the transport constructor options map onto
// CreateAgentUIStreamFromUIMessagesOptions fields).

type tsPC14CtxKey struct{}

func tsPC14I64(v int64) *int64 { return &v }

// The TS beforeEach model with its finish usage (input total 3, output total 10).
func tsPC14HelloChunks() []provider.StreamChunk {
	chunks := tsPC13HelloWorldChunks()
	chunks[len(chunks)-1].Usage = &types.Usage{InputTokens: tsPC14I64(3), OutputTokens: tsPC14I64(10), TotalTokens: tsPC14I64(13)}
	return chunks
}

func tsPC14UserHello() json.RawMessage {
	return json.RawMessage(`[{"id":"user-1","role":"user","parts":[{"type":"text","text":"Hello"}]}]`)
}

func TestTSPortCore14_DirectChatTransportSendMessages(t *testing.T) {
	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should expose UI step snapshots through shared stream options
	t.Run("should expose UI step snapshots through shared stream options", func(t *testing.T) {
		model, _ := tsPC13DirectModel(tsPC14HelloChunks())
		a := NewToolLoopAgent(AgentConfig{Model: model})
		var mu sync.Mutex
		var events []map[string]interface{}
		chunks, errs, err := CreateAgentUIStreamFromUIMessages(context.Background(), a, CreateAgentUIStreamFromUIMessagesOptions{
			UIMessages: tsPC14UserHello(),
			UIMessageStream: ai.UIMessageStreamResultOptions{
				GenerateMessageID: func() string { return "assistant-1" },
				MessageMetadata: func(part map[string]interface{}) map[string]interface{} {
					if part["type"] != "finish-step" {
						return nil
					}
					p := part["part"].(provider.StreamChunk)
					return map[string]interface{}{"totalTokens": *p.Usage.TotalTokens}
				},
				OnStepEnd: func(ev map[string]interface{}) {
					mu.Lock()
					defer mu.Unlock()
					events = append(events, ev)
				},
			},
		})
		require.NoError(t, err)
		drainUIChunks(t, chunks, errs)

		mu.Lock()
		defer mu.Unlock()
		require.Len(t, events, 1) // toHaveBeenCalledOnce
		ev := events[0]
		assert.Equal(t, false, ev["isContinuation"])
		raw, err := json.Marshal(ev["responseMessage"])
		require.NoError(t, err)
		var msg struct {
			ID       string                 `json:"id"`
			Metadata map[string]interface{} `json:"metadata"`
			Parts    []map[string]interface{}
		}
		require.NoError(t, json.Unmarshal(raw, &msg))
		assert.Equal(t, "assistant-1", msg.ID)
		assert.Equal(t, map[string]interface{}{"totalTokens": float64(13)}, msg.Metadata)
		require.Len(t, msg.Parts, 2)
		assert.Equal(t, "step-start", msg.Parts[0]["type"])
		assert.Equal(t, "text", msg.Parts[1]["type"])
		assert.Equal(t, "Hello, world!", msg.Parts[1]["text"])
		assert.Equal(t, "done", msg.Parts[1]["state"])
	})

	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should pass abortSignal to agent
	//
	// Go has no AbortSignal object: the context is the signal. Not made: the
	// identity check (toBe(abortController.signal)). Asserted instead: the model
	// call sees the caller's context (a value set on it) and sees the caller's
	// cancel while the call runs.
	t.Run("should pass abortSignal to agent", func(t *testing.T) {
		callerCtx, cancel := context.WithCancel(context.WithValue(context.Background(), tsPC14CtxKey{}, "caller"))
		defer cancel()
		// The model call runs on the stream's goroutine and the stream ends on
		// the caller's cancel without waiting for it, so the call's findings are
		// read after it returns (modelDone), not after the stream ends.
		var seenValue interface{}
		cancelSeen := false
		modelDone := make(chan struct{})
		model := &functionalAgentLanguageModel{
			doStream: func(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
				defer close(modelDone)
				seenValue = ctx.Value(tsPC14CtxKey{})
				cancel()
				select {
				case <-ctx.Done():
					cancelSeen = true
				case <-time.After(5 * time.Second):
				}
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeStreamStart},
					{Type: provider.ChunkTypeTextStart, ID: "1"},
					{Type: provider.ChunkTypeText, ID: "1", Text: "test"},
					{Type: provider.ChunkTypeTextEnd, ID: "1"},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}), nil
			},
		}
		a := NewToolLoopAgent(AgentConfig{Model: model})
		chunks, _, err := CreateAgentUIStreamFromUIMessages(callerCtx, a, CreateAgentUIStreamFromUIMessagesOptions{
			UIMessages: json.RawMessage(`[{"id":"msg-1","role":"user","parts":[{"type":"text","text":"Hello!"}]}]`),
		})
		require.NoError(t, err)
		for range chunks { // consume the stream
		}
		select {
		case <-modelDone:
		case <-time.After(10 * time.Second):
			t.Fatal("the model call did not return after the caller's cancel")
		}
		assert.Equal(t, "caller", seenValue)
		assert.True(t, cancelSeen, "the caller's cancellation must reach the model call")
	})

	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should pass agent options to agent
	t.Run("should pass agent options to agent", func(t *testing.T) {
		var mu sync.Mutex
		var received map[string]interface{}
		model := &functionalAgentLanguageModel{
			doStream: func(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
				mu.Lock()
				received = opts.ProviderOptions
				mu.Unlock()
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeStreamStart},
					{Type: provider.ChunkTypeTextStart, ID: "1"},
					{Type: provider.ChunkTypeText, ID: "1", Text: "test"},
					{Type: provider.ChunkTypeTextEnd, ID: "1"},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}), nil
			},
		}
		a := NewToolLoopAgent(AgentConfig{
			Model: model,
			PrepareCall: func(ctx context.Context, cfg PrepareCallConfig) PrepareCallConfig {
				// TS prepareCall: ({ options, ...rest }) => ({ ...rest, providerOptions: { custom: { value: options.customOption } } })
				opts := cfg.CallOptions.(map[string]interface{})
				cfg.ProviderOptions = map[string]interface{}{"custom": map[string]interface{}{"value": opts["customOption"]}}
				return cfg
			},
		})
		chunks, errs, err := CreateAgentUIStreamFromUIMessages(context.Background(), a, CreateAgentUIStreamFromUIMessagesOptions{
			UIMessages: json.RawMessage(`[{"id":"msg-1","role":"user","parts":[{"type":"text","text":"Hello!"}]}]`),
			// TS transport option `options: { customOption: 'test-value' }`
			AgentOptions: AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{CallOptions: map[string]interface{}{"customOption": "test-value"}}},
		})
		require.NoError(t, err)
		drainUIChunks(t, chunks, errs)

		mu.Lock()
		defer mu.Unlock()
		custom, ok := received["custom"].(map[string]interface{})
		require.True(t, ok, "providerOptions: %#v", received)
		assert.Equal(t, "test-value", custom["value"])
	})

	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should apply UIMessageStreamOptions
	t.Run("should apply UIMessageStreamOptions", func(t *testing.T) {
		model, _ := tsPC13DirectModel([]provider.StreamChunk{
			{Type: provider.ChunkTypeStreamStart},
			{Type: provider.ChunkTypeReasoningStart, ID: "r1"},
			{Type: provider.ChunkTypeReasoning, ID: "r1", Reasoning: "thinking..."},
			{Type: provider.ChunkTypeReasoningEnd, ID: "r1"},
			{Type: provider.ChunkTypeTextStart, ID: "1"},
			{Type: provider.ChunkTypeText, ID: "1", Text: "result"},
			{Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
		})
		a := NewToolLoopAgent(AgentConfig{Model: model})
		yes := true
		chunks, errs, err := CreateAgentUIStreamFromUIMessages(context.Background(), a, CreateAgentUIStreamFromUIMessagesOptions{
			UIMessages:      json.RawMessage(`[{"id":"msg-1","role":"user","parts":[{"type":"text","text":"Hello!"}]}]`),
			UIMessageStream: ai.UIMessageStreamResultOptions{SendReasoning: &yes},
		})
		require.NoError(t, err)
		got := drainUIChunks(t, chunks, errs)
		var reasoning int
		for _, c := range got {
			switch c["type"] {
			case "reasoning-start", "reasoning-delta", "reasoning-end":
				reasoning++
			}
		}
		assert.Greater(t, reasoning, 0)
	})

	// TS: packages/ai/src/ui/direct-chat-transport.test.ts :: DirectChatTransport > sendMessages > should continue an approved tool call when onEnd is provided
	t.Run("should continue an approved tool call when onEnd is provided", func(t *testing.T) {
		model, _ := tsPC13DirectModel(tsPC14HelloChunks())
		var executions int
		var mu sync.Mutex
		var end map[string]interface{}
		maxRetries := 0
		a := NewToolLoopAgent(AgentConfig{
			Model:      model,
			MaxRetries: &maxRetries,
			Tools: []types.Tool{{
				Name:          "lookup",
				Parameters:    map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
				NeedsApproval: true,
				Execute: func(ctx context.Context, input map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					mu.Lock()
					executions++
					mu.Unlock()
					return "ok", nil
				},
			}},
		})
		chunks, errs, err := CreateAgentUIStreamFromUIMessages(context.Background(), a, CreateAgentUIStreamFromUIMessagesOptions{
			UIMessages: json.RawMessage(`[
				{"id":"user-1","role":"user","parts":[{"type":"text","text":"Run the lookup."}]},
				{"id":"assistant-1","role":"assistant","parts":[{"type":"tool-lookup","toolCallId":"call-1","input":{},"state":"approval-responded","approval":{"id":"approval-1","approved":true}}]}]`),
			UIMessageStream: ai.UIMessageStreamResultOptions{
				ResponseMessageID: "assistant-1", // TS sendMessages messageId: 'assistant-1'
				OnEnd: func(ev map[string]interface{}) {
					mu.Lock()
					defer mu.Unlock()
					end = ev
				},
			},
		})
		require.NoError(t, err)
		got := drainUIChunks(t, chunks, errs)

		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, 1, executions)
		var found bool
		for _, c := range got {
			if c["type"] == "tool-output-available" && c["toolCallId"] == "call-1" && c["output"] == "ok" {
				found = true
			}
		}
		assert.True(t, found, "chunks: %v", got)
		require.NotNil(t, end, "onEnd was not called")
		assert.Equal(t, true, end["isContinuation"])
		raw, err := json.Marshal(end["responseMessage"])
		require.NoError(t, err)
		var msg struct {
			ID    string                   `json:"id"`
			Parts []map[string]interface{} `json:"parts"`
		}
		require.NoError(t, json.Unmarshal(raw, &msg))
		assert.Equal(t, "assistant-1", msg.ID)
		var haveTool, haveText bool
		for _, p := range msg.Parts {
			if p["type"] == "tool-lookup" && p["toolCallId"] == "call-1" && p["state"] == "output-available" && p["output"] == "ok" {
				haveTool = true
			}
			if p["type"] == "text" && p["text"] == "Hello, world!" {
				haveText = true
			}
		}
		assert.True(t, haveTool, "parts: %v", msg.Parts)
		assert.True(t, haveText, "parts: %v", msg.Parts)
	})
}
