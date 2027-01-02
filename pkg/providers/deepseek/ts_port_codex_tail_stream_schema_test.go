package deepseek

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The TS case also checks Zod constructor order and validator identity. This
// pin checks its observable assertion: a nonstring stream error message is
// rejected by the public stream decoder.
func TestTSPortCodexTailDeepSeekRejectsMalformedStreamError(t *testing.T) {
	p := newDeepseekProviderWithTransport(t, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader("data: {\"error\":{\"message\":1}}\n\ndata: [DONE]\n\n"))}, nil
	})
	m, err := p.LanguageModel("deepseek-chat")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := m.DoStream(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close() //nolint:errcheck
	for {
		chunk, err := stream.Next()
		if err != nil && !errors.Is(err, io.EOF) {
			return
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if chunk != nil && chunk.Type == provider.ChunkTypeError && chunk.Err != nil {
			return
		}
	}
	t.Fatal("nonstring stream error message was not rejected")
}
