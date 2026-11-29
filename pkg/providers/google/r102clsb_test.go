package google

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r102clsbPtr[T any](v T) *T { return &v }

func r102clsbNilValues() []interface{} {
	return []interface{}{
		nil,
		map[string]interface{}(nil),
		map[string]string(nil),
		(*map[string]interface{})(nil),
		(*GoogleEmbeddingProviderOptions)(nil),
		(*GoogleInteractionsProviderOptions)(nil),
		(*GoogleSpeechModelOptions)(nil),
		(*GoogleVideoModelOptions)(nil),
	}
}

func TestR102clsbNilOptionsAreAbsent(t *testing.T) {
	sp := &SpeechModel{cfg: SpeechModelConfig{ProviderOptionsKeys: []string{"google"}}}
	for i, v := range r102clsbNilValues() {
		po := map[string]interface{}{"google": v}
		if got, err := parseEmbeddingProviderOptions(&provider.EmbedModelOptions{ProviderOptions: po}); err != nil || got.TaskType != "" || got.OutputDimensionality != nil {
			t.Errorf("embedding %d (%T): %+v, %v", i, v, got, err)
		}
		if got, err := sp.extractProviderOptions(po); err != nil || !reflect.DeepEqual(got, GoogleSpeechModelOptions{}) {
			t.Errorf("speech %d (%T): %+v, %v", i, v, got, err)
		}
		if got, err := parseInteractionsProviderOptions(po); err != nil || !reflect.DeepEqual(got, GoogleInteractionsProviderOptions{}) {
			t.Errorf("interactions %d (%T): %+v, %v", i, v, got, err)
		}
		if got, extra, err := extractVideoProviderOptions(po); err != nil || len(extra) != 0 || (got != nil && !reflect.DeepEqual(*got, GoogleVideoModelOptions{})) {
			t.Errorf("video %d (%T): %+v %v, %v", i, v, got, extra, err)
		}
		if got, err := parseSpeechTranslationModelOptionsChecked(po); err != nil || got.EchoTargetLanguage != nil {
			t.Errorf("translation %d (%T): %+v, %v", i, v, got, err)
		}
	}
}

func TestR102clsbSpeechTranslationNullEchoIsRejected(t *testing.T) {
	if _, err := parseSpeechTranslationModelOptionsChecked(map[string]interface{}{"google": map[string]interface{}{"echoTargetLanguage": nil}}); err == nil {
		t.Fatal("echoTargetLanguage: null must fail (z.boolean().optional())")
	}
	got, err := parseSpeechTranslationModelOptionsChecked(map[string]interface{}{"google": map[string]interface{}{"echoTargetLanguage": true}})
	if err != nil || got.EchoTargetLanguage == nil || !*got.EchoTargetLanguage {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := parseSpeechTranslationModelOptionsChecked(map[string]interface{}{"google": map[string]interface{}{}}); err != nil || got.EchoTargetLanguage != nil {
		t.Fatalf("absent key: %+v, %v", got, err)
	}
}

func TestR102clsbVideoOptionKeysAreExact(t *testing.T) {
	got, extra, err := extractVideoProviderOptions(map[string]interface{}{"google": map[string]interface{}{
		"PersonGeneration": "bogus", "NegativePrompt": "x", "personGeneration": "allow_all",
		"referenceImages": []interface{}{map[string]interface{}{"GcsUri": "g", "bytesBase64Encoded": "b"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got.PersonGeneration == nil || *got.PersonGeneration != "allow_all" || got.NegativePrompt != nil {
		t.Errorf("wrongly-cased keys applied: %+v", got)
	}
	if len(got.ReferenceImages) != 1 || got.ReferenceImages[0].GcsURI != nil || got.ReferenceImages[0].BytesBase64Encoded == nil {
		t.Errorf("nested keys must match exactly: %+v", got.ReferenceImages)
	}
	// looseObject: unknown keys (including a wrongly cased one) pass through.
	if extra["PersonGeneration"] != "bogus" || extra["NegativePrompt"] != "x" {
		t.Errorf("extra = %v", extra)
	}
}

func TestR102clsbTypedOptionsMatchMap(t *testing.T) {
	// Embedding: same validation error and same parsed options.
	typed := GoogleEmbeddingProviderOptions{TaskType: "BOGUS"}
	_, e1 := parseEmbeddingProviderOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"google": typed}})
	_, e2 := parseEmbeddingProviderOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"taskType": "BOGUS"}}})
	if e1 == nil || e2 == nil {
		t.Fatalf("typed %v, map %v: both must be rejected", e1, e2)
	}
	a, _ := parseEmbeddingProviderOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"google": &GoogleEmbeddingProviderOptions{TaskType: "RETRIEVAL_QUERY", OutputDimensionality: r102clsbPtr(64)}}})
	b, _ := parseEmbeddingProviderOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"taskType": "RETRIEVAL_QUERY", "outputDimensionality": 64}}})
	if a.TaskType != b.TaskType || *a.OutputDimensionality != *b.OutputDimensionality {
		t.Errorf("embedding typed %+v != map %+v", a, b)
	}

	// Interactions: same validation outcome for an invalid enum value.
	_, i1 := parseInteractionsProviderOptions(map[string]interface{}{"google": GoogleInteractionsProviderOptions{ServiceTier: "bogus"}})
	_, i2 := parseInteractionsProviderOptions(map[string]interface{}{"google": map[string]interface{}{"serviceTier": "bogus"}})
	if (i1 == nil) != (i2 == nil) {
		t.Errorf("interactions typed %v, map %v", i1, i2)
	}

	// Video: the typed struct and the map reach the same options.
	v1, x1, err1 := extractVideoProviderOptions(map[string]interface{}{"google": &GoogleVideoModelOptions{PersonGeneration: r102clsbPtr("allow_all"), NegativePrompt: r102clsbPtr("n")}})
	v2, x2, err2 := extractVideoProviderOptions(map[string]interface{}{"google": map[string]interface{}{"personGeneration": "allow_all", "negativePrompt": "n"}})
	if err1 != nil || err2 != nil || !reflect.DeepEqual(v1, v2) || !reflect.DeepEqual(x1, x2) {
		t.Errorf("video typed %+v %v %v, map %+v %v %v", v1, x1, err1, v2, x2, err2)
	}
	_, _, ve1 := extractVideoProviderOptions(map[string]interface{}{"google": &GoogleVideoModelOptions{PersonGeneration: r102clsbPtr("bogus")}})
	_, _, ve2 := extractVideoProviderOptions(map[string]interface{}{"google": map[string]interface{}{"personGeneration": "bogus"}})
	if ve1 == nil || ve2 == nil || ve1.Error() != ve2.Error() {
		t.Errorf("video validation typed %v, map %v", ve1, ve2)
	}
}

func TestR102clsbSpeechTypedMatchesMap(t *testing.T) {
	sp := &SpeechModel{cfg: SpeechModelConfig{ProviderOptionsKeys: []string{"google"}}}
	typed := GoogleSpeechModelOptions{Turns: []GoogleSpeechTurn{{Text: "hi"}}}
	asMap := map[string]interface{}{"turns": []interface{}{map[string]interface{}{"text": "hi"}}}
	a, errA := sp.extractProviderOptions(map[string]interface{}{"google": typed})
	b, errB := sp.extractProviderOptions(map[string]interface{}{"google": asMap})
	if errA != nil || errB != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("typed %+v %v, map %+v %v", a, errA, b, errB)
	}
}
