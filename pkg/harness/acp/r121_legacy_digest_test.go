package acp

import "testing"

// The v0.5.2 digest of a payload with invalid UTF-8 is one value on every Go
// release (one spelling of the replacement character).
func TestR121LegacyDigestIsTheSameOnEveryGoRelease(t *testing.T) {
	invalid := map[string]any{"authentication": map[string]any{"methodId": "m", "meta": map[string]any{"k": "a\xffb<"}}}
	valid := map[string]any{"authentication": map[string]any{"methodId": "m", "meta": map[string]any{"k": "a�b<"}}}
	const want = "9fbbf111eb2592a890185907c157af379bc1a6f765f2701151f9c6ee9d7cea01"
	if got := legacyDigestOf(invalid); got != want {
		t.Errorf("legacyDigestOf(invalid UTF-8) = %s, want %s", got, want)
	}
	if got := legacyDigestOf(valid); got != want {
		t.Errorf("legacyDigestOf(valid U+FFFD) = %s, want %s", got, want)
	}
}
