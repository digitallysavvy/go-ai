package elevenlabs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// p9HasUnsupported reports an unsupported warning for feature.
func p9HasUnsupported(ws []types.Warning, feature string) bool {
	for _, w := range ws {
		if w.Type == "unsupported" && w.Feature == feature {
			return true
		}
	}
	return false
}

// TS: packages/elevenlabs/src/elevenlabs-speech-model.test.ts :: ElevenLabsSpeechModel > doGenerate > should warn about and ignore streaming-only options
func TestP9SpeechGenerateWarnsAboutStreamingOnlyOptions(t *testing.T) {
	p, calls := genServer(t)
	r, err := gen(t, p, "eleven_multilingual_v2", &provider.SpeechGenerateOptions{
		Text: "Hello, world!", ProviderOptions: el("streaming", m("autoMode", true)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !p9HasUnsupported(r.Warnings, "providerOptions.elevenlabs.streaming") {
		t.Fatalf("warnings = %+v", r.Warnings)
	}
	if _, has := (*calls)[0].query["auto_mode"]; has {
		t.Fatalf("auto_mode sent: %v", (*calls)[0].query)
	}
}

// TS: packages/elevenlabs/src/elevenlabs-speech-model.test.ts :: ElevenLabsSpeechModel > doGenerate > should warn about and ignore dialogue options
func TestP9SpeechGenerateWarnsAboutDialogueOptions(t *testing.T) {
	p, _ := genServer(t)
	r, err := gen(t, p, "eleven_multilingual_v2", &provider.SpeechGenerateOptions{
		Text: "Hello, world!", ProviderOptions: el("dialogue", m("voices", []interface{}{"a"})),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !p9HasUnsupported(r.Warnings, "providerOptions.elevenlabs.dialogue") {
		t.Fatalf("warnings = %+v", r.Warnings)
	}
}

// TS: packages/elevenlabs/src/elevenlabs-speech-model.test.ts :: ElevenLabsSpeechModel > dialogue > should require a dialogue model
func TestP9SpeechGenerateDialogueRequiresDialogueModel(t *testing.T) {
	p, calls := genServer(t)
	_, err := gen(t, p, "eleven_multilingual_v2", &provider.SpeechGenerateOptions{Text: "x", ProviderOptions: el("inputs", dlgInputs)})
	var unsupported *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &unsupported) || !strings.Contains(err.Error(), "ElevenLabs dialogue requires an eleven_v3 or eleven_v4 model; eleven_multilingual_v2 is not one.") {
		t.Fatalf("err = %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("calls = %d", len(*calls))
	}
}

// TS: packages/elevenlabs/src/elevenlabs-speech-model.test.ts :: ElevenLabsSpeechModel > music models > should reject a plan chunk without a length
func TestP9SpeechGenerateMusicRejectsPlanChunkWithoutLength(t *testing.T) {
	p, calls := genServer(t)
	_, err := gen(t, p, "music_v2_5", &provider.SpeechGenerateOptions{Text: "ignored",
		ProviderOptions: el("compositionPlan", m("chunks", []interface{}{m("text", "[Intro]")}))})
	if err == nil || len(*calls) != 0 {
		t.Fatalf("err = %v calls = %d", err, len(*calls))
	}
}

// TS: packages/elevenlabs/src/elevenlabs-speech-model.test.ts :: ElevenLabsSpeechModel > music models > should reject $option: $value combined with a composition plan
func TestP9SpeechGenerateMusicRejectsOptionWithCompositionPlan(t *testing.T) {
	for _, c := range []struct {
		option string
		value  interface{}
	}{{"musicLengthMs", 5000.0}, {"forceInstrumental", false}} {
		t.Run(c.option, func(t *testing.T) {
			p, calls := genServer(t)
			_, err := gen(t, p, "music_v2_5", &provider.SpeechGenerateOptions{Text: "ignored",
				ProviderOptions: el("compositionPlan", m("chunks", []interface{}{}), c.option, c.value)})
			if err == nil || !strings.Contains(err.Error(), "ElevenLabs music "+c.option+" cannot be combined with compositionPlan.") || len(*calls) != 0 {
				t.Fatalf("err = %v calls = %d", err, len(*calls))
			}
		})
	}
}

// TS: packages/elevenlabs/src/elevenlabs-speech-model.test.ts :: ElevenLabsSpeechModel > music models > should reject an out-of-range music length
func TestP9SpeechGenerateMusicRejectsOutOfRangeLength(t *testing.T) {
	p, calls := genServer(t)
	_, err := gen(t, p, "music_v2_5", &provider.SpeechGenerateOptions{Text: "Lo-fi beat", ProviderOptions: el("musicLengthMs", 1000.0)})
	if err == nil || len(*calls) != 0 {
		t.Fatalf("err = %v calls = %d", err, len(*calls))
	}
}

// TS: packages/elevenlabs/src/elevenlabs-speech-model.test.ts :: ElevenLabsSpeechModel > should reject streaming with %s and cancel the text stream
func TestP9SpeechStreamRejectsMusicAndSoundEffectModels(t *testing.T) {
	for _, id := range []string{"music_v2_5", "eleven_text_to_sound_v2"} {
		t.Run(id, func(t *testing.T) {
			text := speechTexts("Hi")
			model := NewSpeechModel(New(Config{APIKey: "k", BaseURL: "http://127.0.0.1:1"}), id)
			_, err := model.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text})
			var unsupported *providererrors.UnsupportedFunctionalityError
			if !errors.As(err, &unsupported) || !strings.Contains(err.Error(), "ElevenLabs "+id+" does not support streaming; use generateSpeech instead.") {
				t.Fatalf("err = %v", err)
			}
			if !text.wasCancelled() {
				t.Fatal("the text stream was not cancelled")
			}
		})
	}
}

// p9SetupFails runs DoStreamSpeech against a loopback socket server and
// asserts the setup error type, that no connection was made and (when
// wantCancel) that the text stream was cancelled.
func p9SetupFails(t *testing.T, modelID string, opts *provider.SpeechStreamOptions, wantInvalid, wantCancel bool) {
	t.Helper()
	server := newRealtimeTestServer(t)
	defer server.close()
	text := speechTexts("Hi")
	opts.Text = text
	_, err := newSpeechTestModel(t, server.ts.URL, modelID).DoStreamSpeech(context.Background(), opts)
	var invalid *providererrors.InvalidArgumentError
	var unsupported *providererrors.UnsupportedFunctionalityError
	if wantInvalid && !errors.As(err, &invalid) || !wantInvalid && !errors.As(err, &unsupported) {
		t.Fatalf("err = %T %v", err, err)
	}
	server.mu.Lock()
	connected := server.handshakeAll != nil
	server.mu.Unlock()
	if connected {
		t.Fatal("the socket connected")
	}
	if wantCancel && !text.wasCancelled() {
		t.Fatal("the text stream was not cancelled")
	}
}

// TS: packages/elevenlabs/src/elevenlabs-speech-stream.test.ts :: ElevenLabsSpeechModel.doStream > should reject unversioned pronunciation dictionary locators before connecting
func TestP9SpeechStreamRejectsUnversionedLocators(t *testing.T) {
	p9SetupFails(t, "eleven_flash_v2_5", &provider.SpeechStreamOptions{
		ProviderOptions: m("elevenlabs", m("pronunciationDictionaryLocators", []PronunciationDictionaryLocator{{PronunciationDictionaryID: "dict"}})),
	}, true, true)
}

// TS: packages/elevenlabs/src/elevenlabs-speech-stream.test.ts :: ElevenLabsSpeechModel.doStream > should reject %s without dialogue options, since the TTS WebSocket does not serve it
func TestP9SpeechStreamRejectsDialogueModelsWithoutDialogueOptions(t *testing.T) {
	for _, id := range []string{"eleven_v3", "eleven_v3_conversational", "eleven_v4"} {
		t.Run(id, func(t *testing.T) { p9SetupFails(t, id, &provider.SpeechStreamOptions{}, false, false) })
	}
}

// TS: packages/elevenlabs/src/elevenlabs-speech-stream.test.ts :: ElevenLabsSpeechModel.doStream (dialogue) > rejects a call voice that is not a dialogue voice before connecting
func TestP9DialogueStreamRejectsCallVoiceNotListed(t *testing.T) {
	p9SetupFails(t, "eleven_v4", &provider.SpeechStreamOptions{Voice: "c", ProviderOptions: dialogueOpts("a")}, true, false)
}

// TS: packages/elevenlabs/src/elevenlabs-speech-stream.test.ts :: ElevenLabsSpeechModel.doStream (dialogue) > rejects more than one voice for eleven_v3_conversational before connecting
func TestP9DialogueStreamRejectsTwoVoicesForV3Conversational(t *testing.T) {
	p9SetupFails(t, "eleven_v3_conversational", &provider.SpeechStreamOptions{ProviderOptions: dialogueOpts("a", "b")}, true, true)
}

// TS: packages/elevenlabs/src/elevenlabs-speech-stream.test.ts :: ElevenLabsSpeechModel.doStream (dialogue) > rejects dialogue on non-dialogue models
func TestP9DialogueStreamRejectsNonDialogueModel(t *testing.T) {
	p9SetupFails(t, "eleven_flash_v2_5", &provider.SpeechStreamOptions{ProviderOptions: dialogueOpts("a")}, false, false)
}
