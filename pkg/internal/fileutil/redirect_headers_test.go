package fileutil

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestStripCrossOriginRequestHeaders(t *testing.T) {
	start := &http.Request{URL: &url.URL{Scheme: "https", Host: "origin.example", Path: "/start"}}
	same := &http.Request{URL: &url.URL{Scheme: "https", Host: "origin.example:443", Path: "/same"}}
	other := &http.Request{URL: &url.URL{Scheme: "https", Host: "origin.example:8443"}}
	safe := http.Header{
		"Accept":          {"application/json", "text/plain"},
		"Accept-Encoding": {"gzip"},
		"Accept-Language": {"en"},
		"User-Agent":      {"fileutil-test"},
	}
	const mediaType = "application/json"
	withType := safe.Clone()
	withType.Set("Content-Type", mediaType)
	initial := withType.Clone()
	initial.Set("Authorization", fakeRedirectCredential("Bearer ", "FAKE-fileutil-test"))
	initial["aUtHoRiZaTiOn"] = []string{fakeRedirectCredential("Bearer ", "FAKE-header-alias")}
	initial["x-aPi-kEy"] = []string{fakeRedirectCredential("FAKE-", "fileutil-key")}
	initial.Set("Cookie", fakeRedirectCredential("session=", "FAKE-fileutil-session"))
	initial.Set("X-Project", "EXAMPLE-project")
	initial["aCcEpT"] = []string{"text/html"}
	initial["cOnTeNt-TyPe"] = []string{"text/html"}

	for _, tc := range []struct {
		name   string
		target string
		via    []*http.Request
		body   io.ReadCloser
		strip  bool
		want   http.Header
	}{
		{"no history", "https://origin.example:8443/next", nil, nil, false, initial},
		{"same origin", "https://origin.example:443/next", []*http.Request{start, same}, nil, false, initial},
		{"different port with nil body", "https://origin.example:8443/next", []*http.Request{start}, nil, true, safe},
		{"different port with no body", "https://origin.example:8443/next", []*http.Request{start}, http.NoBody, true, safe},
		{"different port with body", "https://origin.example:8443/next", []*http.Request{start}, io.NopCloser(strings.NewReader("{}")), true, withType},
		{"return to origin", "https://origin.example/next", []*http.Request{start, other}, nil, true, safe},
		{"missing previous URL", "https://origin.example/next", []*http.Request{start, {}}, nil, true, safe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, tc.target, tc.body)
			if err != nil {
				t.Fatal(err)
			}
			req.Header = initial.Clone()
			if got := StripCrossOriginRequestHeaders(req, tc.via); got != tc.strip {
				t.Errorf("stripped = %t, want %t", got, tc.strip)
			}
			if !reflect.DeepEqual(req.Header, tc.want) {
				t.Errorf("headers = %v, want %v", req.Header, tc.want)
			}
		})
	}
}

func TestDownloadRedirectHeaderIsolation(t *testing.T) {
	const (
		start = "https://origin.example/start"
		same  = "https://origin.example/same"
		cross = "https://origin.example:8443/cross"
		next  = "https://origin.example:8443/next"
		back  = "https://origin.example/back"
	)

	redirects := &r88provcRedirectTransport{
		status: http.StatusTemporaryRedirect,
		locations: map[string]string{
			start: same,
			same:  cross,
			cross: next,
			next:  back,
		},
	}
	var headers []http.Header
	opts := DownloadOptions{
		UserAgent: UserAgentNone,
		Headers: map[string]string{
			"accept":          "application/json",
			"accept-encoding": "gzip",
			"accept-language": "en",
			"user-agent":      "fileutil-test",
			"authorization":   fakeRedirectCredential("Bearer ", "FAKE-fileutil-test"),
			"x-api-key":       fakeRedirectCredential("FAKE-", "fileutil-key"),
			"x-project":       "EXAMPLE-project",
			"content-type":    "application/json",
		},
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			headers = append(headers, req.Header.Clone())
			return redirects.RoundTrip(req)
		}),
	}

	result, err := DownloadWithMetadata(context.Background(), start, opts)
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Data) != "download" || result.StatusCode != http.StatusOK {
		t.Fatalf("result = %q (status %d), want download (status 200)", result.Data, result.StatusCode)
	}
	wantURLs := []string{start, same, cross, next, back}
	if !reflect.DeepEqual(redirects.requests, wantURLs) {
		t.Fatalf("requests = %v, want %v", redirects.requests, wantURLs)
	}
	for _, i := range []int{0, 1} {
		for name, want := range opts.Headers {
			if got := headers[i].Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", wantURLs[i], name, got, want)
			}
		}
	}
	wantSafe := http.Header{
		"Accept":          {"application/json"},
		"Accept-Encoding": {"gzip"},
		"Accept-Language": {"en"},
		"User-Agent":      {"fileutil-test"},
	}
	for _, i := range []int{2, 3, 4} {
		if !reflect.DeepEqual(headers[i], wantSafe) {
			t.Errorf("%s: headers = %v, want %v", wantURLs[i], headers[i], wantSafe)
		}
	}
}

// Generated test fixture, not a credential. Built from parts so that no source literal
// matches a token pattern.
func fakeRedirectCredential(prefix, body string) string { return prefix + body }
