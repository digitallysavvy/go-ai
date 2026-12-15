package mistral

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the small mistral TS test files (usage, prepare-tools, embedding
// options, speech and transcription model accessors and validation).

type tsRoundTripFunc func(*http.Request) (*http.Response, error)

func (f tsRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// tsMistralServe returns a provider whose transport answers every request
// with status 200 and body, recording how many requests were made.
func tsMistralServe(body string, sent *int) *Provider {
	return New(Config{APIKey: "test-api-key", HTTPClient: &http.Client{Transport: tsRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		*sent++
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}})
}

var tsMistralBasicUsage = map[string]interface{}{"prompt_tokens": 100, "completion_tokens": 50, "total_tokens": 150}

func tsMistralChatBody(usage interface{}) string {
	b, _ := json.Marshal(map[string]interface{}{
		"id": "chat-1", "object": "chat.completion", "model": "mistral-small-latest", "created": 1,
		"choices": []interface{}{map[string]interface{}{"index": 0, "finish_reason": "stop", "message": map[string]interface{}{"role": "assistant", "content": "hi"}}},
		"usage":   usage,
	})
	return string(b)
}

// TS: packages/mistral/src/convert-mistral-usage.test.ts :: mistralUsageSchema > should preserve additional usage and token detail fields
func TestTSPortMistralUsagePreservesAdditionalFields(t *testing.T) {
	usage := map[string]interface{}{
		"prompt_tokens": 100.0, "completion_tokens": 50.0, "total_tokens": 150.0,
		"additional_usage_field":    map[string]interface{}{"value": true},
		"prompt_tokens_details":     map[string]interface{}{"cached_tokens": 20.0, "additional_prompt_field": []interface{}{"value"}},
		"prompt_token_details":      map[string]interface{}{"audio_tokens": 5.0, "additional_prompt_token_field": 1.0},
		"completion_tokens_details": map[string]interface{}{"reasoning_tokens": 10.0, "additional_completion_field": nil},
	}
	raw, _ := json.Marshal(usage)
	// TS asserts the schema parse is strictly equal to the input; the Go
	// counterpart is the usage the chat model reports (Usage.Raw is the whole
	// decoded object).
	sent := 0
	m := NewLanguageModel(tsMistralServe(tsMistralChatBody(json.RawMessage(raw)), &sent), "mistral-small-latest")
	res, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Usage.Raw, usage) {
		t.Fatalf("Usage.Raw = %#v, want %#v", res.Usage.Raw, usage)
	}
}

// TS: packages/mistral/src/convert-mistral-usage.test.ts :: mistralUsageSchema > should reject an invalid %s value
func TestTSPortMistralUsageRejectsInvalidValues(t *testing.T) {
	with := func(k string, v interface{}) map[string]interface{} {
		m := map[string]interface{}{}
		for kk, vv := range tsMistralBasicUsage {
			m[kk] = vv
		}
		m[k] = v
		return m
	}
	for _, c := range []struct {
		field string
		usage map[string]interface{}
	}{
		{"prompt_tokens", with("prompt_tokens", "100")},
		{"completion_tokens", with("completion_tokens", "50")},
		{"total_tokens", with("total_tokens", "150")},
		{"prompt_audio_seconds", with("prompt_audio_seconds", "10")},
		{"request_count", with("request_count", "1")},
		{"service_tier", with("service_tier", 1)},
		{"num_cached_tokens", with("num_cached_tokens", "20")},
		{"prompt_tokens_details.cached_tokens", with("prompt_tokens_details", map[string]interface{}{"cached_tokens": "20"})},
		{"prompt_tokens_details.audio_tokens", with("prompt_tokens_details", map[string]interface{}{"audio_tokens": "5"})},
		{"prompt_tokens_details.messages", with("prompt_tokens_details", map[string]interface{}{"messages": map[string]interface{}{}})},
		{"prompt_token_details.cached_tokens", with("prompt_token_details", map[string]interface{}{"cached_tokens": "20"})},
		{"prompt_token_details.audio_tokens", with("prompt_token_details", map[string]interface{}{"audio_tokens": "5"})},
		{"prompt_token_details.messages", with("prompt_token_details", map[string]interface{}{"messages": map[string]interface{}{}})},
		{"completion_tokens_details.reasoning_tokens", with("completion_tokens_details", map[string]interface{}{"reasoning_tokens": "10"})},
	} {
		t.Run(c.field, func(t *testing.T) {
			// The usage schema is part of the response schema in Go: an
			// invalid usage makes the response fail validation.
			sent := 0
			m := NewLanguageModel(tsMistralServe(tsMistralChatBody(c.usage), &sent), "mistral-small-latest")
			_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
			if err == nil {
				t.Fatalf("response with invalid %s was accepted", c.field)
			}
		})
	}
}

// TS: packages/mistral/src/mistral-prepare-tools.test.ts :: prepareTools > maps %s tool choice to %s
func TestTSPortMistralPrepareToolsMapsToolChoice(t *testing.T) {
	tools := []types.Tool{
		{Name: "weather", Description: "weather", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}},
		{Name: "attractions", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}},
	}
	for _, c := range []struct {
		in   types.ToolChoiceType
		want string
	}{{types.ToolChoiceAuto, "auto"}, {types.ToolChoiceNone, "none"}, {types.ToolChoiceRequired, "any"}} {
		t.Run(string(c.in)+" to "+c.want, func(t *testing.T) {
			m := NewLanguageModel(New(Config{APIKey: "k"}), "mistral-small-latest")
			body := m.buildRequestBody(&provider.GenerateOptions{Tools: tools, ToolChoice: types.ToolChoice{Type: c.in}}, false)
			if body["tool_choice"] != c.want {
				t.Errorf("tool_choice = %v, want %q", body["tool_choice"], c.want)
			}
			raw, _ := json.Marshal(body["tools"])
			var got []struct {
				Function struct{ Name string } `json:"function"`
			}
			_ = json.Unmarshal(raw, &got)
			if len(got) != 2 || got[0].Function.Name != "weather" || got[1].Function.Name != "attractions" {
				t.Errorf("tools = %s, want weather then attractions", raw)
			}
		})
	}
}

// TS: packages/mistral/src/mistral-embedding-model-options.test.ts :: mistralEmbeddingModelOptions > accepts supported embedding provider options
func TestTSPortMistralEmbeddingOptionsAcceptSupported(t *testing.T) {
	err := validateEmbeddingProviderOptions(map[string]interface{}{"mistral": map[string]interface{}{
		"metadata": map[string]interface{}{"source": "test"}, "outputDimension": 1024, "outputDtype": "float",
	}})
	if err != nil {
		t.Fatal(err)
	}
}

// TS: packages/mistral/src/mistral-embedding-model-options.test.ts :: mistralEmbeddingModelOptions > accepts all supported output dtypes
func TestTSPortMistralEmbeddingOptionsAcceptAllDtypes(t *testing.T) {
	for _, d := range []string{"float", "int8", "uint8", "binary", "ubinary"} {
		if err := validateEmbeddingProviderOptions(map[string]interface{}{"mistral": map[string]interface{}{"outputDtype": d}}); err != nil {
			t.Errorf("outputDtype %q rejected: %v", d, err)
		}
	}
}

// TS: packages/mistral/src/mistral-embedding-model-options.test.ts :: mistralEmbeddingModelOptions > rejects invalid output dtype values
func TestTSPortMistralEmbeddingOptionsRejectInvalidDtype(t *testing.T) {
	if err := validateEmbeddingProviderOptions(map[string]interface{}{"mistral": map[string]interface{}{"outputDtype": "base64"}}); err == nil {
		t.Fatal("outputDtype base64 accepted")
	}
}

// TS: packages/mistral/src/mistral-speech-model.test.ts :: MistralSpeechModel > should expose correct provider and model information
func TestTSPortMistralSpeechExposesProviderAndModel(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).SpeechModel("voxtral-mini-tts-2603")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "mistral.speech" || m.ModelID() != "voxtral-mini-tts-2603" || m.SpecificationVersion() != "v4" {
		t.Fatalf("provider=%q modelId=%q spec=%q", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
}

// TS: packages/mistral/src/mistral-speech-model.test.ts :: MistralSpeechModel > should create speech models through both provider factories
func TestTSPortMistralSpeechFactoryCreatesSpeechModel(t *testing.T) {
	// TS has two factories (speech, speechModel); Go has the one
	// SpeechModel accessor, so only it is asserted.
	m, err := New(Config{APIKey: "k"}).SpeechModel("voxtral-mini-tts-2603")
	if _, ok := m.(*SpeechModel); err != nil || !ok {
		t.Fatalf("model = %T, err = %v, want *SpeechModel", m, err)
	}
}

// TS: packages/mistral/src/mistral-speech-model.test.ts :: doGenerate > should reject invalid delivery controls: %j
func TestTSPortMistralSpeechRejectsInvalidDeliveryControls(t *testing.T) {
	for name, options := range map[string]map[string]interface{}{
		`{"expressiveness":0.9}`:           {"expressiveness": 0.9},
		`{"expressiveness":5.1}`:           {"expressiveness": 5.1},
		`{"phonemeHints":{"tomato":[]}}`:   {"phonemeHints": map[string]interface{}{"tomato": []interface{}{}}},
		`{"phonemeHints":{"tomato":[""]}}`: {"phonemeHints": map[string]interface{}{"tomato": []interface{}{""}}},
	} {
		t.Run(name, func(t *testing.T) {
			sent := 0
			m, _ := tsMistralServe(`{"audio_data":"SUQzBAAAAAAA"}`, &sent).SpeechModel("voxtral-mini-tts-3-0")
			_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{
				Text: "I like tomato soup.", ProviderOptions: map[string]interface{}{"mistral": options},
			})
			if err == nil || !strings.Contains(err.Error(), "invalid mistral provider options") {
				t.Fatalf("err = %v, want it to contain 'invalid mistral provider options'", err)
			}
			if sent != 0 {
				t.Errorf("requests = %d, want 0", sent)
			}
		})
	}
}

// TS: packages/mistral/src/mistral-transcription-model.test.ts :: MistralTranscriptionModel > should expose correct provider and model information
func TestTSPortMistralTranscriptionExposesProviderAndModel(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).TranscriptionModel("voxtral-mini-latest")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "mistral.transcription" || m.ModelID() != "voxtral-mini-latest" || m.SpecificationVersion() != "v4" {
		t.Fatalf("provider=%q modelId=%q spec=%q", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
}

// TS: packages/mistral/src/mistral-transcription-model.test.ts :: MistralTranscriptionModel > should create transcription models through both provider factories
func TestTSPortMistralTranscriptionFactoryCreatesTranscriptionModel(t *testing.T) {
	// TS has two factories (transcription, transcriptionModel); Go has the
	// one TranscriptionModel accessor, so only it is asserted.
	m, err := New(Config{APIKey: "k"}).TranscriptionModel("voxtral-mini-latest")
	if _, ok := m.(*TranscriptionModel); err != nil || !ok {
		t.Fatalf("model = %T, err = %v, want *TranscriptionModel", m, err)
	}
}

// TS: packages/mistral/src/mistral-transcription-model.test.ts :: doGenerate > should reject empty context bias entries
func TestTSPortMistralTranscriptionRejectsEmptyContextBias(t *testing.T) {
	sent := 0
	m, _ := tsMistralServe(`{}`, &sent).TranscriptionModel("voxtral-mini-latest")
	_, err := m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{
		Audio: []byte{0, 1, 2, 3, 4}, MimeType: "audio/wav",
		ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"contextBias": []interface{}{""}}},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid mistral provider options") {
		t.Fatalf("err = %v, want it to contain 'invalid mistral provider options'", err)
	}
	if sent != 0 {
		t.Errorf("requests = %d, want 0", sent)
	}
}

// TS: packages/mistral/src/mistral-transcription-model.test.ts :: doGenerate > should reject language combined with timestamps for %s
func TestTSPortMistralTranscriptionRejectsLanguageWithTimestamps(t *testing.T) {
	for _, id := range []string{"voxtral-mini-2507", "voxtral-mini-2602", "voxtral-mini-latest"} {
		t.Run(id, func(t *testing.T) {
			sent := 0
			m, _ := tsMistralServe(`{}`, &sent).TranscriptionModel(id)
			_, err := m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{
				Audio: []byte{0, 1, 2, 3, 4}, MimeType: "audio/wav",
				ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"language": "en", "timestampGranularities": []interface{}{"segment"}}},
			})
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) {
				t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
			}
		})
	}
}
