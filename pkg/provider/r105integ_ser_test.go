package provider

import (
	"reflect"
	"testing"
)

// r105integPlacements wraps a string in the places a config can hold it.
func r105integPlacements(s string) map[string]map[string]interface{} {
	return map[string]map[string]interface{}{
		"field":  {"Notes": s},
		"nested": {"Opts": map[string]interface{}{"note": s}},
		"list":   {"Lines": []string{"keep-me", s}},
		"labels": {"Labels": map[string]string{"note": s}},
		"header": {"Headers": map[string]string{"X-Note": s}},
	}
}

// LOSS check of round 105's header-line rule: a header line inside free text
// whose name is not a credential header keeps any value, and a name that only
// matches a credential pattern (X-Cache-Key, *-token) keeps a value of two
// plain words; only the standard credential headers (Authorization, X-Api-Key,
// Cookie, ...) make any two words a credential.
func TestR105integNonCredentialHeaderLinesKept(t *testing.T) {
	for _, line := range []string{
		"User-Agent: Acme Bot",
		"Accept: application/json",
		"Content-Type: text/plain",
		"Cache-Control: no cache",
		"Accept-Language: en US",
		"X-Request-Id: abc def",
		"X-Title: My App",
		"X-Environment: staging eu",
		"OpenAI-Organization: org-abc",
		"anthropic-beta: tools-2024-04-04",
		"HTTP-Referer: https://example.com",
		"Idempotency-Key: abc def",
		"Author: Jane Doe",
		"X-Cache-Key: user profile",
		"X-Refresh-Token: not set",
		"GET /x\nX-Cache-Key: user profile\nAccept: */*",
	} {
		for where, cfg := range r105integPlacements(line) {
			if !r105serHolds(cfg, line) {
				t.Errorf("%s: %q dropped: %v", where, line, SerializableConfig(cfg))
			}
		}
	}
	// The same values as real header map entries and name / value pairs.
	for _, h := range [][2]string{{"User-Agent", "Acme Bot/1.0"}, {"X-Request-Id", "abc def"}, {"X-Title", "My App"}, {"Accept", "application/json"}, {"Idempotency-Key", "abc def"}} {
		cfg := map[string]interface{}{"Headers": map[string]string{h[0]: h[1]}}
		if !r105serHolds(cfg, h[1]) {
			t.Errorf("header %s: %q dropped", h[0], h[1])
		}
		pair := map[string]interface{}{"Extra": []map[string]string{{"name": h[0], "value": h[1]}}}
		if !r105serHolds(pair, h[1]) {
			t.Errorf("pair %s: %q dropped", h[0], h[1])
		}
	}
}

// LEAK check of the same rule: the standard credential headers drop a value of
// any two words, and a pattern-named credential header drops a scheme plus a
// token.
func TestR105integCredentialHeaderLinesDropped(t *testing.T) {
	for _, tc := range []struct{ line, secret string }{
		{"Authorization: Token abc", "abc"},
		{"Authorization: Key fal-1", "fal-1"},
		{"Proxy-Authorization: Basic xy", "xy"},
		{"Cookie: session abc", "abc"},
		{"X-Api-Key: Key abc", "abc"},
		{"X-Functions-Key: Key abcdef123", "abcdef123"},
		{"X-Cache-Key: Bearer abcdef123", "abcdef123"},
		{"X-Refresh-Token: Bearer abcdef123", "abcdef123"},
		{"GET /x\nAuthorization: Token abc\nAccept: */*", "Token abc"},
	} {
		for where, cfg := range r105integPlacements(tc.line) {
			if r105serHolds(cfg, tc.secret) {
				t.Errorf("%s: %q serialized: %v", where, tc.line, SerializableConfig(cfg))
			}
		}
	}
	pair := map[string]interface{}{"Extra": []map[string]string{{"name": "Authorization", "value": "Token abc"}}}
	if r105serHolds(pair, "abc") {
		t.Errorf("Authorization pair value serialized: %v", SerializableConfig(pair))
	}
}

// LOSS check of the "letter run of 20+ after a scheme word is a token" rule:
// the whole-string values built-in config fields hold in documented use (base
// URLs, model IDs, regions, User-Agent and other non-credential headers,
// labels) are kept. A scheme word followed by exactly one run of 20 or more
// letters is a token by the guarantee (the documented loss); 19 letters is
// still a word.
func TestR105integSchemeWordLetterRunKeepsConfigValues(t *testing.T) {
	type cfg struct {
		BaseURL   string
		ModelID   string
		Region    string
		UserAgent string
		Headers   map[string]string
		Labels    map[string]string
	}
	in := cfg{
		BaseURL:   "https://basic.example.com/v1/bearer",
		ModelID:   "basic-internationalization-model-v1",
		Region:    "us-east-1",
		UserAgent: "Basic-Client/1.0 (+https://example.com/bot)",
		Headers:   map[string]string{"User-Agent": "Negotiate/2.0 enterprise client", "X-Plan": "Basic subscription", "X-Note": "Bearer of good news"},
		Labels:    map[string]string{"tier": "basic", "plan": "Basic straightforwardness"},
	}
	want := map[string]interface{}{
		"BaseURL":   in.BaseURL,
		"ModelID":   in.ModelID,
		"Region":    in.Region,
		"UserAgent": in.UserAgent,
		"Headers":   map[string]interface{}{"User-Agent": "Negotiate/2.0 enterprise client", "X-Plan": "Basic subscription", "X-Note": "Bearer of good news"},
		"Labels":    map[string]interface{}{"tier": "basic", "plan": "Basic straightforwardness"},
	}
	if got := SerializableConfig(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("SerializableConfig =\n%v\nwant\n%v", got, want)
	}
	for _, s := range []string{"Bearer abcdefghijklmnopqrstuvwxyzabcdef", "Basic internationalization"} {
		for where, c := range r105integPlacements(s) {
			if r105serHolds(c, s) {
				t.Errorf("%s: %q serialized (scheme plus a 20+ letter token)", where, s)
			}
		}
	}
}
