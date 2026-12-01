package googlevertex

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS google-vertex transcription model test: the streaming-only error names
// streamTranscription (f958ef0e21).
func TestR112GradGeminiTranscriptionStreamingOnlyMessage(t *testing.T) {
	prov := newVertexTestProvider(t, "http://example.invalid")
	model := NewGeminiTranscriptionModel(prov, ModelGemini35TranscribeLive)
	_, err := model.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1}, MimeType: "audio/wav"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Use ai.StreamTranscription, or a unary model such as")
	assert.NotContains(t, err.Error(), "Experimental")
}
