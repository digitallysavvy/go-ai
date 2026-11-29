package hume

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func r102clscModel() *SpeechModel {
	m, _ := New(Config{APIKey: "k"}).SpeechModel("")
	return m.(*SpeechModel)
}

func r102clscBody(t *testing.T, po map[string]interface{}) string {
	t.Helper()
	if err := validateSpeechOptions(po); err != nil {
		t.Fatalf("validate: %v", err)
	}
	body, _ := r102clscModel().buildRequestBody(&provider.SpeechGenerateOptions{Text: "hi", ProviderOptions: po})
	b, _ := json.Marshal(body)
	return string(b)
}

// Class A: typed nil pointer, nil map and nil slice values are absent.
func TestR102clscTypedNilIsAbsent(t *testing.T) {
	want := r102clscBody(t, nil)
	var nilMap map[string]interface{}
	var nilSlice []interface{}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*SpeechModelOptions)(nil),
		"nil map":       nilMap,
		"nil slice":     nilSlice,
		"zero struct":   SpeechModelOptions{},
		"ptr to zero":   &SpeechModelOptions{},
		"nil context":   &SpeechModelOptions{Context: (*Context)(nil)},
	} {
		if name == "nil slice" {
			// a slice is not an object: same error as a non-object in TS
			if err := validateSpeechOptions(map[string]interface{}{"hume": v}); err == nil {
				t.Errorf("%s: want InvalidArgumentError", name)
			}
			continue
		}
		if got := r102clscBody(t, map[string]interface{}{"hume": v}); got != want {
			t.Errorf("%s: body %s, want %s", name, got, want)
		}
	}
}

// Class B: zod matches keys exactly; "CONTEXT" is an unknown, stripped key.
func TestR102clscOptionKeysAreCaseExact(t *testing.T) {
	want := r102clscBody(t, nil)
	for _, key := range []string{"CONTEXT", "Context"} {
		got := r102clscBody(t, map[string]interface{}{"hume": map[string]interface{}{key: map[string]interface{}{"generationId": "g"}}})
		if got != want {
			t.Errorf("key %s applied: %s", key, got)
		}
	}
	got := r102clscBody(t, map[string]interface{}{"hume": map[string]interface{}{"context": map[string]interface{}{"generationId": "g"}}})
	if got == want {
		t.Errorf("exact key not applied")
	}
}

// Class C: the typed struct and the equivalent map agree on body and errors.
func TestR102clscTypedMatchesMap(t *testing.T) {
	speed := 1.5
	typed := &SpeechModelOptions{Context: &Context{Utterances: []Utterance{{Text: "a", Speed: &speed, Voice: &UtteranceVoice{Name: "n", Provider: "HUME_AI"}}}}}
	asMap := map[string]interface{}{"context": map[string]interface{}{"utterances": []interface{}{
		map[string]interface{}{"text": "a", "speed": 1.5, "voice": map[string]interface{}{"name": "n", "provider": "HUME_AI"}}}}}
	if a, b := r102clscBody(t, map[string]interface{}{"hume": typed}), r102clscBody(t, map[string]interface{}{"hume": asMap}); a != b {
		t.Errorf("typed %s != map %s", a, b)
	}
	// Same validation errors: an empty context and a voice with neither id nor name.
	for name, pair := range map[string][2]interface{}{
		"empty context": {&SpeechModelOptions{Context: &Context{}}, map[string]interface{}{"context": map[string]interface{}{}}},
		"empty voice":   {&SpeechModelOptions{Context: &Context{Utterances: []Utterance{{Text: "a", Voice: &UtteranceVoice{}}}}}, map[string]interface{}{"context": map[string]interface{}{"utterances": []interface{}{map[string]interface{}{"text": "a", "voice": map[string]interface{}{}}}}}},
		"bad provider":  {&SpeechModelOptions{Context: &Context{Utterances: []Utterance{{Text: "a", Voice: &UtteranceVoice{ID: "x", Provider: "OTHER"}}}}}, map[string]interface{}{"context": map[string]interface{}{"utterances": []interface{}{map[string]interface{}{"text": "a", "voice": map[string]interface{}{"id": "x", "provider": "OTHER"}}}}}},
	} {
		e1 := validateSpeechOptions(map[string]interface{}{"hume": pair[0]})
		e2 := validateSpeechOptions(map[string]interface{}{"hume": pair[1]})
		var i1, i2 *providererrors.InvalidArgumentError
		if !errors.As(e1, &i1) || !errors.As(e2, &i2) || !reflect.DeepEqual(e1.Error(), e2.Error()) {
			t.Errorf("%s: typed %v, map %v", name, e1, e2)
		}
	}
}
