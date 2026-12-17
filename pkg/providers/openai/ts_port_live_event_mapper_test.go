package openai

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Port of packages/openai/src/live/openai-live-event-mapper.test.ts through
// OpenAIRealtimeModelLive.ParseServerEvent. The Go event marshals with the TS
// property names, so toMatchObject becomes a subset comparison of the event's
// JSON; "not.toHaveProperty" is a missing JSON key (omitempty). The Go Live
// model has only the stateless parser (no createServerEventParser).

func tsLiveModel() *OpenAIRealtimeModelLive {
	return NewRealtimeModelLive(New(Config{APIKey: "test-api-key"}), "gpt-live-1")
}

func tsLiveParse(t *testing.T, raw string) []provider.RealtimeServerEvent {
	t.Helper()
	events, err := tsLiveModel().ParseServerEvent(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("ParseServerEvent(%s): %v", raw, err)
	}
	return events
}

// tsLiveSubset reports whether every key of want is in got with an equal value.
func tsLiveSubset(got, want map[string]interface{}) bool {
	for k, w := range want {
		g, ok := got[k]
		if !ok {
			return false
		}
		if wm, isMap := w.(map[string]interface{}); isMap {
			gm, ok := g.(map[string]interface{})
			if !ok || !tsLiveSubset(gm, wm) {
				return false
			}
			continue
		}
		if !reflect.DeepEqual(g, w) {
			return false
		}
	}
	return true
}

func tsLiveEventMap(t *testing.T, e provider.RealtimeServerEvent) map[string]interface{} {
	t.Helper()
	m, _ := tsRTJSON(t, e).(map[string]interface{})
	return m
}

// TS: packages/openai/src/live/openai-live-event-mapper.test.ts :: OpenAI Live server events > normalizes %j and retains the original event
func TestTSPortLiveEventMapperNormalizes(t *testing.T) {
	cases := []struct{ raw, want string }{
		{`{"type":"session.started","session":{"id":"session-1","model":"gpt-live-1"}}`, `{"type":"session-started","sessionId":"session-1"}`},
		{`{"type":"session.closed","session":{"id":"session-1"},"usage":{"seconds":12},"reason":"close_requested"}`, `{"type":"session-closed","sessionId":"session-1","usage":{"seconds":12},"reason":"close_requested"}`},
		{`{"type":"session.closed","usage":{"seconds":0},"reason":"connection_lost"}`, `{"type":"session-closed","usage":{"seconds":0},"reason":"connection_lost"}`},
		{`{"type":"session.usage.updated","usage":{"seconds":12},"context_window":{"usage_ratio":0.42}}`, `{"type":"session-usage","usage":{"seconds":12},"contextWindowUsageRatio":0.42}`},
		{`{"type":"session.output_audio.delta","delta":"AAAA"}`, `{"type":"audio-chunk","delta":"AAAA"}`},
		{`{"type":"session.input_transcript.delta","delta":" hello","start_ms":100,"end_ms":200}`, `{"type":"transcript-fragment","speaker":"user","delta":" hello","startMs":100,"endMs":200}`},
		{`{"type":"session.output_transcript.delta","delta":"Hi ","start_ms":120,"end_ms":210}`, `{"type":"transcript-fragment","speaker":"assistant","delta":"Hi ","startMs":120,"endMs":210}`},
		{`{"type":"session.delegation.created","offset_ms":1000,"delegation":{"id":"opaque-delegation","target":"client","type":"delegation"}}`, `{"type":"delegation-created","delegationId":"opaque-delegation","target":"client","offsetMs":1000}`},
		{`{"type":"session.input_audio.muted","client_event_id":"mute-1"}`, `{"type":"command-acknowledged","command":"session.input_audio.mute","clientEventId":"mute-1"}`},
		{`{"type":"session.input_audio.unmuted"}`, `{"type":"command-acknowledged","command":"session.input_audio.unmute"}`},
		{`{"type":"session.updated","session":{"id":"session-1"},"client_event_id":"update-1"}`, `{"type":"command-acknowledged","command":"session.update","clientEventId":"update-1"}`},
		{`{"type":"session.instructions.appended","client_event_id":"append-1","start_ms":10,"end_ms":20}`, `{"type":"command-acknowledged","command":"session.instructions.append","clientEventId":"append-1"}`},
		{`{"type":"session.thinking.appended","start_ms":10,"end_ms":20}`, `{"type":"command-acknowledged","command":"session.thinking.append"}`},
		{`{"type":"session.commentary.appended","start_ms":10,"end_ms":20}`, `{"type":"command-acknowledged","command":"session.commentary.append"}`},
		{`{"type":"error","error":{"message":"Rejected","code":"immutable_field_update","client_event_id":"update-1"}}`, `{"type":"error","message":"Rejected","code":"immutable_field_update","clientEventId":"update-1"}`},
	}
	for _, tc := range cases {
		parsed := tsLiveParse(t, tc.raw)
		if len(parsed) != 1 {
			t.Fatalf("%s: %d events", tc.raw, len(parsed))
		}
		got := tsLiveEventMap(t, parsed[0])
		var want map[string]interface{}
		_ = json.Unmarshal([]byte(tc.want), &want)
		if !tsLiveSubset(got, want) {
			t.Fatalf("%s:\n got  %v\n want %v", tc.raw, got, want)
		}
		if !reflect.DeepEqual(tsRTJSON(t, parsed[0].Raw), tsRTJSON(t, tc.raw)) {
			t.Fatalf("%s: raw = %s", tc.raw, parsed[0].Raw)
		}
		if _, ok := got["itemId"]; ok {
			t.Fatalf("%s: unexpected itemId", tc.raw)
		}
		if _, ok := got["responseId"]; ok {
			t.Fatalf("%s: unexpected responseId", tc.raw)
		}
	}
}

// TS: packages/openai/src/live/openai-live-event-mapper.test.ts :: OpenAI Live server events > retains cumulative usage snapshots rather than summing updates
func TestTSPortLiveEventMapperCumulativeUsage(t *testing.T) {
	for _, seconds := range []string{"1", "2", "2", "3"} {
		parsed := tsLiveParse(t, `{"type":"session.usage.updated","usage":{"seconds":`+seconds+`}}`)
		want := map[string]interface{}{"type": "session-usage", "usage": map[string]interface{}{"seconds": mustFloat(seconds)}}
		if len(parsed) != 1 || !tsLiveSubset(tsLiveEventMap(t, parsed[0]), want) {
			t.Fatalf("seconds %s: %+v", seconds, parsed)
		}
	}
}

func mustFloat(s string) float64 {
	var f float64
	_ = json.Unmarshal([]byte(s), &f)
	return f
}

// TS: packages/openai/src/live/openai-live-event-mapper.test.ts :: OpenAI Live server events > handles an error code of %s and keeps the raw value
func TestTSPortLiveEventMapperErrorCode(t *testing.T) {
	for _, tc := range []struct{ name, code, want string }{
		{"null", `null`, ""}, {"undefined", ``, ""}, {"rejected", `"rejected"`, "rejected"},
	} {
		field := ""
		if tc.code != "" {
			field = `,"code":` + tc.code
		}
		raw := `{"type":"error","error":{"message":"Rejected"` + field + `}}`
		parsed := tsLiveParse(t, raw)
		if len(parsed) != 1 {
			t.Fatalf("%s: %+v", tc.name, parsed)
		}
		e := parsed[0]
		if e.Type != "error" || e.Message != "Rejected" || e.Code != tc.want || e.ClientEventID != "" || !reflect.DeepEqual(tsRTJSON(t, e.Raw), tsRTJSON(t, raw)) {
			t.Fatalf("%s: %+v", tc.name, e)
		}
	}
}

// TS: packages/openai/src/live/openai-live-event-mapper.test.ts :: OpenAI Live server events > preserves response.event as custom with opaque ID %s
func TestTSPortLiveEventMapperResponseEventCustom(t *testing.T) {
	event := `{"type":"response.completed","response":{"id":"response-1","output":[],"usage":{"input_tokens":10}},"additional":{"future":true}}`
	for _, id := range []string{`"opaque-delegation"`, `null`, ``} {
		field := ""
		if id != "" {
			field = `"delegation_id":` + id + `,`
		}
		raw := `{"type":"response.event",` + field + `"event":` + event + `}`
		parsed := tsLiveParse(t, raw)
		if len(parsed) != 1 || parsed[0].Type != "custom" || parsed[0].RawType != "response.event" || !reflect.DeepEqual(tsRTJSON(t, parsed[0].Raw), tsRTJSON(t, raw)) {
			t.Fatalf("id %s: %+v", id, parsed)
		}
		if got := tsLiveEventMap(t, parsed[0]); len(got) != 3 { // type, rawType, raw
			t.Fatalf("id %s: extra properties: %v", id, got)
		}
	}
}

// TS: packages/openai/src/live/openai-live-event-mapper.test.ts :: OpenAI Live server events > preserves unknown %s events as custom
func TestTSPortLiveEventMapperUnknownAsCustom(t *testing.T) {
	for _, typ := range []string{"future.event", "response.completed", "response.output_text.delta"} {
		raw := `{"type":"` + typ + `","additional":true}`
		parsed := tsLiveParse(t, raw)
		if len(parsed) != 1 || parsed[0].Type != "custom" || parsed[0].RawType != typ || !reflect.DeepEqual(tsRTJSON(t, parsed[0].Raw), tsRTJSON(t, raw)) {
			t.Fatalf("%s: %+v", typ, parsed)
		}
		if got := tsLiveEventMap(t, parsed[0]); len(got) != 3 {
			t.Fatalf("%s: extra properties: %v", typ, got)
		}
	}
}

// TS: packages/openai/src/live/openai-live-event-mapper.test.ts :: OpenAI Live server events > reports invalid known events without signaling readiness or finalization: %j
func TestTSPortLiveEventMapperInvalidKnownEvents(t *testing.T) {
	for _, raw := range []string{
		`null`,
		`"not an event object"`,
		`{}`,
		`{"type":"session.started"}`,
		`{"type":"session.started","session":{"id":""}}`,
		`{"type":"session.closed","session":{"id":"session-1"},"reason":"close_requested"}`,
		`{"type":"session.closed","usage":{"seconds":1}}`,
		`{"type":"session.closed","session":{"id":123},"usage":{"seconds":1},"reason":"expired"}`,
		`{"type":"session.usage.updated","usage":{"seconds":-1}}`,
		`{"type":"session.usage.updated","usage":{"seconds":"1"}}`,
		`{"type":"session.usage.updated","usage":{"seconds":1},"context_window":{"usage_ratio":"0.2"}}`,
		`{"type":"session.output_audio.delta","delta":123}`,
		`{"type":"session.input_transcript.delta","delta":"hi"}`,
		`{"type":"session.output_transcript.delta","delta":"hi","start_ms":20,"end_ms":10}`,
		`{"type":"session.delegation.created","delegation":{}}`,
		`{"type":"session.updated"}`,
		`{"type":"session.input_audio.muted","client_event_id":123}`,
		`{"type":"session.instructions.appended","client_event_id":"append-1"}`,
		`{"type":"error","error":{"message":"bad","code":42}}`,
	} {
		parsed := tsLiveParse(t, raw)
		if len(parsed) != 1 || parsed[0].Type != "error" || parsed[0].Code != "invalid_server_event" {
			t.Fatalf("%s: %+v", raw, parsed)
		}
		if !reflect.DeepEqual(tsRTJSON(t, parsed[0].Raw), tsRTJSON(t, raw)) {
			t.Fatalf("%s: raw = %s", raw, parsed[0].Raw)
		}
	}
}

// TS: packages/openai/src/live/openai-live-event-mapper.test.ts :: OpenAI Live server events > preserves confirmed delegation mode %j as %s
func TestTSPortLiveEventMapperDelegationMode(t *testing.T) {
	for _, tc := range []struct{ delegation, mode string }{
		{``, "client"}, {`null`, "client"}, {`{"type":"client"}`, "client"}, {`{"type":"responses"}`, "provider"},
	} {
		field := ""
		if tc.delegation != "" {
			field = `,"delegation":` + tc.delegation
		}
		raw := `{"type":"session.started","session":{"id":"session-1"` + field + `}}`
		parsed := tsLiveParse(t, raw)
		if len(parsed) != 1 || parsed[0].Type != "session-started" || parsed[0].SessionID != "session-1" || parsed[0].DelegationMode != tc.mode || !reflect.DeepEqual(tsRTJSON(t, parsed[0].Raw), tsRTJSON(t, raw)) {
			t.Fatalf("delegation %s: %+v", tc.delegation, parsed)
		}
	}
}

// TS: packages/openai/src/live/openai-live-event-mapper.test.ts :: OpenAI Live server events > preserves delegation metadata without inventing response identity
func TestTSPortLiveEventMapperDelegationMetadata(t *testing.T) {
	for _, responseID := range []string{"", "opaque-response"} {
		field := ""
		if responseID != "" {
			field = `,"response_id":"` + responseID + `"`
		}
		raw := `{"type":"session.delegation.created","delegation":{"id":"opaque-delegation","target":"responses"` + field + `}}`
		parsed := tsLiveParse(t, raw)
		if len(parsed) != 1 {
			t.Fatalf("%+v", parsed)
		}
		e := parsed[0]
		if e.Type != "delegation-created" || e.DelegationID != "opaque-delegation" || e.Target != "provider" || e.OffsetMs != nil || e.ResponseID != responseID || !reflect.DeepEqual(tsRTJSON(t, e.Raw), tsRTJSON(t, raw)) {
			t.Fatalf("responseId %q: %+v", responseID, e)
		}
	}
}

// Behaviour half of "returns fresh pure parsers and preserves unknown
// envelopes without normalization": response.event envelopes stay custom and
// untouched. The parser-instance half has no Go counterpart (not credited).
func TestTSPortLiveEventMapperEnvelopesStayCustom(t *testing.T) {
	for _, raw := range []string{
		`{"type":"response.event","event":{"type":"response.created","response":{"id":"response-1"}}}`,
		`{"type":"response.event","event":null}`,
		`{"type":"response.event"}`,
	} {
		for i := 0; i < 3; i++ {
			parsed := tsLiveParse(t, raw)
			if len(parsed) != 1 || parsed[0].Type != "custom" || parsed[0].RawType != "response.event" || !reflect.DeepEqual(tsRTJSON(t, parsed[0].Raw), tsRTJSON(t, raw)) {
				t.Fatalf("%s: %+v", raw, parsed)
			}
		}
	}
}

// Go idiom: the Live model has one stateless parser (no createServerEventParser
// factory), so "fresh parser instances" is not asserted; the unknown-envelope
// half is: each raw envelope becomes one custom event that keeps the raw bytes.
// TS: packages/openai/src/live/openai-live-event-mapper.test.ts :: OpenAI Live server events > returns fresh pure parsers and preserves unknown envelopes without normalization
func TestTSPortLiveEventMapperPreservesUnknownEnvelopes(t *testing.T) {
	for _, raw := range []string{
		`{"type":"response.event","event":{"type":"response.created","response":{"id":"response-1"}}}`,
		`{"type":"response.event","event":null}`,
		`{"type":"response.event"}`,
	} {
		for range 2 { // a second parse of the same raw gives the same result
			parsed := tsLiveParse(t, raw)
			if len(parsed) != 1 || parsed[0].Type != "custom" || parsed[0].RawType != "response.event" || string(parsed[0].Raw) != raw {
				t.Fatalf("parsed(%s) = %+v", raw, parsed)
			}
		}
	}
}
