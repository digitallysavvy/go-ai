package openai

// Port of TS 4296b459cb (#25846) convert-openai-compatible-chat-usage.test.ts
// against the Go openai-compatible usage path (convertCompatUsage, used by
// cerebras/baseten/deepinfra/... providers built on openai.Provider in compat mode).

import (
	"encoding/json"
	"fmt"
	"testing"
)

func p2s(p *int64) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}

func TestUpstream25846CompatCacheWrite(t *testing.T) {
	cases := []struct {
		name, raw                 string
		noCache, read, cacheWrite string
	}{
		{"cache_write subtracts from noCache", `{"prompt_tokens":3680,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":0,"cache_write_tokens":3678}}`, "2", "0", "3678"},
		{"cached + cache_write", `{"prompt_tokens":1000,"completion_tokens":100,"prompt_tokens_details":{"cached_tokens":400,"cache_write_tokens":500}}`, "100", "400", "500"},
		{"cache_write 0 preserved", `{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":10,"cache_write_tokens":0}}`, "90", "10", "0"},
		{"cache_write null -> undefined", `{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":10,"cache_write_tokens":null}}`, "90", "10", "nil"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var u openAIUsage
			if err := json.Unmarshal([]byte(tc.raw), &u); err != nil {
				t.Fatal(err)
			}
			got := convertCompatUsage(u)
			d := got.InputDetails
			gn, gr, gw := p2s(d.NoCacheTokens), p2s(d.CacheReadTokens), p2s(d.CacheWriteTokens)
			if gn != tc.noCache || gr != tc.read || gw != tc.cacheWrite {
				t.Errorf("noCache=%s cacheRead=%s cacheWrite=%s; want noCache=%s cacheRead=%s cacheWrite=%s", gn, gr, gw, tc.noCache, tc.read, tc.cacheWrite)
			}
		})
	}
}
