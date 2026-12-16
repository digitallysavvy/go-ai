package providerutils_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// TS getFromApi({ validateUrl: true, trustedOrigin, headers }) is
// fileutil.DownloadWithMetadata with fileutil.TrustedOriginDownloadOptions (or
// the plain download options when no origin is trusted) over an injected
// RoundTripper (the TS injected `fetch`). getFromApi without validateUrl is
// internalhttp.Client.Get. Go idiom for every case here: TS createJsonResponseHandler
// parsing is json.Unmarshal of the returned bytes; a TS DownloadError is
// *providererrors.DownloadError. The TS user-agent assertion (`ai-sdk-provider-utils`
// suffix) is the Go UserAgentAPI mode (runtime tag only), asserted below as a
// non-empty user-agent; the TS `redirect: 'manual'` fetch init is not asserted.

const tsPortGetFromAPIBody = `{"name":"test","value":123}`

func tsPortJSONOKRoute() tsPortDLRoute {
	return func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(200, "200 OK", map[string]string{"content-type": "application/json"},
			&tsPortClosedBody{Reader: strings.NewReader(tsPortGetFromAPIBody)}), nil
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > rejects a %s URL without fetching it
func TestTSPortGetFromAPIRejectsInternalURLWithoutFetching(t *testing.T) {
	for _, tc := range []struct{ label, url string }{
		{"loopback", "http://127.0.0.1/file"},
		{"link-local / metadata", "http://169.254.169.254/latest/meta-data/"},
		{"private RFC1918", "http://10.0.0.1/file"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			tr := &tsPortDLTransport{}
			_, err := fileutil.DownloadWithMetadata(context.Background(), tc.url, tsPortBlobOptions(tr))
			tsPortWantDownloadErr(t, err)
			if got := tr.requested(); len(got) != 0 {
				t.Fatalf("requested = %v, want none", got)
			}
		})
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > fetches and returns a public URL as before
func TestTSPortGetFromAPIFetchesPublicURL(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute()}}
	res, err := fileutil.DownloadWithMetadata(context.Background(), "https://cdn.example.com/image.png", tsPortBlobOptions(tr))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(res.Data, &got); err != nil {
		t.Fatal(err)
	}
	if got["name"] != "test" || got["value"] != float64(123) {
		t.Fatalf("value = %v, want {name: test, value: 123}", got)
	}
	if urls := tr.requested(); len(urls) != 1 || urls[0] != "https://cdn.example.com/image.png" {
		t.Fatalf("requested = %v", urls)
	}
	if method := tr.requests()[0].Method; method != http.MethodGet {
		t.Fatalf("method = %s, want GET", method)
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > rejects a redirect to an internal address without following it
func TestTSPortGetFromAPIRejectsRedirectToInternalAddress(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "https://169.254.169.254/", nil)}}
	_, err := fileutil.DownloadWithMetadata(context.Background(), "https://cdn.example.com/image.png", tsPortBlobOptions(tr))
	tsPortWantDownloadErr(t, err)
	if got := tr.requested(); len(got) != 1 {
		t.Fatalf("requested = %v, want exactly the first hop", got)
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > strips forwarding, metadata, and cookie headers from the request
func TestTSPortGetFromAPIStripsForwardingMetadataAndCookieHeaders(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute()}}
	opts := tsPortBlobOptions(tr)
	opts.UserAgent = fileutil.UserAgentAPI
	opts.Headers = map[string]string{
		"authorization":     "Bearer secret",
		"x-key":             "provider-secret",
		"x-custom-metadata": "custom-value",
		"metadata-flavor":   "Google",
		"x-forwarded-for":   "10.0.0.1",
		"cookie":            "session=abc",
	}
	if _, err := fileutil.DownloadWithMetadata(context.Background(), "https://cdn.example.com/image.png", opts); err != nil {
		t.Fatal(err)
	}
	h := tr.requests()[0].Header
	for _, name := range []string{"metadata-flavor", "x-forwarded-for", "cookie"} {
		if got := h.Get(name); got != "" {
			t.Errorf("header %s = %q, want removed", name, got)
		}
	}
	// The existing first-hop contract when no credentialedOrigin is provided.
	for name, want := range map[string]string{"authorization": "Bearer secret", "x-key": "provider-secret", "x-custom-metadata": "custom-value"} {
		if got := h.Get(name); got != want {
			t.Errorf("header %s = %q, want %q", name, got, want)
		}
	}
	if h.Get("user-agent") == "" {
		t.Errorf("user-agent is empty, want the SDK runtime tag")
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > drops all caller headers except user-agent when a redirect crosses origin
func TestTSPortGetFromAPIDropsCallerHeadersOnCrossOriginRedirect(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{
		tsPortRedirectRoute(302, "https://other.example.net/asset", nil),
		tsPortJSONOKRoute(),
	}}
	opts := tsPortBlobOptions(tr)
	opts.UserAgent = fileutil.UserAgentAPI
	opts.Headers = map[string]string{"authorization": "Bearer secret", "x-key": "provider-api-key"}
	if _, err := fileutil.DownloadWithMetadata(context.Background(), "https://cdn.example.com/image.png", opts); err != nil {
		t.Fatal(err)
	}
	reqs := tr.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	second := reqs[1].Header
	if second.Get("authorization") != "" || second.Get("x-key") != "" {
		t.Fatalf("second hop headers = %v, want no authorization or x-key", second)
	}
	if second.Get("user-agent") == "" {
		t.Errorf("second hop user-agent is empty, want the SDK tag kept")
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > fetches a private URL when it is same-origin with trustedOrigin (self-hosted deployments)
func TestTSPortGetFromAPIFetchesPrivateURLSameOriginAsTrustedOrigin(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute()}}
	opts := tsPortTrustedOptions("http://localhost:5000", tr)
	opts.Transport = tr
	res, err := fileutil.DownloadWithMetadata(context.Background(), "http://localhost:5000/predictions/123", opts)
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Data) != tsPortGetFromAPIBody {
		t.Fatalf("body = %q", res.Data)
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > still rejects a private URL on a different origin than trustedOrigin
func TestTSPortGetFromAPIRejectsPrivateURLOnOtherOrigin(t *testing.T) {
	tr := &tsPortDLTransport{}
	opts := tsPortTrustedOptions("http://localhost:5000", tr)
	opts.Transport = tr
	_, err := fileutil.DownloadWithMetadata(context.Background(), "http://169.254.169.254/latest/meta-data/", opts)
	tsPortWantDownloadErr(t, err)
	if got := tr.requested(); len(got) != 0 {
		t.Fatalf("requested = %v, want none", got)
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > does not validate the URL when validateUrl is omitted (backwards compatibility)
func TestTSPortGetFromAPINoValidationWhenOmitted(t *testing.T) {
	// Go idiom: getFromApi without validateUrl is the provider client's Get on
	// the configured base URL; a loopback base URL is requested as given.
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute()}}
	client := internalhttp.NewClient(internalhttp.Config{BaseURL: "http://127.0.0.1", HTTPClient: &http.Client{Transport: tr}})
	if _, err := client.Get(context.Background(), "/file"); err != nil {
		t.Fatal(err)
	}
	if got := tr.requested(); len(got) != 1 || got[0] != "http://127.0.0.1/file" {
		t.Fatalf("requested = %v, want [http://127.0.0.1/file]", got)
	}
	if method := tr.requests()[0].Method; method != http.MethodGet {
		t.Fatalf("method = %s, want GET", method)
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > does not validate the URL when validateUrl is false
func TestTSPortGetFromAPINoValidationWhenFalse(t *testing.T) {
	// Same Go unit as the omitted case: the TS difference between undefined and
	// false does not exist in Go (a client Get never validates), so this case
	// repeats the assertion with the second TS URL spelling.
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute()}}
	client := internalhttp.NewClient(internalhttp.Config{BaseURL: "http://127.0.0.1", HTTPClient: &http.Client{Transport: tr}})
	resp, err := client.Get(context.Background(), "/file")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got := tr.requested(); len(got) != 1 || got[0] != "http://127.0.0.1/file" {
		t.Fatalf("requested = %v", got)
	}
}
