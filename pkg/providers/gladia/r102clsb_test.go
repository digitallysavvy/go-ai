package gladia

import (
	"reflect"
	"testing"
)

func r102clsbPtr[T any](v T) *T { return &v }

// Round 102 (S5): TS sends the caller's model ID for everything but the
// "default" placeholder; Go no longer drops other IDs with a warning.
func TestR102clsbModelIDIsSent(t *testing.T) {
	for _, id := range []string{"whisper-v3", "future-model", "solaria-1", "solaria-3"} {
		m := &TranscriptionModel{provider: New(Config{APIKey: "k"}), modelID: id}
		body, warnings := m.getArgs(nil)
		if body["model"] != id {
			t.Errorf("%s: model = %v, want it sent", id, body["model"])
		}
		for _, w := range warnings {
			if w.Feature == "modelId" {
				t.Errorf("%s: unexpected modelId warning %+v", id, w)
			}
		}
	}
	for _, id := range []string{"", "default"} {
		m := &TranscriptionModel{provider: New(Config{APIKey: "k"}), modelID: id}
		if body, _ := m.getArgs(nil); body["model"] != nil {
			t.Errorf("%q: model = %v, want omitted", id, body["model"])
		}
	}
}

func TestR102clsbOptionsTypedNilKeysAndTypedMatchMap(t *testing.T) {
	for i, v := range []interface{}{nil, (*TranscriptionModelOptions)(nil), map[string]interface{}(nil), map[string]string(nil)} {
		po := map[string]interface{}{"gladia": v}
		if err := validateOptions(normalizeGladiaOptions(po)); err != nil {
			t.Errorf("%d (%T): %v", i, v, err)
		}
		if obj, ok := gladiaOptionsObject(po); ok || obj != nil {
			t.Errorf("%d (%T): present %v", i, v, obj)
		}
	}
	typed := &TranscriptionModelOptions{Language: "en", DetectLanguage: r102clsbPtr(true), LanguageConfig: &LanguageConfig{Languages: []string{"en"}}}
	asMap := map[string]interface{}{"language": "en", "detectLanguage": true, "languageConfig": map[string]interface{}{"languages": []interface{}{"en"}}}
	m := &TranscriptionModel{provider: New(Config{APIKey: "k"}), modelID: "solaria-1"}
	tObj, _ := gladiaOptionsObject(map[string]interface{}{"gladia": typed})
	mObj, _ := gladiaOptionsObject(map[string]interface{}{"gladia": asMap})
	b1, w1 := m.getArgs(tObj)
	b2, w2 := m.getArgs(mObj)
	if !reflect.DeepEqual(b1, b2) || !reflect.DeepEqual(w1, w2) {
		t.Fatalf("typed %v %v != map %v %v", b1, w1, b2, w2)
	}
	// Same validation error for the typed struct and the map.
	bad := &TranscriptionModelOptions{CustomVocabulary: 5}
	e1 := validateOptions(normalizeGladiaOptions(map[string]interface{}{"gladia": bad}))
	e2 := validateOptions(normalizeGladiaOptions(map[string]interface{}{"gladia": map[string]interface{}{"customVocabulary": 5}}))
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Fatalf("typed %v, map %v", e1, e2)
	}
	// Option keys match exactly: a wrongly cased key is not an option.
	b3, _ := m.getArgs(map[string]interface{}{"Language": "fr", "DetectLanguage": true})
	if _, has := b3["language"]; has {
		t.Errorf("wrongly-cased key applied: %v", b3)
	}
}
