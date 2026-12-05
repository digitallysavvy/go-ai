package provider

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// A scheme-word token needs at least six characters: five is a word, six is a
// token. (Kills plausibleCredentialToken `6` -> `5`.)
func TestR113mutPlausibleCredentialTokenMinimumLength(t *testing.T) {
	if plausibleCredentialToken("a1b2c") {
		t.Error("five characters must not count as a token")
	}
	if !plausibleCredentialToken("a1b2c3") {
		t.Error("six characters with digits must count as a token")
	}
	if plausibleCredentialToken("abcdef") {
		t.Error("a plain six-letter word is not a token")
	}
}

// The value of a pair named "key" is a token from eight characters on, even
// when it is all letters; seven letters are a word. (Kills
// pairValueLooksLikeToken `len(x) >= 8` -> `>`.)
func TestR113mutPairValueTokenLength(t *testing.T) {
	p := cycleguard.New()
	for v, want := range map[string]bool{
		"abcdefg":  false, // 7
		"abcdefgh": true,  // 8
		"abcdef1":  true,  // symbol or digit
		"id":       false,
		"":         false,
	} {
		if got := pairValueLooksLikeToken(v, p); got != want {
			t.Errorf("pairValueLooksLikeToken(%q) = %v, want %v", v, got, want)
		}
	}
}

func r113mutWrap(inner string, levels int) string {
	s := inner
	for i := 0; i < levels; i++ {
		b, _ := json.Marshal(map[string]string{"a": s})
		s = string(b)
	}
	return s
}

// A string of JSON text inside JSON text is decoded four times; what is
// nested deeper is dropped without being read (fail closed). A two-character
// "{}" at the limit is still past it, and so is any text.
// (Kills configStringHasSecret `depth >= 4` -> `>` and `len(t) < 2` -> `<=`.)
func TestR113mutConfigStringDepthLimit(t *testing.T) {
	for _, inner := range []string{"{}", "[]", `{"a":1}`, `["x"]`} {
		for levels := 0; levels <= 6; levels++ {
			s := r113mutWrap(inner, levels)
			// inner is read at depth `levels`: dropped from depth 4 on.
			if got, want := configStringHasSecret(s, 0), levels >= 4; got != want {
				t.Errorf("%d levels of %s: configStringHasSecret = %v, want %v", levels, inner, got, want)
			}
		}
		if configStringHasSecret(inner, 3) || !configStringHasSecret(inner, 4) {
			t.Errorf("%s at depth 3 / 4: want false / true", inner)
		}
	}
	// Plain text and a one-character or empty JSON opener are not JSON text.
	for _, s := range []string{"", "{", "[", " x ", "plain"} {
		if configStringHasSecret(s, 4) {
			t.Errorf("%q is not JSON text", s)
		}
	}
}
