package google

import "testing"

// Ports of packages/google/src/google-supported-file-url.test.ts.
// TS isSupportedFileUrl(url: URL) is the "*" supportedUrls patterns of the
// language model (googleSupportedURLs) matched against the WHATWG
// serialization of the URL (so a bare origin is "https://example.com/").

func supportedFileURL(t *testing.T, url string) bool {
	t.Helper()
	m := NewLanguageModel(New(Config{APIKey: "k"}), "gemini-pro")
	return providerSupports(map[string][]string{"*": m.SupportedURLs()["*"]}, "application/octet-stream", url)
}

func checkSupportedFileURLs(t *testing.T, want bool, urls ...string) {
	t.Helper()
	for _, u := range urls {
		if got := supportedFileURL(t, u); got != want {
			t.Errorf("%s: supported = %v, want %v", u, got, want)
		}
	}
}

// TS: packages/google/src/google-supported-file-url.test.ts :: should return true for valid Google generative language file URLs
func TestTSPortSupportedFileURLGoogleFiles(t *testing.T) {
	checkSupportedFileURLs(t, true,
		"https://generativelanguage.googleapis.com/v1beta/files/00000000-00000000-00000000-00000000",
		"https://generativelanguage.googleapis.com/v1beta/files/test123")
}

// TS: packages/google/src/google-supported-file-url.test.ts :: should return true for valid YouTube URLs
func TestTSPortSupportedFileURLYouTube(t *testing.T) {
	checkSupportedFileURLs(t, true,
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://youtube.com/watch?v=dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ&feature=youtu.be",
		"https://youtu.be/dQw4w9WgXcQ?t=42")
}

// TS: packages/google/src/google-supported-file-url.test.ts :: should return false for invalid YouTube URLs
func TestTSPortSupportedFileURLInvalidYouTube(t *testing.T) {
	checkSupportedFileURLs(t, false,
		"https://youtube.com/channel/UCdQw4w9WgXcQ",
		"https://youtube.com/playlist?list=PLdQw4w9WgXcQ",
		"https://m.youtube.com/watch?v=dQw4w9WgXcQ",
		"http://youtube.com/watch?v=dQw4w9WgXcQ",
		"https://vimeo.com/123456789")
}

// TS: packages/google/src/google-supported-file-url.test.ts :: should return false for non-Google generative language file URLs
func TestTSPortSupportedFileURLNonGoogle(t *testing.T) {
	checkSupportedFileURLs(t, false,
		"https://example.com/",
		"https://example.com/foo/bar",
		"https://generativelanguage.googleapis.com/",
		"https://generativelanguage.googleapis.com/v1/other",
		"http://generativelanguage.googleapis.com/v1beta/files/test",
		"https://api.googleapis.com/v1beta/files/test")
}
