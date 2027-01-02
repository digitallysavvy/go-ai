//go:build tsportred

package langchain

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// TS key d5992c3c33f6
// TS: packages/langchain/src/adapter.test.ts :: toUIMessageStream > should handle text streaming from messages
func TestTSPortCodexNaportLangChainFullMessagesAreNotTextDeltas(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	events := make(chan interface{}, 3)
	for _, text := range []string{"Hello", " World"} {
		msg := map[string]interface{}{
			"lc":     1,
			"type":   "constructor",
			"id":     []interface{}{"langchain_core", "messages", "AIMessage"},
			"kwargs": map[string]interface{}{"content": text, "id": "msg-1"},
		}
		events <- []interface{}{"messages", []interface{}{msg}}
	}
	events <- []interface{}{"values", map[string]interface{}{}}
	close(events)

	out, errs := ToUIMessageStreamFromAny(ctx, events)
	got := collectOutputChunks(t, out, errs)
	want := []ai.UIMessageChunk{{"type": "start"}, {"type": "finish"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks = %#v, want %#v", got, want)
	}
}
