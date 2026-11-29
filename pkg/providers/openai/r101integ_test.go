package openai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type r101integRoundTrip func(*http.Request) (*http.Response, error)

func (f r101integRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The model catalog response body is read with the shared 2 GiB limit.
func TestR101integModelCatalogBodyIsBounded(t *testing.T) {
	r := ModelCatalogRefresher{APIKey: "k", Endpoint: "https://api.openai.test/v1/models", HTTPClient: &http.Client{Transport: r101integRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Request: r, ContentLength: 3 << 30,
			Header: http.Header{"Content-Type": {"application/json"}, "Content-Length": {"3221225472"}},
			Body:   io.NopCloser(strings.NewReader(`{"data":[{"id":"gpt-x"}]}`))}, nil
	})}}
	_, err := r.Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum size") {
		t.Fatalf("err = %v, want the response size limit", err)
	}
}
