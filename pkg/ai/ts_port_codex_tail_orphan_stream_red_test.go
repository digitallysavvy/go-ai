//go:build tsportred

package ai

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func TestTSPortCodexTailStreamMissingBlockID(t *testing.T) {
	const id = "__proto__"
	cases := []struct {
		name  string
		delta provider.StreamChunk
		want  string
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > errors > should not read Object.prototype for missing text part ids
		{"text", provider.StreamChunk{Type: provider.ChunkTypeText, ID: id, Text: "Hello"}, "text part __proto__ not found"},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > errors > should not read Object.prototype for missing reasoning part ids
		{"reasoning", provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: id, Reasoning: "Thinking..."}, "reasoning part __proto__ not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				input, output := int64(3), int64(10)
				usage := types.Usage{InputTokens: &input, OutputTokens: &output, InputDetails: &types.InputTokenDetails{NoCacheTokens: &input}, OutputDetails: &types.OutputTokenDetails{TextTokens: &output}}
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.Unix(0, 0)}},
					tc.delta,
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: &usage},
				}), nil
			}}
			result, err := StreamText(t.Context(), StreamTextOptions{Model: model, Prompt: "test-input", OnError: func(context.Context, error) {}})
			if err != nil {
				t.Fatal(err)
			}
			stream := result.Stream()
			defer stream.Close() //nolint:errcheck
			for {
				chunk, err := stream.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if chunk.Type == provider.ChunkTypeError && chunk.Err != nil && chunk.Err.Error() == tc.want {
					return
				}
			}
			t.Fatalf("stream lacks error part %q", tc.want)
		})
	}
}
