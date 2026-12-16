package ai

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func v060c3TextChan(texts ...string) <-chan string {
	ch := make(chan string, len(texts))
	for _, s := range texts {
		ch <- s
	}
	close(ch)
	return ch
}

func v060c3CollectUI(t *testing.T, ctx context.Context, in <-chan string) []UIMessageChunk {
	t.Helper()
	out := TransformTextToUIMessageStream(ctx, in)
	var got []UIMessageChunk
	watchdog := time.After(20 * time.Second)
	for {
		select {
		case c, ok := <-out:
			if !ok {
				return got
			}
			got = append(got, c)
		case <-watchdog:
			t.Fatal("watchdog: the UI stream did not end")
		}
	}
}

func TestV060Core3TransformTextToUIMessageStream(t *testing.T) {
	head := []UIMessageChunk{{"type": "start"}, {"type": "start-step"}, {"type": "text-start", "id": "text-1"}}
	tail := []UIMessageChunk{{"type": "text-end", "id": "text-1"}, {"type": "finish-step"}, {"type": "finish"}}
	delta := func(d string) UIMessageChunk { return UIMessageChunk{"type": "text-delta", "id": "text-1", "delta": d} }
	cases := []struct {
		name   string
		in     []string
		deltas []UIMessageChunk
	}{
		// TS: packages/ai/src/ui/transform-text-to-ui-message-stream.test.ts :: transformTextToUiMessageStream > should transform text stream into UI message stream with correct sequence
		{"correct sequence", []string{"Hello", " ", "World"}, []UIMessageChunk{delta("Hello"), delta(" "), delta("World")}},
		// TS: packages/ai/src/ui/transform-text-to-ui-message-stream.test.ts :: transformTextToUiMessageStream > should handle empty streams correctly
		{"empty stream", nil, nil},
		// TS: packages/ai/src/ui/transform-text-to-ui-message-stream.test.ts :: transformTextToUiMessageStream > should handle single chunk streams
		{"single chunk", []string{"Complete message"}, []UIMessageChunk{delta("Complete message")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := append(append(append([]UIMessageChunk{}, head...), tc.deltas...), tail...)
			if got := v060c3CollectUI(t, context.Background(), v060c3TextChan(tc.in...)); !reflect.DeepEqual(got, want) {
				t.Fatalf("chunks = %v, want %v", got, want)
			}
		})
	}
}

// TestV060Core3TransformTextToUIMessageStreamCancel: a cancelled ctx ends the
// stream (the channel closes) although the text source stays open.
func TestV060Core3TransformTextToUIMessageStreamCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	open := make(chan string)
	out := TransformTextToUIMessageStream(ctx, open)
	if c := <-out; c["type"] != "start" {
		t.Fatalf("first chunk = %v", c)
	}
	cancel()
	watchdog := time.After(20 * time.Second)
	for {
		select {
		case _, ok := <-out:
			if !ok {
				return
			}
		case <-watchdog:
			t.Fatal("watchdog: the UI stream did not close after cancel")
		}
	}
}
