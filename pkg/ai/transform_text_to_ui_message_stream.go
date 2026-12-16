package ai

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// TransformTextToUIMessageStream serves a plain text stream as a UI message
// stream (TS transformTextToUiMessageStream): start, start-step and a
// text-start with id "text-1", one text-delta per text, then text-end,
// finish-step and finish once text is closed. The returned channel is closed
// after the finish chunk, or early when ctx ends (without the closing
// chunks).
func TransformTextToUIMessageStream(ctx context.Context, text <-chan string) <-chan UIMessageChunk {
	out := make(chan UIMessageChunk)
	guard.Go("text to UI message stream", func() {
		send := func(chunk UIMessageChunk) bool {
			select {
			case out <- chunk:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for _, chunk := range []UIMessageChunk{{"type": "start"}, {"type": "start-step"}, {"type": "text-start", "id": "text-1"}} {
			if !send(chunk) {
				return
			}
		}
		for {
			var delta string
			var ok bool
			select {
			case delta, ok = <-text:
			case <-ctx.Done():
				return
			}
			if !ok {
				break
			}
			if !send(UIMessageChunk{"type": "text-delta", "id": "text-1", "delta": delta}) {
				return
			}
		}
		for _, chunk := range []UIMessageChunk{{"type": "text-end", "id": "text-1"}, {"type": "finish-step"}, {"type": "finish"}} {
			if !send(chunk) {
				return
			}
		}
	}, func(*guard.Fault) { close(out) })
	return out
}
