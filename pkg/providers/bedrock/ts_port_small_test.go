package bedrock

import "testing"

// Ports of the small packages/amazon-bedrock/src test files: api-types,
// normalize-tool-call-id (isMistralModel) and anthropic-model-support.

func TestTSPortCachePointAPITypes(t *testing.T) {
	// TS createAmazonBedrockCachePoint(ttl) is an internal builder with no Go
	// counterpart; the Go decision that produces the same block is
	// bedrockCachePoint, which turns the caller's cachePoint option into the
	// cachePoint block (a config with no ttl stays without one, a ttl is kept).
	opts := func(cp interface{}) map[string]interface{} {
		return map[string]interface{}{"amazonBedrock": map[string]interface{}{"cachePoint": cp}}
	}
	// TS: packages/amazon-bedrock/src/amazon-bedrock-api-types.test.ts :: createAmazonBedrockCachePoint > should return default cache point when no TTL is provided
	t.Run("default no ttl", func(t *testing.T) {
		got, ok := bedrockCachePoint(opts(map[string]interface{}{"type": "default"}))
		if !ok || len(got) != 1 || got["type"] != "default" {
			t.Fatalf("cachePoint = %v, %v", got, ok)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-api-types.test.ts :: createAmazonBedrockCachePoint > should create cache point with 5m TTL
	t.Run("5m ttl", func(t *testing.T) {
		got, ok := bedrockCachePoint(opts(map[string]interface{}{"type": "default", "ttl": "5m"}))
		if !ok || len(got) != 2 || got["type"] != "default" || got["ttl"] != "5m" {
			t.Fatalf("cachePoint = %v, %v", got, ok)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-api-types.test.ts :: createAmazonBedrockCachePoint > should create cache point with 1h TTL
	t.Run("1h ttl", func(t *testing.T) {
		got, ok := bedrockCachePoint(opts(map[string]interface{}{"type": "default", "ttl": "1h"}))
		if !ok || len(got) != 2 || got["type"] != "default" || got["ttl"] != "1h" {
			t.Fatalf("cachePoint = %v, %v", got, ok)
		}
	})
}

func TestTSPortIsMistralModel(t *testing.T) {
	check := func(t *testing.T, want bool, ids ...string) {
		t.Helper()
		for _, id := range ids {
			if got := isMistralModel(id); got != want {
				t.Errorf("isMistralModel(%q) = %v, want %v", id, got, want)
			}
		}
	}
	// TS: packages/amazon-bedrock/src/normalize-tool-call-id.test.ts :: isMistralModel > should return true for mistral models
	t.Run("true for mistral models", func(t *testing.T) {
		check(t, true, "mistral.mistral-7b-instruct-v0:2", "mistral.mixtral-8x7b-instruct-v0:1", "mistral.mistral-large-2402-v1:0",
			"mistral.mistral-small-2402-v1:0", "mistral.mistral-large-2407-v1:0", "mistral.ministral-3-14b-instruct", "mistral.ministral-3-8b-instruct")
	})
	// TS: packages/amazon-bedrock/src/normalize-tool-call-id.test.ts :: isMistralModel > should return true for region-prefixed mistral models
	t.Run("true for region-prefixed mistral models", func(t *testing.T) {
		check(t, true, "us.mistral.pixtral-large-2502-v1:0", "eu.mistral.mistral-large-2407-v1:0")
	})
	// TS: packages/amazon-bedrock/src/normalize-tool-call-id.test.ts :: isMistralModel > should return false for non-mistral models
	t.Run("false for non-mistral models", func(t *testing.T) {
		check(t, false, "anthropic.claude-3-5-sonnet-20241022-v2:0", "amazon.nova-pro-v1:0", "openai.gpt-4o", "meta.llama3-70b-instruct-v1:0")
	})
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-anthropic-model-support.test.ts :: preserves Bedrock capabilities for %s
func TestTSPortAnthropicModelSupportCapabilities(t *testing.T) {
	for _, c := range []struct {
		id             string
		native, strict bool
	}{
		{"anthropic.claude-3-7-sonnet-20250219-v1:0", true, true},
		{"anthropic.claude-sonnet-4-20250514-v1:0", true, true},
		{"us.anthropic.claude-opus-4-1-20250805-v1:0", true, true},
		{"anthropic.claude-sonnet-4-5-20250929-v1:0", true, true},
		{"anthropic.claude-opus-4-6-v1", true, true},
		{"anthropic.claude-sonnet-4-6-v1", false, true},
		{"anthropic.claude-haiku-4-5-20251001-v1:0", false, true},
		{"anthropic.claude-opus-4-7", false, false},
		{"anthropic.claude-opus-5", true, true},
		{"anthropic.claude-opus-5-5", true, true},
		{"anthropic.claude-sonnet-5", true, true},
		{"anthropic.claude-sonnet-5-5", true, true},
		{"global.anthropic.claude-sonnet-5-5", true, true},
		{"global.anthropic.claude-haiku-5-5", true, true},
		{"anthropic.claude-haiku-5", false, false},
		{"anthropic.claude-haiku-5-5-preview", false, false},
		{"anthropic.claude-haiku-5-5-9", false, false},
		{"anthropic.claude-sonnet-5-9", false, false},
		{"anthropic.claude-opus-5-60-v1", false, false},
		{"us.anthropic.claude-opus-6-v1:0", false, false},
		{"global.anthropic.claude-future-v1:0", false, false},
		{"anthropic.claude-opus-4-60-v1", false, false},
		{"meta.llama3-70b-instruct-v1:0", true, true},
		{"arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/custom", true, true},
	} {
		if got := bedrockSupportsNativeStructuredOutput(c.id); got != c.native {
			t.Errorf("native(%q) = %v, want %v", c.id, got, c.native)
		}
		if got := bedrockSupportsStrictTools(c.id); got != c.strict {
			t.Errorf("strict(%q) = %v, want %v", c.id, got, c.strict)
		}
	}
}
