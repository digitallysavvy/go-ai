//go:build tsportred

package ai

import (
	"context"
	"errors"
	"slices"
	"sync"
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
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.consumeStream > should ignore AbortError during stream consumption
		{"abort_error", codexTailStreamError{"AbortError", "Stream aborted"}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.consumeStream > should ignore ResponseAborted error during stream consumption
		{"response_aborted", codexTailStreamError{"ResponseAborted", "Response aborted"}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.consumeStream > should ignore any errors during stream consumption
		{"any_error", errors.New("Some error")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := codexTailFailedStream(t, tc.err, nil)
			if err := result.ConsumeStream(); err != nil {
				t.Fatalf("ConsumeStream error = %v, want nil", err)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.consumeStream > should call the onError callback with the error
func TestTSPortCodexTailConsumeStreamOnError(t *testing.T) {
	want := errors.New("Some error")
	var mu sync.Mutex
	var seen []error
	result := codexTailFailedStream(t, want, func(_ context.Context, err error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, err)
	})
	if err := result.ConsumeStream(); err != nil {
		t.Errorf("ConsumeStream error = %v, want nil", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.ContainsFunc(seen, func(err error) bool { return err != nil && err.Error() == "Some error" }) {
		t.Errorf("OnError observed %v, want Some error", seen)
	}
}

func codexTailFailedStream(t *testing.T, cause error, onError func(context.Context, error)) *StreamTextResult {
	t.Helper()
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return &r76streamPullStream{chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"},
			{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
		}, fail: func() error { return cause }}, nil
	}}
	result, err := StreamText(t.Context(), StreamTextOptions{Model: model, Prompt: "test-input", OnError: onError})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
