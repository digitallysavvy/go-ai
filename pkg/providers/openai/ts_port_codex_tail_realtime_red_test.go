//go:build tsportred

package openai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestTSPortCodexTailRealtimeEventID(t *testing.T) {
	instructions := "Be concise."
	cases := []struct {
		name  string
		event provider.RealtimeClientEvent
		body  string
	}{
		// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: serializeOpenAIRealtimeClientEvent > preserves session-update eventId %j on the wire
		{"session_update", provider.RealtimeClientEvent{Type: "session-update", Config: provider.RealtimeSessionConfig{Instructions: &instructions}}, `{"type":"session.update","session":{"type":"realtime","model":"gpt-realtime","instructions":"Be concise."}}`},
		// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: serializeOpenAIRealtimeClientEvent > preserves input-audio-append eventId %j on the wire
		{"audio_append", provider.RealtimeClientEvent{Type: "input-audio-append", Audio: "AA=="}, `{"type":"input_audio_buffer.append","audio":"AA=="}`},
	}
	m := tsRTModel()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, id := range []struct {
				name  string
				value *string
			}{{"client_event", tailEventID("client-event")}, {"empty", tailEventID("")}, {"unset", nil}} {
				t.Run(id.name, func(t *testing.T) {
					event := tc.event
					want := tsRTJSON(t, tc.body).(map[string]any)
					if id.value != nil {
						event.EventID = *id.value
						want["event_id"] = *id.value
					}
					raw, err := m.SerializeClientEvent(event)
					if err != nil {
						t.Fatal(err)
					}
					if got := tsRTJSON(t, raw); !reflect.DeepEqual(got, want) {
						t.Errorf("event=%s, want %v", raw, want)
					}
				})
			}
		})
	}
}

func tailEventID(v string) *string { return &v }
