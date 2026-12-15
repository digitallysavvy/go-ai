package middleware

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core21Simulate runs a generate result through SimulateStreamingMiddleware on a wrapped model and
// returns every stream chunk. The model has no stream function, so only doGenerate can supply the result.
func core21Simulate(t *testing.T, res *types.GenerateResult) []*provider.StreamChunk {
	t.Helper()
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) { return res, nil },
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			t.Error("doStream must not be called")
			return nil, nil
		},
	}
	wrapped := WrapLanguageModel(model, []*LanguageModelMiddleware{SimulateStreamingMiddleware()}, nil, nil)
	stream, err := wrapped.DoStream(context.Background(), &provider.GenerateOptions{})
	if err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	var out []*provider.StreamChunk
	for {
		c, err := stream.Next()
		if err != nil {
			break
		}
		out = append(out, c)
	}
	_ = stream.Close()
	return out
}

func core21SimSeq(out []*provider.StreamChunk) []string {
	var s []string
	for _, c := range out {
		meta := ""
		if len(c.ProviderMetadata) > 0 {
			meta = "|" + string(c.ProviderMetadata)
		}
		switch c.Type {
		case provider.ChunkTypeTextStart, provider.ChunkTypeTextEnd, provider.ChunkTypeReasoningStart, provider.ChunkTypeReasoningEnd:
			s = append(s, string(c.Type)+":"+c.ID+meta)
		case provider.ChunkTypeText:
			s = append(s, "text-delta:"+c.ID+":"+c.Text)
		case provider.ChunkTypeReasoning:
			s = append(s, "reasoning-delta:"+c.ID+":"+c.Reasoning)
		case provider.ChunkTypeToolCall:
			s = append(s, "tool-call:"+c.ToolCall.ID)
		case provider.ChunkTypeFinish:
			s = append(s, "finish:"+string(c.FinishReason)+meta)
		}
	}
	return s
}

func core21SimMeta(v string) json.RawMessage { return json.RawMessage(v) }

// TS: packages/ai/src/middleware/simulate-streaming-middleware.test.ts :: simulateStreamingMiddleware > should simulate streaming with reasoning as string
func TestTSPortCore21SimulateStreamingReasoningString(t *testing.T) {
	// Chunk sequence of the middleware (the streamText start/start-step/finish-step wrapper parts are not compared).
	out := core21Simulate(t, core21GenResult(types.ReasoningContent{Text: "This is the reasoning process"}, types.TextContent{Text: "This is a test response"}))
	core21Check(t, core21SimSeq(out), []string{
		"reasoning-start:0", "reasoning-delta:0:This is the reasoning process", "reasoning-end:0",
		"text-start:1", "text-delta:1:This is a test response", "text-end:1", "finish:stop",
	})
}

// TS: packages/ai/src/middleware/simulate-streaming-middleware.test.ts :: simulateStreamingMiddleware > should simulate streaming with reasoning as array of text objects
func TestTSPortCore21SimulateStreamingReasoningArrayText(t *testing.T) {
	sig := core21SimMeta(`{"testProvider":{"signature":"abc"}}`)
	out := core21Simulate(t, core21GenResult(
		types.TextContent{Text: "This is a test response"},
		types.ReasoningContent{Text: "First reasoning step"},
		types.ReasoningContent{Text: "Second reasoning step"},
		types.ReasoningContent{Text: "", ProviderMetadata: sig},
	))
	core21Check(t, core21SimSeq(out), []string{
		"text-start:0", "text-delta:0:This is a test response", "text-end:0",
		"reasoning-start:1", "reasoning-delta:1:First reasoning step", "reasoning-end:1",
		"reasoning-start:2", "reasoning-delta:2:Second reasoning step", "reasoning-end:2",
		"reasoning-start:3|" + string(sig), "reasoning-delta:3:", "reasoning-end:3",
		"finish:stop",
	})
}

// TS: packages/ai/src/middleware/simulate-streaming-middleware.test.ts :: simulateStreamingMiddleware > should simulate streaming with reasoning as array of mixed objects
func TestTSPortCore21SimulateStreamingReasoningMixed(t *testing.T) {
	red := core21SimMeta(`{"testProvider":{"isRedacted":true}}`)
	out := core21Simulate(t, core21GenResult(
		types.ReasoningContent{Text: "First reasoning step"},
		types.ReasoningContent{Text: "data", ProviderMetadata: red},
		types.TextContent{Text: "This is a test response"},
	))
	core21Check(t, core21SimSeq(out), []string{
		"reasoning-start:0", "reasoning-delta:0:First reasoning step", "reasoning-end:0",
		"reasoning-start:1|" + string(red), "reasoning-delta:1:data", "reasoning-end:1",
		"text-start:2", "text-delta:2:This is a test response", "text-end:2",
		"finish:stop",
	})
}

// TS: packages/ai/src/middleware/simulate-streaming-middleware.test.ts :: simulateStreamingMiddleware > should preserve additional metadata in the response
func TestTSPortCore21SimulateStreamingResponseMetadata(t *testing.T) {
	res := core21GenResult(types.TextContent{Text: "This is a test response"})
	res.ProviderMetadata = map[string]interface{}{"custom": map[string]interface{}{"key": "value"}}
	out := core21Simulate(t, res)
	core21Check(t, core21SimSeq(out), []string{
		"text-start:0", "text-delta:0:This is a test response", "text-end:0",
		`finish:stop|{"custom":{"key":"value"}}`,
	})
}

// TS: packages/ai/src/middleware/simulate-streaming-middleware.test.ts :: simulateStreamingMiddleware > should handle empty text response
func TestTSPortCore21SimulateStreamingEmptyText(t *testing.T) {
	// Snapshot: no text block at all (start, start-step, finish-step, finish only); middleware level: just the finish.
	out := core21Simulate(t, core21GenResult(types.TextContent{Text: ""}))
	core21Check(t, core21SimSeq(out), []string{"finish:stop"})
}

// TS: packages/ai/src/middleware/simulate-streaming-middleware.test.ts :: simulateStreamingMiddleware > should pass through warnings from the model
func TestTSPortCore21SimulateStreamingWarnings(t *testing.T) {
	// Go's types.Warning has no code field, so the TS `code: 'test_warning'` part of the input and the
	// expected value is not expressible; type and message are asserted.
	res := core21GenResult(types.TextContent{Text: "This is a test response"})
	res.Warnings = []types.Warning{{Type: "other", Message: "Test warning"}}
	out := core21Simulate(t, res)
	var got []types.Warning
	for _, c := range out {
		if c.Type == provider.ChunkTypeStreamStart {
			got = c.Warnings
		}
	}
	if !reflect.DeepEqual(got, []types.Warning{{Type: "other", Message: "Test warning"}}) {
		t.Fatalf("stream-start warnings = %#v", got)
	}
}

// TS: packages/ai/src/middleware/simulate-streaming-middleware.test.ts :: simulateStreamingMiddleware > should preserve provider metadata from generated text
func TestTSPortCore21SimulateStreamingTextProviderMetadata(t *testing.T) {
	// TS asserts result.content and response.messages (providerOptions); the middleware-level counterpart
	// is the text-start chunk carrying the part's providerMetadata unchanged. Messages are not built here.
	pm := core21SimMeta(`{"testProvider":{"signature":"test-signature"}}`)
	out := core21Simulate(t, core21GenResult(types.TextContent{Text: "This is a test response", ProviderMetadata: pm}))
	core21Check(t, core21SimSeq(out), []string{
		"text-start:0|" + string(pm), "text-delta:0:This is a test response", "text-end:0", "finish:stop",
	})
}
