package cohere

import "testing"

// A base URL that is only slashes must not fall back to the default host:
// one trailing slash is dropped, as TS withoutTrailingSlash does.
func TestNormalizeBaseURLDropsOneTrailingSlashOnly(t *testing.T) {
	for in, want := range map[string]string{
		"":                       DefaultBaseURL,
		"/":                      "",
		"//":                     "/",
		"https://proxy.test/v2/": "https://proxy.test/v2",
		"https://proxy.test/v2":  "https://proxy.test/v2",
	} {
		if got := normalizeBaseURL(in); got != want {
			t.Errorf("normalizeBaseURL(%q) = %q, want %q", in, got, want)
		}
	}
}
