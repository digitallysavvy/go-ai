package google

import "testing"

// Ports of packages/google/src/google-speech-input.test.ts against
// GetSpeechInput. Go idiom: an omitted voice is "" (TS undefined); `null` and
// `undefined` provider-option values are Go nil / an absent key.

type jm = map[string]interface{}
type jl = []interface{}

// TS: packages/google/src/google-speech-input.test.ts :: getGoogleSpeechInput > extracts only transcript text, preserving Unicode and inline tags
func TestTSPortSpeechInputExtractsTranscriptText(t *testing.T) {
	got := GetSpeechInput("Ignored top-level text", "", jm{"google": jm{"turns": jl{
		jm{"text": "Hello <sigh>", "speechMetadata": jm{"speaker": "Alice", "style": "whispering"}},
		jm{"text": "世界 👋", "speechMetadata": jm{"speaker": "Bob"}},
	}}})
	if got != (SpeechInput{Text: "Hello <sigh>世界 👋", UsesCustomVoice: false}) {
		t.Fatalf("got %+v", got)
	}
}

// TS: packages/google/src/google-speech-input.test.ts :: getGoogleSpeechInput > preserves an empty structured transcript instead of using top-level text
func TestTSPortSpeechInputEmptyStructuredTranscript(t *testing.T) {
	if got := GetSpeechInput("Ignored", "", jm{"google": jm{"turns": jl{jm{"text": ""}}}}).Text; got != "" {
		t.Fatalf("text = %q", got)
	}
}

// TS: packages/google/src/google-speech-input.test.ts :: getGoogleSpeechInput > leaves malformed options to provider validation: %j
func TestTSPortSpeechInputMalformedOptions(t *testing.T) {
	for name, po := range map[string]jm{
		"undefined":          nil,
		"empty":              {},
		"google null":        {"google": nil},
		"google invalid":     {"google": "invalid"},
		"turns empty":        {"google": jm{"turns": jl{}}},
		"turns string":       {"google": jm{"turns": "Hello"}},
		"turns null element": {"google": jm{"turns": jl{nil}}},
		"turn text number":   {"google": jm{"turns": jl{jm{"text": 123}}}},
		"partial then empty": {"google": jm{"turns": jl{jm{"text": "Partial"}, jm{}}}},
		"other provider":     {"openai": jm{"turns": jl{jm{"text": "Other provider"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := GetSpeechInput("Hello", "", po); got != (SpeechInput{Text: "Hello"}) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

// TS: packages/google/src/google-speech-input.test.ts :: getGoogleSpeechInput > identifies a top-level custom voice: %s
func TestTSPortSpeechInputTopLevelCustomVoice(t *testing.T) {
	for _, v := range []string{"voice_test", "voicekey_test"} {
		t.Run(v, func(t *testing.T) {
			if !GetSpeechInput("Hello", v, nil).UsesCustomVoice {
				t.Fatal("usesCustomVoice = false")
			}
		})
	}
}

// TS: packages/google/src/google-speech-input.test.ts :: getGoogleSpeechInput > identifies explicit custom voice fields regardless of their value: %j
func TestTSPortSpeechInputExplicitCustomVoiceField(t *testing.T) {
	for name, v := range map[string]interface{}{"voice_test": "voice_test", "voicekey_test": "voicekey_test", "unprefixed-id": "unprefixed-id", "empty": "", "null": nil} {
		t.Run(name, func(t *testing.T) {
			po := jm{"google": jm{"multiSpeakerVoiceConfig": jm{"speakerVoiceConfigs": jl{jm{"speaker": "Alice", "voiceConfig": jm{"voice": v}}}}}}
			if !GetSpeechInput("Hello", "", po).UsesCustomVoice {
				t.Fatal("usesCustomVoice = false")
			}
		})
	}
}

// TS: packages/google/src/google-speech-input.test.ts :: getGoogleSpeechInput > recognizes custom voices even when multi-speaker configuration overrides voice
func TestTSPortSpeechInputCustomVoiceWithMultiSpeakerOverride(t *testing.T) {
	po := jm{"google": jm{"multiSpeakerVoiceConfig": jm{"speakerVoiceConfigs": jl{
		jm{"speaker": "Alice", "voiceConfig": jm{"prebuiltVoiceConfig": jm{"voiceName": "Kore"}}}}}}}
	if !GetSpeechInput("Hello", "voice_test", po).UsesCustomVoice {
		t.Fatal("usesCustomVoice = false")
	}
}

// TS: packages/google/src/google-speech-input.test.ts :: getGoogleSpeechInput > does not infer custom voices from unrelated fields: %j
func TestTSPortSpeechInputNoInferenceFromUnrelatedFields(t *testing.T) {
	for name, cfg := range map[string]interface{}{
		"undefined": nil, "null": nil, "invalid": "invalid",
		"speakerVoiceConfigs null":      jm{"speakerVoiceConfigs": nil},
		"null, empty, voiceConfig null": jm{"speakerVoiceConfigs": jl{nil, jm{}, jm{"voiceConfig": nil}}},
		"prebuilt only":                 jm{"speakerVoiceConfigs": jl{jm{"speaker": "Alice", "voiceConfig": jm{"prebuiltVoiceConfig": jm{"voiceName": "Kore"}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			if GetSpeechInput("Hello", "Kore", jm{"google": jm{"multiSpeakerVoiceConfig": cfg}}).UsesCustomVoice {
				t.Fatal("usesCustomVoice = true")
			}
		})
	}
}
