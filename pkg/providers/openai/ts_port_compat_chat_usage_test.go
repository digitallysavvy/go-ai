package openai

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of openai-compatible chat/convert-openai-compatible-chat-usage.test.ts
// against convertCompatUsage (the openai-compatible usage path). TS
// undefined is a nil pointer; createNullLanguageModelUsage is the zero
// types.Usage (every count unknown).

func tsPortCompatUsage(t *testing.T, raw string) types.Usage {
	t.Helper()
	var u openAIUsage
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatal(err)
	}
	return convertCompatUsage(u)
}

func tsPortI64(t *testing.T, name string, got *int64, want int64) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s = %v, want %d", name, got, want)
	}
}

func tsPortWantCompatUsage(t *testing.T, raw string, input, noCache, cacheRead, output, text, reasoning int64) {
	t.Helper()
	got := tsPortCompatUsage(t, raw)
	tsPortI64(t, "inputTokens.total", got.InputTokens, input)
	tsPortI64(t, "inputTokens.noCache", got.InputDetails.NoCacheTokens, noCache)
	tsPortI64(t, "inputTokens.cacheRead", got.InputDetails.CacheReadTokens, cacheRead)
	if got.InputDetails.CacheWriteTokens != nil {
		t.Fatalf("inputTokens.cacheWrite = %d, want undefined", *got.InputDetails.CacheWriteTokens)
	}
	tsPortI64(t, "outputTokens.total", got.OutputTokens, output)
	tsPortI64(t, "outputTokens.text", got.OutputDetails.TextTokens, text)
	tsPortI64(t, "outputTokens.reasoning", got.OutputDetails.ReasoningTokens, reasoning)
	var want map[string]interface{}
	_ = json.Unmarshal([]byte(raw), &want)
	gotRaw, _ := json.Marshal(got.Raw)
	var gotMap map[string]interface{}
	_ = json.Unmarshal(gotRaw, &gotMap)
	if !reflect.DeepEqual(gotMap, want) {
		t.Fatalf("raw = %s, want %s", gotRaw, raw)
	}
}

// TS: packages/openai-compatible/src/chat/convert-openai-compatible-chat-usage.test.ts :: convertOpenAICompatibleChatUsage > returns null usage when usage is missing
func TestTSPortCompatChatUsageMissing(t *testing.T) {
	if got := convertCompatUsage(openAIUsage{}); !reflect.DeepEqual(got, types.Usage{}) {
		t.Fatalf("usage = %+v, want the null usage", got)
	}
}

// TS: packages/openai-compatible/src/chat/convert-openai-compatible-chat-usage.test.ts :: convertOpenAICompatibleChatUsage > splits completion tokens into text and reasoning
func TestTSPortCompatChatUsageSplitsReasoning(t *testing.T) {
	tsPortWantCompatUsage(t, `{"prompt_tokens":10,"completion_tokens":20,"completion_tokens_details":{"reasoning_tokens":5}}`, 10, 10, 0, 20, 15, 5)
}

// TS: packages/openai-compatible/src/chat/convert-openai-compatible-chat-usage.test.ts :: convertOpenAICompatibleChatUsage > clamps text tokens at 0 when reasoning exceeds completion
func TestTSPortCompatChatUsageClampsText(t *testing.T) {
	tsPortWantCompatUsage(t, `{"prompt_tokens":951,"completion_tokens":6000,"total_tokens":6952,"prompt_tokens_details":{"cached_tokens":60},"completion_tokens_details":{"reasoning_tokens":6001}}`, 951, 891, 60, 6000, 0, 6001)
}

// Ports of the "config" cases of the openai-compatible chat and completion
// model tests: TS providerOptionsName is provider.split('.')[0].trim(); Go
// reads it from the provider name (compatName for chat,
// completionProviderOptionsName for completion on an OpenAICompatible
// wrapper).

func tsPortCompatProvider(name string) *Provider {
	return New(Config{Name: name, OpenAICompatible: true, BaseURL: "https://my.api.com/v1", APIKey: "k"})
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: config > should extract base name from provider string
func TestTSPortCompatChatConfigBaseName(t *testing.T) {
	if got := NewLanguageModel(tsPortCompatProvider("anthropic.beta"), "gpt-5").compatName(); got != "anthropic" {
		t.Fatalf("providerOptionsName = %q, want anthropic", got)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: config > should handle provider without dot notation
func TestTSPortCompatChatConfigNoDot(t *testing.T) {
	if got := NewLanguageModel(tsPortCompatProvider("openai"), "gpt-5").compatName(); got != "openai" {
		t.Fatalf("providerOptionsName = %q, want openai", got)
	}
}

// TS: packages/openai-compatible/src/completion/openai-compatible-completion-language-model.test.ts :: config > should extract base name from provider string
func TestTSPortCompatCompletionConfigBaseName(t *testing.T) {
	if got := tsPortCompatProvider("anthropic.beta").completionProviderOptionsName(); got != "anthropic" {
		t.Fatalf("providerOptionsName = %q, want anthropic", got)
	}
}

// TS: packages/openai-compatible/src/completion/openai-compatible-completion-language-model.test.ts :: config > should handle provider without dot notation
func TestTSPortCompatCompletionConfigNoDot(t *testing.T) {
	if got := tsPortCompatProvider("openai").completionProviderOptionsName(); got != "openai" {
		t.Fatalf("providerOptionsName = %q, want openai", got)
	}
}
