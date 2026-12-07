package credname

import (
	"reflect"
	"testing"
)

func TestWords(t *testing.T) {
	for in, want := range map[string][]string{
		"APIKeyID":           {"api", "key", "id"},
		"x-goog-api-key":     {"x", "goog", "api", "key"},
		"dSN":                {"dsn"},
		"sessionToken":       {"session", "token"},
		"max_tokens":         {"max", "tokens"},
		"ServiceAccountJSON": {"service", "account", "json"},
	} {
		if got := Words(in); !reflect.DeepEqual(got, want) {
			t.Errorf("Words(%q) = %v, want %v", in, got, want)
		}
	}
}
