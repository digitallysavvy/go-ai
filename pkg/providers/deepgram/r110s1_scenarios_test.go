package deepgram

import (
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r110s1Scenario is one speech buildArgs call with plain (control-free)
// caller values. r110s1Golden holds the query and warnings the code before
// the warning sanitizer (8486637f4) produced for each, so the differential
// test pins "plain values are byte-identical before and after".
type r110s1Scenario struct {
	name  string
	model string
	opts  provider.SpeechGenerateOptions
}

func r110s1DG(m map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"deepgram": m}
}

func r110s1Scenarios() []r110s1Scenario {
	sp := func(v float64) *float64 { return &v }
	return []r110s1Scenario{
		{"family voice", "aura-2", provider.SpeechGenerateOptions{Voice: "thalia"}},
		{"family auto language", "aura-2", provider.SpeechGenerateOptions{Voice: "thalia", Language: "auto"}},
		{"family unicode voice", "aura", provider.SpeechGenerateOptions{Voice: "Grüße 世界", Language: "de"}},
		{"full id voice ignored", "aura-2-helena-en", provider.SpeechGenerateOptions{Voice: "different-voice"}},
		{"full id language ignored", "aura-2-helena-en", provider.SpeechGenerateOptions{Language: "en"}},
		{"full id voice and language", "aura-2-helena-en", provider.SpeechGenerateOptions{Voice: "o'brien \"q\"", Language: "fr-CA"}},
		{"instructions", "aura-2-helena-en", provider.SpeechGenerateOptions{Instructions: "be calm"}},
		{"speed", "aura-2-helena-en", provider.SpeechGenerateOptions{Speed: sp(1.25)}},
		{"callbackMethod", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"callbackMethod": "POST"})}},
		{"linear16 container mp3", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "linear16", "container": "ogg"})}},
		{"mulaw container flac", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "MuLaw", "container": "Flac"})}},
		{"mp3 container wav", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mp3", "container": "wav"})}},
		{"flac container", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "flac", "container": "wav"})}},
		{"aac container", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "aac", "container": "ogg"})}},
		{"opus container", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "opus", "container": "wav"})}},
		{"linear16 rate 44100", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "linear16", "sampleRate": 44100})}},
		{"linear16 rate 16000", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "linear16", "sampleRate": 16000})}},
		{"mulaw rate 24000", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mulaw", "sampleRate": 24000})}},
		{"alaw rate 8000", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "alaw", "sampleRate": 8000})}},
		{"flac rate 44100", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "flac", "sampleRate": 44100})}},
		{"mp3 rate", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mp3", "sampleRate": 24000})}},
		{"opus rate", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "opus", "sampleRate": 24000})}},
		{"aac rate fractional", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "aac", "sampleRate": 22050.5})}},
		{"mp3 bitrate 24000", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mp3", "bitRate": 24000})}},
		{"mp3 bitrate 48000", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mp3", "bitRate": 48000})}},
		{"mp3 bitrate word", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mp3", "bitRate": "loud"})}},
		{"opus bitrate 1000", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "opus", "bitRate": 1000})}},
		{"aac bitrate 999999", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "aac", "bitRate": 999999})}},
		{"linear16 bitrate", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "linear16", "bitRate": 32000})}},
		{"flac bitrate string", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "flac", "bitRate": "32k"})}},
		{"outputFormat wav_44100", "aura-2-helena-en", provider.SpeechGenerateOptions{OutputFormat: "wav_44100"}},
		{"outputFormat linear16_24000 + bitRate", "aura-2-helena-en", provider.SpeechGenerateOptions{OutputFormat: "linear16_24000", ProviderOptions: r110s1DG(map[string]interface{}{"bitRate": 32000})}},
		{"mip tag", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"mipOptOut": true, "tag": []interface{}{"a", "b"}})}},
	}
}

type r110s1Record struct {
	Query    string      `json:"query"`
	Warnings [][3]string `json:"warnings"`
	Error    string      `json:"error,omitempty"`
}

func r110s1Run(sc r110s1Scenario) r110s1Record {
	m := NewSpeechModel(New(Config{APIKey: "k"}), sc.model)
	opts := sc.opts
	q, warnings, err := m.buildArgs(&opts)
	if err != nil {
		return r110s1Record{Error: err.Error()}
	}
	var parts []string
	for _, k := range q.keys {
		parts = append(parts, k+"="+q.vals[k])
	}
	rec := r110s1Record{Query: strings.Join(parts, "&")}
	for _, w := range warnings {
		rec.Warnings = append(rec.Warnings, [3]string{w.Type, w.Feature, w.Details})
	}
	return rec
}
