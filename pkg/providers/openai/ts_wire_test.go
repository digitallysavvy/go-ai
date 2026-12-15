package openai

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TestTSWire replays the recorded TS openai tests (testdata/tswire/openai__*.jsonl.gz)
// through the Go OpenAI provider: requests are diffed against what the TS
// models sent, and what the models return (language results included) against
// the TS result.
//
// Each recording has its own tsfixture.RunWire call with the suite literal in
// the call, so that the replay table of pkg/internal/tsmap reads which cases
// this replay settles. The suite settings every call shares are the
// openaiWire* functions and the fields repeated in each literal.
func TestTSWire(t *testing.T) {
	files, _ := filepath.Glob("../testdata/tswire/openai__*.jsonl.gz")
	if len(files) == 0 {
		t.Skip("no recordings")
	}
	r85provbSkipIfStaleRecording(t, files, "should send language and vocabulary hints for gpt-transcribe")
	only := os.Getenv("TSWIRE_FILE")
	wantFile := func(name string) bool { return only == "" || strings.Contains(name, only) }
	replayed := 0
	t.Run("openai__convert-openai-chat-usage", func(t *testing.T) {
		if !wantFile("openai__convert-openai-chat-usage") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__convert-openai-chat-usage.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__convert-to-openai-chat-messages", func(t *testing.T) {
		if !wantFile("openai__convert-to-openai-chat-messages") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__convert-to-openai-chat-messages.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__convert-to-openai-responses-input", func(t *testing.T) {
		if !wantFile("openai__convert-to-openai-responses-input") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__convert-to-openai-responses-input.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__convert-to-openai-responses-input-tool-search", func(t *testing.T) {
		if !wantFile("openai__convert-to-openai-responses-input-tool-search") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__convert-to-openai-responses-input-tool-search.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__expand-parallel-tool-call", func(t *testing.T) {
		if !wantFile("openai__expand-parallel-tool-call") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__expand-parallel-tool-call.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__lazy-schemas", func(t *testing.T) {
		if !wantFile("openai__lazy-schemas") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__lazy-schemas.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__normalize-openai-json-schema", func(t *testing.T) {
		if !wantFile("openai__normalize-openai-json-schema") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__normalize-openai-json-schema.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-batch", func(t *testing.T) {
		if !wantFile("openai__openai-batch") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-batch.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", ExactError: map[string]bool{
			"OpenAI batch service > batch result lifecycle > rejects result retrieval while the batch is pending": true,
			"OpenAI batch service > batch result lifecycle > rejects a completed batch without output":            true,
		}, Provider: openaiWireProvider, Language: openaiWireLanguage, Skip: map[string]string{
			"OpenAI batch service > creates a Responses batch from prepared JSONL requests":         "provider headers are not captured in the batch recording config; JSONL line key order is semantically irrelevant (covered by batch unit tests)",
			"OpenAI batch service > warns when a provider tool can return unsupported batch output": "typed Go hosted tools are named by their id, so the warning feature text differs from the TS tool name; covered by TestBatchWarnsForUnsupportedHostedTool",
		}})
	})
	t.Run("openai__openai-chat-language-model", func(t *testing.T) {
		if !wantFile("openai__openai-chat-language-model") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-chat-language-model.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", ExactError: map[string]bool{
			"doGenerate > should reject a response without choices":                        true,
			"doStream > should throw an api error when the first stream chunk is an error": true,
			"doStream > should preserve numeric status codes from early stream errors":     true,
		}, Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-chat-prepare-tools", func(t *testing.T) {
		if !wantFile("openai__openai-chat-prepare-tools") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-chat-prepare-tools.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-completion-language-model", func(t *testing.T) {
		if !wantFile("openai__openai-completion-language-model") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-completion-language-model.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", ExactError: map[string]bool{
			"doStream > should throw an api error when the first stream chunk is an error": true,
		}, Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-decision", func(t *testing.T) {
		if !wantFile("openai__openai-decision") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-decision.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", ExactError: map[string]bool{
			"rejects missing, duplicate, and unexpected answer names":                true,
			"rejects duplicate distribution values before converting arrays to maps": true,
			"rejects malformed successful responses":                                 true,
			"uses the standard OpenAI API error handler":                             true,
			"fails the decision when an unnamed question is refused":                 true,
		}, Provider: openaiWireProvider, Language: openaiWireLanguage, Skip: map[string]string{
			"falls back to input_text beyond input_json limits: '32 container levels'": "the recorder truncates call arguments nested deeper than 14 levels, so the replayed value is not the TS one; covered by TestR85provbDecisionInputJSON",
			"falls back to input_text beyond input_json limits: '33 container levels'": "the recorder truncates call arguments nested deeper than 14 levels, so the replayed value is not the TS one; covered by TestR85provbDecisionInputJSON",
		}})
	})
	t.Run("openai__openai-embedding-model", func(t *testing.T) {
		if !wantFile("openai__openai-embedding-model") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-embedding-model.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-error", func(t *testing.T) {
		if !wantFile("openai__openai-error") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-error.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-extraction", func(t *testing.T) {
		if !wantFile("openai__openai-extraction") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-extraction.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-files", func(t *testing.T) {
		if !wantFile("openai__openai-files") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-files.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-forward-compatible-defaults", func(t *testing.T) {
		if !wantFile("openai__openai-forward-compatible-defaults") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-forward-compatible-defaults.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-image-model", func(t *testing.T) {
		if !wantFile("openai__openai-image-model") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-image-model.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-language-model-capabilities", func(t *testing.T) {
		if !wantFile("openai__openai-language-model-capabilities") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-language-model-capabilities.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-live-event-mapper", func(t *testing.T) {
		if !wantFile("openai__openai-live-event-mapper") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-live-event-mapper.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-live-session-config", func(t *testing.T) {
		if !wantFile("openai__openai-live-session-config") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-live-session-config.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-provider", func(t *testing.T) {
		if !wantFile("openai__openai-provider") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-provider.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", ExactError: map[string]bool{
			"createOpenAI > baseURL configuration > uses the Responses API for the default language model": true,
			"createOpenAI > baseURL configuration > uses the Chat Completions API for chat models":         true,
		}, Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-realtime-event-mapper", func(t *testing.T) {
		if !wantFile("openai__openai-realtime-event-mapper") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-realtime-event-mapper.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-realtime-factory", func(t *testing.T) {
		if !wantFile("openai__openai-realtime-factory") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-realtime-factory.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-realtime-model", func(t *testing.T) {
		if !wantFile("openai__openai-realtime-model") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-realtime-model.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-realtime-model-live", func(t *testing.T) {
		if !wantFile("openai__openai-realtime-model-live") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-realtime-model-live.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-api", func(t *testing.T) {
		if !wantFile("openai__openai-responses-api") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-api.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-computer", func(t *testing.T) {
		if !wantFile("openai__openai-responses-computer") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-computer.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-input-transformations", func(t *testing.T) {
		if !wantFile("openai__openai-responses-input-transformations") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-input-transformations.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-language-model", func(t *testing.T) {
		if !wantFile("openai__openai-responses-language-model") {
			return
		}
		prep := newOpenAIResponsesWirePrep(t)
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-language-model.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", ExactError: map[string]bool{
			"OpenAIResponsesLanguageModel > doGenerate > should throw a descriptive error when the response has no output": true,
			"OpenAIResponsesLanguageModel > doGenerate > errors > should throw an error":                                   true,
		}, Provider: openaiWireProvider, Language: prep.language(openaiWireLanguage), PrepareTest: prep.prepareTest, Skip: map[string]string{
			"OpenAIResponsesLanguageModel > doGenerate > basic text response > should replay a regular function named tool_search as a function call": "the TS tool-call input is an object whose key order Go maps cannot carry; Go sends the Input string it is given as is",
		}})
	})
	t.Run("openai__openai-responses-language-model-p2", func(t *testing.T) {
		if !wantFile("openai__openai-responses-language-model-p2") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-language-model-p2.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-language-model-p3", func(t *testing.T) {
		if !wantFile("openai__openai-responses-language-model-p3") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-language-model-p3.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", ExactError: map[string]bool{
			"OpenAIResponsesLanguageModel > doStream > errors > should throw an api error when the stream errors before output starts":                            true,
			"OpenAIResponsesLanguageModel > doStream > errors > should throw a retryable api error for nested error events with a null code before output starts": true,
			"OpenAIResponsesLanguageModel > doStream > errors > should throw an api error for documented top-level error events before output starts":             true,
			"OpenAIResponsesLanguageModel > doStream > errors > should throw an api error when response.failed arrives before output starts":                      true,
		}, Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-language-model-p4", func(t *testing.T) {
		if !wantFile("openai__openai-responses-language-model-p4") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-language-model-p4.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-prepare-tools", func(t *testing.T) {
		if !wantFile("openai__openai-responses-prepare-tools") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-prepare-tools.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-prompt-cache-diagnostics", func(t *testing.T) {
		if !wantFile("openai__openai-responses-prompt-cache-diagnostics") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-prompt-cache-diagnostics.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-reasoning-effort-update", func(t *testing.T) {
		if !wantFile("openai__openai-responses-reasoning-effort-update") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-reasoning-effort-update.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-responses-text-format-update", func(t *testing.T) {
		if !wantFile("openai__openai-responses-text-format-update") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-responses-text-format-update.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-skills", func(t *testing.T) {
		if !wantFile("openai__openai-skills") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-skills.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-speech-model", func(t *testing.T) {
		if !wantFile("openai__openai-speech-model") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-speech-model.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-speech-translation-model", func(t *testing.T) {
		if !wantFile("openai__openai-speech-translation-model") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-speech-translation-model.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-stream-error", func(t *testing.T) {
		if !wantFile("openai__openai-stream-error") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-stream-error.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	t.Run("openai__openai-transcription-model", func(t *testing.T) {
		if !wantFile("openai__openai-transcription-model") {
			return
		}
		replayed++
		tsfixture.RunWire(t, "../testdata/tswire/openai__openai-transcription-model.jsonl.gz", tsfixture.WireSuite{LanguageResults: true, ProviderTool: tsProviderTool, BatchPrefix: "/v1", Provider: openaiWireProvider, Language: openaiWireLanguage})
	})
	// A recording added without a call above would not be replayed.
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".jsonl.gz")
		if only == "" && !openaiWireRecordings[name] {
			t.Errorf("recording %s has no tsfixture.RunWire call in TestTSWire", name)
		}
	}
	if only == "" && replayed != len(openaiWireRecordings) {
		t.Errorf("replayed %d recordings, want %d", replayed, len(openaiWireRecordings))
	}
}

// openaiWireRecordings lists the recordings TestTSWire has a call for.
var openaiWireRecordings = map[string]bool{
	"openai__convert-openai-chat-usage":                     true,
	"openai__convert-to-openai-chat-messages":               true,
	"openai__convert-to-openai-responses-input":             true,
	"openai__convert-to-openai-responses-input-tool-search": true,
	"openai__expand-parallel-tool-call":                     true,
	"openai__lazy-schemas":                                  true,
	"openai__normalize-openai-json-schema":                  true,
	"openai__openai-batch":                                  true,
	"openai__openai-chat-language-model":                    true,
	"openai__openai-chat-prepare-tools":                     true,
	"openai__openai-completion-language-model":              true,
	"openai__openai-decision":                               true,
	"openai__openai-embedding-model":                        true,
	"openai__openai-error":                                  true,
	"openai__openai-extraction":                             true,
	"openai__openai-files":                                  true,
	"openai__openai-forward-compatible-defaults":            true,
	"openai__openai-image-model":                            true,
	"openai__openai-language-model-capabilities":            true,
	"openai__openai-live-event-mapper":                      true,
	"openai__openai-live-session-config":                    true,
	"openai__openai-provider":                               true,
	"openai__openai-realtime-event-mapper":                  true,
	"openai__openai-realtime-factory":                       true,
	"openai__openai-realtime-model":                         true,
	"openai__openai-realtime-model-live":                    true,
	"openai__openai-responses-api":                          true,
	"openai__openai-responses-computer":                     true,
	"openai__openai-responses-input-transformations":        true,
	"openai__openai-responses-language-model":               true,
	"openai__openai-responses-language-model-p2":            true,
	"openai__openai-responses-language-model-p3":            true,
	"openai__openai-responses-language-model-p4":            true,
	"openai__openai-responses-prepare-tools":                true,
	"openai__openai-responses-prompt-cache-diagnostics":     true,
	"openai__openai-responses-reasoning-effort-update":      true,
	"openai__openai-responses-text-format-update":           true,
	"openai__openai-skills":                                 true,
	"openai__openai-speech-model":                           true,
	"openai__openai-speech-translation-model":               true,
	"openai__openai-stream-error":                           true,
	"openai__openai-transcription-model":                    true,
}

// openaiWireProvider builds the Go provider for a recorded TS model config.
func openaiWireProvider(base string, m tsfixture.WireModel) (provider.Provider, error) {
	headers := map[string]string{}
	if h, ok := m.Config["headers"].(map[string]interface{}); ok {
		for k, v := range h {
			if s, ok := v.(string); ok && !strings.EqualFold(k, "user-agent") {
				headers[k] = s
			}
		}
	}
	cfg := Config{APIKey: "test-api-key", BaseURL: base, Headers: headers,
		HTTPClient: &http.Client{Transport: tsfixture.GuardTransport{Next: http.DefaultTransport}}}
	if v, ok := m.Config["supportsWebSearchSourcesInclude"].(bool); ok {
		cfg.SupportsWebSearchSourcesInclude = &v
	}
	// Tests that build a model under another provider name (for example
	// "azure.responses") select name-dependent behavior.
	switch {
	case strings.HasSuffix(m.Provider, ".responses"):
		cfg.ResponsesProviderName = m.Provider
	case strings.HasSuffix(m.Provider, ".chat"):
		cfg.ChatProviderName = m.Provider
	case strings.HasSuffix(m.Provider, ".completion"):
		cfg.CompletionProviderName = m.Provider
	case strings.HasSuffix(m.Provider, ".batch"):
		// "azure.batch": the provider name picks the batch options
		// namespace (TS parseBatchProviderOptions).
		cfg.Name = strings.TrimSuffix(m.Provider, ".batch")
	}
	return New(cfg), nil
}

// openaiWireLanguage builds the language model for a recorded TS class.
func openaiWireLanguage(p provider.Provider, cls, id string) (provider.LanguageModel, error) {
	op := p.(*Provider)
	switch {
	case strings.Contains(cls, "Chat"):
		return op.ChatModel(id)
	case strings.Contains(cls, "Completion"):
		return op.CompletionModel(id)
	default:
		return op.ResponsesModel(id)
	}
}

// r85provbSkipIfStaleRecording skips a replay of a recording made before TS
// 30548ee7f9: Go follows the TS e64ed82f27..30548ee7f9 changes (reasoning
// rounding, transcription defaults, web search status, Decisions input),
// which the older recording does not have. The 30548ee7f9 recording is in
// state/parity/oct_27_2026/reports/r85-provb-tswire/; once it replaces the
// committed one, marker is found and the replay runs.
func r85provbSkipIfStaleRecording(t *testing.T, paths []string, marker string) {
	t.Helper()
	// The openai recording is split per TS test file (openai__<file>*.jsonl.gz,
	// round 101): the marker must be in one of them.
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			t.Fatalf("open %s: %v", path, err)
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			_ = f.Close()
			t.Fatalf("gzip %s: %v", path, err)
		}
		data, err := io.ReadAll(zr)
		_ = f.Close()
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if bytes.Contains(data, []byte(marker)) {
			return
		}
	}
	t.Skipf("the openai recordings predate TS 30548ee7f9 (no %q); replace them with a current recording", marker)
}
