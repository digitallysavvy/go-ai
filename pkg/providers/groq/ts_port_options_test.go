package groq

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports of packages/groq/src/groq-chat-language-model-options.test.ts. The TS
// safeParse of groqLanguageModelChatOptions is providerutils.ParseProviderOptions
// with groqChatOptionsSchema (the schema validateChatProviderOptions uses): a
// nil error is success, the returned map is result.data.

func tsGroqParse(opts map[string]interface{}) (map[string]interface{}, error) {
	return providerutils.ParseProviderOptions("groq", map[string]interface{}{"groq": opts}, groqChatOptionsSchema)
}

// TS: packages/groq/src/groq-chat-language-model-options.test.ts :: groqLanguageModelChatOptions > reasoningEffort > accepts valid reasoningEffort values
func TestTSPortGroqOptionsAcceptsValidReasoningEffort(t *testing.T) {
	for _, v := range []string{"none", "default", "low", "medium", "high"} {
		data, err := tsGroqParse(map[string]interface{}{"reasoningEffort": v})
		if err != nil || data["reasoningEffort"] != v {
			t.Errorf("%s: data=%v err=%v", v, data, err)
		}
	}
}

// TS: packages/groq/src/groq-chat-language-model-options.test.ts :: groqLanguageModelChatOptions > reasoningEffort > rejects invalid reasoningEffort values
func TestTSPortGroqOptionsRejectsInvalidReasoningEffort(t *testing.T) {
	for _, v := range []string{"invalid", "high-effort", "minimal", "maximum", ""} {
		if _, err := tsGroqParse(map[string]interface{}{"reasoningEffort": v}); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
}

// TS: packages/groq/src/groq-chat-language-model-options.test.ts :: groqLanguageModelChatOptions > reasoningEffort > allows reasoningEffort to be undefined
func TestTSPortGroqOptionsAllowsReasoningEffortUndefined(t *testing.T) {
	data, err := tsGroqParse(map[string]interface{}{})
	if err != nil || data["reasoningEffort"] != nil {
		t.Errorf("data=%v err=%v", data, err)
	}
}

// TS: packages/groq/src/groq-chat-language-model-options.test.ts :: groqLanguageModelChatOptions > reasoningEffort > allows reasoningEffort to be omitted explicitly
func TestTSPortGroqOptionsAllowsReasoningEffortOmittedExplicitly(t *testing.T) {
	// TS { reasoningEffort: undefined } cannot be expressed: a Go map value
	// of nil is JSON null, which the schema rejects exactly as TS rejects
	// null for an optional enum. The nearest input is the key left out, so
	// this case runs the same input as the empty-options case; it also
	// asserts that nil is not taken as undefined.
	data, err := tsGroqParse(map[string]interface{}{})
	if err != nil || data["reasoningEffort"] != nil {
		t.Errorf("absent key: data=%v err=%v", data, err)
	}
	if _, err := tsGroqParse(map[string]interface{}{"reasoningEffort": nil}); err == nil {
		t.Error("nil (JSON null) accepted for reasoningEffort")
	}
}

// TS: packages/groq/src/groq-chat-language-model-options.test.ts :: groqLanguageModelChatOptions > combined options with reasoningEffort > accepts reasoningEffort with other valid options
func TestTSPortGroqOptionsAcceptsReasoningEffortWithOtherOptions(t *testing.T) {
	data, err := tsGroqParse(map[string]interface{}{
		"reasoningEffort": "high", "parallelToolCalls": true, "user": "test-user", "structuredOutputs": false, "serviceTier": "flex",
	})
	if err != nil {
		t.Fatal(err)
	}
	if data["reasoningEffort"] != "high" || data["parallelToolCalls"] != true || data["user"] != "test-user" {
		t.Errorf("data = %v", data)
	}
}

// TS: packages/groq/src/groq-chat-language-model-options.test.ts :: groqLanguageModelChatOptions > combined options with reasoningEffort > rejects when reasoningEffort is invalid among valid options
func TestTSPortGroqOptionsRejectsInvalidReasoningEffortAmongValidOptions(t *testing.T) {
	if _, err := tsGroqParse(map[string]interface{}{"reasoningEffort": "ultra-high", "parallelToolCalls": true, "user": "test-user"}); err == nil {
		t.Error("ultra-high accepted")
	}
}

// TS: packages/groq/src/groq-chat-language-model-options.test.ts :: groqLanguageModelChatOptions > serviceTier > accepts valid serviceTier values
func TestTSPortGroqOptionsAcceptsValidServiceTier(t *testing.T) {
	for _, v := range []string{"on_demand", "performance", "flex", "auto"} {
		data, err := tsGroqParse(map[string]interface{}{"serviceTier": v})
		if err != nil || data["serviceTier"] != v {
			t.Errorf("%s: data=%v err=%v", v, data, err)
		}
	}
}

// TS: packages/groq/src/groq-chat-language-model-options.test.ts :: groqLanguageModelChatOptions > serviceTier > rejects invalid serviceTier values
func TestTSPortGroqOptionsRejectsInvalidServiceTier(t *testing.T) {
	for _, v := range []string{"priority", "default", "turbo", ""} {
		if _, err := tsGroqParse(map[string]interface{}{"serviceTier": v}); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
}

// TS: packages/groq/src/groq-chat-language-model-options.test.ts :: groqLanguageModelChatOptions > all reasoningEffort enum variants > validates all reasoningEffort variants individually
func TestTSPortGroqOptionsValidatesAllReasoningEffortVariants(t *testing.T) {
	for _, v := range []string{"none", "default", "low", "medium", "high"} {
		t.Run(v, func(t *testing.T) {
			data, err := tsGroqParse(map[string]interface{}{"reasoningEffort": v})
			if err != nil || !reflect.DeepEqual(data["reasoningEffort"], v) {
				t.Errorf("data=%v err=%v", data, err)
			}
		})
	}
}
