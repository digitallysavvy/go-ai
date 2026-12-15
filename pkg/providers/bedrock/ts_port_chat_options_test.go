package bedrock

import "testing"

// Ports of packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-options.test.ts.
// TS amazonBedrockLanguageModelChatOptions.safeParse(options).success is
// validateChatProviderOptions(providerOptions) == nil, with the options under
// the provider's namespace. The TS assertions on result.data (the parsed
// value) have no Go counterpart: Go validates the map and reads the fields
// later, so only the accept / reject decision is asserted.

func tsoptValidate(options map[string]interface{}) error {
	return validateChatProviderOptions(map[string]interface{}{"bedrock": options})
}

func TestTSPortChatOptions(t *testing.T) {
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-options.test.ts :: amazonBedrockLanguageModelChatOptions > structuredOutputMode > accepts %s
	t.Run("structuredOutputMode accepts", func(t *testing.T) {
		for _, v := range []string{"outputFormat", "jsonTool", "auto"} {
			if err := tsoptValidate(map[string]interface{}{"structuredOutputMode": v}); err != nil {
				t.Fatalf("%s: %v", v, err)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-options.test.ts :: amazonBedrockLanguageModelChatOptions > structuredOutputMode > rejects invalid values
	t.Run("structuredOutputMode rejects", func(t *testing.T) {
		if err := tsoptValidate(map[string]interface{}{"structuredOutputMode": "native"}); err == nil {
			t.Fatal("native accepted")
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-options.test.ts :: amazonBedrockLanguageModelChatOptions > serviceTier > accepts valid service tier values
	t.Run("serviceTier accepts", func(t *testing.T) {
		for _, v := range []string{"reserved", "priority", "default", "flex"} {
			if err := tsoptValidate(map[string]interface{}{"serviceTier": v}); err != nil {
				t.Fatalf("%s: %v", v, err)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-options.test.ts :: amazonBedrockLanguageModelChatOptions > serviceTier > rejects invalid service tier values
	t.Run("serviceTier rejects", func(t *testing.T) {
		for _, v := range []string{"on-demand", "auto", "standard", "", "PRIORITY"} {
			if err := tsoptValidate(map[string]interface{}{"serviceTier": v}); err == nil {
				t.Fatalf("%q accepted", v)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-options.test.ts :: amazonBedrockLanguageModelChatOptions > requestMetadata > accepts a Record<string, string>
	t.Run("requestMetadata accepts strings", func(t *testing.T) {
		if err := tsoptValidate(map[string]interface{}{"requestMetadata": map[string]interface{}{"team": "search", "environment": "prod"}}); err != nil {
			t.Fatal(err)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-options.test.ts :: amazonBedrockLanguageModelChatOptions > requestMetadata > rejects non-string values in the record
	t.Run("requestMetadata rejects non-strings", func(t *testing.T) {
		if err := tsoptValidate(map[string]interface{}{"requestMetadata": map[string]interface{}{"team": float64(42)}}); err == nil {
			t.Fatal("42 accepted")
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-options.test.ts :: amazonBedrockLanguageModelChatOptions > requestMetadata > is optional
	t.Run("requestMetadata optional", func(t *testing.T) {
		if err := tsoptValidate(map[string]interface{}{}); err != nil {
			t.Fatal(err)
		}
	})
}
