package google

import (
	"reflect"
	"testing"
)

// Usage cases of google-realtime-event-mapper.test.ts. TS `not.toHaveProperty`
// and `toBeUndefined()` on usage are "key absent from the event JSON" here.

// rtList is the TS `Array.isArray(r) ? r : [r]`.
func rtList(v interface{}) []map[string]interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		return []map[string]interface{}{x}
	case []interface{}:
		out := make([]map[string]interface{}, len(x))
		for i, e := range x {
			out[i], _ = e.(map[string]interface{})
		}
		return out
	}
	return nil
}

func rtFind(list []map[string]interface{}, typ string) map[string]interface{} {
	for _, e := range list {
		if e["type"] == typ {
			return e
		}
	}
	return nil
}

// rtSubset is toMatchObject: every key of want equal (recursively) in got.
func rtSubset(t *testing.T, got interface{}, want interface{}) {
	t.Helper()
	w, ok := want.(map[string]interface{})
	if !ok {
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		return
	}
	g, ok := got.(map[string]interface{})
	if !ok {
		t.Fatalf("got %v, want an object with %v", got, want)
	}
	for k, wv := range w {
		rtSubset(t, g[k], wv)
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper usage > includes reported thinking, tool-use and cache counts without changing modality subsets
func TestTSPortRealtimeMapperUsageThinkingToolUseCache(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"turnComplete":true},"usageMetadata":{"promptTokenCount":30,"responseTokenCount":9,"toolUsePromptTokenCount":3,"thoughtsTokenCount":7,"cachedContentTokenCount":8,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":30}],"responseTokensDetails":[{"modality":"AUDIO","tokenCount":9}]}}`
	done := rtFind(rtList(m.parse(raw)), "response-done")
	rtSubset(t, done, rtParse(t, `{"usage":{"inputTokens":33,"outputTokens":16,"cachedInputTokens":8,"inputAudioTokens":30,"outputAudioTokens":9}}`))
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper usage > does not invent gross totals from partial thinking or tool-use counts
func TestTSPortRealtimeMapperUsageNoGrossTotals(t *testing.T) {
	m := newRTMapper(t)
	ev, _ := m.parse(`{"usageMetadata":{"toolUsePromptTokenCount":3,"thoughtsTokenCount":7,"cachedContentTokenCount":0}}`).(map[string]interface{})
	rtSubset(t, ev, rtParse(t, `{"usage":{"cachedInputTokens":0}}`))
	usage, _ := ev["usage"].(map[string]interface{})
	for _, k := range []string{"inputTokens", "outputTokens"} {
		if _, has := usage[k]; has {
			t.Fatalf("usage has %s: %v", k, usage)
		}
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper usage > preserves totals and known zeros without inventing missing modality counts
func TestTSPortRealtimeMapperUsageKnownZeros(t *testing.T) {
	m := newRTMapper(t)
	ev, _ := m.parse(`{"usageMetadata":{"promptTokenCount":10,"responseTokenCount":0,"promptTokensDetails":[{"modality":"AUDIO"},{"modality":"TEXT","tokenCount":0},{"modality":"IMAGE","tokenCount":10}],"responseTokensDetails":[{"modality":"AUDIO","tokenCount":null}]}}`).(map[string]interface{})
	rtSubset(t, ev, rtParse(t, `{"type":"custom","usage":{"inputTokens":10,"outputTokens":0,"inputTextTokens":0}}`))
	usage, _ := ev["usage"].(map[string]interface{})
	for _, k := range []string{"inputAudioTokens", "outputAudioTokens"} {
		if _, has := usage[k]; has {
			t.Fatalf("usage has %s: %v", k, usage)
		}
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper usage > attaches per-modality usage to response-done on turnComplete
func TestTSPortRealtimeMapperUsageResponseDoneModality(t *testing.T) {
	m := newRTMapper(t)
	raw := `{"serverContent":{"turnComplete":true},"usageMetadata":{"promptTokenCount":60,"responseTokenCount":200,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":50},{"modality":"TEXT","tokenCount":10}],"responseTokensDetails":[{"modality":"AUDIO","tokenCount":200}]}}`
	done := rtFind(rtList(m.parse(raw)), "response-done")
	if got, want := done["usage"], rtParse(t, `{"inputAudioTokens":50,"inputTextTokens":10,"inputTokens":60,"outputAudioTokens":200,"outputTokens":200}`); !reflect.DeepEqual(got, want) {
		t.Fatalf("usage = %v, want %v", got, want)
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper usage > preserves aggregate counts without inventing modality details
func TestTSPortRealtimeMapperUsageAggregateOnly(t *testing.T) {
	m := newRTMapper(t)
	done := rtFind(rtList(m.parse(`{"serverContent":{"turnComplete":true},"usageMetadata":{"promptTokenCount":12,"responseTokenCount":34}}`)), "response-done")
	if got, want := done["usage"], rtParse(t, `{"inputTokens":12,"outputTokens":34}`); !reflect.DeepEqual(got, want) {
		t.Fatalf("usage = %v, want %v", got, want)
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper usage > retains usage alongside non-terminal messages: %j
func TestTSPortRealtimeMapperUsageNonTerminal(t *testing.T) {
	for _, frame := range []string{
		`"setupComplete":true`,
		`"toolCall":{"functionCalls":[{"id":"call","name":"tool"}]}`,
		`"toolCallCancellation":{"ids":["call"]}`,
		`"inputTranscription":{"text":"hello"}`,
		`"serverContent":{"interrupted":true}`,
	} {
		t.Run(frame, func(t *testing.T) {
			m := newRTMapper(t)
			raw := `{` + frame + `,"usageMetadata":{"promptTokensDetails":[{"modality":"TEXT","tokenCount":12}]}}`
			list := rtList(m.parse(raw))
			var all []interface{}
			for _, e := range list {
				all = append(all, e)
			}
			m.contains(all, raw, `{"type":"custom","rawType":"usageMetadata","usage":{"inputTextTokens":12},"raw":@raw}`)
			if rtFind(list, "response-done") != nil {
				t.Fatalf("response-done emitted: %v", list)
			}
		})
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper usage > keeps unassociated usage snapshots separate from completion and later turns
func TestTSPortRealtimeMapperUsageSnapshotsSeparate(t *testing.T) {
	m := newRTMapper(t)
	snapshot := func(n string) string {
		return `{"usageMetadata":{"promptTokensDetails":[{"modality":"TEXT","tokenCount":` + n + `}]}}`
	}
	hasUsage := func(list []map[string]interface{}) bool {
		for _, e := range list {
			if _, ok := e["usage"]; ok {
				return true
			}
		}
		return false
	}
	m.match(snapshot("12"), `{"type":"custom","usage":{"inputTextTokens":12}}`)
	done := rtList(m.parse(`{"serverContent":{"turnComplete":true}}`))
	if rtFind(done, "response-done") == nil {
		t.Fatalf("no response-done: %v", done)
	}
	if hasUsage(done) {
		t.Fatalf("completion carries usage: %v", done)
	}
	// A late final snapshot is retained instead of discarded as a duplicate.
	m.match(snapshot("15"), `{"type":"custom","rawType":"usageMetadata","usage":{"inputTextTokens":15}}`)
	m.parse(`{"toolCall":{"functionCalls":[]}}`)
	m.match(snapshot("16"), `{"type":"custom","usage":{"inputTextTokens":16}}`)
	m.parse(`{"serverContent":{"interrupted":true}}`)
	m.match(snapshot("17"), `{"type":"custom","usage":{"inputTextTokens":17}}`)
	next := rtList(m.parse(`{"serverContent":{"modelTurn":{"parts":[{"text":"next"}]},"turnComplete":true}}`))
	if hasUsage(next) {
		t.Fatalf("next turn carries usage: %v", next)
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper usage > omits usage when no usageMetadata is present
func TestTSPortRealtimeMapperUsageOmitted(t *testing.T) {
	m := newRTMapper(t)
	done := rtFind(rtList(m.parse(`{"serverContent":{"turnComplete":true}}`)), "response-done")
	if done == nil {
		t.Fatal("no response-done")
	}
	if _, has := done["usage"]; has {
		t.Fatalf("usage = %v, want undefined", done["usage"])
	}
}
