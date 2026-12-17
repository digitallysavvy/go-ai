package deepgram

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// deepgram-warning-text.test.ts 5: plain values are returned unchanged (the
// differential half of the safety guard: ordinary text is byte-identical).
func TestR110s1SanitizeWarningTextLeavesPlainValues(t *testing.T) {
	for _, v := range []string{
		"", "haley", "aura-2-helena-en", "providerOptions.deepgram.smartFormat",
		"Grüße, 世界", "a b  c", "quote\" and 'apostrophe' and \\ backslash",
		"emoji \U0001F600", "\xff\xfe invalid utf-8 stays as it is", "\u00a0nbsp \u200b zero width \u2027",
	} {
		if got := sanitizeWarningText(v); got != v {
			t.Errorf("sanitizeWarningText(%q) = %q, want unchanged", v, got)
		}
	}
}

// deepgram-warning-text.test.ts 14.
// TS: packages/deepgram/src/deepgram-warning-text.test.ts :: sanitizeWarningText > replaces line breaks, separators, and other control characters with visible escapes
func TestR110s1SanitizeWarningTextEscapesControlCharacters(t *testing.T) {
	for in, want := range map[string]string{
		"a\nb\rc":                      `a\nb\rc`,
		"a\tb":                         `a\tb`,
		"a\u2028b\u2029c":              `a\u2028b\u2029c`,
		"a\x00b\x1bc\x7fd\u0085e":      `a\u0000b\u001bc\u007fd\u0085e`,
		"\u009f\u0080\x1f\x0b\x0c":     `\u009f\u0080\u001f\u000b\u000c`,
		"bad\xffbyte\nline":            "bad\xffbyte\\nline",
		"\u2028\u2029":                 `\u2028\u2029`,
		"\x01\x02\x03\x04\x05\x06\x07": `\u0001\u0002\u0003\u0004\u0005\u0006\u0007`,
	} {
		if got := sanitizeWarningText(in); got != want {
			t.Errorf("sanitizeWarningText(%q) = %q, want %q", in, got, want)
		}
	}
}

// deepgram-warning-text.test.ts 23: a key-shaped value stays on one line.
// TS: packages/deepgram/src/deepgram-warning-text.test.ts :: sanitizeWarningText > keeps key-shaped values used in warning features on one line
func TestR110s1SanitizeWarningTextKeepsKeysOnOneLine(t *testing.T) {
	key := "evil\nAI SDK Warning (deepgram.transcription / flux-general-en): forged"
	got := sanitizeWarningText(key)
	if want := `evil\nAI SDK Warning (deepgram.transcription / flux-general-en): forged`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if strings.ContainsAny(got, "\r\n\u2028\u2029") {
		t.Fatalf("%q still has a line break", got)
	}
}

func TestR110s1SpeechModelIDHelpers(t *testing.T) {
	for id, want := range map[string]bool{"flux": true, "flux-haley-en": true, "fluxx": false, "aura-2": false, "my-flux": false, "": false} {
		if got := isFluxSpeechModelID(id); got != want {
			t.Errorf("isFluxSpeechModelID(%q) = %v, want %v", id, got, want)
		}
	}
	for id, want := range map[string]bool{"flux-general-en": true, "flux": true, "fluxx": true, "nova-3": false, "my-flux": false, "": false} {
		if got := isFluxTranscriptionModelID(id); got != want {
			t.Errorf("isFluxTranscriptionModelID(%q) = %v, want %v", id, got, want)
		}
	}
	for id, want := range map[string]bool{"aura": true, "aura-2": true, "flux": true, "flux-haley-en": false, "aura-2-thalia-en": false, "": false} {
		if got := isSpeechVoiceFamilyID(id); got != want {
			t.Errorf("isSpeechVoiceFamilyID(%q) = %v, want %v", id, got, want)
		}
	}
	if speechPath("flux") != "/v2/speak" || speechPath("flux-haley-en") != "/v2/speak" || speechPath("aura-2") != "/v1/speak" || speechPath("fluxx") != "/v1/speak" {
		t.Error("speechPath routes only flux and flux-* to /v2/speak")
	}
}

func TestR110s1ComposeSpeechModelID(t *testing.T) {
	var w []types.Warning
	got, err := composeSpeechModelID("flux", " haley ", "", &w)
	if err != nil || got != "flux-haley-en" || len(w) != 0 {
		t.Fatalf("got %q, %v, %v", got, err, w)
	}
	got, err = composeSpeechModelID("aura-2", "thalia", "auto", &w)
	if err != nil || got != "aura-2-thalia-en" || len(w) != 1 || w[0].Type != "compatibility" {
		t.Fatalf("got %q, %v, %v", got, err, w)
	}
	got, err = composeSpeechModelID("flux-haley-en", "", "fr", &w)
	if err != nil || got != "flux-haley-en" {
		t.Fatalf("a full voice ID passes through: %q, %v", got, err)
	}
	if _, err = composeSpeechModelID("flux", " ", "", &w); err == nil || !strings.Contains(err.Error(), "voice: 'haley'") {
		t.Fatalf("flux error = %v", err)
	}
	if _, err = composeSpeechModelID("aura", "", "", &w); err == nil || !strings.Contains(err.Error(), "voice: 'thalia'") {
		t.Fatalf("aura error = %v", err)
	}
}

func TestR110s1IgnoredVoiceLanguageWarnings(t *testing.T) {
	forged := "x\nAI SDK Warning: forged"
	v := ignoredVoiceWarning("aura-2-helena-en", "aura-2-helena-en", forged)
	if v == nil || strings.ContainsAny(v.Details, "\n") || !strings.Contains(v.Details, `x\nAI SDK Warning: forged`) {
		t.Fatalf("voice warning = %+v", v)
	}
	l := ignoredLanguageWarning("aura-2-helena-en", "aura-2-helena-en", forged)
	if l == nil || strings.ContainsAny(l.Details, "\n") {
		t.Fatalf("language warning = %+v", l)
	}
	if ignoredVoiceWarning("aura-2", "aura-2-thalia-en", "thalia") != nil || ignoredVoiceWarning("m", "m", "m") != nil || ignoredVoiceWarning("m", "m", "") != nil {
		t.Error("no voice warning when composed, equal to the model ID or empty")
	}
	if ignoredLanguageWarning("aura-2", "aura-2-thalia-en", "en") != nil || ignoredLanguageWarning("m", "m", "") != nil {
		t.Error("no language warning when composed or empty")
	}
}
