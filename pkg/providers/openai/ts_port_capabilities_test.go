package openai

import (
	"reflect"
	"testing"
)

// Ports of the it.each tables and capability objects of
// openai-language-model-capabilities.test.ts. Go idiom: the TS undefined
// supportedReasoningEfforts is a nil slice.

// tsportTSCapabilities is GetLanguageModelCapabilities limited to the nine
// fields of the TS capabilities object: the Go struct also carries
// SupportsPromptCacheRetention, SupportsChatTemperatureWithoutReasoning and
// ResponsesLogprobsRequireNonReasoning (Go-only fields the TS toEqual objects
// do not have), which are cleared before the whole-object comparison.
func tsportTSCapabilities(modelID string) LanguageModelCapabilities {
	c := GetLanguageModelCapabilities(modelID)
	c.SupportsPromptCacheRetention = false
	c.SupportsChatTemperatureWithoutReasoning = false
	c.ResponsesLogprobsRequireNonReasoning = false
	return c
}

func TestTSPortLanguageModelCapabilities(t *testing.T) {
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > isReasoningModel > %s reasoning model: %s
	t.Run("%s reasoning model: %s", func(t *testing.T) {
		for _, c := range []struct {
			modelID string
			want    bool
		}{
			{"gpt-4.1", false},
			{"gpt-4.1-2025-04-14", false},
			{"gpt-4.1-mini", false},
			{"gpt-4.1-mini-2025-04-14", false},
			{"gpt-4.1-nano", false},
			{"gpt-4.1-nano-2025-04-14", false},
			{"gpt-4o", false},
			{"gpt-4o-2024-05-13", false},
			{"gpt-4o-2024-08-06", false},
			{"gpt-4o-2024-11-20", false},
			{"gpt-4o-audio-preview", false},
			{"gpt-4o-audio-preview-2024-12-17", false},
			{"gpt-4o-search-preview", false},
			{"gpt-4o-search-preview-2025-03-11", false},
			{"gpt-4o-mini-search-preview", false},
			{"gpt-4o-mini-search-preview-2025-03-11", false},
			{"gpt-4o-mini", false},
			{"gpt-4o-mini-2024-07-18", false},
			{"gpt-3.5-turbo-0125", false},
			{"gpt-3.5-turbo", false},
			{"gpt-3.5-turbo-1106", false},
			{"gpt-5-chat-latest", false},
			{"gpt-5.99-chat-latest", true},
			{"o1", true},
			{"o1-2024-12-17", true},
			{"o3-mini", true},
			{"o3-mini-2025-01-31", true},
			{"o3", true},
			{"o3-2025-04-16", true},
			{"o4", true},
			{"o4-mini", true},
			{"o4-mini-2025-04-16", true},
			{"o99", true},
			{"o99-2099-01-01", true},
			{"gpt-5", true},
			{"gpt-5-2025-08-07", true},
			{"gpt-5-codex", true},
			{"gpt-5-mini", true},
			{"gpt-5-mini-2025-08-07", true},
			{"gpt-5-nano", true},
			{"gpt-5-nano-2025-08-07", true},
			{"gpt-5-pro", true},
			{"gpt-5-pro-2025-10-06", true},
			{"gpt-5.4-mini", true},
			{"gpt-5.4-mini-2026-03-17", true},
			{"gpt-5.4-nano", true},
			{"gpt-5.4-nano-2026-03-17", true},
			{"gpt-5.5", true},
			{"gpt-5.5-2026-04-23", true},
			{"gpt-5.6", true},
			{"gpt-5.6-luna", true},
			{"gpt-5.6-sol", true},
			{"gpt-5.6-terra", true},
			{"gpt-5.99", true},
			{"gpt-6-astra", true},
			{"gpt-99", true},
			{"gpt-99-mini", true},
			{"new-unknown-model", false},
			{"ft:gpt-4o-2024-08-06:org:custom:abc123", false},
			{"ft:gpt-99:org:custom:abc123", false},
			{"acme-gpt-99-proxy", false},
			{"custom-model", false},
		} {
			if got := GetLanguageModelCapabilities(c.modelID).IsReasoningModel; got != c.want {
				t.Errorf("%s: IsReasoningModel = %v, want %v", c.modelID, got, c.want)
			}
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > supportsNonReasoningParameters > %s supports non-reasoning parameters: %s
	t.Run("%s supports non-reasoning parameters: %s", func(t *testing.T) {
		for _, c := range []struct {
			modelID string
			want    bool
		}{
			{"gpt-5.1", true},
			{"gpt-5.1-codex-mini", true},
			{"gpt-5.1-codex", true},
			{"gpt-5.2", true},
			{"gpt-5.4", true},
			{"gpt-5.4-mini", true},
			{"gpt-5.4-nano", true},
			{"gpt-5.4-2026-03-05", true},
			{"gpt-5.4-mini-2026-03-17", true},
			{"gpt-5.4-nano-2026-03-17", true},
			{"gpt-5.5", true},
			{"gpt-5.5-2026-04-23", true},
			{"gpt-5.6", true},
			{"gpt-5.6-luna", true},
			{"gpt-5.6-sol", true},
			{"gpt-5.6-terra", true},
			{"gpt-6-sol", true},
			{"gpt-6-luna", true},
			{"gpt-6.1-terra", true},
			{"gpt-6-astra", false},
			{"gpt-6.1-sol", false},
			{"gpt-6.2-astra", false},
			{"gpt-6.2-sol", false},
			{"gpt-99", false},
			{"gpt-5.99", false},
			{"gpt-5.100", false},
			{"gpt-5", false},
			{"gpt-5.0", false},
			{"gpt-5-mini", false},
			{"gpt-5-nano", false},
			{"gpt-5-pro", false},
			{"gpt-5-chat-latest", false},
			{"gpt-5.1-chat-latest", false},
			{"gpt-5.2-chat-latest", false},
			{"gpt-5.3-chat-latest", false},
			{"gpt-5.2-pro", false},
			{"gpt-5.4-pro", false},
			{"ft:gpt-99:org:custom:abc123", false},
			{"acme-gpt-99-proxy", false},
		} {
			if got := GetLanguageModelCapabilities(c.modelID).SupportsNonReasoningParameters; got != c.want {
				t.Errorf("%s: SupportsNonReasoningParameters = %v, want %v", c.modelID, got, c.want)
			}
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > GPT-6 and later reasoning capabilities > %s supports async tool calling: %s
	t.Run("%s supports async tool calling: %s", func(t *testing.T) {
		for _, c := range []struct {
			modelID string
			want    bool
		}{
			{"gpt-5.6", false},
			{"gpt-6-astra", true},
			{"gpt-6.1", true},
			{"gpt-7", true},
			{"gpt-99", true},
			{"custom-model", false},
		} {
			if got := GetLanguageModelCapabilities(c.modelID).SupportsAsyncToolCalling; got != c.want {
				t.Errorf("%s: SupportsAsyncToolCalling = %v, want %v", c.modelID, got, c.want)
			}
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > GPT-6 and later reasoning capabilities > %s supports configuration updates: %s
	t.Run("%s supports configuration updates: %s", func(t *testing.T) {
		for _, c := range []struct {
			modelID string
			want    bool
		}{
			{"gpt-5.5", false},
			{"gpt-5.6", true},
			{"gpt-5.6-luna", true},
			{"gpt-5.6-sol", true},
			{"gpt-5.6-terra", true},
			{"gpt-6-astra", true},
			{"gpt-6.1", true},
			{"gpt-99", true},
		} {
			if got := GetLanguageModelCapabilities(c.modelID).SupportsConfigurationUpdate; got != c.want {
				t.Errorf("%s: SupportsConfigurationUpdate = %v, want %v", c.modelID, got, c.want)
			}
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > GPT-6 and later reasoning capabilities > %s supports the expected reasoning efforts
	t.Run("%s supports the expected reasoning efforts", func(t *testing.T) {
		for _, c := range []struct {
			modelID string
			want    []string
		}{
			{"gpt-6-astra", []string{"low", "medium", "high", "xhigh", "max"}},
			{"gpt-99", []string{"low", "medium", "high", "xhigh", "max"}},
		} {
			if got := GetLanguageModelCapabilities(c.modelID).SupportedReasoningEfforts; !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: SupportedReasoningEfforts = %#v, want %#v", c.modelID, got, c.want)
			}
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > GPT-5 reasoning efforts > %s supports the expected reasoning efforts
	t.Run("%s supports the expected reasoning efforts", func(t *testing.T) {
		for _, c := range []struct {
			modelID string
			want    []string
		}{
			{"gpt-5", []string{"minimal", "low", "medium", "high"}},
			{"gpt-5-nano-2025-08-07", []string{"minimal", "low", "medium", "high"}},
			{"gpt-5.1", []string{"none", "low", "medium", "high"}},
			{"gpt-5.2", []string{"none", "low", "medium", "high", "xhigh"}},
			{"gpt-5.4-mini", []string{"none", "low", "medium", "high", "xhigh"}},
			{"gpt-5.5", []string{"none", "low", "medium", "high", "xhigh"}},
			{"gpt-5.6", []string{"none", "low", "medium", "high", "xhigh", "max"}},
			{"gpt-5.6-luna", []string{"none", "low", "medium", "high", "xhigh", "max"}},
			{"gpt-5-pro", []string{"high"}},
			{"gpt-5-codex", []string{"low", "medium", "high"}},
			{"gpt-5.1-codex-max", []string{"none", "low", "medium", "high", "xhigh"}},
			{"gpt-5.2-pro", []string{"medium", "high", "xhigh"}},
			{"gpt-5.3-codex", []string{"none", "low", "medium", "high", "xhigh"}},
			{"gpt-5.2-chat-latest", []string{"medium"}},
			{"o3", []string{"low", "medium", "high"}},
			{"gpt-5-chat-latest", nil},
			{"gpt-4o", nil},
		} {
			if got := GetLanguageModelCapabilities(c.modelID).SupportedReasoningEfforts; !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: SupportedReasoningEfforts = %#v, want %#v", c.modelID, got, c.want)
			}
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > supportsFlexProcessing > %s supports flex processing: %s
	t.Run("%s supports flex processing: %s", func(t *testing.T) {
		for _, c := range []struct {
			modelID string
			want    bool
		}{
			{"o1", false},
			{"o3", true},
			{"o4", true},
			{"o99", true},
			{"gpt-4.1", false},
			{"gpt-5", true},
			{"gpt-5.99", true},
			{"gpt-6-astra", true},
			{"gpt-6.1-sol", true},
			{"gpt-6.2-astra", false},
			{"gpt-6.2-sol", false},
			{"gpt-99", true},
			{"gpt-99-chat-latest", false},
			{"ft:gpt-99:org:custom:abc123", false},
			{"acme-gpt-99-proxy", false},
		} {
			if got := GetLanguageModelCapabilities(c.modelID).SupportsFlexProcessing; got != c.want {
				t.Errorf("%s: SupportsFlexProcessing = %v, want %v", c.modelID, got, c.want)
			}
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > supportsPriorityProcessing > %s supports priority processing: %s
	t.Run("%s supports priority processing: %s", func(t *testing.T) {
		for _, c := range []struct {
			modelID string
			want    bool
		}{
			{"o1", false},
			{"o3", true},
			{"o4", true},
			{"o99", true},
			{"gpt-4.1", true},
			{"gpt-5", true},
			{"gpt-5-nano", true},
			{"gpt-5.4-nano", true},
			{"gpt-5.99", true},
			{"gpt-6-astra", true},
			{"gpt-99", true},
			{"gpt-99-nano", true},
			{"gpt-99-chat-latest", false},
			{"ft:gpt-99:org:custom:abc123", false},
			{"acme-gpt-99-proxy", false},
		} {
			if got := GetLanguageModelCapabilities(c.modelID).SupportsPriorityProcessing; got != c.want {
				t.Errorf("%s: SupportsPriorityProcessing = %v, want %v", c.modelID, got, c.want)
			}
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > GPT-6 and later reasoning capabilities > supports the documented GPT-6.1 Sol capabilities
	t.Run("supports the documented GPT-6.1 Sol capabilities", func(t *testing.T) {
		want := LanguageModelCapabilities{
			IsReasoningModel: true, SystemMessageMode: "developer",
			SupportsFlexProcessing: true, SupportsPriorityProcessing: true,
			SupportsConfigurationUpdate: true, SupportsAsyncToolCalling: true,
			SupportedReasoningEfforts:      []string{"low", "medium", "high", "xhigh", "max"},
			SupportsNonReasoningParameters: false, SupportsChatFunctionToolsWithReasoning: false,
		}
		if got := tsportTSCapabilities("gpt-6.1-sol"); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > GPT-6 and later reasoning capabilities > supports the documented %s capabilities
	t.Run("supports the documented %s capabilities", func(t *testing.T) {
		for _, modelID := range []string{"gpt-6.2-astra", "gpt-6.2-sol"} {
			want := LanguageModelCapabilities{
				IsReasoningModel: true, SystemMessageMode: "developer",
				SupportsFlexProcessing: false, SupportsPriorityProcessing: true,
				SupportsConfigurationUpdate: true, SupportsAsyncToolCalling: true,
				SupportedReasoningEfforts:      []string{"low", "medium", "high", "xhigh", "max"},
				SupportsNonReasoningParameters: false, SupportsChatFunctionToolsWithReasoning: false,
			}
			if got := tsportTSCapabilities(modelID); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: got %+v, want %+v", modelID, got, want)
			}
		}
	})
	// TS: packages/openai/src/openai-language-model-capabilities.test.ts :: getOpenAILanguageModelCapabilities > GPT-6 and later reasoning capabilities > supports the documented GPT-6.1 Terra capabilities
	t.Run("supports the documented GPT-6.1 Terra capabilities", func(t *testing.T) {
		want := LanguageModelCapabilities{
			IsReasoningModel: true, SystemMessageMode: "developer",
			SupportsFlexProcessing: true, SupportsPriorityProcessing: true,
			SupportsConfigurationUpdate: true, SupportsAsyncToolCalling: true,
			SupportedReasoningEfforts:      []string{"none", "low", "medium", "high", "xhigh", "max"},
			SupportsNonReasoningParameters: true, SupportsChatFunctionToolsWithReasoning: false,
		}
		if got := tsportTSCapabilities("gpt-6.1-terra"); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
}
