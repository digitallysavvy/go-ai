package xai

import (
	"encoding/json"
	"testing"
)

// Ports of the usage cases of
// packages/xai/src/realtime/xai-realtime-event-mapper.test.ts. Usage fields
// are compared as the JSON of provider.RealtimeUsage (absent number = TS
// absent key; the camelCase keys are the TS field names).

func tsXAIParseSingle(t *testing.T, raw string) (typ string, responseID string, usage json.RawMessage, hasUsage bool) {
	t.Helper()
	events, err := NewRealtimeModel(New(Config{APIKey: "k"}), "grok-voice-latest").ParseServerEvent(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	e := events[0]
	if e.Usage != nil {
		b, _ := json.Marshal(e.Usage)
		return e.Type, e.ResponseID, b, true
	}
	return e.Type, e.ResponseID, nil, false
}

func tsXAIWantUsage(t *testing.T, got json.RawMessage, has bool, want string) {
	t.Helper()
	if !has {
		t.Fatalf("usage is absent, want %s", want)
	}
	var g, w map[string]interface{}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if len(g) != len(w) {
		t.Fatalf("usage = %s, want %s", got, want)
	}
	for k, v := range w {
		if g[k] != v {
			t.Fatalf("usage = %s, want %s", got, want)
		}
	}
}

// TS: packages/xai/src/realtime/xai-realtime-event-mapper.test.ts :: parseXaiRealtimeServerEvent usage > reads top-level response.done usage even when nested usage is empty
func TestTSPortXAIRealtimeMapperReadsTopLevelUsage(t *testing.T) {
	typ, _, usage, has := tsXAIParseSingle(t, `{"type":"response.done","response":{"id":"response","status":"completed","usage":{}},"usage":{"input_tokens":4,"output_tokens":37,"input_token_details":{"text_tokens":4,"audio_tokens":0},"output_token_details":{"text_tokens":1,"audio_tokens":36}}}`)
	if typ != "response-done" {
		t.Fatalf("type = %q", typ)
	}
	tsXAIWantUsage(t, usage, has, `{"inputTokens":4,"outputTokens":37,"inputTextTokens":4,"inputAudioTokens":0,"outputTextTokens":1,"outputAudioTokens":36}`)
}

// TS: packages/xai/src/realtime/xai-realtime-event-mapper.test.ts :: parseXaiRealtimeServerEvent usage > retains gross totals without inventing modality splits
func TestTSPortXAIRealtimeMapperRetainsGrossTotals(t *testing.T) {
	typ, _, usage, has := tsXAIParseSingle(t, `{"type":"response.done","response":{"id":"response","usage":{"input_tokens":10,"output_tokens":0,"input_token_details":{"cached_tokens":4,"image_tokens":10}}}}`)
	if typ != "response-done" {
		t.Fatalf("type = %q", typ)
	}
	tsXAIWantUsage(t, usage, has, `{"inputTokens":10,"outputTokens":0,"cachedInputTokens":4}`)
}

// TS: packages/xai/src/realtime/xai-realtime-event-mapper.test.ts :: parseXaiRealtimeServerEvent usage > extracts gross input/output and separate cached tokens from response.done
func TestTSPortXAIRealtimeMapperExtractsGrossAndCachedTokens(t *testing.T) {
	typ, id, usage, has := tsXAIParseSingle(t, `{"type":"response.done","response":{"id":"resp_1","status":"completed","usage":{"input_token_details":{"audio_tokens":80,"text_tokens":20,"cached_tokens_details":{"audio_tokens":16,"text_tokens":4}},"output_token_details":{"audio_tokens":120,"text_tokens":6}}}}`)
	if typ != "response-done" || id != "resp_1" {
		t.Fatalf("type=%q responseId=%q, want response-done resp_1", typ, id)
	}
	tsXAIWantUsage(t, usage, has, `{"cachedInputAudioTokens":16,"cachedInputTextTokens":4,"inputAudioTokens":80,"inputTextTokens":20,"outputAudioTokens":120,"outputTextTokens":6}`)
}

// TS: packages/xai/src/realtime/xai-realtime-event-mapper.test.ts :: parseXaiRealtimeServerEvent usage > omits usage when response.done carries none
func TestTSPortXAIRealtimeMapperOmitsUsageWhenNone(t *testing.T) {
	typ, _, _, has := tsXAIParseSingle(t, `{"type":"response.done","response":{"id":"resp_1","status":"completed"}}`)
	if typ != "response-done" || has {
		t.Fatalf("type=%q hasUsage=%v, want response-done with no usage", typ, has)
	}
}

// TS: packages/xai/src/realtime/xai-realtime-event-mapper.test.ts :: parseXaiRealtimeServerEvent usage > retains duration usage on transcription completions
func TestTSPortXAIRealtimeMapperRetainsDurationUsage(t *testing.T) {
	typ, _, usage, has := tsXAIParseSingle(t, `{"type":"conversation.item.input_audio_transcription.completed","item_id":"item","transcript":"hello","usage":{"type":"duration","seconds":2}}`)
	if typ != "input-transcription-completed" {
		t.Fatalf("type = %q, want input-transcription-completed", typ)
	}
	tsXAIWantUsage(t, usage, has, `{"seconds":2}`)
}
