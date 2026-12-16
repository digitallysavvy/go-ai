package fileutil

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// swapDefaultTransportFunc replaces http.DefaultTransport, for one test, with
// a func-typed RoundTripper (an uncomparable dynamic type, as test kits and
// instrumentation wrappers install) that counts and refuses every request.
func swapDefaultTransportFunc(t *testing.T) *atomic.Int32 {
	t.Helper()
	var hits atomic.Int32
	old := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		hits.Add(1)
		return nil, errors.New("test: http.DefaultTransport reached")
	})
	t.Cleanup(func() { http.DefaultTransport = old })
	return &hits
}

// Comparing a caller transport with http.DefaultTransport must not panic when
// both hold the same uncomparable dynamic type; the transport still counts as
// the runtime default (never as a declared validating transport).
func TestValidatedEndpointUncomparableDefaultTransportDoesNotPanic(t *testing.T) {
	t.Run("pinned transport used", func(t *testing.T) {
		hits := swapDefaultTransportFunc(t)
		safe := &recordingTransport{}
		resp, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
			Method: http.MethodGet, URL: "https://example.com/metadata",
			Client: &http.Client{Transport: http.DefaultTransport}, TransportValidatesDNS: true,
			safe: safe,
		})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close() //nolint:errcheck
		if safe.count() != 1 || hits.Load() != 0 {
			t.Fatalf("pinned requests = %d, default requests = %d; want 1 and 0", safe.count(), hits.Load())
		}
	})
	t.Run("strict DNS validation rejects it", func(t *testing.T) {
		hits := swapDefaultTransportFunc(t)
		_, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
			Method: http.MethodGet, URL: "https://example.com/metadata",
			Client: &http.Client{Transport: http.DefaultTransport}, TransportValidatesDNS: true, RequireDNSValidation: true,
			safe: &recordingTransport{},
		})
		if err == nil || !strings.Contains(err.Error(), "requires a custom fetch with connect-time DNS validation") || hits.Load() != 0 {
			t.Fatalf("err = %v, default requests = %d; want the strict DNS error and no request", err, hits.Load())
		}
	})
}
