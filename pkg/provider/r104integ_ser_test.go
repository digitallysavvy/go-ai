package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

// Prose and header values that hold both a URL and an "@" (an e-mail address,
// a handle in a path) are ordinary text. The parse-failure branch dropped the
// whole string ("see https://... or mail team@...") even from a built-in
// Headers value such as a User-Agent.
func TestR104integProseWithURLAndAtSurvives(t *testing.T) {
	values := []string{
		"see https://example.com/docs or mail team@example.com",
		"mail team@example.com, docs https://example.com/x",
		"Acme support bot (https://example.com/bot, contact team@example.com)",
		"https://example.com/@handle",
		"docs: https://example.com",
		"Contact: ops@example.com (https://status.example.com).",
	}
	for _, v := range values {
		got := SerializableConfig(map[string]interface{}{
			"system":  v,
			"Headers": map[string]string{"User-Agent": v},
			"list":    []string{v},
		})
		b, _ := json.Marshal(got)
		if strings.Count(string(b), strings.Trim(mustJSON(t, v), `"`)) != 3 {
			t.Errorf("%q not kept everywhere: %s", v, b)
		}
	}
}

// Negative case: user info and credential queries of a URL are still removed
// when the URL sits inside a longer string, and a string with an unparsable
// URL carrying user info or a scheme-less user:password@host is still dropped.
func TestR104integEmbeddedURLCredentialsStillRemoved(t *testing.T) {
	stripped := map[string]string{
		"https://user:pass@host/x":                       "https://host/x",
		"docs: https://user:pass@host/x":                 "docs: https://host/x",
		"see https://user:pass@host/x now":               "see https://host/x now",
		"see https://host/x?api_key=abcdef123 and more":  "see https://host/x and more",
		"MyBot/1.0 (+https://user:pass@example.com/bot)": "MyBot/1.0 (+https://example.com/bot)",
		"mail a@b.com or use https://u:p@host/x.":        "mail a@b.com or use https://host/x.",
	}
	for in, want := range stripped {
		got := SerializableConfig(map[string]interface{}{"system": in})
		if got["system"] != want {
			t.Errorf("%q -> %v, want %q", in, got["system"], want)
		}
	}
	for _, in := range []string{
		"see https://example.com, db at admin:secret@db:5432",
		"see https://user:pass@[::1/x now",
	} {
		got := SerializableConfig(map[string]interface{}{"system": in})
		if _, ok := got["system"]; ok {
			t.Errorf("%q kept: %v", in, got["system"])
		}
	}
}
