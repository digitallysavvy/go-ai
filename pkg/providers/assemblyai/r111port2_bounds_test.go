package assemblyai

import (
	"math"
	"strings"
	"testing"
)

// Bounds of assemblyaiTranscriptionModelOptionsSchema's `streaming` object at
// the boundary and one step outside, including what a JSON number can and a Go
// float can carry (5.0 is an integer in JS; NaN and Infinity are not numbers
// to zod; string length counts UTF-16 code units). The map form and the typed
// form give the same verdict and the same text.
func TestR111port2StreamingBoundsExhaustive(t *testing.T) {
	type c struct {
		v  interface{}
		ok bool
	}
	emoji875 := strings.Repeat("😀", 875) // 1750 UTF-16 units
	emoji876 := strings.Repeat("😀", 876) // 1752
	nan, inf := math.NaN(), math.Inf(1)
	table := map[string][]c{
		"agentContext":        {{strings.Repeat("a", 1750), true}, {strings.Repeat("a", 1751), false}, {emoji875, true}, {emoji876, false}, {"", true}, {nil, true}, {1, false}},
		"prompt":              {{strings.Repeat("a", 1750), true}, {strings.Repeat("a", 1751), false}, {emoji875, true}, {emoji876, false}, {nil, true}},
		"domain":              {{"medical-v1", true}, {"veterinary-v1", true}, {"Medical-v1", false}, {"", false}, {nil, true}},
		"filterProfanity":     {{true, true}, {false, true}, {nil, true}, {"true", false}, {1, false}},
		"inactivityTimeout":   {{5, true}, {3600, true}, {4, false}, {3601, false}, {5.0, true}, {5.5, false}, {nan, false}, {inf, false}, {"5", false}, {nil, true}},
		"includePartialTurns": {{true, true}, {nil, true}, {0, false}},
		"interruptionDelay":   {{0, true}, {1000, true}, {-1, false}, {1001, false}, {0.5, false}, {nil, true}},
		"keytermsPrompt":      {{[]interface{}{}, true}, {make([]interface{}, 0), true}, {[]string{"a"}, true}, {"a", false}, {[]interface{}{"a", 1}, false}, {nil, true}},
		"languageCodes":       {{[]interface{}{}, true}, {[]interface{}{"en"}, true}, {[]interface{}{""}, true}, {[]interface{}{nil}, false}, {nil, true}},
		"languageDetection":   {{true, true}, {nil, true}, {"true", false}},
		"maxSpeakers":         {{1, true}, {10, true}, {0, false}, {11, false}, {1.5, false}, {nil, true}},
		"maxTurnSilence": {{0, true}, {1, true}, {-1, false}, {0.5, false}, {float64(1<<53 - 1), true}, {float64(1 << 53), false}, // zod .int() accepts safe integers only
			{nan, false}, {-inf, false}, {nil, true}},
		"minTurnSilence":        {{0, true}, {-1, false}, {0.5, false}, {nil, true}},
		"mode":                  {{"balanced", true}, {"manual", true}, {"max_accuracy", true}, {"min_latency", true}, {"Balanced", false}, {nil, true}},
		"previousContextNTurns": {{0, true}, {100, true}, {-1, false}, {101, false}, {nil, true}},
		"redactPii":             {{true, true}, {nil, true}, {"x", false}},
		"redactPiiPolicies":     {{[]interface{}{}, true}, {[]interface{}{"a"}, true}, {[]interface{}{1}, false}, {nil, true}},
		"redactPiiSub":          {{"entity_name", true}, {"hash", true}, {"mask", false}, {nil, true}},
		"speakerLabels":         {{true, true}, {nil, true}, {"yes", false}},
		"vadThreshold":          {{0.0, true}, {1.0, true}, {0.5, true}, {-0.0000001, false}, {1.0000001, false}, {nan, false}, {inf, false}, {nil, true}},
		"voiceFocus":            {{"far-field", true}, {"near-field", true}, {"mid-field", false}, {nil, true}},
		"voiceFocusThreshold":   {{0, true}, {1, true}, {-0.1, false}, {1.1, false}, {nan, false}, {nil, true}},
	}
	for key, cases := range table {
		for _, tc := range cases {
			err := validateOptions(map[string]interface{}{"assemblyai": map[string]interface{}{"streaming": map[string]interface{}{key: tc.v}}})
			if (err == nil) != tc.ok {
				t.Errorf("%s=%v: err = %v, want ok=%v", key, tc.v, err, tc.ok)
			}
		}
	}
	// The typed form, where the Go types can carry the value: same verdict and text.
	f := func(v float64) *float64 { return &v }
	typed := []struct {
		name  string
		m     map[string]interface{}
		typed *StreamingOptions
	}{
		{"vadThreshold NaN", map[string]interface{}{"vadThreshold": nan}, &StreamingOptions{VadThreshold: f(nan)}},
		{"vadThreshold Inf", map[string]interface{}{"vadThreshold": inf}, &StreamingOptions{VadThreshold: f(inf)}},
		{"voiceFocusThreshold NaN", map[string]interface{}{"voiceFocusThreshold": nan}, &StreamingOptions{VoiceFocusThreshold: f(nan)}},
		{"agentContext emoji", map[string]interface{}{"agentContext": emoji876}, &StreamingOptions{AgentContext: &emoji876}},
		{"prompt emoji", map[string]interface{}{"prompt": emoji876}, &StreamingOptions{Prompt: &emoji876}},
		{"maxTurnSilence -1", map[string]interface{}{"maxTurnSilence": -1}, &StreamingOptions{MaxTurnSilence: intPtr(-1)}},
	}
	for _, tc := range typed {
		mapErr := validateOptions(map[string]interface{}{"assemblyai": map[string]interface{}{"streaming": tc.m}})
		typedErr := validateOptions(map[string]interface{}{"assemblyai": &TranscriptionModelOptions{Streaming: tc.typed}})
		if mapErr == nil || typedErr == nil || mapErr.Error() != typedErr.Error() {
			t.Errorf("%s: map %v, typed %v", tc.name, mapErr, typedErr)
		}
	}
}

// assemblyaiSpeechModelOptionsSchema: enums and number literals, all
// `.optional()` (so null is rejected), through the map and the typed form.
func TestR111port2SpeechOptionBounds(t *testing.T) {
	type c struct {
		v  interface{}
		ok bool
	}
	table := map[string][]c{
		"encoding":   {{"pcm_s16le", true}, {"pcm_mulaw", true}, {"pcm_alaw", true}, {"mp3", true}, {"MP3", false}, {"wav", false}, {"", false}, {nil, false}, {1, false}},
		"container":  {{"raw", true}, {"wav", true}, {"RAW", false}, {"", false}, {nil, false}},
		"sampleRate": {{8000, true}, {16000, true}, {22050, true}, {24000, true}, {44100, true}, {48000, true}, {22051, false}, {0, false}, {8000.5, false}, {16000.0, true}, {"8000", false}, {nil, false}, {-8000, false}},
		"bitRate":    {{32000, true}, {48000, true}, {64000, true}, {96000, true}, {128000, true}, {31999, false}, {128001, false}, {0, false}, {"32000", false}, {nil, false}},
	}
	for key, cases := range table {
		for _, tc := range cases {
			_, err := parseSpeechOptions(map[string]interface{}{"assemblyai": map[string]interface{}{key: tc.v}})
			if (err == nil) != tc.ok {
				t.Errorf("%s=%v: err = %v, want ok=%v", key, tc.v, err, tc.ok)
			}
		}
	}
	bad := 22051
	_, mapErr := parseSpeechOptions(map[string]interface{}{"assemblyai": map[string]interface{}{"sampleRate": bad}})
	_, typedErr := parseSpeechOptions(map[string]interface{}{"assemblyai": &SpeechModelOptions{SampleRate: &bad}})
	if mapErr == nil || typedErr == nil || mapErr.Error() != typedErr.Error() {
		t.Errorf("sampleRate typed %v, map %v", typedErr, mapErr)
	}
	_, typedErr = parseSpeechOptions(map[string]interface{}{"assemblyai": &SpeechModelOptions{Encoding: "wav"}})
	_, mapErr = parseSpeechOptions(map[string]interface{}{"assemblyai": map[string]interface{}{"encoding": "wav"}})
	if mapErr == nil || typedErr == nil || mapErr.Error() != typedErr.Error() {
		t.Errorf("encoding typed %v, map %v", typedErr, mapErr)
	}
}
