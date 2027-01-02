package http

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The text of an error names the host and the path of the request URL only:
// a query, a fragment or userinfo never reach Error(). The URL itself stays
// available to errors.As (*url.Error), as TS keeps it in APICallError.url.

const urlTextQuery = "key=q-marker-7"

func urlTextAssertClean(t *testing.T, what, text string) {
	t.Helper()
	for _, bad := range []string{"q-marker-7", "key=", "frag-marker", "u-marker", "p-marker"} {
		if strings.Contains(text, bad) {
			t.Fatalf("%s text %q contains %q", what, text, bad)
		}
	}
}

func urlTextRefusedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestURLTextConnectionErrorNamesHostAndPathOnly(t *testing.T) {
	addr := urlTextRefusedAddr(t)
	client := NewClient(Config{BaseURL: "http://u-marker:p-marker@" + addr + "/v1", HTTPClient: &http.Client{Transport: &http.Transport{}}})
	_, err := client.Do(context.Background(), Request{Method: http.MethodGet, Path: "/models?" + urlTextQuery + "#frag-marker"})
	if err == nil {
		t.Fatal("err = nil, want the refused connection")
	}
	text := err.Error()
	urlTextAssertClean(t, "connection error", text)
	if !strings.HasPrefix(text, "Cannot connect to API: ") {
		t.Fatalf("text = %q, want the Cannot connect to API prefix", text)
	}
	var uerr *url.Error
	if !errors.As(err, &uerr) || !strings.Contains(uerr.URL, urlTextQuery) {
		t.Fatalf("errors.As(*url.Error) = %v, want the full request URL kept in the chain", uerr)
	}
}

func TestURLTextQueryParamsNeverInErrorText(t *testing.T) {
	addr := urlTextRefusedAddr(t)
	client := NewClient(Config{BaseURL: "http://" + addr, HTTPClient: &http.Client{Transport: &http.Transport{}}})
	_, err := client.Do(context.Background(), Request{Method: http.MethodGet, Path: "/v1/models", Query: map[string]string{"key": "q-marker-7"}})
	if err == nil {
		t.Fatal("err = nil, want the refused connection")
	}
	urlTextAssertClean(t, "connection error", err.Error())
}

func TestURLTextCallerAbortKeepsErrorButNotQuery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := NewClient(Config{BaseURL: "http://127.0.0.1:1", HTTPClient: &http.Client{Transport: &http.Transport{}}})
	_, err := client.Do(ctx, Request{Method: http.MethodGet, Path: "/v1/models?" + urlTextQuery})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	urlTextAssertClean(t, "abort error", err.Error())
	var uerr *url.Error
	if !errors.As(err, &uerr) {
		t.Fatalf("err = %T, want *url.Error still in the chain", err)
	}
}

func TestURLTextBadRequestURLNotInErrorText(t *testing.T) {
	client := NewClient(Config{BaseURL: "http://api.test.com", HTTPClient: &http.Client{Transport: &http.Transport{}}})
	_, err := client.Do(context.Background(), Request{Method: http.MethodGet, Path: "/v1\x00?" + urlTextQuery})
	if err == nil {
		t.Fatal("err = nil, want the URL parse failure")
	}
	urlTextAssertClean(t, "request error", err.Error())
	if !strings.Contains(err.Error(), "invalid control character") {
		t.Fatalf("err = %v, want the URL parse failure", err)
	}
	_, err = client.DoStream(context.Background(), Request{Method: http.MethodGet, Path: "/v1\x00?" + urlTextQuery})
	if err == nil {
		t.Fatal("DoStream err = nil, want the URL parse failure")
	}
	urlTextAssertClean(t, "stream request error", err.Error())
}

func TestURLTextTransportErrorUsesCauseText(t *testing.T) {
	// Spec-Change: v0.6.0 ruling 39, the cause is a network failure (a
	// plain errors.New cause is returned as is, URL scrubbed: below).
	in := &url.Error{Op: "Get", URL: "https://u-marker@api.test.com/data?" + urlTextQuery, Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("Failed to connect")}}
	got := TransportError(in)
	if got.Error() != "Cannot connect to API: dial tcp: Failed to connect" {
		t.Fatalf("text = %q, want %q", got.Error(), "Cannot connect to API: dial tcp: Failed to connect")
	}
	unknown := &url.Error{Op: "Get", URL: in.URL, Err: errors.New("Failed to connect")}
	urlTextAssertClean(t, "unknown transport error", TransportError(unknown).Error())
	if r, ok := TransportError(unknown).(interface{ IsRetryable() bool }); ok && r.IsRetryable() {
		t.Fatal("an unknown transport error is retryable")
	}
	// a caller's wrapper around the *url.Error: its text is kept, the URL in it is not
	wrapped := errors.Join(errors.New("proxy said no"), in)
	urlTextAssertClean(t, "wrapped transport error", TransportError(wrapped).Error())
	if !strings.Contains(TransportError(wrapped).Error(), "https://api.test.com/data") {
		t.Fatalf("text = %q, want the host and path", TransportError(wrapped).Error())
	}
}

func TestURLTextSizeLimitMessageNamesHostAndPathOnly(t *testing.T) {
	client := NewClient(Config{BaseURL: "https://api.test.com", MaxResponseBytes: 4, HTTPClient: &http.Client{Transport: ut1RoundTripper(func(r *http.Request) (*http.Response, error) {
		return ut1JSONResponse(200, "OK", `{"id":"too-long"}`), nil
	})}})
	_, err := client.Do(context.Background(), Request{Method: http.MethodGet, Path: "/v1/files?" + urlTextQuery})
	if err == nil || !strings.Contains(err.Error(), "Download of https://api.test.com/v1/files exceeded maximum size of 4 bytes.") {
		t.Fatalf("err = %v, want the size-limit text with the host and path", err)
	}
	urlTextAssertClean(t, "size-limit error", err.Error())
}
