package fileutil

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The size-limit error text names the URL by scheme, host and path only: a
// signed URL's query (for example a signature) never reaches Error().
const sizeLimitQuery = "?sig=s-marker-9&x=1#frag-marker"

func sizeLimitAssertClean(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want the size-limit error")
	}
	text := err.Error()
	if !strings.Contains(text, "exceeded maximum size") {
		t.Fatalf("text = %q, want the size-limit error", text)
	}
	for _, bad := range []string{"s-marker-9", "sig=", "frag-marker"} {
		if strings.Contains(text, bad) {
			t.Fatalf("text %q contains %q", text, bad)
		}
	}
}

func TestReadResponseWithSizeLimitTextNamesHostAndPathOnly(t *testing.T) {
	raw := "https://files.example.com/a.png" + sizeLimitQuery
	t.Run("content length", func(t *testing.T) {
		resp := &http.Response{StatusCode: 200, ContentLength: 100, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(make([]byte, 100)))}
		_, err := ReadResponseWithSizeLimit(resp, raw, 10)
		sizeLimitAssertClean(t, err)
	})
	t.Run("stream", func(t *testing.T) {
		resp := &http.Response{StatusCode: 200, ContentLength: -1, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(make([]byte, 100)))}
		_, err := ReadResponseWithSizeLimit(resp, raw, 10)
		sizeLimitAssertClean(t, err)
	})
}

func TestDownloadToWriterSizeLimitTextNamesHostAndPathOnly(t *testing.T) {
	for _, chunked := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if chunked {
				w.(http.Flusher).Flush()
			}
			_, _ = w.Write(make([]byte, 100))
		}))
		var buf bytes.Buffer
		err := DownloadToWriter(context.Background(), srv.URL+"/a.png"+sizeLimitQuery, &buf, DownloadOptions{MaxSize: 10})
		srv.Close()
		sizeLimitAssertClean(t, err)
	}
}

// A data: URL over the size limit is named by its scheme only: the payload
// (and anything after a '?' in it) never reaches Error().
func TestDataURLSizeLimitTextNamesSchemeOnly(t *testing.T) {
	raw := "data:text/plain," + strings.Repeat("A", 64) + "?sig=s-marker-9"
	want := "Download of data: URL exceeded maximum size of 10 bytes."
	t.Run("DownloadWithMetadata", func(t *testing.T) {
		_, err := DownloadWithMetadata(context.Background(), raw, DownloadOptions{MaxSize: 10})
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})
	t.Run("DownloadToWriter", func(t *testing.T) {
		var buf bytes.Buffer
		err := DownloadToWriter(context.Background(), raw, &buf, DownloadOptions{MaxSize: 10})
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})
}
