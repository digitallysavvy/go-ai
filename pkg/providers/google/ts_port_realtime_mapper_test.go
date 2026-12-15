package google

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Ports of google-realtime-event-mapper.test.ts. TS `toEqual` on the event or
// event list is the exact JSON comparison of rtMapper.eq (the TS `raw` field is
// the input message, written @raw); `toMatchObject` is rtMapper.match (every
// listed key equal, extra keys allowed). One TS case is one test function; a
// TS describe.each / it.each case is one function over its parameters.

type rtMapper struct {
	t *testing.T
	m *googleRealtimeEventMapper
}

func newRTMapper(t *testing.T) *rtMapper {
	return &rtMapper{t: t, m: &googleRealtimeEventMapper{}}
}

var rtLocations = []string{"serverContent", "top-level"}

// rtWrap is the TS wrap(): an inputTranscription inside serverContent or top level.
func rtWrap(loc, inputTranscription string) string {
	if loc == "serverContent" {
		return `{"serverContent":{"inputTranscription":` + inputTranscription + `}}`
	}
	return `{"inputTranscription":` + inputTranscription + `}`
}

// parse feeds one server message and returns the TS-shaped result: nil, one
// event object, or an array.
func (r *rtMapper) parse(raw string) interface{} {
	r.t.Helper()
	events := r.m.parseServerEvent(json.RawMessage(raw))
	b, err := json.Marshal(events)
	if err != nil {
		r.t.Fatal(err)
	}
	var arr []interface{}
	if err := json.Unmarshal(b, &arr); err != nil {
		r.t.Fatal(err)
	}
	switch len(arr) {
	case 0:
		return nil
	case 1:
		return arr[0]
	}
	return arr
}

func rtJSON(t *testing.T, raw, tmpl string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(strings.ReplaceAll(tmpl, "@raw", raw)), &v); err != nil {
		t.Fatalf("bad expectation %s: %v", tmpl, err)
	}
	return v
}

func (r *rtMapper) eq(raw, want string) {
	r.t.Helper()
	got := r.parse(raw)
	if w := rtJSON(r.t, raw, want); !reflect.DeepEqual(got, w) {
		gb, _ := json.Marshal(got)
		wb, _ := json.Marshal(w)
		r.t.Fatalf("events for %s\n got  %s\n want %s", raw, gb, wb)
	}
}

func (r *rtMapper) match(raw, want string) {
	r.t.Helper()
	got, ok := r.parse(raw).(map[string]interface{})
	if !ok {
		r.t.Fatalf("events for %s: want a single event, got %v", raw, got)
	}
	for k, w := range rtJSON(r.t, raw, want).(map[string]interface{}) {
		if !reflect.DeepEqual(got[k], w) {
			r.t.Fatalf("events for %s: %s = %v, want %v (event %v)", raw, k, got[k], w, got)
		}
	}
}

// contains is toContainEqual.
func (r *rtMapper) contains(events []interface{}, raw, want string) {
	r.t.Helper()
	w := rtJSON(r.t, raw, want)
	for _, e := range events {
		if reflect.DeepEqual(e, w) {
			return
		}
	}
	r.t.Fatalf("events %v do not contain %v", events, w)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps setupComplete to session-created
func TestTSPortRealtimeMapperParseSetupComplete(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"setupComplete":true}`
	m.eq(raw, `{"type":"session-created","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps serverContent with audio to audio-delta
func TestTSPortRealtimeMapperParseAudio(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"base64audio"}}]}}}`
	m.eq(raw, `{"type":"audio-delta","responseId":"google-resp-0","itemId":"google-item-0","delta":"base64audio","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps serverContent with text to text-delta
func TestTSPortRealtimeMapperParseText(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"modelTurn":{"parts":[{"text":"hello world"}]}}}`
	m.eq(raw, `{"type":"text-delta","responseId":"google-resp-0","itemId":"google-item-0","delta":"hello world","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps serverContent with outputTranscription to audio-transcript-delta
func TestTSPortRealtimeMapperParseOutputTranscription(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"outputTranscription":{"text":"transcribed text"}}}`
	m.eq(raw, `{"type":"audio-transcript-delta","responseId":"google-resp-0","itemId":"google-item-0","delta":"transcribed text","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps serverContent with inputTranscription to input-transcription-completed
func TestTSPortRealtimeMapperParseInputTranscription(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"inputTranscription":{"text":"Can you hear me?"}}}`
	m.eq(raw, `{"type":"input-transcription-completed","itemId":"google-input-0","transcript":"Can you hear me?","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps top-level inputTranscription to input-transcription-completed
func TestTSPortRealtimeMapperParseTopLevelInputTranscription(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"inputTranscription":{"text":"Can you hear me?"}}`
	m.eq(raw, `{"type":"input-transcription-completed","itemId":"google-input-0","transcript":"Can you hear me?","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > increments top-level input transcription IDs after turnComplete
func TestTSPortRealtimeMapperParseTopLevelInputIDsIncrement(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"inputTranscription":{"text":"What time is it?"}}`)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio1"}}]}}}`)
	m.parse(`{"serverContent":{"turnComplete":true}}`)
	raw := `{"inputTranscription":{"text":"And the date?"}}`
	m.eq(raw, `{"type":"input-transcription-completed","itemId":"google-input-1","transcript":"And the date?","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps serverContent with interrupted to speech-started
func TestTSPortRealtimeMapperParseInterrupted(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"interrupted":true}}`
	m.eq(raw, `{"type":"speech-started","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps serverContent with turnComplete after audio to done events + response-done
func TestTSPortRealtimeMapperParseTurnCompleteAfterAudio(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio"}}]}}}`)
	raw := `{"serverContent":{"turnComplete":true}}`
	m.eq(raw, `[{"type":"audio-done","responseId":"google-resp-0","itemId":"google-item-0","raw":@raw},{"type":"response-done","responseId":"google-resp-0","status":"completed","raw":@raw}]`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps serverContent with turnComplete after text to done events + response-done
func TestTSPortRealtimeMapperParseTurnCompleteAfterText(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"text":"hello"}]}}}`)
	raw := `{"serverContent":{"turnComplete":true}}`
	m.eq(raw, `[{"type":"text-done","responseId":"google-resp-0","itemId":"google-item-0","raw":@raw},{"type":"response-done","responseId":"google-resp-0","status":"completed","raw":@raw}]`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > increments IDs after turnComplete
func TestTSPortRealtimeMapperParseIDsIncrement(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio1"}}]}}}`)
	m.parse(`{"serverContent":{"turnComplete":true}}`)
	raw := `{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio2"}}]}}}`
	m.eq(raw, `{"type":"audio-delta","responseId":"google-resp-1","itemId":"google-item-1","delta":"audio2","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > increments input transcription IDs after turnComplete
func TestTSPortRealtimeMapperParseInputIDsIncrement(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"inputTranscription":{"text":"What time is it?"}}}`)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio1"}}]}}}`)
	m.parse(`{"serverContent":{"turnComplete":true}}`)
	raw := `{"serverContent":{"inputTranscription":{"text":"And the date?"}}}`
	m.eq(raw, `{"type":"input-transcription-completed","itemId":"google-input-1","transcript":"And the date?","raw":@raw}`)
	m.match(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio2"}}]}}}`, `{"responseId":"google-resp-1","itemId":"google-item-1"}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > keeps the interrupted response active until its trailing turnComplete
func TestTSPortRealtimeMapperParseInterruptedKeepsResponse(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"inputTranscription":{"text":"Tell me a story."}}}`)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio1"}}]}}}`)
	m.parse(`{"serverContent":{"interrupted":true}}`)
	raw := `{"serverContent":{"inputTranscription":{"text":"Stop."}}}`
	m.eq(raw, `{"type":"input-transcription-completed","itemId":"google-input-1","transcript":"Stop.","raw":@raw}`)
	tc := `{"serverContent":{"turnComplete":true}}`
	m.eq(tc, `[{"type":"audio-done","responseId":"google-resp-0","itemId":"google-item-0","raw":@raw},{"type":"response-done","responseId":"google-resp-0","status":"completed","raw":@raw}]`)
	m.match(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio2"}}]}}}`, `{"responseId":"google-resp-1","itemId":"google-item-1"}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > keeps an interrupting utterance together across the trailing turnComplete
func TestTSPortRealtimeMapperParseInterruptingUtteranceTogether(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"inputTranscription":{"text":"Tell me a story."}}}`)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio1"}}]}}}`)
	m.parse(`{"serverContent":{"interrupted":true}}`)
	first := `{"serverContent":{"inputTranscription":{"text":"Stop","finished":false}}}`
	m.eq(first, `{"type":"input-transcription-completed","itemId":"google-input-1","transcript":"Stop","raw":@raw}`)
	m.parse(`{"serverContent":{"turnComplete":true}}`)
	final := `{"serverContent":{"inputTranscription":{"text":" now.","finished":true}}}`
	m.eq(final, `{"type":"input-transcription-completed","itemId":"google-input-1","transcript":"Stop now.","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > keeps a delayed final fragment with its utterance and separates the next one
func TestTSPortRealtimeMapperParseDelayedFinalFragment(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"inputTranscription":{"text":"What time","finished":false}}}`)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio1"}}]}}}`)
	m.parse(`{"serverContent":{"turnComplete":true}}`)
	delayed := `{"serverContent":{"inputTranscription":{"text":" is it?","finished":true}}}`
	m.eq(delayed, `{"type":"input-transcription-completed","itemId":"google-input-0","transcript":"What time is it?","raw":@raw}`)
	next := `{"serverContent":{"inputTranscription":{"text":"And the date?","finished":true}}}`
	m.eq(next, `{"type":"input-transcription-completed","itemId":"google-input-1","transcript":"And the date?","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > assigns separate IDs to consecutive finished transcriptions
func TestTSPortRealtimeMapperParseConsecutiveFinished(t *testing.T) {
	m := newRTMapper(t)
	first := `{"serverContent":{"inputTranscription":{"text":"First utterance.","finished":true}}}`
	m.eq(first, `{"type":"input-transcription-completed","itemId":"google-input-0","transcript":"First utterance.","raw":@raw}`)
	second := `{"serverContent":{"inputTranscription":{"text":"Second utterance.","finished":true}}}`
	m.eq(second, `{"type":"input-transcription-completed","itemId":"google-input-1","transcript":"Second utterance.","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > starts a new response after interruption without a trailing turnComplete
func TestTSPortRealtimeMapperParseNewResponseAfterInterruption(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"inputTranscription":{"text":"Tell me a story."},"modelTurn":{"parts":[{"text":"Once upon a time"}]}}}`)
	m.parse(`{"serverContent":{"interrupted":true}}`)
	m.match(`{"serverContent":{"inputTranscription":{"text":"Stop."}}}`, `{"itemId":"google-input-1","transcript":"Stop."}`)
	m.match(`{"serverContent":{"modelTurn":{"parts":[{"text":"OK."}]}}}`, `{"responseId":"google-resp-1","itemId":"google-item-1"}`)
	m.parse(`{"serverContent":{"turnComplete":true}}`)
	m.match(`{"serverContent":{"inputTranscription":{"text":"Next question."}}}`, `{"itemId":"google-input-2","transcript":"Next question."}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > accumulates consecutive input transcription fragments into one utterance
func TestTSPortRealtimeMapperParseAccumulateFragments(t *testing.T) {
	m := newRTMapper(t)
	f1 := `{"serverContent":{"inputTranscription":{"text":"The quick brown fox"}}}`
	m.eq(f1, `{"type":"input-transcription-completed","itemId":"google-input-0","transcript":"The quick brown fox","raw":@raw}`)
	f2 := `{"serverContent":{"inputTranscription":{"text":" jumps over the"}}}`
	m.eq(f2, `{"type":"input-transcription-completed","itemId":"google-input-0","transcript":"The quick brown fox jumps over the","raw":@raw}`)
	f3 := `{"serverContent":{"inputTranscription":{"text":" lazy dog."}}}`
	m.eq(f3, `{"type":"input-transcription-completed","itemId":"google-input-0","transcript":"The quick brown fox jumps over the lazy dog.","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > starts a fresh accumulation for the next utterance after a completed turn
func TestTSPortRealtimeMapperParseFreshAccumulation(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio1"}}]}}}`)
	m.parse(`{"serverContent":{"turnComplete":true}}`)
	delayed := `{"serverContent":{"inputTranscription":{"text":"What time is it?"}}}`
	m.eq(delayed, `{"type":"input-transcription-completed","itemId":"google-input-0","transcript":"What time is it?","raw":@raw}`)
	continued := `{"serverContent":{"inputTranscription":{"text":" And the date?"}}}`
	m.eq(continued, `{"type":"input-transcription-completed","itemId":"google-input-0","transcript":"What time is it? And the date?","raw":@raw}`)
	m.match(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio2"}}]}}}`, `{"responseId":"google-resp-1","itemId":"google-item-1"}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > keeps a late transcript attached to the just-completed turn
func TestTSPortRealtimeMapperParseLateTranscript(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio1"}}]}}}`)
	m.parse(`{"serverContent":{"turnComplete":true}}`)
	raw := `{"serverContent":{"outputTranscription":{"text":"late transcript"}}}`
	m.eq(raw, `{"type":"audio-transcript-delta","responseId":"google-resp-0","itemId":"google-item-0","delta":"late transcript","raw":@raw}`)
	m.match(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio2"}}]}}}`, `{"responseId":"google-resp-1"}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps multi-part serverContent to multiple events
func TestTSPortRealtimeMapperParseMultiPart(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"audio"}},{"text":"text"}]}}}`
	m.eq(raw, `[{"type":"audio-delta","responseId":"google-resp-0","itemId":"google-item-0","delta":"audio","raw":@raw},{"type":"text-delta","responseId":"google-resp-0","itemId":"google-item-0","delta":"text","raw":@raw}]`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps toolCall to function-call-arguments-delta and done events
func TestTSPortRealtimeMapperParseToolCall(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"toolCall":{"functionCalls":[{"id":"call_1","name":"getWeather","args":{"city":"NYC"}},{"id":"call_2","name":"rollDice","args":{}}]}}`
	m.eq(raw, `[
{"type":"function-call-arguments-delta","responseId":"google-resp-0","itemId":"google-item-0","callId":"call_1","delta":"{\"city\":\"NYC\"}","raw":@raw},
{"type":"function-call-arguments-done","responseId":"google-resp-0","itemId":"google-item-0","callId":"call_1","name":"getWeather","arguments":"{\"city\":\"NYC\"}","raw":@raw},
{"type":"function-call-arguments-delta","responseId":"google-resp-0","itemId":"google-item-0","callId":"call_2","delta":"{}","raw":@raw},
{"type":"function-call-arguments-done","responseId":"google-resp-0","itemId":"google-item-0","callId":"call_2","name":"rollDice","arguments":"{}","raw":@raw}]`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps toolCallCancellation to custom event
func TestTSPortRealtimeMapperParseToolCallCancellation(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"toolCallCancellation":{"ids":["call_1"]}}`
	m.eq(raw, `{"type":"custom","rawType":"toolCallCancellation","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps goAway to a stable custom lifecycle event
func TestTSPortRealtimeMapperParseGoAway(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"goAway":{"timeLeft":"30s"}}`
	m.eq(raw, `{"type":"custom","rawType":"goAway","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps sessionResumptionUpdate to a stable custom lifecycle event
func TestTSPortRealtimeMapperParseSessionResumptionUpdate(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"sessionResumptionUpdate":{"newHandle":"resume-handle","resumable":true,"lastConsumedClientMessageIndex":"42"}}`
	m.eq(raw, `{"type":"custom","rawType":"sessionResumptionUpdate","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > surfaces interactionStatus as a custom event
func TestTSPortRealtimeMapperParseInteractionStatus(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"interactionStatus":"IN_PROGRESS"}}`
	m.eq(raw, `{"type":"custom","rawType":"interactionStatus","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > emits interactionStatus alongside turnComplete events
func TestTSPortRealtimeMapperParseInteractionStatusWithTurnComplete(t *testing.T) {
	m := newRTMapper(t)
	m.parse(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"AAAA"}}]}}}`)
	raw := `{"serverContent":{"turnComplete":true,"interactionStatus":"IDLE"}}`
	events, ok := m.parse(raw).([]interface{})
	if !ok {
		t.Fatalf("want an array of events, got %v", m.parse(raw))
	}
	m.contains(events, raw, `{"type":"custom","rawType":"interactionStatus","raw":@raw}`)
	m.contains(events, raw, `{"type":"response-done","responseId":"google-resp-0","status":"completed","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > surfaces waitingForInput as a custom event
func TestTSPortRealtimeMapperParseWaitingForInput(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"waitingForInput":true}}`
	m.eq(raw, `{"type":"custom","rawType":"waitingForInput","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > keeps generationComplete distinct from turnComplete
func TestTSPortRealtimeMapperParseGenerationComplete(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"generationComplete":true}}`
	m.eq(raw, `{"type":"custom","rawType":"generationComplete","raw":@raw}`)
	m.match(`{"serverContent":{"modelTurn":{"parts":[{"text":"still turn zero"}]}}}`, `{"type":"text-delta","responseId":"google-resp-0"}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > maps unrecognized top-level key to custom event
func TestTSPortRealtimeMapperParseUnrecognizedKey(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"somethingNew":{"data":123}}`
	m.eq(raw, `{"type":"custom","rawType":"somethingNew","raw":@raw}`)
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > %s input transcription boundaries > honors a standalone completion marker %j after turnComplete
func TestTSPortRealtimeMapperParseBoundaryCompletionMarker(t *testing.T) {
	for _, loc := range rtLocations {
		for _, completion := range []string{`{"finished":true}`, `{"text":"","finished":true}`} {
			t.Run(loc+"/"+completion, func(t *testing.T) {
				m := newRTMapper(t)
				m.parse(rtWrap(loc, `{"text":"First","finished":false}`))
				m.parse(`{"serverContent":{"turnComplete":true}}`)
				// Completion-only messages must not create an empty user message.
				m.match(rtWrap(loc, completion), `{"type":"custom"}`)
				next := rtWrap(loc, `{"text":"Second","finished":true}`)
				m.eq(next, `{"type":"input-transcription-completed","itemId":"google-input-1","transcript":"Second","raw":@raw}`)
			})
		}
	}
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > %s input transcription boundaries > separates utterances using standalone completion markers without response events
func TestTSPortRealtimeMapperParseBoundarySeparates(t *testing.T) {
	for _, loc := range rtLocations {
		t.Run(loc, func(t *testing.T) {
			m := newRTMapper(t)
			m.parse(rtWrap(loc, `{"text":"First"}`))
			m.parse(rtWrap(loc, `{"finished":true}`))
			// Empty or repeated markers must not consume another ID or reopen
			// the completed utterance.
			m.parse(rtWrap(loc, `{"finished":true}`))
			m.parse(rtWrap(loc, `{"text":"","finished":false}`))
			next := rtWrap(loc, `{"text":"Second"}`)
			m.eq(next, `{"type":"input-transcription-completed","itemId":"google-input-1","transcript":"Second","raw":@raw}`)
		})
	}
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > %s input transcription boundaries > does not allocate an utterance for empty input
func TestTSPortRealtimeMapperParseBoundaryEmptyInput(t *testing.T) {
	for _, loc := range rtLocations {
		t.Run(loc, func(t *testing.T) {
			m := newRTMapper(t)
			for _, tr := range []string{`{}`, `{"finished":false}`, `{"finished":true}`, `{"text":"","finished":true}`} {
				m.match(rtWrap(loc, tr), `{"type":"custom"}`)
			}
			m.match(rtWrap(loc, `{"text":"First"}`), `{"itemId":"google-input-0","transcript":"First"}`)
		})
	}
}


// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > parseServerEvent > %s input transcription boundaries > preserves an interrupting utterance until its standalone completion marker
func TestTSPortRealtimeMapperParseBoundaryInterruptingUtterance(t *testing.T) {
	for _, loc := range rtLocations {
		t.Run(loc, func(t *testing.T) {
			m := newRTMapper(t)
			m.parse(rtWrap(loc, `{"text":"First"}`))
			m.parse(`{"serverContent":{"interrupted":true}}`)
			m.parse(rtWrap(loc, `{"text":"Stop"}`))
			m.parse(`{"serverContent":{"turnComplete":true}}`)
			m.match(rtWrap(loc, `{"text":" now"}`), `{"itemId":"google-input-1","transcript":"Stop now"}`)
			m.parse(rtWrap(loc, `{"finished":true}`))
			m.match(rtWrap(loc, `{"text":"Next"}`), `{"itemId":"google-input-2","transcript":"Next"}`)
		})
	}
}
