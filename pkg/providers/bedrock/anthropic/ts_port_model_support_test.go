package anthropic

import (
	"strings"
	"testing"
)

// Ports of the model-support cases of
// packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts.
//
// TS asserts the config passed to the (mocked) AnthropicLanguageModel constructor:
// supportsNativeStructuredOutput and supportsStrictTools. In Go the provider decides
// both through supportsNativeStructuredOutput(modelID) and supportsStrictTools(modelID)
// (model_support.go, read from the model catalog), so each model id of the TS table is
// checked against those two functions.

func tsmsRun(t *testing.T, ids []string, check func(id string) bool, want bool, what string) {
	t.Helper()
	for _, id := range ids {
		if got := check(id); got != want {
			t.Errorf("%s(%q) = %v, want %v", what, id, got, want)
		}
	}
}

func TestTSPortAnthropicProviderModelSupport(t *testing.T) {
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should disable native structured output for %s
	t.Run("disable native structured output", func(t *testing.T) {
		tsmsRun(t, []string{
			"anthropic.claude-haiku-4-5-20251001-v1:0", "us.anthropic.claude-haiku-4-5-20251001-v1:0",
			"eu.anthropic.claude-haiku-4-5-20251001-v1:0", "global.anthropic.claude-haiku-4-5-20251001-v1:0",
			"anthropic.claude-sonnet-4-6-v1", "us.anthropic.claude-sonnet-4-6-v1", "eu.anthropic.claude-sonnet-4-6-v1", "global.anthropic.claude-sonnet-4-6-v1",
			"us.anthropic.claude-opus-6-v1:0", "global.anthropic.claude-future-v1:0",
			"anthropic.claude-opus-4-7", "us.anthropic.claude-opus-4-7", "eu.anthropic.claude-opus-4-7",
			"anthropic.claude-opus-4-8", "us.anthropic.claude-opus-4-8", "eu.anthropic.claude-opus-4-8",
			"anthropic.claude-fable-5", "us.anthropic.claude-fable-5", "eu.anthropic.claude-fable-5",
			"anthropic.claude-fable-5-1", "anthropic.claude-fable-5-2", "us.anthropic.claude-fable-5-1", "us.anthropic.claude-fable-5-2",
			"global.anthropic.claude-fable-5-1", "global.anthropic.claude-fable-5-2",
		}, supportsNativeStructuredOutput, false, "supportsNativeStructuredOutput")
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should disable strict tools for %s (Bedrock rejects tools[].strict)
	t.Run("disable strict tools", func(t *testing.T) {
		tsmsRun(t, []string{
			"us.anthropic.claude-opus-6-v1:0", "global.anthropic.claude-future-v1:0",
			"anthropic.claude-opus-4-7", "us.anthropic.claude-opus-4-7", "eu.anthropic.claude-opus-4-7",
			"anthropic.claude-opus-4-8", "us.anthropic.claude-opus-4-8", "eu.anthropic.claude-opus-4-8",
			"anthropic.claude-fable-5", "us.anthropic.claude-fable-5", "eu.anthropic.claude-fable-5",
			"anthropic.claude-fable-5-1", "anthropic.claude-fable-5-2", "us.anthropic.claude-fable-5-1", "us.anthropic.claude-fable-5-2",
			"global.anthropic.claude-fable-5-1", "global.anthropic.claude-fable-5-2",
		}, supportsStrictTools, false, "supportsStrictTools")
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should enable native structured output and strict tools for %s
	t.Run("enable native structured output and strict tools", func(t *testing.T) {
		ids := []string{
			"anthropic.claude-opus-5", "us.anthropic.claude-opus-5", "eu.anthropic.claude-opus-5",
			"anthropic.claude-sonnet-5", "us.anthropic.claude-sonnet-5", "eu.anthropic.claude-sonnet-5",
			"global.anthropic.claude-sonnet-5-5", "global.anthropic.claude-haiku-5-5",
		}
		tsmsRun(t, ids, supportsNativeStructuredOutput, true, "supportsNativeStructuredOutput")
		tsmsRun(t, ids, supportsStrictTools, true, "supportsStrictTools")
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should keep strict tools enabled for %s
	t.Run("keep strict tools enabled", func(t *testing.T) {
		tsmsRun(t, []string{"anthropic.claude-sonnet-4-6-v1", "us.anthropic.claude-haiku-4-5-20251001-v1:0"}, supportsStrictTools, true, "supportsStrictTools")
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should create a language model with default settings
	t.Run("default settings", func(t *testing.T) {
		// TS asserts the constructor config of 'anthropic.claude-3-5-sonnet-20241022-v2:0':
		// provider 'bedrock.anthropic.messages', a bedrock-runtime baseURL, supportsNativeStructuredOutput
		// true and supportsStrictTools true (headers, buildRequestUrl, transformRequestBody and
		// supportedUrls are function-valued config fields: their effect is asserted by the request
		// tests of this package, not by this row).
		const id = "anthropic.claude-3-5-sonnet-20241022-v2:0"
		c := tspaRequest(t, Config{Region: "us-east-1", Credentials: &AWSCredentials{AccessKeyID: "test-key", SecretAccessKey: "test-secret"}}, id, false)
		if c.url == "" || !containsAll(c.url, "bedrock-runtime") {
			t.Fatalf("request url = %q", c.url)
		}
		m, err := New(Config{Region: "us-east-1", Credentials: &AWSCredentials{AccessKeyID: "test-key", SecretAccessKey: "test-secret"}}).LanguageModel(id)
		if err != nil {
			t.Fatal(err)
		}
		if m.Provider() != "bedrock.anthropic.messages" {
			t.Fatalf("Provider() = %q", m.Provider())
		}
		if !supportsNativeStructuredOutput(id) || !supportsStrictTools(id) {
			t.Fatalf("native=%v strict=%v", supportsNativeStructuredOutput(id), supportsStrictTools(id))
		}
	})
}

func containsAll(s string, subs ...string) bool {
	for _, x := range subs {
		if !strings.Contains(s, x) {
			return false
		}
	}
	return true
}
