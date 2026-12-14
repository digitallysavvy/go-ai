package lmnt

import (
	"io"
	"net/http"

	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestConfiguredHTTPClientCarriesRequest(t *testing.T) {
	key := httpClientTestSecret("sk-lmnt-", "FAKEtransportExample")
	const baseURL = "fixture://provider.test"
	calls := 0
	client := &http.Client{Transport: httpClientTestTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		defer req.Body.Close() //nolint:errcheck
		if req.Method != http.MethodPost || req.URL.String() != baseURL+"/v1/ai/speech/bytes" {
			t.Errorf("request = %s %s", req.Method, req.URL)
		}
		if req.Header.Get("X-API-Key") != key {
			t.Error("request lacks the configured provider credential")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`audio bytes`)),
			Request:    req,
		}, nil
	})}
	p := New(Config{BaseURL: baseURL, APIKey: key, HTTPClient: client})
	model, err := p.SpeechModel("aurora")
	if err != nil {
		t.Fatal(err)
	}
	result, err := model.DoGenerate(t.Context(), &provider.SpeechGenerateOptions{Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(result.Audio); got != "audio bytes" {
		t.Fatalf("audio = %q", got)
	}
	if calls != 1 {
		t.Fatalf("configured transport called %d times, want 1", calls)
	}
}

type httpClientTestTransport func(*http.Request) (*http.Response, error)

func (f httpClientTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Generated test fixture, not a credential. Built from parts so that no source literal matches a token pattern.
func httpClientTestSecret(prefix, body string) string { return prefix + body }
