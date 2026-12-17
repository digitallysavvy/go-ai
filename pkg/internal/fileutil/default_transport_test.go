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
			Pinned: safe,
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
			Pinned: &recordingTransport{},
		})
		if err == nil || !strings.Contains(err.Error(), "requires a custom fetch with connect-time DNS validation") || hits.Load() != 0 {
			t.Fatalf("err = %v, default requests = %d; want the strict DNS error and no request", err, hits.Load())
		}
	})
}

func TestIsRuntimeDefaultTransport(t *testing.T) {
	custom := &recordingTransport{}
	for _, tc := range []struct {
		name string
		rt   func() http.RoundTripper
		want bool
	}{
		{"nil", func() http.RoundTripper { return nil }, true},
		{"http.DefaultTransport", func() http.RoundTripper { return http.DefaultTransport }, true},
		{"custom transport", func() http.RoundTripper { return custom }, false},
		{"func transport while the default is a struct pointer", func() http.RoundTripper {
			return roundTripperFunc(func(*http.Request) (*http.Response, error) { return nil, nil })
		}, false},
		{"SafeTransport", SafeTransport, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsRuntimeDefaultTransport(tc.rt()); got != tc.want {
				t.Fatalf("IsRuntimeDefaultTransport = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("uncomparable default of the same type", func(t *testing.T) {
		swapDefaultTransportFunc(t)
		if !IsRuntimeDefaultTransport(http.DefaultTransport) {
			t.Fatal("the swapped default is not reported as the runtime default")
		}
		other := roundTripperFunc(func(*http.Request) (*http.Response, error) { return nil, nil })
		if !IsRuntimeDefaultTransport(other) {
			t.Fatal("a transport of the default's uncomparable type must keep pinning")
		}
	})
}
