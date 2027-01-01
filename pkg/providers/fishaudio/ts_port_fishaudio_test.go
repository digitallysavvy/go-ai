package fishaudio

import (
	"errors"
	"reflect"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/fish-audio/src/fish-audio-error.test.ts :: fishAudioErrorDataSchema > should parse a Fish Audio error
func TestTSPortFishAudioErrorParses(t *testing.T) {
	err := handleError(&internalhttp.HTTPStatusError{StatusCode: 401, Body: []byte(`{"status":401,"message":"No permission -- see authorization schemes"}`)})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) {
		t.Fatalf("%T", err)
	}
	want := map[string]interface{}{"status": float64(401), "message": "No permission -- see authorization schemes"}
	if perr.Message != "No permission -- see authorization schemes" || !reflect.DeepEqual(perr.Data, want) {
		t.Fatalf("message = %q data = %#v", perr.Message, perr.Data)
	}
}

// TS: packages/fish-audio/src/fish-audio-error.test.ts :: fishAudioErrorDataSchema > should tolerate a payload without a message
func TestTSPortFishAudioErrorWithoutMessage(t *testing.T) {
	err := handleError(&internalhttp.HTTPStatusError{StatusCode: 402, Body: []byte(`{"status":402}`)})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) || perr.Message != "Unknown Fish Audio error" || !reflect.DeepEqual(perr.Data, map[string]interface{}{"status": float64(402)}) {
		t.Fatalf("err = %#v", err)
	}
}

// TS: packages/fish-audio/src/fish-audio-provider.test.ts :: createFishAudio > should create speech models
func TestTSPortFishAudioCreatesSpeechModels(t *testing.T) {
	m, err := New(Config{APIKey: "test-api-key"}).SpeechModel("s1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*SpeechModel); !ok {
		t.Fatalf("%T", m)
	}
}

// TS: packages/fish-audio/src/fish-audio-provider.test.ts :: createFishAudio > should create transcription models
func TestTSPortFishAudioCreatesTranscriptionModels(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	for _, id := range []string{"", "transcribe-1"} {
		m, err := p.TranscriptionModel(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := m.(*TranscriptionModel); !ok {
			t.Fatalf("%q: %T", id, m)
		}
	}
}

// TS: packages/fish-audio/src/fish-audio-provider.test.ts :: createFishAudio > should default the transcription model id to `transcribe-1`
func TestTSPortFishAudioDefaultTranscriptionModelID(t *testing.T) {
	m, err := New(Config{APIKey: "test-api-key"}).TranscriptionModel("")
	if err != nil || m.ModelID() != "transcribe-1" {
		t.Fatalf("model = %v err = %v", m, err)
	}
}

// TS: packages/fish-audio/src/fish-audio-provider.test.ts :: createFishAudio > should expose the speech model id and provider
func TestTSPortFishAudioSpeechModelInfo(t *testing.T) {
	m, err := New(Config{APIKey: "test-api-key"}).SpeechModel("s2-pro")
	if err != nil {
		t.Fatal(err)
	}
	if m.ModelID() != "s2-pro" || m.Provider() != "fish-audio.speech" || m.SpecificationVersion() != "v4" {
		t.Fatalf("%q %q %q", m.ModelID(), m.Provider(), m.SpecificationVersion())
	}
}

// TS: packages/fish-audio/src/fish-audio-provider.test.ts :: createFishAudio > should expose the transcription model provider
func TestTSPortFishAudioTranscriptionModelInfo(t *testing.T) {
	m, err := New(Config{APIKey: "test-api-key"}).TranscriptionModel("")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "fish-audio.transcription" || m.SpecificationVersion() != "v4" {
		t.Fatalf("%q %q", m.Provider(), m.SpecificationVersion())
	}
}

// TS: packages/fish-audio/src/fish-audio-provider.test.ts :: createFishAudio > should throw for unsupported model types
func TestTSPortFishAudioNoSuchModel(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	var nsm *providererrors.NoSuchModelError
	if _, err := p.LanguageModel("s1"); !errors.As(err, &nsm) {
		t.Errorf("LanguageModel err = %v", err)
	}
	if _, err := p.EmbeddingModel("s1"); !errors.As(err, &nsm) {
		t.Errorf("EmbeddingModel err = %v", err)
	}
	if _, err := p.ImageModel("s1"); !errors.As(err, &nsm) {
		t.Errorf("ImageModel err = %v", err)
	}
}
