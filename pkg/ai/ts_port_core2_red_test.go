//go:build tsportred

package ai

import (
	"context"
	"sync"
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

// TS case (not mapped, red): streamText > result.toUIMessageStream > should call onFinish when stream is aborted via AbortController
//
// The TS provider stream starts a response, emits "Hello" and " world", and
// errors when the signal aborts. Three UI chunks are read, then the call is
// aborted: the next chunk is an abort chunk, onFinish runs once with the
// assistant message and isAborted true. TS reads three chunks and the stream
// is pulled lazily, so the text part is still empty then; Go's call context
// plays the AbortController.
func TestTSPortCore2_UIStreamAbortedViaContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &r70ChanStream{ch: make(chan provider.StreamChunk, 8)}
	src.ch <- provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "msg-1", ModelID: "test-model"}}
	src.ch <- provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "1"}
	src.ch <- provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"}
	src.ch <- provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: " world"}
	r, err := StreamText(ctx, StreamTextOptions{Prompt: "Say hello", Model: r69Model(func() (provider.TextStream, error) { return src, nil }), OnError: func(context.Context, error) {}})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var finishes []map[string]interface{}
	ch, errs := r.ToUIMessageStream(context.Background(), UIMessageStreamResultOptions{OnFinish: func(e map[string]interface{}) { mu.Lock(); finishes = append(finishes, e); mu.Unlock() }})
	for i := 0; i < 3; i++ {
		<-ch
	}
	cancel()
	close(src.ch)
	var abortChunk UIMessageChunk
	if c, ok := <-ch; ok {
		abortChunk = c
	}
	if abortChunk["type"] != "abort" {
		t.Fatalf("chunk after abort = %v, want type abort", abortChunk)
	}
	for range ch {
	}
	for range errs {
	}
	mu.Lock()
	defer mu.Unlock()
	if len(finishes) != 1 {
		t.Fatalf("onFinish calls = %d, want 1", len(finishes))
	}
	text := tsPortCore2TextPart(t, finishes[0])
	if text["text"] != "" {
		t.Fatalf("text part text = %q, want empty (TS: text was not streamed yet when aborted)", text["text"])
	}
	if finishes[0]["isAborted"] != true {
		t.Fatalf("isAborted = %v, want true", finishes[0]["isAborted"])
	}
}
