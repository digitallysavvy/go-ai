package ai

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func TestTSPortCodexUIProcessTextStream(t *testing.T) {
	cases := []struct {
		name string
		text []string
	}{
		// TS: packages/ai/src/ui/process-text-stream.test.ts :: processTextStream > should process stream chunks correctly
		{"Chunks", []string{"Hello", " ", "World"}},
		// TS: packages/ai/src/ui/process-text-stream.test.ts :: processTextStream > should handle empty streams
		{"Empty", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts := make([]provider.StreamChunk, 0, len(tc.text))
			for _, text := range tc.text {
				parts = append(parts, provider.StreamChunk{Type: provider.ChunkTypeText, Text: text})
			}
			var chunks []string
			for text, err := range StreamTextDeltas(testutil.NewMockTextStream(parts)) {
				require.NoError(t, err)
				chunks = append(chunks, text)
			}
			require.Len(t, chunks, len(tc.text))
			require.Equal(t, tc.text, chunks)
		})
	}
}
