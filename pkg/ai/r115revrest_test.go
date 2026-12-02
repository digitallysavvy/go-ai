package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r115revrestBoom struct{}

func (r115revrestBoom) MarshalJSON() ([]byte, error) { panic("r115 marshal boom") }

// A message whose metadata holds a value with a panicking marshaler: an error
// (SafeValidateUIMessages returns a result), not a crash.
func TestR115revrestValidateUIMessagesMarshalPanic(t *testing.T) {
	msgs := []UIMessage{{ID: "m1", Role: "user", Metadata: r115revrestBoom{}, Parts: []UIMessagePart{}}}
	res := SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: msgs})
	if res.Success {
		t.Fatal("expected a failure result")
	}
}

// Golden: a StreamText run that finishes normally keeps its reason on every
// UI path (TS to-ui-message-chunk copies part.finishReason); only an empty
// reason is left out. The reader accepts both spellings, and the "" a v0.5.x
// writer produced.
func TestR115revrestNormalFinishKeepsReasonAndReaderAcceptsBoth(t *testing.T) {
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeText, Text: "hi"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
		}), nil
	}}
	last := func(opt func(*StreamTextResult) (<-chan UIMessageChunk, <-chan error)) string {
		res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p"})
		if err != nil {
			t.Fatal(err)
		}
		ch, errc := opt(res)
		var lines []string
		for c := range ch {
			b, _ := json.Marshal(map[string]interface{}(c))
			lines = append(lines, string(b))
		}
		<-errc
		return lines[len(lines)-1]
	}
	const want = `{"finishReason":"stop","type":"finish"}`
	if got := last(func(r *StreamTextResult) (<-chan UIMessageChunk, <-chan error) {
		return ToUIMessageStream(context.Background(), r.Stream())
	}); got != want {
		t.Fatalf("Stream path: %s", got)
	}
	if got := last(func(r *StreamTextResult) (<-chan UIMessageChunk, <-chan error) {
		return r.ToUIMessageStream(context.Background())
	}); got != want {
		t.Fatalf("result path: %s", got)
	}
	c, _ := ToUIMessageChunk(provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonLength}, UIMessageStreamResultOptions{})
	if b, _ := json.Marshal(map[string]interface{}(c)); string(b) != `{"finishReason":"length","type":"finish"}` {
		t.Fatalf("single part: %s", b)
	}
	for _, finish := range []string{`{"type":"finish"}`, `{"type":"finish","finishReason":"stop"}`, `{"type":"finish","finishReason":""}`} {
		sse := "data: {\"type\":\"start\"}\n\ndata: " + finish + "\n\n"
		chunks, err := ReadUIMessageStream(strings.NewReader(sse))
		if err != nil || len(chunks) != 2 || chunks[1]["type"] != "finish" {
			t.Fatalf("%s: %v %v", finish, chunks, err)
		}
		ch := make(chan UIMessageChunk, 2)
		ch <- chunks[0]
		ch <- chunks[1]
		close(ch)
		snaps, errs := ReadUIMessages(context.Background(), ReadUIMessagesOptions{Stream: ch})
		for range snaps {
		}
		if err := <-errs; err != nil {
			t.Fatalf("%s: ReadUIMessages: %v", finish, err)
		}
	}
}
