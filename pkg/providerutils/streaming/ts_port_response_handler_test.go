package streaming

import (
	"encoding/json"
	"strings"
	"testing"
)

// TS createEventSourceResponseHandler(schema, { maxEventSize }) is
// NewSSEParserWithOptions(body, WithMaxEventSize(n)); the first
// reader.read() is the first Next(); the schema parse is a JSON decode of the
// event data. The TS event is split at 60 characters so the limit applies to
// data buffered across chunks.

var tsPortRHEvent = `data: {"value":"` + strings.Repeat("x", 100) + "\"}\n\n"

func tsPortRHFirstEvent(t *testing.T, maxEventSize int) (*SSEEvent, error) {
	t.Helper()
	body := &r100provbChunkReader{chunks: []string{tsPortRHEvent[:60], tsPortRHEvent[60:]}}
	return NewSSEParserWithOptions(body, WithMaxEventSize(maxEventSize)).Next()
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createEventSourceResponseHandler > maxEventSize > should fail the stream when an event is larger than maxEventSize
func TestTSPortRHEventSourceFailsWhenEventLargerThanMaxEventSize(t *testing.T) {
	_, err := tsPortRHFirstEvent(t, 50)
	r100provbIsMaxBuffer(t, err)
	if got := err.(*SSEParseError).Type; got != "max-buffer-size-exceeded" {
		t.Fatalf("type = %q", got)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createEventSourceResponseHandler > maxEventSize > should parse an event within maxEventSize
func TestTSPortRHEventSourceParsesEventWithinMaxEventSize(t *testing.T) {
	ev, err := tsPortRHFirstEvent(t, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var value struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal([]byte(ev.Data), &value); err != nil {
		t.Fatal(err)
	}
	if value.Value != strings.Repeat("x", 100) {
		t.Fatalf("value = %q", value.Value)
	}
}
