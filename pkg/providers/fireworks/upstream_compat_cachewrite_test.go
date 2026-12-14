package fireworks

import (
	"encoding/json"
	"testing"
)

func TestUpstream25846ProviderCacheWrite(t *testing.T) {
	var usage fireworksUsage
	if err := json.Unmarshal([]byte(`{"prompt_tokens":1000,"completion_tokens":100,"prompt_tokens_details":{"cached_tokens":400,"cache_write_tokens":500}}`), &usage); err != nil {
		t.Fatal(err)
	}
	details := convertFireworksUsage(usage).InputDetails
	if details == nil || details.NoCacheTokens == nil || *details.NoCacheTokens != 100 ||
		details.CacheReadTokens == nil || *details.CacheReadTokens != 400 ||
		details.CacheWriteTokens == nil || *details.CacheWriteTokens != 500 {
		t.Fatalf("input details = %+v, want 100 uncached, 400 read, 500 written", details)
	}
}
