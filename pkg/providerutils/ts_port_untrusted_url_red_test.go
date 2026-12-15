//go:build tsportred

package providerutils_test

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	vertexxai "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/xai"
	"github.com/digitallysavvy/go-ai/pkg/providers/lmnt"
	"github.com/digitallysavvy/go-ai/pkg/providers/youcom"
)

// Generated test fixture, not a credential. Built from parts so that no
// source literal matches a token pattern.
func tsPortFakeSecret(prefix, body string) string { return prefix + body }

type tsPortRedirectRecorder struct {
	mu       sync.Mutex
	requests []*http.Request
	headers  []http.Header
}

func (r *tsPortRedirectRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.requests = append(r.requests, req)
	r.headers = append(r.headers, req.Header.Clone())
	n := len(r.requests)
	r.mu.Unlock()
	if n == 1 {
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": []string{"https://other-origin.example.test/landing"}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{}`)),
		Request:    req,
	}, nil
}

// Red under tag tsportred (reported, not fixed). TS fetchUntrustedUrl /
// fetchWithValidatedRedirects send only allowlisted metadata to a hop on another
// origin. The Vertex xai provider's providerHeadersTransport
// (pkg/providers/googlevertex/xai/provider.go) sets Config.Headers on every
// RoundTrip, so a cross-origin redirect hop gets the developer-configured
// headers again after the redirect policy removed them. AuthTransport, which
// sits below it, does skip the bearer token on such a hop.
func TestTSPortRedirectHopDoesNotGetConfiguredHeadersVertexXAI(t *testing.T) {
	secret := tsPortFakeSecret("tok_", "FAKEconfiguredheadervalue0123456789")
	rec := &tsPortRedirectRecorder{}
	p, err := vertexxai.New(vertexxai.Config{
		BaseURL:     "https://vertex-origin.example.test/v1/projects/p/locations/global/endpoints/openapi",
		AccessToken: tsPortFakeSecret("ya29.", "FAKEaccesstoken0123456789"),
		Headers:     map[string]string{"X-Proxy-Token": secret},
		HTTPClient:  &http.Client{Transport: rec},
	})
	if err != nil {
		t.Fatal(err)
	}
	model, err := p.LanguageModel("xai/grok-4")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = model.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}})

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.requests) < 2 {
		t.Fatalf("recorded %d requests, want the redirect hop as the second", len(rec.requests))
	}
	hop := rec.headers[1]
	if got := hop.Get("X-Proxy-Token"); got != "" {
		t.Fatalf("redirect hop to %s carries X-Proxy-Token (configured header); headers = %v", rec.requests[1].URL.Host, hop)
	}
	if got := hop.Get("Authorization"); got != "" {
		t.Fatalf("redirect hop to %s carries Authorization", rec.requests[1].URL.Host)
	}
}

// Red under tag tsportred: pkg/providers/lmnt/speech_model.go sends X-API-Key
// with a plain net/http client and no redirect policy. net/http drops only
// Authorization, Cookie and WWW-Authenticate on a cross-origin redirect, so
// the X-API-Key header (the credential) goes to the redirect target.
// internalhttp.WithFetchRedirects is the SDK's rule for this.
func TestTSPortRedirectHopDoesNotGetAPIKeyLMNT(t *testing.T) {
	key := tsPortFakeSecret("lmnt_", "FAKEkey0123456789")
	rec := &tsPortRedirectRecorder{}
	model, err := lmnt.New(lmnt.Config{
		APIKey:     key,
		BaseURL:    "https://lmnt-origin.example.test",
		HTTPClient: &http.Client{Transport: rec},
	}).SpeechModel("aurora")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = model.DoGenerate(t.Context(), &provider.SpeechGenerateOptions{Text: "hello"})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.requests) < 2 {
		t.Fatalf("recorded %d requests, want the redirect hop as the second", len(rec.requests))
	}
	if got := rec.headers[1].Get("X-API-Key"); got != "" {
		t.Fatalf("redirect hop to %s carries X-API-Key", rec.requests[1].URL.Host)
	}
}

// Red under tag tsportred: pkg/providers/youcom/tools.go, same site class as
// the LMNT test above (X-API-Key, plain client, default redirect policy).
func TestTSPortRedirectHopDoesNotGetAPIKeyYouCom(t *testing.T) {
	key := tsPortFakeSecret("ydc_", "FAKEkey0123456789")
	rec := &tsPortRedirectRecorder{}
	tool := youcom.YouSearch(youcom.YouToolsConfig{
		APIKey:     key,
		SearchURL:  "https://you-origin.example.test/v1/search",
		HTTPClient: &http.Client{Transport: rec},
	})
	_, _ = tool.Execute(t.Context(), map[string]interface{}{"query": "hello"}, types.ToolExecutionOptions{})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.requests) < 2 {
		t.Fatalf("recorded %d requests, want the redirect hop as the second", len(rec.requests))
	}
	if got := rec.headers[1].Get("X-API-Key"); got != "" {
		t.Fatalf("redirect hop to %s carries X-API-Key", rec.requests[1].URL.Host)
	}
}
