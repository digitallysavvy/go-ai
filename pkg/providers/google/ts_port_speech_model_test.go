package google

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of the rejection cases of packages/google/src/google-speech-model.test.ts.
// TS asserts AI_InvalidArgumentError with the argument name and that fetch is
// not called; Go asserts *InvalidArgumentError with Field (or the message for
// the toThrow cases) and that the recording transport saw no request.

var tsModernSpeechModels = []string{"gemini-3.8-flash-tts", "gemini-3.8-flash-lite-tts", "custom-tts-model"}

func tsSpeech(t *testing.T, modelID string) (provider.SpeechModel, *providerCapture) {
	t.Helper()
	c := &providerCapture{}
	p := New(Config{APIKey: "test-api-key", HTTPClient: &http.Client{Transport: c}})
	m, err := p.SpeechModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	return m, c
}

func tsExpectSpeechError(t *testing.T, c *providerCapture, err error, field, msg string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	if field != "" {
		var ia *providererrors.InvalidArgumentError
		if !errors.As(err, &ia) || ia.Field != field {
			t.Fatalf("err = %v (%T), want InvalidArgumentError for %q", err, err, field)
		}
	}
	if msg != "" && !strings.Contains(err.Error(), msg) {
		t.Fatalf("err = %q, want it to contain %q", err, msg)
	}
	if len(c.reqs) != 0 {
		t.Fatalf("%d request(s) sent, want none", len(c.reqs))
	}
}

// TS: packages/google/src/google-speech-model.test.ts :: doGenerate > rejects an empty transcript before fetching for %s
func TestTSPortSpeechRejectsEmptyTranscript(t *testing.T) {
	for _, id := range append([]string{"gemini-2.5-flash-preview-tts", "gemini-3.1-flash-tts-preview"}, tsModernSpeechModels...) {
		t.Run(id, func(t *testing.T) {
			m, c := tsSpeech(t, id)
			_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "", Instructions: "Whisper"})
			tsExpectSpeechError(t, c, err, "text", "")
		})
	}
}

// TS: packages/google/src/google-speech-model.test.ts :: doGenerate > rejects empty turns even with top-level text for %s
func TestTSPortSpeechRejectsEmptyTurns(t *testing.T) {
	for _, id := range tsModernSpeechModels {
		t.Run(id, func(t *testing.T) {
			m, c := tsSpeech(t, id)
			_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Ignored",
				ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"turns": []interface{}{map[string]interface{}{"text": ""}}}}})
			tsExpectSpeechError(t, c, err, "text", "")
		})
	}
}

var tsMultiSpeaker = map[string]interface{}{"speakerVoiceConfigs": []interface{}{
	map[string]interface{}{"speaker": "Joe", "voiceConfig": map[string]interface{}{"prebuiltVoiceConfig": map[string]interface{}{"voiceName": "Kore"}}},
	map[string]interface{}{"speaker": "Jane", "voiceConfig": map[string]interface{}{"prebuiltVoiceConfig": map[string]interface{}{"voiceName": "Puck"}}},
}}

// TS: packages/google/src/google-speech-model.test.ts :: %s > rejects custom voice %s before fetching
func TestTSPortSpeechRejectsCustomVoice(t *testing.T) {
	for _, id := range tsModernSpeechModels {
		for _, voice := range []string{"voice_custom", "voicekey_custom"} {
			t.Run(id+"/"+voice, func(t *testing.T) {
				m, c := tsSpeech(t, id)
				_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hello", Voice: voice})
				tsExpectSpeechError(t, c, err, "voice", "")
			})
		}
	}
}

// TS: packages/google/src/google-speech-model.test.ts :: %s > rejects custom speaker voice configuration %j before fetching
func TestTSPortSpeechRejectsCustomSpeakerVoiceConfig(t *testing.T) {
	for _, id := range tsModernSpeechModels {
		for name, vc := range map[string]map[string]interface{}{
			"voice_custom":        {"voice": "voice_custom"},
			"voicekey_custom":     {"voice": "voicekey_custom"},
			"voice plus prebuilt": {"voice": "voice_custom", "prebuiltVoiceConfig": map[string]interface{}{"voiceName": "Kore"}},
		} {
			t.Run(id+"/"+name, func(t *testing.T) {
				m, c := tsSpeech(t, id)
				_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "", ProviderOptions: map[string]interface{}{"google": map[string]interface{}{
					"turns":                   []interface{}{map[string]interface{}{"text": "Hello", "speechMetadata": map[string]interface{}{"speaker": "Joe"}}},
					"multiSpeakerVoiceConfig": map[string]interface{}{"speakerVoiceConfigs": []interface{}{map[string]interface{}{"speaker": "Joe", "voiceConfig": vc}}},
				}}})
				tsExpectSpeechError(t, c, err, "providerOptions", "")
			})
		}
	}
}

// TS: packages/google/src/google-speech-model.test.ts :: %s > rejects missing or unconfigured speaker %s
func TestTSPortSpeechRejectsMissingOrUnconfiguredSpeaker(t *testing.T) {
	for _, id := range tsModernSpeechModels {
		for name, meta := range map[string]map[string]interface{}{"undefined": {}, "Unknown": {"speaker": "Unknown"}} {
			t.Run(id+"/"+name, func(t *testing.T) {
				m, c := tsSpeech(t, id)
				_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "", ProviderOptions: map[string]interface{}{"google": map[string]interface{}{
					"multiSpeakerVoiceConfig": tsMultiSpeaker,
					"turns":                   []interface{}{map[string]interface{}{"text": "Hello", "speechMetadata": meta}},
				}}})
				tsExpectSpeechError(t, c, err, "", "Every multi-speaker turn must specify")
			})
		}
	}
}

// TS: packages/google/src/google-speech-model.test.ts :: %s > rejects a labelled transcript without structured speakers
func TestTSPortSpeechRejectsLabelledTranscriptWithoutSpeakers(t *testing.T) {
	for _, id := range tsModernSpeechModels {
		t.Run(id, func(t *testing.T) {
			m, c := tsSpeech(t, id)
			_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Joe: Hi. Jane: Hello.",
				ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"multiSpeakerVoiceConfig": tsMultiSpeaker}}})
			tsExpectSpeechError(t, c, err, "", "Every multi-speaker turn must specify")
		})
	}
}

// TS: packages/google/src/google-speech-model.test.ts :: %s > rejects conflicting global and per-turn metadata
// The TS case does not assert that fetch was not called.
func TestTSPortSpeechRejectsConflictingMetadata(t *testing.T) {
	for _, id := range tsModernSpeechModels {
		t.Run(id, func(t *testing.T) {
			m, _ := tsSpeech(t, id)
			_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "", ProviderOptions: map[string]interface{}{"google": map[string]interface{}{
				"speechMetadata": map[string]interface{}{"style": "excited"},
				"turns":          []interface{}{map[string]interface{}{"text": "Hello"}},
			}}})
			if err == nil || !strings.Contains(err.Error(), "Set speechMetadata on each turn") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
