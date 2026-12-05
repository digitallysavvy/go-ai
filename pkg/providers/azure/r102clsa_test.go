package azure

import (
	"reflect"
	"testing"
)

func r102clsaAzure(v interface{}) map[string]interface{} {
	return map[string]interface{}{"azure": v}
}

// Class A: typed nil pointers, nil maps and zero structs are absent options.
func TestR102clsaNilOptionsAreAbsent(t *testing.T) {
	for name, v := range map[string]interface{}{
		"typed nil image ptr":         (*AzureImageModelOptions)(nil),
		"typed nil speech ptr":        (*AzureSpeechModelOptions)(nil),
		"typed nil transcription ptr": (*AzureTranscriptionModelOptions)(nil),
		"typed nil speech api ptr":    (*AzureSpeechTranscriptionOptions)(nil),
		"nil map":                     map[string]interface{}(nil),
		"nil str map":                 map[string]string(nil),
		"zero image ptr":              &AzureImageModelOptions{},
		"zero speech ptr":             &AzureSpeechModelOptions{},
		"zero transcription ptr":      &AzureTranscriptionModelOptions{},
	} {
		po := r102clsaAzure(v)
		if got, err := parseAzureImageProviderOptions(po); err != nil || !reflect.DeepEqual(got, AzureImageModelOptions{}) {
			t.Errorf("image %s: %+v, %v", name, got, err)
		}
		if got, err := parseAzureSpeechProviderOptions(po); err != nil || got.API != "" || got.Style != "" {
			t.Errorf("speech %s: %+v, %v", name, got, err)
		}
		if got, err := parseAzureTranscriptionProviderOptions(po); err != nil || got.API != "" || got.Timestamps != "" {
			t.Errorf("transcription %s: %+v, %v", name, got, err)
		}
	}
}

// Class C: the typed structs and the equivalent maps parse alike and fail
// alike.
func TestR102clsaTypedStructEqualsMap(t *testing.T) {
	yes, degree := true, 1.5
	ti, err1 := parseAzureImageProviderOptions(r102clsaAzure(&AzureImageModelOptions{API: "mai", AutoAspectRatio: &yes, Background: "opaque"}))
	mi, err2 := parseAzureImageProviderOptions(r102clsaAzure(map[string]interface{}{"api": "mai", "autoAspectRatio": true, "background": "opaque"}))
	if err1 != nil || err2 != nil || !reflect.DeepEqual(ti, mi) || ti.API != "mai" {
		t.Fatalf("image typed %+v (%v), map %+v (%v)", ti, err1, mi, err2)
	}
	ts, err1 := parseAzureSpeechProviderOptions(r102clsaAzure(&AzureSpeechModelOptions{API: "speech", AzureSpeechModelSpeechOptions: AzureSpeechModelSpeechOptions{Style: "excited", StyleDegree: &degree}}))
	ms, err2 := parseAzureSpeechProviderOptions(r102clsaAzure(map[string]interface{}{"api": "speech", "style": "excited", "styleDegree": 1.5}))
	if err1 != nil || err2 != nil || !reflect.DeepEqual(ts, ms) || ts.Style != "excited" {
		t.Fatalf("speech typed %+v (%v), map %+v (%v)", ts, err1, ms, err2)
	}
	tt, err1 := parseAzureTranscriptionProviderOptions(r102clsaAzure(&AzureTranscriptionModelOptions{
		API: "speech", AzureSpeechTranscriptionOptions: AzureSpeechTranscriptionOptions{Timestamps: "word", Locales: []string{"en"},
			Diarization: &AzureDiarizationOptions{Enabled: true}, PhraseList: &AzurePhraseListOptions{Phrases: []string{"x"}}}}))
	mt, err2 := parseAzureTranscriptionProviderOptions(r102clsaAzure(map[string]interface{}{
		"api": "speech", "timestamps": "word", "locales": []string{"en"},
		"diarization": map[string]interface{}{"enabled": true}, "phraseList": map[string]interface{}{"phrases": []string{"x"}}}))
	if err1 != nil || err2 != nil || !reflect.DeepEqual(tt, mt) || tt.Timestamps != "word" {
		t.Fatalf("transcription typed %+v (%v), map %+v (%v)", tt, err1, mt, err2)
	}

	_, typedErr := parseAzureSpeechProviderOptions(r102clsaAzure(&AzureSpeechModelOptions{API: "bogus"}))
	_, mapErr := parseAzureSpeechProviderOptions(r102clsaAzure(map[string]interface{}{"api": "bogus"}))
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("speech typed %v, map %v", typedErr, mapErr)
	}
	_, typedErr = parseAzureTranscriptionProviderOptions(r102clsaAzure(&AzureTranscriptionModelOptions{AzureSpeechTranscriptionOptions: AzureSpeechTranscriptionOptions{Timestamps: "bogus"}}))
	_, mapErr = parseAzureTranscriptionProviderOptions(r102clsaAzure(map[string]interface{}{"timestamps": "bogus"}))
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("transcription typed %v, map %v", typedErr, mapErr)
	}
}

// Class B: the strict schemas reject a key that is not exactly a schema key;
// the non-strict image schema ignores it.
func TestR102clsaKeysAreCaseSensitive(t *testing.T) {
	if _, err := parseAzureTranscriptionProviderOptions(r102clsaAzure(map[string]interface{}{"Timestamps": "word"})); err == nil {
		t.Error("transcription: Timestamps accepted")
	}
	if _, err := parseAzureSpeechProviderOptions(r102clsaAzure(map[string]interface{}{"Style": "x"})); err == nil {
		t.Error("speech: Style accepted")
	}
	got, err := parseAzureImageProviderOptions(r102clsaAzure(map[string]interface{}{"API": "mai", "WebGrounding": true}))
	if err != nil || got.API != "" || got.WebGrounding != nil {
		t.Errorf("image: %+v, %v", got, err)
	}
}
