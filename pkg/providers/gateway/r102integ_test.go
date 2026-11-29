package gateway

import (
	"encoding/json"
	"testing"
)

// A {model, when} fallback object is caller input: its keys match exactly,
// as the zod object does (round 102 integrator).
func TestR102integModelFallbackKeysAreExact(t *testing.T) {
	var f GatewayModelFallback
	if err := json.Unmarshal([]byte(`{"Model":"openai/gpt-5"}`), &f); err == nil {
		t.Fatalf("mis-cased model key accepted: %+v", f)
	}
	if err := json.Unmarshal([]byte(`{"model":"openai/gpt-5"}`), &f); err != nil || f.Model != "openai/gpt-5" {
		t.Fatalf("f = %+v, err = %v", f, err)
	}
}
