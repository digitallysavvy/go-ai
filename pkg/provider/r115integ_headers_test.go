package provider

import (
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

type r115integHeaderConfig struct {
	Headers    map[string]string
	Header     http.Header
	Parameters map[string]interface{}
	MaxTokens  int
	Tokenizer  string
}

// The config sanitizer drops a header entry when either rule matches it: the
// telemetry header rule (one list with the spans and events) or the provider's
// own header rules, which also drop names telemetry keeps. The telemetry rule
// stays limited to header containers, so settings whose names mention a token
// (MaxTokens, a tokenizer parameter) are kept.
func TestR115integConfigHeadersAreTheUnionOfBothRules(t *testing.T) {
	cfg := r115integHeaderConfig{
		Headers: map[string]string{
			"X-Credential-Id":              "abc123",
			"X-Token-Id":                   "abc123",
			"X-Cache-Key":                  "abc123",
			"X-Ratelimit-Token-Secret":     "abc123",
			"X-Request-Id":                 "req-1",
			"X-Ratelimit-Remaining-Tokens": "10",
		},
		Header:     http.Header{"X-Credential-Id": {"abc123"}, "Accept": {"text/plain"}},
		Parameters: map[string]interface{}{"tokenizer": "bpe"},
		MaxTokens:  100,
		Tokenizer:  "bpe",
	}
	for name, want := range map[string]bool{
		"X-Credential-Id": true, "X-Token-Id": true,
		"X-Cache-Key": false, "X-Ratelimit-Token-Secret": false,
		"tokenizer": true, "MaxTokens": true,
	} {
		if got := telemetry.IsCredentialHeader(name); got != want {
			t.Fatalf("telemetry.IsCredentialHeader(%q) = %v, the premise of this test is %v", name, got, want)
		}
	}
	out := SerializableConfig(cfg)
	if out == nil {
		t.Fatal("config dropped whole")
	}
	h, _ := out["Headers"].(map[string]interface{})
	for _, name := range []string{"X-Credential-Id", "X-Token-Id", "X-Cache-Key", "X-Ratelimit-Token-Secret"} {
		if _, ok := h[name]; ok {
			t.Errorf("Headers[%q] serialized: %v", name, h)
		}
	}
	for _, name := range []string{"X-Request-Id", "X-Ratelimit-Remaining-Tokens"} {
		if _, ok := h[name]; !ok {
			t.Errorf("Headers[%q] dropped: %v", name, h)
		}
	}
	hh, _ := out["Header"].(map[string]interface{})
	if _, ok := hh["X-Credential-Id"]; ok {
		t.Errorf("http.Header X-Credential-Id serialized: %v", hh)
	}
	if _, ok := hh["Accept"]; !ok {
		t.Errorf("http.Header Accept dropped: %v", hh)
	}
	if p, _ := out["Parameters"].(map[string]interface{}); p["tokenizer"] != "bpe" {
		t.Errorf("Parameters tokenizer dropped: %v", out["Parameters"])
	}
	if out["MaxTokens"] == nil || out["Tokenizer"] != "bpe" {
		t.Errorf("settings dropped: MaxTokens=%v Tokenizer=%v", out["MaxTokens"], out["Tokenizer"])
	}
}
