package providerutils_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of the remaining getFromApi cases of get-from-api.test.ts.
// Go idiom (see ts_port_get_from_api_test.go): getFromApi without validateUrl
// is internalhttp.Client.Get / GetJSON over an injected RoundTripper (the TS
// mocked `fetch`); the validateUrl path is fileutil.FetchUntrustedURL. TS
// APICallError is the ProviderError that NewProviderError builds from the
// client's HTTPStatusError or Invalid-JSON error.

type ut1GetResult struct {
	Name  string `json:"name"`
	Value int    `json:"value"`
}

func ut1GetClient(tr http.RoundTripper, headers map[string]string) *internalhttp.Client {
	return internalhttp.NewClient(internalhttp.Config{BaseURL: "https://api.test.com", Headers: headers, HTTPClient: &http.Client{Transport: tr}})
}

func ut1JSONRoute(status int, statusText, body string) tsPortDLRoute {
	return func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(status, statusText, map[string]string{"content-type": "application/json"}, &tsPortClosedBody{Reader: strings.NewReader(body)}), nil
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > should successfully fetch and parse data
//
// Not asserted: the exact TS user-agent value `ai-sdk-provider-utils/0.0.0-test
// test-env` (the Go runtime tag has its own shape, asserted as "ends with the
// Go runtime tag" by presence only).
func TestTSPortUT1GetFromAPIFetchesAndParses(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{ut1JSONRoute(200, "OK", `{"name":"test","value":123}`)}}
	var got ut1GetResult
	if err := ut1GetClient(tr, map[string]string{"Authorization": "Bearer test"}).GetJSON(context.Background(), "/data", &got); err != nil {
		t.Fatal(err)
	}
	if got != (ut1GetResult{Name: "test", Value: 123}) {
		t.Fatalf("value = %+v, want {test 123}", got)
	}
	reqs := tr.requests()
	if len(reqs) != 1 || reqs[0].URL.String() != "https://api.test.com/data" || reqs[0].Method != http.MethodGet {
		t.Fatalf("requests = %v, want one GET https://api.test.com/data", tr.requested())
	}
	h := reqs[0].Header
	if len(h) != 2 || h.Get("authorization") != "Bearer test" || h.Get("user-agent") == "" {
		t.Fatalf("headers = %v, want exactly authorization and user-agent", h)
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > should handle API errors
func TestTSPortUT1GetFromAPIHandlesAPIErrors(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{ut1JSONRoute(404, "Not Found", `{"error":"Not Found"}`)}}
	var got ut1GetResult
	err := ut1GetClient(tr, nil).GetJSON(context.Background(), "/data", &got)
	var statusErr *internalhttp.HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != 404 || statusErr.Text() != "Not Found" {
		t.Fatalf("err = %v (%T), want an HTTPStatusError 404 Not Found", err, err)
	}
	perr := providererrors.NewProviderError("test", 0, "", "", err)
	if perr.StatusCode != 404 || perr.ResponseBody != `{"error":"Not Found"}` {
		t.Fatalf("provider error = %+v, want status 404 and the response body", perr)
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > should handle abort signals
//
// TS aborts inside fetch and the rejection ('Aborted') propagates; Go cancels
// the context inside the transport and the error is context.Canceled.
func TestTSPortUT1GetFromAPIHandlesAbortSignals(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) {
		cancel()
		return nil, context.Canceled
	}}}
	var got ut1GetResult
	err := ut1GetClient(tr, nil).GetJSON(ctx, "/data", &got)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > should handle errors in response handlers
func TestTSPortUT1GetFromAPIHandlesResponseHandlerErrors(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{ut1JSONRoute(200, "OK", `invalid json`)}}
	var got ut1GetResult
	err := ut1GetClient(tr, nil).GetJSON(context.Background(), "/data", &got)
	if err == nil {
		t.Fatal("err = nil, want an Invalid JSON response error")
	}
	perr := providererrors.NewProviderError("test", 0, "", "", err)
	if perr.Message != providererrors.InvalidJSONResponseMessage || perr.StatusCode != 200 || perr.ResponseBody != "invalid json" {
		t.Fatalf("provider error = %+v, want %q with status 200 and the body", perr, providererrors.InvalidJSONResponseMessage)
	}
}

func ut1FetchWithCredentialedOrigin(t *testing.T, url string) http.Header {
	t.Helper()
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute()}}
	opts := tsPortBlobOptions(tr)
	opts.UserAgent = fileutil.UserAgentAPI
	opts.Headers = map[string]string{"authorization": "Bearer secret"}
	if _, err := fileutil.FetchUntrustedURL(context.Background(), url, opts, fileutil.UntrustedURLOptions{CredentialedOrigin: "https://api.example.com"}); err != nil {
		t.Fatal(err)
	}
	reqs := tr.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	return reqs[0].Header
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > withholds headers when the URL is not same-origin with credentialedOrigin
func TestTSPortUT1GetFromAPIWithholdsHeadersOffCredentialedOrigin(t *testing.T) {
	h := ut1FetchWithCredentialedOrigin(t, "https://cdn.example.com/image.png")
	if got := h.Get("authorization"); got != "" {
		t.Fatalf("authorization = %q, want withheld", got)
	}
	if h.Get("user-agent") == "" {
		t.Fatal("user-agent is empty, want it applied even when caller headers are withheld")
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > validateUrl > sends headers when the URL is same-origin with credentialedOrigin
func TestTSPortUT1GetFromAPISendsHeadersOnCredentialedOrigin(t *testing.T) {
	h := ut1FetchWithCredentialedOrigin(t, "https://api.example.com/poll/123")
	if got := h.Get("authorization"); got != "Bearer secret" {
		t.Fatalf("authorization = %q, want Bearer secret", got)
	}
}

// TS: packages/provider-utils/src/get-from-api.test.ts :: getFromApi > should handle network errors
//
// The Go transport's *url.Error is the TS TypeError('fetch failed'): its Err
// is the cause whose message follows "Cannot connect to API: ". The TS cause
// is a network failure, so the Go cause is a net error (a dial failure);
// a plain error of the caller's transport is an unknown error, returned as
// is (ruling 39, TestTSPortHandleFetchErrorReturnsUnknownErrorsAsIs).
//
// Spec-Change: the cause is a *net.OpError (was errors.New, which ruling 39
// returns as is); the text gains net's "dial tcp: " prefix.
func TestTSPortUT1GetFromAPIHandlesNetworkErrors(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("Failed to connect")}
	}}}
	var got ut1GetResult
	err := ut1GetClient(tr, nil).GetJSON(context.Background(), "/data", &got)
	if err == nil || !strings.Contains(err.Error(), "Cannot connect to API: dial tcp: Failed to connect") {
		t.Fatalf("err = %v, want one that contains %q", err, "Cannot connect to API: dial tcp: Failed to connect")
	}
}
