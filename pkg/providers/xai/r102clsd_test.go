package xai

import (
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r102clsdNilForms are option values that must read as absent (TS undefined).
func r102clsdNilForms() map[string]interface{} {
	return map[string]interface{}{
		"typed nil responses":     (*XAIResponsesProviderOptions)(nil),
		"typed nil image":         (*XAIImageProviderOptions)(nil),
		"typed nil video":         (*XAIVideoProviderOptions)(nil),
		"typed nil speech":        (*XAISpeechProviderOptions)(nil),
		"typed nil transcription": (*XAITranscriptionProviderOptions)(nil),
		"nil map":                 map[string]interface{}(nil),
		"nil string map":          map[string]string(nil),
		"nil slice":               []string(nil),
	}
}

func r102clsdPO(v interface{}) map[string]interface{} { return map[string]interface{}{"xai": v} }

func r102clsdResponsesBody(t *testing.T, v interface{}) (map[string]interface{}, error) {
	t.Helper()
	m := NewResponsesLanguageModel(New(Config{APIKey: "k"}), "grok-4")
	body, _, err := m.buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: r102clsdPO(v)}, false)
	return body, err
}

// Class A.
func TestR102clsdXAITypedNilOptionsAreAbsent(t *testing.T) {
	baseResp, _ := r102clsdResponsesBody(t, nil)
	for name, v := range r102clsdNilForms() {
		if got, err := r102clsdResponsesBody(t, v); err != nil || !reflect.DeepEqual(got, baseResp) {
			t.Errorf("responses %s: %v, %v", name, got, err)
		}
		if got, err := extractImageProviderOptions(r102clsdPO(v)); err != nil || !reflect.DeepEqual(got, &XAIImageProviderOptions{}) {
			t.Errorf("image %s: %#v, %v", name, got, err)
		}
		if got, extra, err := extractVideoProviderOptions(r102clsdPO(v)); err != nil || !reflect.DeepEqual(got, &XAIVideoProviderOptions{}) || len(extra) != 0 {
			t.Errorf("video %s: %#v %v, %v", name, got, extra, err)
		}
		if got, err := extractXAISpeechProviderOptions(r102clsdPO(v)); err != nil || !reflect.DeepEqual(got, XAISpeechProviderOptions{}) {
			t.Errorf("speech %s: %#v, %v", name, got, err)
		}
		if got, err := extractXAITranscriptionProviderOptions(r102clsdPO(v)); err != nil || !reflect.DeepEqual(got, XAITranscriptionProviderOptions{}) {
			t.Errorf("transcription %s: %#v, %v", name, got, err)
		}
		if got, err := extractXAIFilesOptions(r102clsdPO(v)); err != nil || got != (xaiFilesOptions{}) {
			t.Errorf("files %s: %#v, %v", name, got, err)
		}
		if got, err := extractXAIBatchProviderOptions(r102clsdPO(v)); err != nil || got != (xaiBatchProviderOptions{}) {
			t.Errorf("batch %s: %#v, %v", name, got, err)
		}
	}
	// A pointer to a zero struct is the empty options object.
	if got, err := r102clsdResponsesBody(t, &XAIResponsesProviderOptions{}); err != nil || !reflect.DeepEqual(got, baseResp) {
		t.Errorf("responses zero struct: %v, %v", got, err)
	}
	if got, err := extractImageProviderOptions(r102clsdPO(&XAIImageProviderOptions{})); err != nil || !reflect.DeepEqual(got, &XAIImageProviderOptions{}) {
		t.Errorf("image zero struct: %#v, %v", got, err)
	}
}

// Class B: zod strips (or, for the loose video/files objects, passes through)
// a key whose spelling differs; it never reads it as the declared key.
func TestR102clsdXAIOptionKeysAreCaseSensitive(t *testing.T) {
	body, err := r102clsdResponsesBody(t, map[string]interface{}{"MinP": 0.5, "MAXTURNS": 3, "Store": false, "serviceTier": "priority"})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"min_p", "max_turns", "store"} {
		if v, ok := body[k]; ok {
			t.Errorf("responses: %s = %v applied from a mis-cased key", k, v)
		}
	}
	if body["service_tier"] != "priority" {
		t.Errorf("responses: exact key lost: %v", body)
	}
	if v, ok := body["include"]; ok {
		t.Errorf("responses: Store=false applied: include = %v", v)
	}

	img, err := extractImageProviderOptions(r102clsdPO(map[string]interface{}{"Aspect_Ratio": "1:1", "QUALITY": "bogus", "User": "u"}))
	if err != nil || !reflect.DeepEqual(img, &XAIImageProviderOptions{}) {
		t.Errorf("image: %#v, %v", img, err)
	}

	vid, extra, err := extractVideoProviderOptions(r102clsdPO(map[string]interface{}{"Mode": "extend-video", "RESOLUTION": "bogus", "VideoUrl": "", "PollIntervalMs": 0}))
	if err != nil || !reflect.DeepEqual(vid, &XAIVideoProviderOptions{}) {
		t.Errorf("video: %#v, %v", vid, err)
	}
	// looseObject: the unknown spelling passes through to the request body.
	for _, k := range []string{"Mode", "RESOLUTION", "VideoUrl", "PollIntervalMs"} {
		if _, ok := extra[k]; !ok {
			t.Errorf("video: %s not passed through: %v", k, extra)
		}
	}
	nested, _, err := extractVideoProviderOptions(r102clsdPO(map[string]interface{}{
		"keyframes":      []interface{}{map[string]interface{}{"ImageURL": "https://x", "imageUrl": "https://y", "TimestampSeconds": 9, "timestampSeconds": 1}},
		"storageOptions": map[string]interface{}{"FILENAME": "a", "filename": "b"},
	}))
	if err != nil || len(nested.Keyframes) != 1 || nested.Keyframes[0].ImageURL != "https://y" || nested.Keyframes[0].TimestampSeconds != 1 || nested.StorageOptions.Filename != "b" {
		t.Errorf("video nested: %#v, %v", nested, err)
	}

	sp, err := extractXAISpeechProviderOptions(r102clsdPO(map[string]interface{}{"SampleRate": 1, "BITRATE": 2, "TextNormalization": true}))
	if err != nil || !reflect.DeepEqual(sp, XAISpeechProviderOptions{}) {
		t.Errorf("speech: %#v, %v", sp, err)
	}
	tr, err := extractXAITranscriptionProviderOptions(r102clsdPO(map[string]interface{}{"AudioFormat": "bogus", "Language": "en", "streaming": map[string]interface{}{"Endpointing": 99999, "interimResults": true}}))
	if err != nil || tr.AudioFormat != nil || tr.Language != nil || tr.Streaming == nil || tr.Streaming.Endpointing != nil || tr.Streaming.InterimResults == nil {
		t.Errorf("transcription: %#v, %v", tr, err)
	}
	f, err := extractXAIFilesOptions(r102clsdPO(map[string]interface{}{"TeamID": "t", "ExpiresAfter": 1}))
	if err != nil || f != (xaiFilesOptions{}) {
		t.Errorf("files: %#v, %v", f, err)
	}
	b, err := extractXAIBatchProviderOptions(r102clsdPO(map[string]interface{}{"InputFileExpiresAfter": 1}))
	if err != nil || b != (xaiBatchProviderOptions{}) {
		t.Errorf("batch: %#v, %v", b, err)
	}
}

// Class C: a typed struct and the equivalent map give the same result and the
// same validation error.
func TestR102clsdXAIResponsesTypedStructMatchesMap(t *testing.T) {
	yes, no := true, false
	nine := 9
	half := 0.5
	three := 3
	typed := &XAIResponsesProviderOptions{
		ReasoningEffort: "high", Logprobs: &yes, TopLogprobs: &three, MinP: &half, MaxTurns: &three,
		ParallelToolCalls: &no, PromptCacheKey: "k", SafetyIdentifier: "s", User: "u", Store: &no,
		PreviousResponseID: "p", Include: []string{"file_search_call.results"}, ServiceTier: "priority",
	}
	asMap := map[string]interface{}{
		"reasoningEffort": "high", "logprobs": true, "topLogprobs": 3, "minP": 0.5, "maxTurns": 3,
		"parallelToolCalls": false, "promptCacheKey": "k", "safetyIdentifier": "s", "user": "u", "store": false,
		"previousResponseId": "p", "include": []interface{}{"file_search_call.results"}, "serviceTier": "priority",
	}
	a, errA := r102clsdResponsesBody(t, typed)
	b, errB := r102clsdResponsesBody(t, asMap)
	if errA != nil || errB != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("typed %v (%v) != map %v (%v)", a, errA, b, errB)
	}
	// An empty include list is sent as [] (TS `options.include ? [...] : undefined`).
	e1, _ := r102clsdResponsesBody(t, &XAIResponsesProviderOptions{Include: []string{}})
	e2, _ := r102clsdResponsesBody(t, map[string]interface{}{"include": []interface{}{}})
	if !reflect.DeepEqual(e1, e2) || e1["include"] == nil {
		t.Errorf("empty include: typed %v, map %v", e1["include"], e2["include"])
	}
	// The same invalid values fail for both forms.
	for name, pair := range map[string][2]interface{}{
		"topLogprobs": {&XAIResponsesProviderOptions{TopLogprobs: &nine}, map[string]interface{}{"topLogprobs": 9}},
		"minP":        {&XAIResponsesProviderOptions{MinP: func() *float64 { v := 1.5; return &v }()}, map[string]interface{}{"minP": 1.5}},
		"effort":      {&XAIResponsesProviderOptions{ReasoningEffort: "bogus"}, map[string]interface{}{"reasoningEffort": "bogus"}},
		"tier":        {&XAIResponsesProviderOptions{ServiceTier: "bogus"}, map[string]interface{}{"serviceTier": "bogus"}},
		"include":     {&XAIResponsesProviderOptions{Include: []string{"bogus"}}, map[string]interface{}{"include": []interface{}{"bogus"}}},
	} {
		_, errT := r102clsdResponsesBody(t, pair[0])
		_, errM := r102clsdResponsesBody(t, pair[1])
		if errT == nil || errM == nil || errT.Error() != errM.Error() || !strings.Contains(errT.Error(), "invalid xai provider options") {
			t.Errorf("%s: typed %v, map %v", name, errT, errM)
		}
	}
}

func TestR102clsdXAITypedStructsMatchMaps(t *testing.T) {
	yes := true
	n1, n2 := 24000, 1
	typedSpeech := XAISpeechProviderOptions{SampleRate: &n1, OptimizeStreamingLatency: &n2, TextNormalization: &yes, Replace: map[string]string{"a": "b"}}
	mapSpeech := map[string]interface{}{"sampleRate": 24000, "optimizeStreamingLatency": 1, "textNormalization": true, "replace": map[string]interface{}{"a": "b"}}
	s1, e1 := extractXAISpeechProviderOptions(r102clsdPO(&typedSpeech))
	s2, e2 := extractXAISpeechProviderOptions(r102clsdPO(mapSpeech))
	if e1 != nil || e2 != nil || !reflect.DeepEqual(s1, s2) {
		t.Errorf("speech: %#v (%v) vs %#v (%v)", s1, e1, s2, e2)
	}
	bad := 5
	_, e1 = extractXAISpeechProviderOptions(r102clsdPO(&XAISpeechProviderOptions{SampleRate: &bad}))
	_, e2 = extractXAISpeechProviderOptions(r102clsdPO(map[string]interface{}{"sampleRate": 5}))
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Errorf("speech validation: %v vs %v", e1, e2)
	}

	fmtA, ch := "pcm", 2
	typedTr := XAITranscriptionProviderOptions{AudioFormat: &fmtA, Channels: &ch, Keyterm: []string{"x"}, Streaming: &XAIStreamingTranscriptionOptions{InterimResults: &yes}}
	mapTr := map[string]interface{}{"audioFormat": "pcm", "channels": 2, "keyterm": []interface{}{"x"}, "streaming": map[string]interface{}{"interimResults": true}}
	t1, e1 := extractXAITranscriptionProviderOptions(r102clsdPO(&typedTr))
	t2, e2 := extractXAITranscriptionProviderOptions(r102clsdPO(mapTr))
	if e1 != nil || e2 != nil || t1.Streaming == nil || *t1.Streaming.InterimResults != *t2.Streaming.InterimResults || *t1.AudioFormat != *t2.AudioFormat || *t1.Channels != *t2.Channels {
		t.Errorf("transcription: %#v (%v) vs %#v (%v)", t1, e1, t2, e2)
	}

	res, mode := "720p", "extend-video"
	url := "https://x/v.mp4"
	typedVid := XAIVideoProviderOptions{Resolution: &res, Mode: &mode, VideoURL: &url, Keyframes: []XAIVideoKeyframe{{ImageURL: "https://i", TimestampSeconds: 1}}}
	mapVid := map[string]interface{}{"resolution": "720p", "mode": "extend-video", "videoUrl": url, "keyframes": []interface{}{map[string]interface{}{"imageUrl": "https://i", "timestampSeconds": 1}}}
	v1, x1, e1 := extractVideoProviderOptions(r102clsdPO(&typedVid))
	v2, x2, e2 := extractVideoProviderOptions(r102clsdPO(mapVid))
	if e1 != nil || e2 != nil || !reflect.DeepEqual(v1, v2) || !reflect.DeepEqual(x1, x2) {
		t.Errorf("video: %#v %v (%v) vs %#v %v (%v)", v1, x1, e1, v2, x2, e2)
	}
	badRes := "bogus"
	_, _, e1 = extractVideoProviderOptions(r102clsdPO(&XAIVideoProviderOptions{Resolution: &badRes}))
	_, _, e2 = extractVideoProviderOptions(r102clsdPO(map[string]interface{}{"resolution": "bogus"}))
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Errorf("video validation: %v vs %v", e1, e2)
	}

	ar, q := "1:1", "high"
	i1, e1 := extractImageProviderOptions(r102clsdPO(&XAIImageProviderOptions{AspectRatio: &ar, Quality: &q}))
	i2, e2 := extractImageProviderOptions(r102clsdPO(map[string]interface{}{"aspect_ratio": "1:1", "quality": "high"}))
	if e1 != nil || e2 != nil || !reflect.DeepEqual(i1, i2) || i1.AspectRatio == nil {
		t.Errorf("image: %#v (%v) vs %#v (%v)", i1, e1, i2, e2)
	}
	badQ := "bogus"
	_, e1 = extractImageProviderOptions(r102clsdPO(&XAIImageProviderOptions{Quality: &badQ}))
	_, e2 = extractImageProviderOptions(r102clsdPO(map[string]interface{}{"quality": "bogus"}))
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Errorf("image validation: %v vs %v", e1, e2)
	}
}
