//go:build tsportred

package ai

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > throws for unknown part types
func TestTSPortCodexUIChunkUnknownType(t *testing.T) {
	require.PanicsWithError(t, "Unknown chunk type: unknown", func() {
		ToUIMessageChunk(provider.StreamChunk{Type: "unknown"}, UIMessageStreamResultOptions{})
	})
}
