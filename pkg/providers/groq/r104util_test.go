package groq

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r104utilGroqOptions struct {
	ServiceTier       *string `json:"serviceTier"`
	ParallelToolCalls *bool   `json:"parallelToolCalls"`
	ReasoningFormat   *string `json:"reasoningFormat"`
	User              *string `json:"user"`
}

func r104utilBody(t *testing.T, po map[string]interface{}) (map[string]interface{}, []types.Warning) {
	t.Helper()
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}
	return NewLanguageModel(New(Config{APIKey: "k"}), "llama-3.3-70b-versatile").buildRequestBodyWithWarnings(opts, false)
}

// Groq reads providerOptions.groq with camelCase keys only (TS
// groqLanguageModelChatOptions, a z.object). Every option is read from the
// map form and from the typed form; the other namespaces and the snake_case /
// kebab-case spellings are not read.
func TestR104utilGroqChatReadsGroqNamespaceCamelCaseOnly(t *testing.T) {
	want := map[string]interface{}{"service_tier": "flex", "parallel_tool_calls": false, "reasoning_format": "hidden", "user": "u1"}
	check := func(name string, po map[string]interface{}, present bool) {
		t.Helper()
		body, warnings := r104utilBody(t, po)
		for k, v := range want {
			got, ok := body[k]
			if present && (!ok || got != v) {
				t.Errorf("%s: %s = %v (present %v), want %v", name, k, got, ok, v)
			}
			if !present && ok {
				t.Errorf("%s: %s = %v was read", name, k, got)
			}
		}
		if len(warnings) != 0 {
			t.Errorf("%s: warnings %+v", name, warnings)
		}
	}
	camel := map[string]interface{}{"serviceTier": "flex", "parallelToolCalls": false, "reasoningFormat": "hidden", "user": "u1"}
	check("map", map[string]interface{}{"groq": camel}, true)
	tier, par, format, user := "flex", false, "hidden", "u1"
	check("typed", map[string]interface{}{"groq": &r104utilGroqOptions{ServiceTier: &tier, ParallelToolCalls: &par, ReasoningFormat: &format, User: &user}}, true)
	for _, ns := range []string{"openai-compatible", "openaiCompatible"} {
		check(ns, map[string]interface{}{ns: camel}, false)
	}
	for _, spelling := range []map[string]interface{}{
		{"service_tier": "flex", "parallel_tool_calls": false, "reasoning_format": "hidden"},
		{"service-tier": "flex", "parallel-tool-calls": false, "reasoning-format": "hidden"},
	} {
		body, _ := r104utilBody(t, map[string]interface{}{"groq": spelling})
		for _, k := range []string{"service_tier", "parallel_tool_calls", "reasoning_format"} {
			if v, ok := body[k]; ok {
				t.Errorf("spelling %v: %s = %v was read", spelling, k, v)
			}
		}
	}
	// textVerbosity is not a Groq option (stripped by the z.object).
	body, _ := r104utilBody(t, map[string]interface{}{"groq": map[string]interface{}{"textVerbosity": "low"}})
	if v, ok := body["verbosity"]; ok {
		t.Errorf("textVerbosity sent as verbosity = %v", v)
	}
	// An explicit groq reasoningEffort still wins over the top-level reasoning.
	low := types.ReasoningLow
	body2, _ := NewLanguageModel(New(Config{APIKey: "k"}), "openai/gpt-oss-20b").buildRequestBodyWithWarnings(&provider.GenerateOptions{
		Prompt:          types.Prompt{Text: "hi"},
		Reasoning:       &low,
		ProviderOptions: map[string]interface{}{"groq": map[string]interface{}{"reasoningEffort": "high"}, "openai-compatible": map[string]interface{}{"reasoningEffort": "none"}},
	}, false)
	if body2["reasoning_effort"] != "high" {
		t.Errorf("reasoning_effort = %v", body2["reasoning_effort"])
	}
}

// The transcription model reads providerOptions.groq only as well.
func TestR104utilGroqTranscriptionReadsGroqNamespaceOnly(t *testing.T) {
	run := func(po map[string]interface{}) string {
		var body string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"x","x_groq":{"id":"r"}}`))
		}))
		defer server.Close()
		model := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: server.URL}), "whisper-large-v3-turbo")
		if _, err := model.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav", ProviderOptions: po}); err != nil {
			t.Fatal(err)
		}
		return body
	}
	if got := run(map[string]interface{}{"groq": map[string]interface{}{"language": "de"}}); !strings.Contains(got, `name="language"`) {
		t.Errorf("groq language not sent: %s", got)
	}
	for _, ns := range []string{"openai-compatible", "openaiCompatible"} {
		if got := run(map[string]interface{}{ns: map[string]interface{}{"language": "de"}}); strings.Contains(got, `name="language"`) {
			t.Errorf("%s language was read: %s", ns, got)
		}
	}
}
