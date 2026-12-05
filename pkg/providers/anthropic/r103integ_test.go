package anthropic

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestR103integToolOptionsCacheControlKey: TS getCacheControl reads
// cacheControl first and cache_control as a fallback, so both map spellings
// reach the wire as cache_control. The typed ToolOptions writes the TS
// camelCase key (its JSON form is what the provider reads, and what a caller
// sees from json.Marshal).
func TestR103integToolOptionsCacheControlKey(t *testing.T) {
	b, err := json.Marshal(ToolOptions{CacheControl: &CacheControl{Type: "ephemeral"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"cacheControl":`) || strings.Contains(string(b), `"cache_control"`) {
		t.Fatalf("ToolOptions JSON = %s, want the cacheControl key", b)
	}
	for _, key := range []string{"cacheControl", "cache_control"} {
		body, err := r102clsaCallTools(t, r102clsaAbsent, r102clsaTool(map[string]interface{}{"anthropic": map[string]interface{}{key: map[string]interface{}{"type": "ephemeral", "ttl": "1h"}}}))
		if err != nil {
			t.Fatal(err)
		}
		tl, _ := body["tools"].([]interface{})
		if len(tl) != 1 {
			t.Fatalf("%s: tools = %v", key, body["tools"])
		}
		cc, _ := tl[0].(map[string]interface{})["cache_control"].(map[string]interface{})
		if cc["type"] != "ephemeral" || cc["ttl"] != "1h" {
			t.Fatalf("%s: cache_control = %v", key, tl[0])
		}
	}
}
