//go:build tsportred

package providerutils_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// Red port (finding): internalhttp.Client.Do returns the transport error with
// net/http's *url.Error text, so the message is `Cannot connect to API: Get
// "https://api.test.com/data": Failed to connect`; TS handleFetchError names
// only the cause message, and the Go text also carries the full request URL
// (query string included). Fix: transportErrorText (pkg/internal/http/client.go
// ~1152) should read the Err of a *url.Error instead of the wrapper.

// TS case (red, no directive until fixed): packages/provider-utils/src/get-from-api.test.ts :: getFromApi > should handle network errors
func TestTSPortUT1GetFromAPIHandlesNetworkErrors(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) {
		return nil, errors.New("Failed to connect")
	}}}
	var got ut1GetResult
	err := ut1GetClient(tr, nil).GetJSON(context.Background(), "/data", &got)
	if err == nil || !strings.Contains(err.Error(), "Cannot connect to API: Failed to connect") {
		t.Fatalf("err = %v, want one that contains %q", err, "Cannot connect to API: Failed to connect")
	}
}
