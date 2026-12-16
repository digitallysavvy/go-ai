package providerutils_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > uses redirect: manual and omits headers when none are provided
func TestTSPortFetchRedirectsOmitsHeadersWhenNoneAreProvided(t *testing.T) {
	// Go idiom: the TS init shape {signal: undefined, redirect: 'manual'} is a
	// JS fetch input; Go follows redirects through the SDK's CheckRedirect, so
	// "redirect: manual" is not asserted. What is asserted is the observable
	// half: with no caller headers the request carries no header at all.
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortOKRoute()}}
	if _, err := fileutil.Download(context.Background(), "https://example.com/file", tsPortBlobOptions(tr)); err != nil {
		t.Fatalf("error = %v", err)
	}
	reqs := tr.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	if len(reqs[0].Header) != 0 {
		t.Fatalf("headers = %v, want none", reqs[0].Header)
	}
	if got := reqs[0].URL.String(); got != "https://example.com/file" {
		t.Fatalf("url = %q", got)
	}
}

// swappedDefaultTransport fails every request that reaches
// http.DefaultTransport, the Go counterpart of the TS global fetch.
type swappedDefaultTransport struct{ hits int }

func (s *swappedDefaultTransport) RoundTrip(*http.Request) (*http.Response, error) {
	s.hits++
	return nil, errors.New("the global transport must not be used")
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > uses the injected fetch instead of the global one
func TestTSPortFetchRedirectsUsesInjectedFetchInsteadOfGlobalOne(t *testing.T) {
	global := &swappedDefaultTransport{}
	orig := http.DefaultTransport
	http.DefaultTransport = global
	t.Cleanup(func() { http.DefaultTransport = orig })

	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortOKRoute()}}
	if _, err := fileutil.Download(context.Background(), "https://example.com/file", tsPortBlobOptions(tr)); err != nil {
		t.Fatalf("error = %v", err)
	}
	if got := tr.requested(); len(got) != 1 {
		t.Fatalf("injected transport saw %v, want exactly one request", got)
	}
	if global.hits != 0 {
		t.Fatalf("global transport used %d times, want 0", global.hits)
	}
}
