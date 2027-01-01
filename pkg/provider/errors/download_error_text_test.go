package errors

import (
	"errors"
	"fmt"
	"testing"
)

// The default text of a DownloadError names the URL by scheme, host and path
// only (no userinfo, query or fragment); the URL field keeps it as given.
func TestDownloadErrorTextNamesHostAndPathOnly(t *testing.T) {
	const raw = "https://user:pw@files.example.com/a/b.png?sig=abc&x=1#frag"
	cases := []struct {
		name string
		err  *DownloadError
		want string
	}{
		{"status", NewDownloadError(raw, 404, "Not Found", "", nil), "Failed to download https://files.example.com/a/b.png: 404 Not Found"},
		{"cause", NewDownloadError(raw, 0, "", "", errors.New("unexpected EOF")), "Failed to download https://files.example.com/a/b.png: unexpected EOF"},
		{"bare", NewDownloadError(raw, 0, "", "", nil), "Failed to download https://files.example.com/a/b.png"},
		{"plain URL unchanged", NewDownloadError("https://files.example.com/a.png", 500, "Internal Server Error", "", nil), "Failed to download https://files.example.com/a.png: 500 Internal Server Error"},
		{"message wins", NewDownloadError(raw, 404, "Not Found", "custom text", nil), "custom text"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Fatalf("Error() = %q, want %q", got, tc.want)
			}
			var d *DownloadError
			if !errors.As(fmt.Errorf("wrapped: %w", tc.err), &d) || d.URL != tc.err.URL {
				t.Fatalf("the URL field is not reachable unchanged: %+v", d)
			}
		})
	}
}
