package revai

import (
	"reflect"
	"testing"
)

func r102clsdPO(v interface{}) map[string]interface{} { return map[string]interface{}{"revai": v} }

// Class A: a nil option value of any type is absent: no validation error and
// no job config (TS skips zod, and so every .default(), for undefined).
func TestR102clsdRevaiNilOptionsAreAbsent(t *testing.T) {
	for name, v := range map[string]interface{}{
		"typed nil":      (*TranscriptionModelOptions)(nil),
		"nil map":        map[string]interface{}(nil),
		"nil string map": map[string]string(nil),
		"nil slice":      []string(nil),
		"nil interface":  nil,
	} {
		if err := validateOptions(r102clsdPO(v)); err != nil {
			t.Errorf("%s: validate %v", name, err)
		}
		if got := extractOptions(r102clsdPO(v)); got != nil {
			t.Errorf("%s: extract %#v, want nil", name, got)
		}
	}
	// A pointer to a zero struct and an empty map are the empty options object:
	// the zod defaults apply.
	if got := extractOptions(r102clsdPO(&TranscriptionModelOptions{})); got["language"] != "en" {
		t.Errorf("zero struct: %#v", got)
	}
	if got := extractOptions(r102clsdPO(map[string]interface{}{})); got["language"] != "en" {
		t.Errorf("empty map: %#v", got)
	}
}

// Class B: wire keys match exactly.
func TestR102clsdRevaiOptionKeysAreCaseSensitive(t *testing.T) {
	got := extractOptions(r102clsdPO(map[string]interface{}{"Language": "fr", "VERBATIM": true, "notification_config": map[string]interface{}{"URL": "u", "url": "https://x"}}))
	if got["language"] != "en" {
		t.Errorf("language = %v", got["language"])
	}
	if _, ok := got["verbatim"]; ok {
		t.Errorf("verbatim applied from a mis-cased key")
	}
	if nc, _ := got["notification_config"].(map[string]interface{}); nc["url"] != "https://x" || len(nc) != 1 {
		t.Errorf("notification_config = %v", got["notification_config"])
	}
}

// Class C: a typed struct is validated and encoded like the equivalent map.
func TestR102clsdRevaiTypedStructMatchesMap(t *testing.T) {
	yes := true
	n := 5
	typed := &TranscriptionModelOptions{Verbatim: &yes, DeleteAfterSeconds: &n, Language: "fr", DiarizationType: "premium",
		SummarizationConfig: &SummarizationConfig{Type: "bullets"}}
	asMap := map[string]interface{}{"verbatim": true, "delete_after_seconds": 5, "language": "fr", "diarization_type": "premium",
		"summarization_config": map[string]interface{}{"type": "bullets"}}
	if errA, errB := validateOptions(r102clsdPO(typed)), validateOptions(r102clsdPO(asMap)); errA != nil || errB != nil {
		t.Fatalf("validate: %v, %v", errA, errB)
	}
	if a, b := extractOptions(r102clsdPO(typed)), extractOptions(r102clsdPO(asMap)); !reflect.DeepEqual(a, b) {
		t.Errorf("typed %#v != map %#v", a, b)
	}
	errA := validateOptions(r102clsdPO(&TranscriptionModelOptions{SummarizationConfig: &SummarizationConfig{Type: "bogus"}}))
	errB := validateOptions(r102clsdPO(map[string]interface{}{"summarization_config": map[string]interface{}{"type": "bogus"}}))
	if errA == nil || errB == nil || errA.Error() != errB.Error() {
		t.Errorf("validation: typed %v, map %v", errA, errB)
	}
	errA = validateOptions(r102clsdPO(&TranscriptionModelOptions{TranslationConfig: &TranslationConfig{TargetLanguages: []TranslationTarget{{Language: "xx"}}}}))
	errB = validateOptions(r102clsdPO(map[string]interface{}{"translation_config": map[string]interface{}{"target_languages": []interface{}{map[string]interface{}{"language": "xx"}}}}))
	if errA == nil || errB == nil || errA.Error() != errB.Error() {
		t.Errorf("translation validation: typed %v, map %v", errA, errB)
	}
}
