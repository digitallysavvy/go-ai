package ai

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Second port of the TS case packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > throws for unknown part types
// (its directive is on TestV060core13ToUIMessageChunkUnknownTypePanics, core-13).
func TestTSPortCodexUIChunkUnknownType(t *testing.T) {
	require.PanicsWithError(t, "Unknown chunk type: unknown", func() {
		ToUIMessageChunk(provider.StreamChunk{Type: "unknown"}, UIMessageStreamResultOptions{})
	})
}
