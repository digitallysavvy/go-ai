package mistral

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS fad00f1281 (refactor(mistral): declare model capabilities per model ID).
// r112provportMistralRows holds every language row of
// mistral-model-catalog.ts languageModelDefinitions at cb13b44329 (37 rows:
// ten documented, 27 not): the Chat API reasoning efforts and the Conversations
// API reasoning efforts. An unlisted ID has chat ['none', 'high'] and
// conversation [] (an empty list: the reasoning configuration is not
// supported). The TS request path maps the top-level reasoning with
// mapReasoningToProviderEffort over {effort: effort} of the list, sends an
// explicit providerOptions.mistral.reasoningEffort as is, and warns
// "This model does not support reasoning configuration." for a custom
// reasoning value when the list is empty.
var r112provportMistralRows = []struct {
	id           string
	chat         []string
	conversation []string
}{
	{"labs-leanstral-1-5", []string{"none", "high"}, []string{"none", "high"}},
	{"magistral-medium-latest", []string{"none", "high"}, []string{"none", "high"}},
	{"magistral-small-latest", []string{"none", "high"}, []string{"none", "high"}},
	{"ministral-14b-latest", []string{}, []string{}},
	{"ministral-8b-latest", []string{}, []string{}},
	{"mistral-large-latest", []string{}, []string{}},
	{"mistral-medium-latest", []string{"none", "high"}, []string{"none", "high"}},
	{"mistral-small-latest", []string{"none", "high"}, []string{"none", "high"}},
	{"voxtral-small-latest", []string{}, []string{}},
	{"zai-glm-5-2", []string{"none", "high"}, []string{"none", "high"}},
	{"codestral-2508", []string{}, []string{}},
	{"codestral-latest", []string{}, []string{}},
	{"glm-5-2", []string{"none", "high"}, []string{"none", "high"}},
	{"labs-leanstral-1-5-1", []string{"none", "high"}, []string{"none", "high"}},
	{"ministral-14b-2512", []string{}, []string{}},
	{"ministral-3b-2512", []string{}, []string{}},
	{"ministral-3b-latest", []string{}, []string{}},
	{"ministral-8b-2512", []string{}, []string{}},
	{"mistral-code-fim-latest", []string{}, []string{}},
	{"mistral-code-latest", []string{}, []string{}},
	{"mistral-large-2512", []string{}, []string{}},
	{"mistral-large-4", []string{"low", "medium", "high"}, []string{"none", "high"}},
	{"mistral-large-4-0", []string{"low", "medium", "high"}, []string{"none", "high"}},
	{"mistral-medium", []string{"none", "high"}, []string{"none", "high"}},
	{"mistral-medium-2604", []string{"none", "high"}, []string{"none", "high"}},
	{"mistral-medium-3", []string{"none", "high"}, []string{"none", "high"}},
	{"mistral-medium-3-5", []string{"none", "high"}, []string{"none", "high"}},
	{"mistral-medium-3.5", []string{"none", "high"}, []string{"none", "high"}},
	{"mistral-small-2603", []string{"none", "high"}, []string{"none", "high"}},
	{"mistral-vibe-cli-fast", []string{"none", "high"}, []string{"none", "high"}},
	{"mistral-vibe-cli-latest", []string{"none", "high"}, []string{"none", "high"}},
	{"mistral-vibe-cli-with-tools", []string{"none", "high"}, []string{"none", "high"}},
	{"voxtral-small-2507", []string{}, []string{}},
	{"zai-glm-5", []string{"low", "high", "max"}, []string{}},
	{"zai-glm-5-3", []string{"low", "high", "max"}, []string{}},
	{"zai-glm-5-3-flash", []string{"low", "high", "max"}, []string{}},
	{"zai-glm-latest", []string{"low", "high", "max"}, []string{}},
}

var r112provportMistralUnlisted = []string{
	"mistral-large-4-1", "zai-glm-5-4", "magistral-medium-2509", "my-fine-tune", "constructor", "__proto__", "Mistral-Small-Latest",
	"mistral-small-latest ", "ministral-14b", "codestral-2509", "voxtral-small", "labs-leanstral-1-5-2",
}

var r112provportReasoningLevels = []types.ReasoningLevel{
	types.ReasoningNone, types.ReasoningMinimal, types.ReasoningLow, types.ReasoningMedium,
	types.ReasoningHigh, types.ReasoningXHigh, types.ReasoningMax,
}

// r112provportTSEffort is TS mapReasoningToProviderEffort plus the support
// check of the Mistral request path: the effort sent and the warnings.
func r112provportTSEffort(efforts []string, reasoning *types.ReasoningLevel, explicit string) (string, []types.Warning) {
	if len(efforts) == 0 {
		if reasoning != nil {
			return "", []types.Warning{{Type: "unsupported", Feature: "reasoning", Details: "This model does not support reasoning configuration."}}
		}
		return "", nil
	}
	if explicit != "" {
		return explicit, nil
	}
	if reasoning == nil {
		return "", nil
	}
	order := []string{"minimal", "low", "medium", "high", "xhigh", "max"}
	has := func(v string) bool {
		for _, e := range efforts {
			if e == v {
				return true
			}
		}
		return false
	}
	want := string(*reasoning)
	candidates := []string{want}
	idx := -1
	for i, v := range order {
		if v == want {
			idx = i
		}
	}
	start := idx
	if start < 0 {
		start = 0
	}
	for i := start - 1; i >= 0; i-- {
		candidates = append(candidates, order[i])
	}
	candidates = append(candidates, order[idx+1:]...)
	for _, c := range candidates {
		if has(c) {
			var warnings []types.Warning
			if c != want {
				warnings = append(warnings, types.Warning{Type: "compatibility", Feature: "reasoning",
					Details: fmt.Sprintf("reasoning \"%s\" is not directly supported by this model. mapped to effort \"%s\".", want, c)})
			}
			return c, warnings
		}
	}
	return "", []types.Warning{{Type: "unsupported", Feature: "reasoning", Details: fmt.Sprintf("reasoning \"%s\" is not supported by this model.", want)}}
}

func r112provportReasoningWarnings(ws []types.Warning) []types.Warning {
	var out []types.Warning
	for _, w := range ws {
		if w.Feature == "reasoning" {
			out = append(out, types.Warning{Type: w.Type, Feature: w.Feature, Details: w.Details})
		}
	}
	return out
}

func r112provportFind(v interface{}, key string) (interface{}, bool) {
	switch t := v.(type) {
	case map[string]interface{}:
		if x, ok := t[key]; ok {
			return x, true
		}
		for _, c := range t {
			if x, ok := r112provportFind(c, key); ok {
				return x, true
			}
		}
	case []interface{}:
		for _, c := range t {
			if x, ok := r112provportFind(c, key); ok {
				return x, true
			}
		}
	}
	return nil, false
}

// For every listed ID and unlisted ones, on both the Chat API and the
// Conversations API, every reasoning level (and none), with and without an
// explicit providerOptions.mistral.reasoningEffort: the effort sent and the
// reasoning warnings equal the TS result computed from the catalog row.
func TestR112provportMistralReasoningEffortPerModel(t *testing.T) {
	p := New(Config{APIKey: "k"})
	type row struct {
		id                 string
		chat, conversation []string
	}
	var all []row
	for _, r := range r112provportMistralRows {
		all = append(all, row{r.id, r.chat, r.conversation})
	}
	for _, id := range r112provportMistralUnlisted {
		all = append(all, row{id, []string{"none", "high"}, nil})
	}
	levels := []*types.ReasoningLevel{nil}
	for i := range r112provportReasoningLevels {
		levels = append(levels, &r112provportReasoningLevels[i])
	}
	for _, r := range all {
		for _, explicit := range []string{"", "low", "max", "none"} {
			for _, level := range levels {
				name := fmt.Sprintf("%s/explicit=%s/reasoning=%v", r.id, explicit, func() string {
					if level == nil {
						return "default"
					}
					return string(*level)
				}())
				t.Run(name, func(t *testing.T) {
					opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Reasoning: level}
					if explicit != "" {
						opts.ProviderOptions = map[string]interface{}{"mistral": map[string]interface{}{"reasoningEffort": explicit}}
					}
					// Chat API.
					wantEffort, wantWarnings := r112provportTSEffort(r.chat, level, explicit)
					chat := NewLanguageModel(p, r.id)
					body := chat.buildRequestBody(opts, false)
					if got, _ := body["reasoning_effort"].(string); got != wantEffort {
						t.Errorf("chat reasoning_effort = %q, want %q", got, wantEffort)
					}
					if got := r112provportReasoningWarnings(chat.checkReasoningWarnings(opts)); !reflect.DeepEqual(got, wantWarnings) {
						t.Errorf("chat warnings = %+v, want %+v", got, wantWarnings)
					}
					// Conversations API.
					wantEffort, wantWarnings = r112provportTSEffort(r.conversation, level, explicit)
					conv := NewConversationLanguageModel(p, r.id)
					cbody, cwarnings, err := conv.buildRequest(opts)
					if err != nil {
						t.Fatal(err)
					}
					got, _ := r112provportFind(cbody, "reasoning_effort")
					gotEffort, _ := got.(string)
					if gotEffort != wantEffort {
						t.Errorf("conversation reasoning_effort = %q, want %q", gotEffort, wantEffort)
					}
					if got := r112provportReasoningWarnings(cwarnings); !reflect.DeepEqual(got, wantWarnings) {
						t.Errorf("conversation warnings = %+v, want %+v", got, wantWarnings)
					}
				})
			}
		}
	}
}

// Transcription rows of the catalog (ten, four documented) plus the unlisted
// fallback: only voxtral-mini-2507 (unlisted), voxtral-mini-2602 and
// voxtral-mini-latest reject a pinned language together with
// timestampGranularities; every other ID accepts it.
func TestR112provportMistralTranscriptionLanguageWithTimestamps(t *testing.T) {
	cases := []struct {
		id                     string
		languageWithTimestamps bool
	}{
		{"voxtral-mini-transcribe-3-0", true}, {"voxtral-small-transcribe-3-0", true}, {"voxtral-mini-latest", false},
		{"voxtral-mini-2602", false}, {"voxtral-mini-transcribe-3", true}, {"voxtral-mini-transcribe-latest", true},
		{"voxtral-mini-transcribe-realtime-3", true}, {"voxtral-mini-transcribe-realtime-3-0", true},
		{"voxtral-small-transcribe-3", true}, {"voxtral-small-transcribe-latest", true},
		// unlisted
		{"voxtral-mini-2507", false}, {"voxtral-mini-2601", true}, {"my-transcriber", true}, {"constructor", true}, {"", true},
		{"Voxtral-Mini-Latest", true}, {"voxtral-mini-latest ", true},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			_, err := extractMistralTranscriptionOptions(tc.id, &provider.TranscriptionOptions{ProviderOptions: map[string]interface{}{
				"mistral": map[string]interface{}{"language": "en", "timestampGranularities": []interface{}{"word"}},
			}})
			if tc.languageWithTimestamps && err != nil {
				t.Errorf("rejected: %v", err)
			}
			if !tc.languageWithTimestamps && err == nil {
				t.Error("language with timestampGranularities accepted")
			}
			// Either option alone is accepted for every ID.
			for _, only := range []map[string]interface{}{{"language": "en"}, {"timestampGranularities": []interface{}{"word"}}} {
				if _, err := extractMistralTranscriptionOptions(tc.id, &provider.TranscriptionOptions{ProviderOptions: map[string]interface{}{"mistral": only}}); err != nil {
					t.Errorf("%v rejected: %v", only, err)
				}
			}
		})
	}
}

// The speech catalog rows (two documented, two known, others unlisted) are all
// the same in the request path: pcm / wav / mp3 / flac / opus, no
// instructions.
func TestR112provportMistralSpeechRequestIsModelIndependent(t *testing.T) {
	p := New(Config{APIKey: "k"})
	for _, id := range []string{"voxtral-mini-tts-3-0", "voxtral-mini-tts-2603", "voxtral-mini-tts-3", "voxtral-mini-tts-latest", "my-voice-model", "constructor"} {
		t.Run(id, func(t *testing.T) {
			m := NewSpeechModel(p, id)
			for _, format := range []string{"pcm", "wav", "mp3", "flac", "opus", "aac"} {
				body, warnings := m.buildRequestBody(&provider.SpeechGenerateOptions{Text: "hi", Voice: "v", OutputFormat: format, Instructions: "slow"})
				wantFormat := format
				var want []string
				if format == "aac" {
					wantFormat = "mp3"
					want = append(want, "outputFormat")
				}
				want = append(want, "instructions")
				var got []string
				for _, w := range warnings {
					got = append(got, w.Feature)
				}
				if body["response_format"] != wantFormat || !reflect.DeepEqual(got, want) {
					t.Errorf("%s: response_format %v warnings %v", format, body["response_format"], got)
				}
			}
		})
	}
}
