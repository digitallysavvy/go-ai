package googlevertex

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"golang.org/x/oauth2"
)

// Go has no node/edge split: one provider (New) takes AuthToken, AccessToken,
// TokenSource or Application Default Credentials. The TS node entry point
// (google-vertex-provider.ts, google-auth-library) and the edge entry point
// (edge/google-vertex-provider-edge.ts, hand-written JWT exchange) both only
// wire a token generator into the base provider's headers. The observable
// behaviour is the Authorization header of the request, so those cases are
// ported against AuthToken (the mock generator's 'mock-auth-token'). Cases that
// only assert what is passed to the mocked createAuthTokenGenerator or
// generateAuthToken (googleAuthOptions, projectId, googleCredentials, call
// counts of a mocked constructor) have no Go counterpart and are proposed N/A.

type tsvaStaticSource struct{ calls *int }

func (s tsvaStaticSource) Token() (*oauth2.Token, error) {
	*s.calls++
	return &oauth2.Token{AccessToken: "mock-auth-token"}, nil
}

func tsvaAuthConfig(calls *int) Config {
	return Config{Project: "test-project", Location: "us-central1", AuthToken: func(context.Context) (string, error) {
		*calls++
		return "mock-auth-token", nil
	}}
}

func tsvaSend(t *testing.T, cfg Config) *tsvbTransport {
	t.Helper()
	p, tr := tsvbProvider(t, cfg)
	m, err := p.LanguageModel("gemini-2.5-pro")
	if err != nil {
		t.Fatal(err)
	}
	tsvbCallLanguage(t, m)
	tr.url(t)
	return tr
}

func tsvaDefaultHeaders(t *testing.T) {
	t.Helper()
	calls := 0
	tr := tsvaSend(t, tsvaAuthConfig(&calls))
	if got := tr.reqs[0].Header.Get("Authorization"); got != "Bearer mock-auth-token" {
		t.Fatalf("Authorization = %q, want Bearer mock-auth-token", got)
	}
}

func tsvaCustomHeaders(t *testing.T) {
	t.Helper()
	calls := 0
	cfg := tsvaAuthConfig(&calls)
	cfg.Headers = map[string]string{"Custom-Header": "custom-value"}
	tr := tsvaSend(t, cfg)
	r := tr.reqs[0]
	if r.Header.Get("Authorization") != "Bearer mock-auth-token" || r.Header.Get("Custom-Header") != "custom-value" {
		t.Fatalf("Authorization = %q, Custom-Header = %q", r.Header.Get("Authorization"), r.Header.Get("Custom-Header"))
	}
}

func tsvaAPIKeyPassThrough(t *testing.T) {
	t.Helper()
	calls := 0
	cfg := tsvaAuthConfig(&calls)
	cfg.APIKey = "test-api-key"
	tr := tsvaSend(t, cfg)
	r := tr.reqs[0]
	if r.Header.Get("x-goog-api-key") != "test-api-key" {
		t.Fatalf("x-goog-api-key = %q", r.Header.Get("x-goog-api-key"))
	}
	if r.Header.Get("Authorization") != "" || calls != 0 {
		t.Fatalf("Authorization = %q, token generator calls = %d, want none", r.Header.Get("Authorization"), calls)
	}
}

// Go twin of the mocked generator: AuthToken failure fails the call, and a
// TokenSource is read for the bearer token.
func TestTSPortProviderAuthTokenSourceBearer(t *testing.T) {
	calls := 0
	tr := tsvaSend(t, Config{Project: "p", Location: "us-central1", TokenSource: tsvaStaticSource{&calls}})
	if tr.reqs[0].Header.Get("Authorization") != "Bearer mock-auth-token" || calls != 1 {
		t.Fatalf("Authorization = %q, token source calls = %d", tr.reqs[0].Header.Get("Authorization"), calls)
	}
	p, tr2 := tsvbProvider(t, Config{Project: "p", Location: "us-central1", AuthToken: func(context.Context) (string, error) { return "", errors.New("boom") }})
	m, _ := p.LanguageModel("gemini-2.5-pro")
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err == nil || len(tr2.reqs) != 0 {
		t.Fatalf("err = %v, requests = %d", err, len(tr2.reqs))
	}
}

// TS: packages/google-vertex/src/google-vertex-provider.test.ts :: google-vertex-provider > default headers function should return auth token
func TestTSPortProviderNodeDefaultHeaders(t *testing.T) { tsvaDefaultHeaders(t) }

// TS: packages/google-vertex/src/google-vertex-provider.test.ts :: google-vertex-provider > should use custom headers in addition to auth token when provided
//
// TS passes an async headers function; Go Config.Headers is a static map (the
// nearest input). The function form is not asserted.
func TestTSPortProviderNodeCustomHeaders(t *testing.T) { tsvaCustomHeaders(t) }

// TS: packages/google-vertex/src/google-vertex-provider.test.ts :: google-vertex-provider > should pass options through to base provider when apiKey is provided
func TestTSPortProviderNodeAPIKeyPassThrough(t *testing.T) { tsvaAPIKeyPassThrough(t) }

// TS: packages/google-vertex/src/edge/google-vertex-provider-edge.test.ts :: google-vertex-provider-edge > default headers function should return auth token
func TestTSPortProviderEdgeDefaultHeaders(t *testing.T) { tsvaDefaultHeaders(t) }

// TS: packages/google-vertex/src/edge/google-vertex-provider-edge.test.ts :: google-vertex-provider-edge > should use custom headers in addition to auth token when provided
//
// Static header map instead of the TS async headers function.
func TestTSPortProviderEdgeCustomHeaders(t *testing.T) { tsvaCustomHeaders(t) }

// TS: packages/google-vertex/src/edge/google-vertex-provider-edge.test.ts :: google-vertex-provider-edge > should use edge auth token generator
//
// TS asserts the mocked generateAuthToken is called when the headers resolve.
// Go twin: the configured token generator (AuthToken) is called and its token
// is what the request carries.
func TestTSPortProviderEdgeUsesTokenGenerator(t *testing.T) {
	calls := 0
	tr := tsvaSend(t, tsvaAuthConfig(&calls))
	if calls != 1 || tr.reqs[0].Header.Get("Authorization") != "Bearer mock-auth-token" {
		t.Fatalf("generator calls = %d, Authorization = %q", calls, tr.reqs[0].Header.Get("Authorization"))
	}
}

// TS: packages/google-vertex/src/edge/google-vertex-provider-edge.test.ts :: google-vertex-provider-edge > should pass options through to base provider when apiKey is provided
func TestTSPortProviderEdgeAPIKeyPassThrough(t *testing.T) { tsvaAPIKeyPassThrough(t) }
