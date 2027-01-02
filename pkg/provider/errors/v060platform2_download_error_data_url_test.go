package errors

import (
	"errors"
	"strings"
	"testing"
)

// Ruling 55: DownloadError.Error() with an empty Message names a data: URL
// as "data: URL" instead of writing the whole payload.
func TestV060platform2DownloadErrorNamesDataURL(t *testing.T) {
	url := "data:text/plain;base64," + strings.Repeat("QUJD", 1<<14)
	for _, tc := range []struct {
		err  *DownloadError
		want string
	}{
		{&DownloadError{URL: url}, "Failed to download data: URL"},
		{&DownloadError{URL: url, StatusCode: 500, StatusText: "Internal Server Error"}, "Failed to download data: URL: 500 Internal Server Error"},
		{&DownloadError{URL: url, Cause: errors.New("boom")}, "Failed to download data: URL: boom"},
		{&DownloadError{URL: "DATA:,x"}, "Failed to download data: URL"},
		{&DownloadError{URL: url, Message: "custom"}, "custom"},
		{&DownloadError{URL: "https://example.com/a.png?k=v"}, "Failed to download https://example.com/a.png"},
	} {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("Error() = %.80q, want %q", got, tc.want)
		}
	}
}
