package gateway

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type r101integRoundTrip func(*http.Request) (*http.Response, error)

func (f r101integRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The realtime client secret response body is read with the shared 2 GiB
// limit (TS createJsonResponseHandler).
func TestR101integClientSecretBodyIsBounded(t *testing.T) {
	p, err := New(Config{APIKey: "k", BaseURL: "https://gateway.test/v4/ai", HTTPClient: &http.Client{Transport: r101integRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Request: r, ContentLength: 3 << 30,
			Header: http.Header{"Content-Type": {"application/json"}, "Content-Length": {"3221225472"}},
			Body:   io.NopCloser(strings.NewReader(`{"token":"t"}`))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.MintRealtimeClientSecret(context.Background(), MintRealtimeClientSecretParams{ModelID: "openai/gpt-realtime"})
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum size") {
		t.Fatalf("err = %v, want the response size limit", err)
	}
}
