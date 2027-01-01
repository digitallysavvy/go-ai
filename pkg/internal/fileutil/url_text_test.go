package fileutil

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Error text names the host and the path of a URL only: a query, a fragment
// or userinfo never reach the text the SDK formats (TS formats the whole URL
// into some of these messages; Go is stricter). The URL itself stays in
// DownloadError.URL and in the chain (*url.Error).

func urlTextClean(t *testing.T, what, text string) {
	t.Helper()
	for _, bad := range []string{"q-marker-7", "key=", "frag-marker", "u-marker", "p-marker"} {
		if strings.Contains(text, bad) {
			t.Fatalf("%s text %q contains %q", what, text, bad)
		}
	}
}

func TestURLForText(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://api.test.com/v1/files?key=q-marker-7", "https://api.test.com/v1/files"},
		{"https://u-marker:p-marker@api.test.com/v1#frag-marker", "https://api.test.com/v1"},
		{"http://u-marker:p?marker@api.test.com/x?key=q-marker-7", "http://api.test.com/x"},
		{"https://api.test.com", "https://api.test.com"},
		{"http://exa mple.com/?key=q-marker-7", "http://exa mple.com/"},
		{"http://u-marker@[::1/x?key=q-marker-7", "http://[::1/x"},
		{"not a url?key=q-marker-7", "not a url"},
	} {
		if got := URLForText(tc.in); got != tc.want {
			t.Errorf("URLForText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestURLTextInvalidURLMessage(t *testing.T) {
	err := ValidateDownloadURL("http://exa mple.com/?key=q-marker-7")
	var de *providererrors.DownloadError
	if !errors.As(err, &de) || de.Message != "Invalid URL: http://exa mple.com/" {
		t.Fatalf("err = %v, want Invalid URL with the host and path", err)
	}
	if de.URL != "http://exa mple.com/?key=q-marker-7" {
		t.Fatalf("DownloadError.URL = %q, want the URL as given", de.URL)
	}
}

func TestURLTextDownloadSizeLimitAndCause(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 64)))
	}))
	defer srv.Close()
	opts := DownloadOptions{MaxSize: 8, Transport: &http.Transport{}}
	_, err := Download(context.Background(), srv.URL+"/f?key=q-marker-7", opts)
	var de *providererrors.DownloadError
	if !errors.As(err, &de) || !strings.HasPrefix(de.Message, "Download of "+srv.URL+"/f exceeded maximum size of 8 bytes") {
		t.Fatalf("err = %v, want the size-limit message with the host and path", err)
	}
	urlTextClean(t, "size-limit", de.Message)

	ln, lerr := net.Listen("tcp", "127.0.0.1:0")
	if lerr != nil {
		t.Skipf("no loopback listener: %v", lerr)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	_, err = Download(context.Background(), "http://"+addr+"/f?key=q-marker-7", opts)
	if !errors.As(err, &de) || de.Cause == nil {
		t.Fatalf("err = %v, want a DownloadError with the connection cause", err)
	}
	urlTextClean(t, "download cause", de.Cause.Error())
	var uerr *url.Error
	if !errors.As(err, &uerr) || !strings.Contains(uerr.URL, "q-marker-7") {
		t.Fatalf("errors.As(*url.Error) = %v, want the full URL kept in the chain", uerr)
	}
}

func TestURLTextPollDecodeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()
	var out map[string]any
	_, err := PollJSON(context.Background(), srv.URL+"/status?key=q-marker-7", DownloadOptions{Transport: &http.Transport{}}, &out)
	if err == nil || !strings.Contains(err.Error(), srv.URL+"/status") {
		t.Fatalf("err = %v, want the decode failure naming the host and path", err)
	}
	urlTextClean(t, "poll decode", err.Error())
}

func TestURLTextValidatedEndpointRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next?key=q-marker-7", http.StatusFound)
	}))
	defer srv.Close()
	_, err := FetchWithValidatedEndpoint(context.Background(), ValidatedEndpointRequest{Method: http.MethodGet, URL: srv.URL + "/start", TrustedOrigin: srv.URL, Client: &http.Client{Transport: &http.Transport{}}})
	if !errors.Is(err, ErrValidatedEndpointRedirect) {
		t.Fatalf("err = %v, want ErrValidatedEndpointRedirect", err)
	}
	urlTextClean(t, "redirect", err.Error())
	if !strings.Contains(err.Error(), srv.URL+"/next") {
		t.Fatalf("err = %v, want the redirect target's host and path", err)
	}
}
