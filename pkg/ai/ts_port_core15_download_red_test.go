//go:build tsportred

package ai

import (
	"context"
	"net/http"
	"testing"
)

// Failing ports (finding): TS validateDownloadUrl rejects a private, loopback
// or localhost URL with a DownloadError; Go's first-hop validation returns
// *providererrors.SSRFError (a redirect hop is a DownloadError). Behind the
// tsportred tag so the package stays green.

func TestTSPortCore15Red_DownloadSSRF(t *testing.T) {
	// TS: packages/ai/src/util/download/download.test.ts :: download SSRF protection > should reject private IPv4 addresses
	t.Run("should reject private IPv4 addresses", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){tsPC15Once(tsPC15Resp(200, "", nil, tsPC15Bytes('x')))}}
		for _, u := range []string{"http://127.0.0.1/file", "http://10.0.0.1/file", "http://169.254.169.254/latest/meta-data/"} {
			_, err := tsPC15Download(f, 0)(context.Background(), u)
			if _, ok := tsPC15IsDownloadError(err); !ok {
				t.Errorf("%s: err = %v, want a DownloadError", u, err)
			}
		}
		if n := len(f.calls()); n != 0 {
			t.Errorf("transport called %d times for rejected URLs", n)
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download SSRF protection > should reject localhost
	t.Run("should reject localhost", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){tsPC15Once(tsPC15Resp(200, "", nil, tsPC15Bytes('x')))}}
		_, err := tsPC15Download(f, 0)(context.Background(), "http://localhost/file")
		if _, ok := tsPC15IsDownloadError(err); !ok {
			t.Errorf("err = %v, want a DownloadError", err)
		}
		if n := len(f.calls()); n != 0 {
			t.Errorf("transport called %d times", n)
		}
	})
}
