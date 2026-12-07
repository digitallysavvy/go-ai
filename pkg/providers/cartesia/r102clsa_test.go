package cartesia

import (
	"io"
	"mime"
	"mime/multipart"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r102clsaSpeechBody(t *testing.T, value interface{}) map[string]interface{} {
	t.Helper()
	m := &SpeechModel{modelID: "sonic-3"}
	opts := &provider.SpeechGenerateOptions{Text: "hi", Voice: "v"}
	if value != nil {
		opts.ProviderOptions = map[string]interface{}{"cartesia": value}
	}
	body, _, err := m.buildRequestBody(opts)
	if err != nil {
		t.Fatalf("buildRequestBody(%#v): %v", value, err)
	}
	return body
}

func r102clsaTranscriptionForm(t *testing.T, value interface{}) map[string][]string {
	t.Helper()
	m := &TranscriptionModel{provider: New(Config{APIKey: "k"}), modelID: "ink-whisper"}
	opts := &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav"}
	if value != nil {
		opts.ProviderOptions = map[string]interface{}{"cartesia": value}
	}
	buf, ct, _, err := m.buildMultipartBody(opts)
	if err != nil {
		t.Fatalf("buildMultipartBody(%#v): %v", value, err)
	}
	_, params, _ := mime.ParseMediaType(ct)
	r := multipart.NewReader(buf, params["boundary"])
	out := map[string][]string{}
	for {
		p, err := r.NextPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(p)
		if p.FormName() != "file" {
			out[p.FormName()] = append(out[p.FormName()], string(b))
		}
	}
	return out
}

// Class A.
func TestR102clsaNilOptionsAreAbsent(t *testing.T) {
	wantS := r102clsaSpeechBody(t, nil)
	wantT := r102clsaTranscriptionForm(t, nil)
	for name, v := range map[string]interface{}{
		"typed nil speech ptr":        (*SpeechModelOptions)(nil),
		"typed nil transcription ptr": (*TranscriptionModelOptions)(nil),
		"nil map":                     map[string]interface{}(nil),
		"nil string map":              map[string]string(nil),
		"zero speech ptr":             &SpeechModelOptions{},
		"zero transcription ptr":      &TranscriptionModelOptions{},
	} {
		if got := r102clsaSpeechBody(t, v); !reflect.DeepEqual(got, wantS) {
			t.Errorf("speech %s: %v, want %v", name, got, wantS)
		}
		if got := r102clsaTranscriptionForm(t, v); !reflect.DeepEqual(got, wantT) {
			t.Errorf("transcription %s: %v, want %v", name, got, wantT)
		}
	}
}

// Class B: zod strips a key that is not exactly a schema key.
func TestR102clsaKeysAreCaseSensitive(t *testing.T) {
	body := r102clsaSpeechBody(t, map[string]interface{}{"Language": "fr", "SampleRate": 8000, "container": "wav", "encoding": "pcm_s16le", "sampleRate": 16000})
	if _, ok := body["language"]; ok {
		t.Errorf("Language reached the wire: %v", body)
	}
	of, _ := body["output_format"].(map[string]interface{})
	if of["sample_rate"] != 16000 && of["sample_rate"] != float64(16000) {
		t.Errorf("output_format = %v", of)
	}
	form := r102clsaTranscriptionForm(t, map[string]interface{}{"TimestampGranularities": []string{"word"}, "Language": "fr"})
	if len(form["timestamp_granularities[]"]) != 0 || len(form["language"]) != 0 {
		t.Errorf("form = %v", form)
	}
	if got := extractTranscriptionModelOptions(map[string]interface{}{"cartesia": map[string]interface{}{"Streaming": map[string]interface{}{"encoding": "pcm_s16le"}}}); got.Streaming != nil {
		t.Errorf("Streaming decoded: %+v", got.Streaming)
	}
	if got := extractTranscriptionModelOptions(map[string]interface{}{"cartesia": map[string]interface{}{"streaming": map[string]interface{}{"Encoding": "pcm_s16le", "turnDetection": false}}}); got.Streaming == nil || got.Streaming.Encoding != "" || got.Streaming.TurnDetection == nil {
		t.Errorf("nested exact keys: %+v", got.Streaming)
	}
}

// Class C: the typed struct and the map give the same request.
func TestR102clsaTypedStructEqualsMap(t *testing.T) {
	speed, rate := 1.2, 16000
	typed := r102clsaSpeechBody(t, &SpeechModelOptions{Container: "wav", Encoding: "pcm_s16le", SampleRate: &rate, Speed: &speed, Language: "en", Normalization: "auto"})
	mapped := r102clsaSpeechBody(t, map[string]interface{}{"container": "wav", "encoding": "pcm_s16le", "sampleRate": 16000, "speed": 1.2, "language": "en", "normalization": "auto"})
	if !reflect.DeepEqual(typed, mapped) {
		t.Fatalf("typed %v\nmap   %v", typed, mapped)
	}
	if typed["normalization"] != "auto" || typed["language"] != "en" {
		t.Fatalf("typed struct ignored: %v", typed)
	}
	tt := r102clsaTranscriptionForm(t, &TranscriptionModelOptions{Language: "en", TimestampGranularities: []string{"word"}})
	tm := r102clsaTranscriptionForm(t, map[string]interface{}{"language": "en", "timestampGranularities": []string{"word"}})
	if !reflect.DeepEqual(tt, tm) || len(tt["language"]) != 1 {
		t.Fatalf("typed %v\nmap   %v", tt, tm)
	}
}

func TestR102clsaTypedStructValidatesLikeMap(t *testing.T) {
	bad := 12345
	typedErr := validateSpeechOptions(map[string]interface{}{"cartesia": &SpeechModelOptions{SampleRate: &bad}})
	mapErr := validateSpeechOptions(map[string]interface{}{"cartesia": map[string]interface{}{"sampleRate": 12345}})
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("typed %v, map %v", typedErr, mapErr)
	}
	typedErr = validateTranscriptionOptions(map[string]interface{}{"cartesia": &TranscriptionModelOptions{TimestampGranularities: []string{"segment"}}})
	mapErr = validateTranscriptionOptions(map[string]interface{}{"cartesia": map[string]interface{}{"timestampGranularities": []string{"segment"}}})
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("typed %v, map %v", typedErr, mapErr)
	}
}
