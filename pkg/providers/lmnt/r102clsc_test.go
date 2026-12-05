package lmnt

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r102clscBody(t *testing.T, po map[string]interface{}) string {
	t.Helper()
	m, _ := New(Config{APIKey: "k"}).SpeechModel("aurora")
	body, _ := m.(*SpeechModel).buildRequestBody(&provider.SpeechGenerateOptions{Text: "hi", ProviderOptions: po})
	b, _ := json.Marshal(body)
	return string(b)
}

// Class A: a typed nil pointer, nil map or nil slice is absent (no option
// defaults), like null in TS parseProviderOptions.
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	want := r102clscBody(t, nil)
	var nilMap map[string]interface{}
	var nilSlice []interface{}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*SpeechModelOptions)(nil),
		"nil map":       nilMap,
		"nil slice":     nilSlice,
		"untyped nil":   nil,
	} {
		if got := r102clscBody(t, map[string]interface{}{"lmnt": v}); got != want {
			t.Errorf("%s: body %s, want %s", name, got, want)
		}
	}
	// A pointer to a zero struct and an empty map are present options: the
	// zod schema defaults apply.
	a := r102clscBody(t, map[string]interface{}{"lmnt": &SpeechModelOptions{}})
	b := r102clscBody(t, map[string]interface{}{"lmnt": map[string]interface{}{}})
	if a != b || a == want {
		t.Errorf("zero struct %s, empty map %s, absent %s", a, b, want)
	}
}

// Class B: the map form reads keys exactly.
func TestR102clscOptionKeysAreCaseExact(t *testing.T) {
	want := r102clscBody(t, map[string]interface{}{"lmnt": map[string]interface{}{}})
	if got := r102clscBody(t, map[string]interface{}{"lmnt": map[string]interface{}{"TOPP": 0.5, "SampleRate": 8000, "Seed": 1}}); got != want {
		t.Errorf("case-folded keys applied: %s", got)
	}
}

// Class C: the typed struct and the equivalent map give the same body, also
// when the struct is read through its JSON form (json tags are the TS keys).
func TestR102clscTypedMatchesMap(t *testing.T) {
	conv, length, seed, speed, temp, topP, rate := true, 2.0, 7, 1.5, 0.5, 0.9, 8000
	typed := SpeechModelOptions{Conversational: &conv, Length: &length, Seed: &seed, Speed: &speed, Temperature: &temp, TopP: &topP, SampleRate: &rate}
	asMap := map[string]interface{}{"conversational": true, "length": 2.0, "seed": 7, "speed": 1.5, "temperature": 0.5, "topP": 0.9, "sampleRate": 8000}
	want := r102clscBody(t, map[string]interface{}{"lmnt": asMap})
	for name, v := range map[string]interface{}{"value": typed, "ptr": &typed} {
		if got := r102clscBody(t, map[string]interface{}{"lmnt": v}); got != want {
			t.Errorf("%s: %s want %s", name, got, want)
		}
	}
	raw, _ := json.Marshal(typed)
	var viaJSON map[string]interface{}
	_ = json.Unmarshal(raw, &viaJSON)
	if got := r102clscBody(t, map[string]interface{}{"lmnt": viaJSON}); got != want {
		t.Errorf("json form: %s want %s (tags %s)", got, want, raw)
	}
}
