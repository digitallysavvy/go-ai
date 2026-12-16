package eventstream

import (
	"bytes"
	"fmt"
	"io"
	"testing"
)

// Ports of packages/amazon-bedrock/src/amazon-bedrock-event-stream-decoder.test.ts.
// TS createEvent builds an event frame with :message-type event, :event-type
// chunk; the TS decoder reads a ReadableStream of chunks and calls
// processEvent for each frame, Go's Decoder returns each frame from Next.

func tsedEvent(t *testing.T, data string) []byte {
	return buildFrame(t, map[string]string{":message-type": "event", ":event-type": "chunk"}, []byte(data))
}

func tsedAll(r io.Reader) (events []string, err error) {
	d := NewDecoder(r)
	for {
		ev, err := d.Next()
		if err == io.EOF {
			return events, nil
		}
		if err != nil {
			return events, err
		}
		events = append(events, string(ev.Data))
	}
}

func TestTSPortEventStreamDecoder(t *testing.T) {
	// TS: packages/amazon-bedrock/src/amazon-bedrock-event-stream-decoder.test.ts :: createAmazonBedrockEventStreamDecoder > surfaces frame decode errors instead of stranding later frames
	t.Run("frame decode error surfaces", func(t *testing.T) {
		corrupted := tsedEvent(t, "corrupted")
		corrupted[len(corrupted)-1] ^= 0xff
		stream := append(append([]byte{}, corrupted...), tsedEvent(t, "later")...)
		events, err := tsedAll(bytes.NewReader(stream))
		if err == nil {
			t.Fatal("no error for the corrupted frame")
		}
		if len(events) != 0 {
			t.Fatalf("events delivered before the error: %v", events)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-event-stream-decoder.test.ts :: createAmazonBedrockEventStreamDecoder > processes frames split across chunks
	t.Run("frame split across chunks", func(t *testing.T) {
		frame := tsedEvent(t, "data")
		mid := len(frame) / 2
		// a reader that returns the two halves as two reads
		r := io.MultiReader(bytes.NewReader(frame[:mid]), bytes.NewReader(frame[mid:]))
		events, err := tsedAll(r)
		if err != nil || len(events) != 1 || events[0] != "data" {
			t.Fatalf("events = %v, err = %v", events, err)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-event-stream-decoder.test.ts :: createAmazonBedrockEventStreamDecoder > rejects when EOF leaves an incomplete frame
	t.Run("incomplete frame at EOF", func(t *testing.T) {
		frame := tsedEvent(t, "data")
		incomplete := frame[:len(frame)-1]
		_, err := tsedAll(bytes.NewReader(incomplete))
		want := fmt.Sprintf("Incomplete Amazon Bedrock event-stream frame: %d buffered bytes remain at end of stream.", len(incomplete))
		if err == nil || err.Error() != want {
			t.Fatalf("error = %v, want %q", err, want)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-event-stream-decoder.test.ts :: createAmazonBedrockEventStreamDecoder > allows EOF at a complete frame boundary
	t.Run("EOF at a frame boundary", func(t *testing.T) {
		events, err := tsedAll(bytes.NewReader(tsedEvent(t, "data")))
		if err != nil || len(events) != 1 || events[0] != "data" {
			t.Fatalf("events = %v, err = %v", events, err)
		}
	})
}
