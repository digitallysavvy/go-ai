package providerutils_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS fetchWithValidatedRedirects (fetch-with-validated-redirects.ts) is the
// redirect loop of fileutil.NewDownloadClient: every hop is validated
// (opts.URLValidator), an https to http hop and a chain over the bound are
// refused, headers are stripped after a cross-origin hop, and the response body
// of each followed hop is closed (TS body.cancel()). The TS injected `fetch` is
// opts.Transport (a RoundTripper that never touches the network); a TS
// trustedOrigin is fileutil.TrustedOriginDownloadOptions(origin, client) whose
// client carries the fake transport. Go idiom: TS `await ...` returns the
// final response; here fileutil.DownloadWithMetadata returns its bytes, status
// and headers and an error is a *providererrors.DownloadError. Not asserted in
// this file: the TS fetch init shape ({signal, redirect: 'manual'}), JS promise
// timing of cancel() (Go closes the redirect body synchronously) and the
// browser opaque-redirect branch.

func tsPortOKRoute() tsPortDLRoute {
	return func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(200, "200 OK", map[string]string{"content-type": "image/png"}, nil), nil
	}
}

func tsPortWantDownloadErr(t *testing.T, err error) {
	t.Helper()
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
}

func tsPortTrustedOptions(origin string, tr http.RoundTripper) fileutil.DownloadOptions {
	return fileutil.TrustedOriginDownloadOptions(origin, &http.Client{Transport: tr})
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > preserves legacy first-hop credentials and custom headers with trustedOrigin %s
func TestTSPortFetchRedirectsPreservesFirstHopCredentialsAndCustomHeaders(t *testing.T) {
	// TS trustedOrigin undefined, https://example.com, https://provider.example.com.
	// Go: the trusted variants use TrustedOriginDownloadOptions, which also
	// carries getFromApi's user-agent tag, so only the three TS headers are
	// compared (the untrusted variant also checks no other header is present).
	for _, trusted := range []string{"", "https://example.com", "https://provider.example.com"} {
		t.Run("trustedOrigin="+trusted, func(t *testing.T) {
			tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortOKRoute()}}
			opts := tsPortBlobOptions(tr)
			if trusted != "" {
				opts = tsPortTrustedOptions(trusted, tr)
				opts.Transport = tr
			}
			opts.Headers = map[string]string{
				"authorization":     "Bearer secret",
				"x-jfrog-art-api":   "vendor-secret",
				"x-custom-metadata": "custom-value",
			}
			if _, err := fileutil.Download(context.Background(), "https://example.com/file", opts); err != nil {
				t.Fatalf("error = %v", err)
			}
			reqs := tr.requests()
			if len(reqs) != 1 {
				t.Fatalf("%d requests, want 1", len(reqs))
			}
			h := reqs[0].Header
			for k, want := range map[string]string{"authorization": "Bearer secret", "x-jfrog-art-api": "vendor-secret", "x-custom-metadata": "custom-value"} {
				if got := h.Get(k); got != want {
					t.Errorf("header %s = %q, want %q", k, got, want)
				}
			}
			if trusted == "" && len(h) != 3 {
				t.Errorf("headers = %v, want exactly the three caller headers", h)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > validates the initial URL before requesting it
func TestTSPortFetchRedirectsValidatesInitialURLBeforeRequesting(t *testing.T) {
	tr := &tsPortDLTransport{}
	_, err := fileutil.Download(context.Background(), "http://localhost/file", tsPortBlobOptions(tr))
	tsPortWantDownloadErr(t, err)
	if got := tr.requested(); len(got) != 0 {
		t.Fatalf("requested = %v, want none", got)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > follows a redirect to a safe URL, validating the hop
func TestTSPortFetchRedirectsFollowsRedirectToSafeURL(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "https://cdn.example.com/file", nil), tsPortOKRoute()}}
	res, err := fileutil.DownloadWithMetadata(context.Background(), "https://example.com/file", tsPortBlobOptions(tr))
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("result %+v, error %v; want a 200", res, err)
	}
	if got := tr.requested(); len(got) != 2 || got[1] != "https://cdn.example.com/file" {
		t.Fatalf("requested = %v, want a second hop to https://cdn.example.com/file", got)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > rejects HTTPS to HTTP downgrades for a %d redirect before requesting the target
func TestTSPortFetchRedirectsRejectsHTTPSToHTTPDowngrade(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			body := &tsPortClosedBody{Reader: strings.NewReader("")}
			tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(status, "http://example.com/file", body), tsPortOKRoute()}}
			opts := tsPortBlobOptions(tr)
			opts.Headers = map[string]string{"authorization": "Bearer secret"}
			_, err := fileutil.Download(context.Background(), "https://example.com/file", opts)
			tsPortWantDownloadErr(t, err)
			if got := tr.requested(); len(got) != 1 {
				t.Fatalf("requested = %v, want only the first hop", got)
			}
			if !body.wasClosed() {
				t.Fatal("redirect body was not closed (TS: cancel called once)")
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > rejects cross-host HTTPS downgrades even with trustedOrigin %s and no caller headers
func TestTSPortFetchRedirectsRejectsCrossHostDowngradeEvenWithTrustedOrigin(t *testing.T) {
	for _, trusted := range []string{"", "http://cdn.example.com"} {
		t.Run("trustedOrigin="+trusted, func(t *testing.T) {
			tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "http://cdn.example.com/file", nil), tsPortOKRoute()}}
			opts := tsPortBlobOptions(tr)
			if trusted != "" {
				opts = tsPortTrustedOptions(trusted, tr)
				opts.Transport = tr
			}
			_, err := fileutil.Download(context.Background(), "https://example.com/file", opts)
			tsPortWantDownloadErr(t, err)
			if got := tr.requested(); len(got) != 1 {
				t.Fatalf("requested = %v, want only the first hop", got)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > rejects a downgrade after an HTTP request upgrades to HTTPS
func TestTSPortFetchRedirectsRejectsDowngradeAfterHTTPUpgradesToHTTPS(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{
		tsPortRedirectRoute(302, "https://example.com/secure", nil),
		tsPortRedirectRoute(302, "http://example.com/file", nil),
		tsPortOKRoute(),
	}}
	_, err := fileutil.Download(context.Background(), "http://example.com/file", tsPortBlobOptions(tr))
	tsPortWantDownloadErr(t, err)
	if got := tr.requested(); len(got) != 2 {
		t.Fatalf("requested = %v, want 2 hops", got)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > allows an initial HTTP URL to redirect to %s
func TestTSPortFetchRedirectsAllowsInitialHTTPToRedirect(t *testing.T) {
	for _, location := range []string{"http://example.com/next", "https://example.com/next"} {
		t.Run(location, func(t *testing.T) {
			tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, location, nil), tsPortOKRoute()}}
			res, err := fileutil.DownloadWithMetadata(context.Background(), "http://example.com/file", tsPortBlobOptions(tr))
			if err != nil || res.StatusCode != 200 {
				t.Fatalf("result %+v, error %v; want a 200", res, err)
			}
			if got := tr.requested(); len(got) != 2 {
				t.Fatalf("requested = %v, want 2 hops", got)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > rejects a redirect to a private address without requesting it
func TestTSPortFetchRedirectsRejectsRedirectToPrivateAddressWithoutRequestingIt(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "https://169.254.169.254/", nil), tsPortOKRoute()}}
	_, err := fileutil.Download(context.Background(), "https://evil.com/redirect", tsPortBlobOptions(tr))
	tsPortWantDownloadErr(t, err)
	if got := tr.requested(); len(got) != 1 {
		t.Fatalf("requested = %v, want only the first hop", got)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > starts cancelling redirect response bodies to prevent socket leaks
func TestTSPortFetchRedirectsCancelsRedirectBodiesToPreventSocketLeaks(t *testing.T) {
	first := &tsPortClosedBody{Reader: strings.NewReader("redirecting")}
	second := &tsPortClosedBody{Reader: strings.NewReader("redirecting")}
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{
		tsPortRedirectRoute(302, "https://cdn.example.com/file", first),
		tsPortRedirectRoute(302, "https://169.254.169.254/", second),
	}}
	_, err := fileutil.Download(context.Background(), "https://example.com/file", tsPortBlobOptions(tr))
	tsPortWantDownloadErr(t, err)
	if !first.wasClosed() || !second.wasClosed() {
		t.Fatalf("closed: followed hop %v, rejected hop %v; want both closed (TS onCancel called twice)", first.wasClosed(), second.wasClosed())
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > resolves relative redirect targets against the current URL
func TestTSPortFetchRedirectsResolvesRelativeTargetsAgainstCurrentURL(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "/internal", nil), tsPortOKRoute()}}
	if _, err := fileutil.Download(context.Background(), "https://example.com/start", tsPortBlobOptions(tr)); err != nil {
		t.Fatalf("error = %v", err)
	}
	if got := tr.requested(); len(got) != 2 || got[1] != "https://example.com/internal" {
		t.Fatalf("requested = %v, want the second hop https://example.com/internal", got)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > follows a %d redirect
func TestTSPortFetchRedirectsFollowsRedirectStatuses(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(status, "https://cdn.example.com/file", nil), tsPortOKRoute()}}
			if _, err := fileutil.Download(context.Background(), "https://example.com/file", tsPortBlobOptions(tr)); err != nil {
				t.Fatalf("error = %v", err)
			}
			if got := tr.requested(); len(got) != 2 {
				t.Fatalf("requested = %v, want 2 hops", got)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > returns a %d response as final even when it carries a Location header
func TestTSPortFetchRedirectsReturns300And304AsFinalEvenWithLocation(t *testing.T) {
	for _, status := range []int{300, 304} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(status, "http://169.254.169.254/", nil)}}
			opts := tsPortBlobOptions(tr)
			opts.RawFetch = true // TS returns the response for any status; RawFetch is that call
			res, err := fileutil.DownloadWithMetadata(context.Background(), "https://example.com/file", opts)
			if err != nil || res.StatusCode != status {
				t.Fatalf("result %+v, error %v; want the %d response as final", res, err, status)
			}
			if got := tr.requested(); len(got) != 1 {
				t.Fatalf("requested = %v, want only the first request", got)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > rejects once the redirect limit is exceeded
func TestTSPortFetchRedirectsRejectsOnceRedirectLimitIsExceeded(t *testing.T) {
	// TS passes maxRedirects: 2; Go's bound is fixed (10), so the endless
	// redirect is checked to end in a DownloadError, not at hop 2.
	loop := func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(302, "", map[string]string{"location": "https://example.com/next"}, nil), nil
	}
	tr := &tsPortDLTransport{}
	for i := 0; i < 50; i++ {
		tr.routes = append(tr.routes, loop)
	}
	_, err := fileutil.Download(context.Background(), "https://example.com/start", tsPortBlobOptions(tr))
	tsPortWantDownloadErr(t, err)
	if got := tr.requested(); len(got) >= 50 {
		t.Fatalf("%d requests, want the chain stopped by the redirect limit", len(got))
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > passes each hop an independent header snapshot (later hops must not mutate earlier ones)
func TestTSPortFetchRedirectsPassesEachHopAnIndependentHeaderSnapshot(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "https://other.example.net/a", nil), tsPortOKRoute()}}
	opts := tsPortBlobOptions(tr)
	opts.Headers = map[string]string{"authorization": "Bearer secret"}
	if _, err := fileutil.Download(context.Background(), "https://example.com/file", opts); err != nil {
		t.Fatalf("error = %v", err)
	}
	reqs := tr.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	first, second := reqs[0].Header, reqs[1].Header
	if got := first.Get("authorization"); got != "Bearer secret" {
		t.Errorf("first hop authorization = %q, want Bearer secret (the second hop's credential drop must not show here)", got)
	}
	if got := second.Get("authorization"); got != "" {
		t.Errorf("second hop authorization = %q, want none", got)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > skips validation for hops same-origin with trustedOrigin %s
func TestTSPortFetchRedirectsSkipsValidationForSameOriginHopsWithTrustedOrigin(t *testing.T) {
	for _, trusted := range []string{"http://localhost:5000", "https://service.internal"} {
		t.Run(trusted, func(t *testing.T) {
			tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, trusted+"/final", nil), tsPortOKRoute()}}
			opts := tsPortTrustedOptions(trusted, tr)
			res, err := fileutil.DownloadWithMetadata(context.Background(), trusted+"/predictions/123", opts)
			if err != nil || res.StatusCode != 200 {
				t.Fatalf("result %+v, error %v; want a 200", res, err)
			}
			if got := tr.requested(); len(got) != 2 {
				t.Fatalf("requested = %v, want 2 hops", got)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > validates hops on other origins even when trustedOrigin is set: %s
func TestTSPortFetchRedirectsValidatesHopsOnOtherOriginsEvenWithTrustedOrigin(t *testing.T) {
	for _, redirectURL := range []string{"http://169.254.169.254/", "https://other.internal/file"} {
		t.Run(redirectURL, func(t *testing.T) {
			tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, redirectURL, nil)}}
			opts := tsPortTrustedOptions("http://localhost:5000", tr)
			_, err := fileutil.Download(context.Background(), "http://localhost:5000/predictions/123", opts)
			tsPortWantDownloadErr(t, err)
			if got := tr.requested(); len(got) != 1 {
				t.Fatalf("requested = %v, want only the first hop", got)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > strips blocked request headers before sending
func TestTSPortFetchRedirectsStripsBlockedRequestHeadersBeforeSending(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortOKRoute()}}
	opts := tsPortBlobOptions(tr)
	opts.Headers = map[string]string{
		"authorization":   "Bearer secret",
		"metadata-flavor": "Google",
		"x-forwarded-for": "10.0.0.1",
		"cookie":          "session=abc",
	}
	if _, err := fileutil.Download(context.Background(), "https://example.com/file", opts); err != nil {
		t.Fatalf("error = %v", err)
	}
	sent := tr.requests()[0].Header
	for _, name := range []string{"metadata-flavor", "x-forwarded-for", "cookie"} {
		if got := sent.Get(name); got != "" {
			t.Errorf("%s = %q, want it stripped", name, got)
		}
	}
	if got := sent.Get("authorization"); got != "Bearer secret" {
		t.Errorf("authorization = %q, want Bearer secret", got)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > drops all caller headers except user-agent on a cross-origin redirect but keeps them same-origin
func TestTSPortFetchRedirectsDropsCallerHeadersCrossOriginButKeepsThemSameOrigin(t *testing.T) {
	t.Run("cross-origin", func(t *testing.T) {
		tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "https://other.example.net/a", nil), tsPortOKRoute()}}
		opts := tsPortBlobOptions(tr)
		opts.Headers = map[string]string{"authorization": "Bearer secret", "x-key": "provider-api-key", "user-agent": "ai-sdk/test"}
		if _, err := fileutil.Download(context.Background(), "https://example.com/file", opts); err != nil {
			t.Fatalf("error = %v", err)
		}
		second := tr.requests()[1].Header
		if second.Get("authorization") != "" || second.Get("x-key") != "" {
			t.Errorf("second hop headers = %v, want no authorization or x-key", second)
		}
		if got := second.Get("user-agent"); got != "ai-sdk/test" {
			t.Errorf("second hop user-agent = %q, want ai-sdk/test", got)
		}
	})
	t.Run("same-origin", func(t *testing.T) {
		tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "https://example.com/next", nil), tsPortOKRoute()}}
		opts := tsPortBlobOptions(tr)
		opts.Headers = map[string]string{"authorization": "Bearer secret", "x-key": "provider-api-key"}
		if _, err := fileutil.Download(context.Background(), "https://example.com/file", opts); err != nil {
			t.Fatalf("error = %v", err)
		}
		hop := tr.requests()[1].Header
		if hop.Get("authorization") != "Bearer secret" || hop.Get("x-key") != "provider-api-key" {
			t.Errorf("same-origin hop headers = %v, want both preserved", hop)
		}
	})
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > does not re-attach dropped headers when a later hop returns to the original origin
func TestTSPortFetchRedirectsDoesNotReattachDroppedHeadersWhenReturningToOriginalOrigin(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{
		tsPortRedirectRoute(302, "https://other.example.net/a", nil),
		tsPortRedirectRoute(302, "https://example.com/back", nil),
		tsPortOKRoute(),
	}}
	opts := tsPortBlobOptions(tr)
	opts.Headers = map[string]string{"authorization": "Bearer secret", "x-key": "provider-api-key"}
	if _, err := fileutil.Download(context.Background(), "https://example.com/file", opts); err != nil {
		t.Fatalf("error = %v", err)
	}
	third := tr.requests()[2].Header
	if third.Get("authorization") != "" || third.Get("x-key") != "" {
		t.Fatalf("third hop headers = %v, want no authorization or x-key", third)
	}
}
