package openai

import (
	"encoding/json"
	"reflect"
	"regexp"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Port of packages/openai/src/realtime/openai-realtime-event-mapper.test.ts
// through the OpenAIRealtimeModel methods that wrap the mapper (ParseServerEvent,
// SerializeClientEvent*, BuildSessionConfigForIntent). Go idiom: an unset
// string field is "", usage is a pointer, an error is a returned value.

func tsRTModel() *OpenAIRealtimeModel {
	return NewRealtimeModel(New(Config{APIKey: "test-api-key"}), "gpt-realtime")
}

// tsRTJSON decodes JSON into the generic form reflect.DeepEqual can compare.
func tsRTJSON(t *testing.T, v interface{}) interface{} {
	t.Helper()
	var b []byte
	switch x := v.(type) {
	case string:
		b = []byte(x)
	case json.RawMessage:
		b = x
	default:
		var err error
		if b, err = json.Marshal(v); err != nil {
			t.Fatal(err)
		}
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return out
}

func tsRTParseOne(t *testing.T, raw string) provider.RealtimeServerEvent {
	t.Helper()
	events, err := tsRTModel().ParseServerEvent(json.RawMessage(raw))
	if err != nil || len(events) != 1 {
		t.Fatalf("ParseServerEvent(%s) = %+v, %v", raw, events, err)
	}
	return events[0]
}

func TestTSPortRealtimeEventMapperUsage(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		typ   string
		usage string // JSON of the expected usage; "" means none
	}{
		// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: parseOpenAIRealtimeServerEvent usage > retains gross totals without inventing modality splits
		{"gross totals", `{"type":"response.done","response":{"id":"response","usage":{"input_tokens":10,"output_tokens":0,"input_token_details":{"cached_tokens":4,"image_tokens":10}}}}`,
			"response-done", `{"inputTokens":10,"outputTokens":0,"cachedInputTokens":4}`},
		// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: parseOpenAIRealtimeServerEvent usage > extracts gross input/output and separate cached tokens from response.done
		{"gross input/output and cached", `{"type":"response.done","response":{"id":"resp_1","status":"completed","usage":{"input_token_details":{"audio_tokens":100,"text_tokens":40,"cached_tokens_details":{"audio_tokens":30,"text_tokens":10}},"output_token_details":{"audio_tokens":200,"text_tokens":12}}}}`,
			"response-done", `{"cachedInputAudioTokens":30,"cachedInputTextTokens":10,"inputAudioTokens":100,"inputTextTokens":40,"outputAudioTokens":200,"outputTextTokens":12}`},
		// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: parseOpenAIRealtimeServerEvent usage > omits usage when response.done carries none
		{"no usage", `{"type":"response.done","response":{"id":"resp_1","status":"completed"}}`, "response-done", ""},
		// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: parseOpenAIRealtimeServerEvent usage > extracts duration usage from a transcription completion
		{"duration usage", `{"type":"conversation.item.input_audio_transcription.completed","item_id":"item_1","transcript":"hello","usage":{"type":"duration","seconds":3.5}}`,
			"input-transcription-completed", `{"seconds":3.5}`},
		// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: parseOpenAIRealtimeServerEvent usage > extracts token usage from a transcription completion
		{"token usage", `{"type":"conversation.item.input_audio_transcription.completed","item_id":"item_1","transcript":"hello","usage":{"type":"tokens","input_token_details":{"audio_tokens":50,"text_tokens":4},"output_tokens":8}}`,
			"input-transcription-completed", `{"inputAudioTokens":50,"inputTextTokens":4,"outputTextTokens":8,"outputTokens":8}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := tsRTParseOne(t, tc.raw)
			if e.Type != tc.typ {
				t.Fatalf("type = %q, want %q", e.Type, tc.typ)
			}
			if tc.usage == "" {
				if e.Usage != nil {
					t.Fatalf("usage = %+v, want none", e.Usage)
				}
				return
			}
			if e.Usage == nil {
				t.Fatal("usage missing")
			}
			if got, want := tsRTJSON(t, e.Usage), tsRTJSON(t, tc.usage); !reflect.DeepEqual(got, want) {
				t.Fatalf("usage = %v, want %v", got, want)
			}
		})
	}
	// the response.done snapshot also names the response
	if e := tsRTParseOne(t, cases[1].raw); e.ResponseID != "resp_1" {
		t.Fatalf("responseId = %q", e.ResponseID)
	}
}

func TestTSPortRealtimeEventMapperSerializeEventID(t *testing.T) {
	m := tsRTModel()
	instructions := "Be concise."
	// A present-but-empty eventId ('') cannot be set in Go (EventID is a plain string, "" is unset);
	// see ts_port_realtime_event_id_red_test.go (tsportred).
	for _, tc := range []struct{ name, eventID string }{{"client-event", "client-event"}, {"undefined", ""}} {
		// Not credited (the eventId "" case is red under tsportred): openai-realtime-event-mapper.test.ts serializeOpenAIRealtimeClientEvent > preserves session-update eventId %j on the wire
		t.Run("session-update "+tc.name, func(t *testing.T) {
			raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "session-update", Config: provider.RealtimeSessionConfig{Instructions: &instructions}, EventID: tc.eventID})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]interface{}{"type": "session.update", "session": map[string]interface{}{"type": "realtime", "model": "gpt-realtime", "instructions": "Be concise."}}
			if tc.eventID != "" {
				want["event_id"] = tc.eventID
			}
			if got := tsRTJSON(t, raw); !reflect.DeepEqual(got, want) {
				t.Fatalf("wire = %v, want %v", got, want)
			}
		})
		// Not credited (the eventId "" case is red under tsportred): openai-realtime-event-mapper.test.ts serializeOpenAIRealtimeClientEvent > preserves input-audio-append eventId %j on the wire
		t.Run("input-audio-append "+tc.name, func(t *testing.T) {
			raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "input-audio-append", Audio: "AA==", EventID: tc.eventID})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]interface{}{"type": "input_audio_buffer.append", "audio": "AA=="}
			if tc.eventID != "" {
				want["event_id"] = tc.eventID
			}
			if got := tsRTJSON(t, raw); !reflect.DeepEqual(got, want) {
				t.Fatalf("wire = %v, want %v", got, want)
			}
		})
	}
}

func TestTSPortRealtimeEventMapperErrors(t *testing.T) {
	// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: parseOpenAIRealtimeServerEvent > normalizes nested error.event_id %j as clientEventId
	t.Run("nested error.event_id", func(t *testing.T) {
		for _, tc := range []struct{ name, field, want string }{
			{"client-event", `"event_id":"client-event",`, "client-event"},
			{"empty string", `"event_id":"",`, ""},
			{"null", `"event_id":null,`, ""},
			{"undefined", ``, ""},
		} {
			raw := `{"type":"error","event_id":"server-event","error":{"message":"Invalid audio","code":"invalid_audio",` + tc.field + `"client_event_id":"live-client-event"}}`
			e := tsRTParseOne(t, raw)
			if e.Type != "error" || e.Message != "Invalid audio" || e.Code != "invalid_audio" || e.ClientEventID != tc.want {
				t.Fatalf("%s: event = %+v", tc.name, e)
			}
			if !reflect.DeepEqual(tsRTJSON(t, e.Raw), tsRTJSON(t, raw)) {
				t.Fatalf("%s: raw = %s", tc.name, e.Raw)
			}
		}
	})
	// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: parseOpenAIRealtimeServerEvent > handles missing or null optional error fields (%j)
	t.Run("missing or null optional error fields", func(t *testing.T) {
		for _, raw := range []string{
			`{"type":"error","event_id":"server-event"}`,
			`{"type":"error","event_id":"server-event","error":null}`,
			`{"type":"error","event_id":"server-event","error":{}}`,
			`{"type":"error","event_id":"server-event","error":{"message":null,"code":null,"event_id":null}}`,
		} {
			e := tsRTParseOne(t, raw)
			if e.Type != "error" || e.Message != "Unknown error" || e.Code != "" || e.ClientEventID != "" {
				t.Fatalf("%s: event = %+v", raw, e)
			}
			if !reflect.DeepEqual(tsRTJSON(t, e.Raw), tsRTJSON(t, raw)) {
				t.Fatalf("%s: raw = %s", raw, e.Raw)
			}
		}
	})
	// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: parseOpenAIRealtimeServerEvent > preserves top-level message and code fallbacks
	t.Run("top-level fallbacks", func(t *testing.T) {
		raw := `{"type":"error","message":"Invalid request","code":"invalid_request","error":{"message":null,"code":null}}`
		e := tsRTParseOne(t, raw)
		if e.Type != "error" || e.Message != "Invalid request" || e.Code != "invalid_request" || e.ClientEventID != "" {
			t.Fatalf("event = %+v", e)
		}
		if !reflect.DeepEqual(tsRTJSON(t, e.Raw), tsRTJSON(t, raw)) {
			t.Fatalf("raw = %s", e.Raw)
		}
	})
}

func TestTSPortRealtimeEventMapperSessionConfig(t *testing.T) {
	m := tsRTModel()
	str := func(s string) *string { return &s }
	// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: buildOpenAISessionConfig > rejects unsupported transcription configuration: %j
	t.Run("rejects unsupported transcription configuration", func(t *testing.T) {
		whisper := NewRealtimeModel(New(Config{APIKey: "test-api-key"}), "gpt-realtime-whisper")
		for name, cfg := range map[string]provider.RealtimeSessionConfig{
			"voice":            {Voice: str("alloy")},
			"instructions":     {Instructions: str("hello")},
			"tools":            {Tools: []provider.RealtimeToolDefinition{}},
			"outputModalities": {OutputModalities: []string{"audio"}},
		} {
			_, err := whisper.BuildSessionConfigForIntent(cfg, provider.RealtimeSessionIntentTranscription)
			if err == nil || !regexp.MustCompile(`transcription sessions do not support`).MatchString(err.Error()) {
				t.Fatalf("%s: err = %v", name, err)
			}
		}
	})
	// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: buildOpenAISessionConfig > builds a dedicated transcription session with the selected model id
	t.Run("dedicated transcription session", func(t *testing.T) {
		rate := 24000
		got, err := m.BuildSessionConfigForIntent(provider.RealtimeSessionConfig{
			InputAudioFormat:        &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &rate},
			InputAudioTranscription: &provider.RealtimeAudioTranscriptionConfig{Model: str("gpt-realtime-whisper"), Language: str("en"), Prompt: str("Medical vocabulary.")},
		}, provider.RealtimeSessionIntentTranscription)
		if err != nil {
			t.Fatal(err)
		}
		want := `{"type":"transcription","audio":{"input":{"format":{"type":"audio/pcm","rate":24000},"transcription":{"model":"gpt-realtime-whisper","language":"en","prompt":"Medical vocabulary."}}}}`
		if !reflect.DeepEqual(tsRTJSON(t, got), tsRTJSON(t, want)) {
			t.Fatalf("session = %s", tsRTJSON(t, got))
		}
	})
	// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: buildOpenAISessionConfig > maps input audio transcription options
	t.Run("maps input audio transcription options", func(t *testing.T) {
		session, ok := m.BuildSessionConfig(provider.RealtimeSessionConfig{
			InputAudioTranscription: &provider.RealtimeAudioTranscriptionConfig{Model: str("gpt-4o-mini-transcribe"), Language: str("en"), Prompt: str("Transcribe short voice chat messages.")},
		}).(map[string]interface{})
		if !ok {
			t.Fatal("session is not a map")
		}
		want := `{"input":{"transcription":{"model":"gpt-4o-mini-transcribe","language":"en","prompt":"Transcribe short voice chat messages."}}}`
		if !reflect.DeepEqual(tsRTJSON(t, session["audio"]), tsRTJSON(t, want)) {
			t.Fatalf("audio = %s", tsRTJSON(t, session["audio"]))
		}
	})
	// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: buildOpenAISessionConfig > does not build translation sessions until the normalized codec supports them
	t.Run("translation intent is not supported", func(t *testing.T) {
		translate := NewRealtimeModel(New(Config{APIKey: "test-api-key"}), "gpt-realtime-translate")
		_, err := translate.BuildSessionConfigForIntent(provider.RealtimeSessionConfig{}, provider.RealtimeSessionIntent("translation"))
		if err == nil || !regexp.MustCompile(`is not supported`).MatchString(err.Error()) {
			t.Fatalf("err = %v", err)
		}
	})
}

// TS: packages/openai/src/realtime/openai-realtime-event-mapper.test.ts :: serializeOpenAIRealtimeClientEvent > passes the session intent through to session-update serialization
func TestTSPortRealtimeEventMapperSerializeIntent(t *testing.T) {
	whisper := NewRealtimeModel(New(Config{APIKey: "test-api-key"}), "gpt-realtime-whisper")
	raw, err := whisper.SerializeClientEventForIntent(provider.RealtimeClientEvent{Type: "session-update"}, provider.RealtimeSessionIntentTranscription)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"session.update","session":{"type":"transcription","audio":{"input":{"transcription":{"model":"gpt-realtime-whisper"}}}}}`
	if !reflect.DeepEqual(tsRTJSON(t, raw), tsRTJSON(t, want)) {
		t.Fatalf("wire = %s", raw)
	}
}
