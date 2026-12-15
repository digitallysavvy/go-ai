//go:build tsportred

package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS case (not mapped, red): streamText > errors > should not read Object.prototype for missing text part ids
// TS case (not mapped, red): streamText > errors > should not read Object.prototype for missing reasoning part ids
//
// A delta for a part id that was never started (here the id "__proto__") is an
// error part naming the part kind and the id. The TS assertions that
// Object.prototype stayed clean have no Go analog: a Go map has no prototype
// chain, so "__proto__" is an ordinary key.
func TestTSPortCore2_ProtoPartIDsAreErrorParts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		chunk provider.StreamChunk
		want  string
	}{
		{"text", provider.StreamChunk{Type: provider.ChunkTypeText, ID: "__proto__", Text: "Hello"}, "text part __proto__ not found"},
		{"reasoning", provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: "__proto__", Reasoning: "Thinking..."}, "reasoning part __proto__ not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, parts := r73streamParts(t, StreamTextOptions{
				Model: r71streamModel(nil, []provider.StreamChunk{
					{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id"}},
					tc.chunk,
					r77streamFinishStop(),
				}),
				Prompt: "test-input",
			})
			for _, p := range parts {
				if p.Type == provider.ChunkTypeError {
					msg := p.Text
					if p.Err != nil {
						msg = p.Err.Error()
					}
					if msg != tc.want {
						t.Fatalf("error part = %q, want %q", msg, tc.want)
					}
					return
				}
			}
			t.Fatalf("no error part in %v", r73streamNames(parts))
		})
	}
}
