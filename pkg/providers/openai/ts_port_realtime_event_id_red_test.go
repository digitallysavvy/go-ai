//go:build tsportred

package openai

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Finding, not credited: TS serializeOpenAIRealtimeClientEvent keeps a
// present-but-empty eventId (”) on the wire (event_id: ""), for
// session-update and input-audio-append (openai-realtime-event-mapper.test.ts
// "preserves session-update eventId %j on the wire" and "preserves
// input-audio-append eventId %j on the wire"). Go RealtimeClientEvent.EventID
// is a plain string, so "" is indistinguishable from unset and no event_id is
// written. Run with -tags tsportred.
func TestTSPortRedRealtimeEmptyEventIDOnTheWire(t *testing.T) {
	m := NewRealtimeModel(New(Config{APIKey: "test-api-key"}), "gpt-realtime")
	raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "input-audio-append", Audio: "AA==", EventID: ""})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"event_id":""`) {
		t.Fatalf("wire = %s, want event_id \"\" kept as TS does for eventId ''", raw)
	}
}
