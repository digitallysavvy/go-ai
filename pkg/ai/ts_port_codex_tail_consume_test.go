package ai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type codexTailStreamError struct {
	name, message string
}

func (e codexTailStreamError) ErrorName() string { return e.name }
func (e codexTailStreamError) Error() string     { return e.message }

func TestTSPortCodexTailConsumeStreamErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"abort_error", codexTailStreamError{"AbortError", "Stream aborted"}},
		{"response_aborted", codexTailStreamError{"ResponseAborted", "Response aborted"}},
		{"any_error", errors.New("Some error")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			codexTailAssertConsumedError(t, tc.err)
		})
	}
}

// The terminal provider failure is available to the consuming caller as
// an error return instead of a per-consumer callback.
func TestTSPortCodexTailConsumeStreamTerminalErrorReturn(t *testing.T) {
	codexTailAssertConsumedError(t, errors.New("Some error"))
}

func codexTailAssertConsumedError(t *testing.T, want error) {
	t.Helper()
	result := codexTailFailedStream(t, want)
	if err := result.ConsumeStream(); err == nil || err.Error() != want.Error() {
		t.Fatalf("ConsumeStream error=%v, want %q", err, want)
	}
	stream := result.Stream()
	defer stream.Close() //nolint:errcheck
	var text strings.Builder
	for {
		chunk, err := stream.Next()
		if err != nil {
			break
		}
		if chunk.Type == provider.ChunkTypeText {
			text.WriteString(chunk.Text)
		}
	}
	if text.String() != "Hello" {
		t.Fatalf("drained text=%q, want Hello", text.String())
	}

}

func codexTailFailedStream(t *testing.T, cause error) *StreamTextResult {
	t.Helper()
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return &r76streamPullStream{chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"},
			{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
		}, fail: func() error { return cause }}, nil
	}}
	result, err := StreamText(t.Context(), StreamTextOptions{Model: model, Prompt: "test-input"})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
