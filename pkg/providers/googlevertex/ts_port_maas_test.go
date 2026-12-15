package googlevertex

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Go has one MaaS entry point (NewMaaS) for the TS base provider and its node
// and edge wrappers. The TS wrapper tests call the wrapper's auth fetch
// directly against a mocked base provider; the Go observable is the request a
// MaaS model sends through its Fetch client (Authorization from AuthToken or
// GoogleAuthOptions.TokenSource, merged headers, no credentials for other
// origins). Assertions on vi.mock constructor arguments and call counts are
// proposed N/A.

func tsmProvider(t *testing.T, cfg MaaSConfig) (*MaaSProvider, *tsvbTransport) {
	t.Helper()
	t.Setenv("GOOGLE_VERTEX_PROJECT", "")
	t.Setenv("GOOGLE_VERTEX_LOCATION", "")
	t.Setenv("GOOGLE_VERTEX_ACCESS_TOKEN", "")
	tr := &tsvbTransport{}
	cfg.Fetch = &http.Client{Transport: tr}
	if cfg.AuthToken == nil && cfg.GoogleAuthOptions == nil {
		cfg.AuthToken = func(context.Context) (string, error) { return "mock-auth-token", nil }
	}
	return NewMaaS(cfg), tr
}

// tsmChat sends one chat request; the canned body is not a chat completion,
// so the call error is ignored (the recorded request is what is asserted).
func tsmChat(t *testing.T, p *MaaSProvider, modelID string, opts *provider.GenerateOptions) {
	t.Helper()
	m, err := p.LanguageModel(modelID)
	if err != nil {
		t.Fatalf("LanguageModel: %v", err)
	}
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	opts.Prompt = types.Prompt{Text: "hi"}
	_, _ = m.DoGenerate(context.Background(), opts)
}

func tsmURLCase(t *testing.T, cfg MaaSConfig, wantBase string) {
	t.Helper()
	p, tr := tsmProvider(t, cfg)
	if p.Name() != "vertex.maas" {
		t.Fatalf("Name() = %q", p.Name())
	}
	tsmChat(t, p, "test-model", nil)
	if got, want := tr.url(t), wantBase+"/chat/completions"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider.test.ts :: google-vertex-maas-provider > should create a provider with correct base URL for global location
//
// The TS inline snapshot also pins fetch undefined and a transformRequestBody
// function (the latter is covered by the Llama 4 port below).
func TestTSPortMaaSProviderGlobalBaseURL(t *testing.T) {
	tsmURLCase(t, MaaSConfig{Project: "test-project", Location: "global"}, "https://aiplatform.googleapis.com/v1/projects/test-project/locations/global/endpoints/openapi")
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider.test.ts :: google-vertex-maas-provider > should create a provider with correct base URL for regional location
func TestTSPortMaaSProviderRegionalBaseURL(t *testing.T) {
	tsmURLCase(t, MaaSConfig{Project: "test-project", Location: "us-central1"}, "https://us-central1-aiplatform.googleapis.com/v1/projects/test-project/locations/us-central1/endpoints/openapi")
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider.test.ts :: google-vertex-maas-provider > should create a provider with correct base URL for multi-region location
func TestTSPortMaaSProviderMultiRegionBaseURL(t *testing.T) {
	tsmURLCase(t, MaaSConfig{Project: "test-project", Location: "eu"}, "https://aiplatform.eu.rep.googleapis.com/v1/projects/test-project/locations/eu/endpoints/openapi")
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider.test.ts :: google-vertex-maas-provider > should default to global location when not specified
func TestTSPortMaaSProviderDefaultsToGlobal(t *testing.T) {
	tsmURLCase(t, MaaSConfig{Project: "test-project"}, "https://aiplatform.googleapis.com/v1/projects/test-project/locations/global/endpoints/openapi")
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider.test.ts :: google-vertex-maas-provider > should use custom baseURL when provided
func TestTSPortMaaSProviderCustomBaseURL(t *testing.T) {
	tsmURLCase(t, MaaSConfig{Project: "test-project", BaseURL: "https://custom-endpoint.example.com"}, "https://custom-endpoint.example.com")
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider.test.ts :: google-vertex-maas-provider > should construct correct URL with trailing slash removed from baseURL
func TestTSPortMaaSProviderTrailingSlashRemoved(t *testing.T) {
	tsmURLCase(t, MaaSConfig{Project: "test-project", BaseURL: "https://custom-endpoint.example.com/"}, "https://custom-endpoint.example.com")
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider.test.ts :: google-vertex-maas-provider > should construct correct URL when baseURL is empty string
//
// Go: an empty BaseURL means unset (documented difference), which is the
// outcome the TS case expects (the derived URL).
func TestTSPortMaaSProviderEmptyBaseURL(t *testing.T) {
	tsmURLCase(t, MaaSConfig{Project: "test-project", Location: "us-central1", BaseURL: ""}, "https://us-central1-aiplatform.googleapis.com/v1/projects/test-project/locations/us-central1/endpoints/openapi")
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider.test.ts :: google-vertex-maas-provider > should pass custom fetch to openai-compatible provider
//
// Observed: the configured Fetch client carries the model request.
func TestTSPortMaaSProviderCustomFetch(t *testing.T) {
	p, tr := tsmProvider(t, MaaSConfig{Project: "test-project"})
	tsmChat(t, p, "test-model", nil)
	if len(tr.reqs) != 1 {
		t.Fatalf("custom Fetch client saw %d requests, want 1", len(tr.reqs))
	}
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider.test.ts :: google-vertex-maas-provider > should default Llama 4 max tokens without overriding explicit or other model settings
//
// TS applies the body transform to three bodies; the Go equivalent sends the
// three requests. TS max_tokens undefined is "no max tokens" in Go.
func TestTSPortMaaSProviderLlama4MaxTokens(t *testing.T) {
	sixtyFour := 64
	cases := []struct {
		model string
		opts  *provider.GenerateOptions
		want  interface{}
	}{
		{"meta/llama-4-scout-17b-16e-instruct-maas", nil, float64(8192)},
		{"meta/llama-4-maverick-17b-128e-instruct-maas", &provider.GenerateOptions{MaxTokens: &sixtyFour}, float64(64)},
		{"openai/gpt-oss-20b-maas", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.model, func(t *testing.T) {
			p, tr := tsmProvider(t, MaaSConfig{Project: "test-project"})
			tsmChat(t, p, c.model, c.opts)
			var body map[string]interface{}
			if err := json.Unmarshal(tr.bodies[0], &body); err != nil {
				t.Fatalf("body: %v", err)
			}
			if body["model"] != c.model {
				t.Fatalf("model = %v", body["model"])
			}
			if got := body["max_tokens"]; got != c.want {
				t.Fatalf("max_tokens = %v, want %v", got, c.want)
			}
		})
	}
}

// ---- node and edge wrappers ----

func tsmAuthAndHeaders(t *testing.T, cfg MaaSConfig, call *provider.GenerateOptions) *http.Request {
	t.Helper()
	cfg.BaseURL = "https://example.com/v1"
	p, tr := tsmProvider(t, cfg)
	tsmChat(t, p, "test-model", call)
	tr.url(t)
	return tr.reqs[0]
}

func tsmGeneratesAuthToken(t *testing.T) {
	t.Helper()
	calls := 0
	r := tsmAuthAndHeaders(t, MaaSConfig{Project: "test-project", AuthToken: func(context.Context) (string, error) { calls++; return "mock-auth-token", nil }}, nil)
	if r.Header.Get("Authorization") != "Bearer mock-auth-token" || calls != 1 {
		t.Fatalf("Authorization = %q, generator calls = %d", r.Header.Get("Authorization"), calls)
	}
	if r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("Content-Type = %q, want the request's own header preserved", r.Header.Get("Content-Type"))
	}
}

func tsmMergesHeaders(t *testing.T) {
	t.Helper()
	r := tsmAuthAndHeaders(t, MaaSConfig{Project: "test-project", Headers: StaticHeaders(map[string]string{"X-Custom": "header-value"})}, nil)
	if r.Header.Get("Authorization") != "Bearer mock-auth-token" || r.Header.Get("X-Custom") != "header-value" || r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers = %v", r.Header)
	}
}

func tsmAsyncHeaders(t *testing.T) {
	t.Helper()
	r := tsmAuthAndHeaders(t, MaaSConfig{Project: "test-project", Headers: func(context.Context) (map[string]string, error) {
		return map[string]string{"X-Async": "async-value"}, nil
	}}, nil)
	if r.Header.Get("X-Async") != "async-value" || r.Header.Get("Authorization") != "Bearer mock-auth-token" {
		t.Fatalf("headers = %v", r.Header)
	}
}

func tsmPreservesCallHeaders(t *testing.T) {
	t.Helper()
	r := tsmAuthAndHeaders(t, MaaSConfig{Project: "test-project"}, &provider.GenerateOptions{Headers: map[string]string{"X-Request-ID": "test-id", "X-Other": "kept"}})
	if r.Header.Get("X-Request-ID") != "test-id" || r.Header.Get("X-Other") != "kept" || r.Header.Get("Authorization") != "Bearer mock-auth-token" {
		t.Fatalf("headers = %v", r.Header)
	}
}

func tsmNoCredentialsToOtherOrigins(t *testing.T) {
	t.Helper()
	calls := 0
	p, tr := tsmProvider(t, MaaSConfig{
		BaseURL:   "https://example.com/v1",
		Project:   "test-project",
		Headers:   StaticHeaders(map[string]string{"X-Custom-Header": "custom-value"}),
		AuthToken: func(context.Context) (string, error) { calls++; return "mock-auth-token", nil },
	})
	if _, err := p.LanguageModel("test-model"); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://other.example/image.png", nil)
	req.Header.Set("Accept", "image/*")
	resp, err := p.provider.Client().HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	r := tr.reqs[0]
	if r.URL.String() != "https://other.example/image.png" || r.Header.Get("Accept") != "image/*" {
		t.Fatalf("request = %s %v", r.URL, r.Header)
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("X-Custom-Header") != "" || calls != 0 {
		t.Fatalf("foreign origin got Authorization = %q, X-Custom-Header = %q; token generator calls = %d", r.Header.Get("Authorization"), r.Header.Get("X-Custom-Header"), calls)
	}
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider-node.test.ts :: google-vertex-maas-provider-node > should generate auth token and add to request headers
func TestTSPortMaaSNodeGeneratesAuthToken(t *testing.T) { tsmGeneratesAuthToken(t) }

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider-node.test.ts :: google-vertex-maas-provider-node > should pass googleAuthOptions to createAuthTokenGenerator
//
// Go twin of googleAuthOptions is GoogleAuthOptions.TokenSource: the token
// comes from the options' source and is sent as the bearer token. The scopes
// value and the mocked generator's call arguments are not asserted.
func TestTSPortMaaSNodeGoogleAuthOptionsTokenSource(t *testing.T) {
	r := tsmAuthAndHeaders(t, MaaSConfig{Project: "test-project", GoogleAuthOptions: &GoogleAuthOptions{TokenSource: staticTokenSource("mock-auth-token")}}, nil)
	if got := r.Header.Get("Authorization"); got != "Bearer mock-auth-token" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider-node.test.ts :: google-vertex-maas-provider-node > should merge custom headers with auth header
func TestTSPortMaaSNodeMergesHeaders(t *testing.T) { tsmMergesHeaders(t) }

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider-node.test.ts :: google-vertex-maas-provider-node > should use custom fetch when provided
func TestTSPortMaaSNodeCustomFetch(t *testing.T) { tsmGeneratesAuthToken(t) }

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider-node.test.ts :: google-vertex-maas-provider-node > should handle async custom headers
func TestTSPortMaaSNodeAsyncHeaders(t *testing.T) { tsmAsyncHeaders(t) }

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider-node.test.ts :: google-vertex-maas-provider-node > should preserve headers from init parameter
//
// The TS init headers are the request's own; here the call headers. The TS
// User-Agent value is not asserted (Go adds its own tag to the user agent).
func TestTSPortMaaSNodePreservesCallHeaders(t *testing.T) { tsmPreservesCallHeaders(t) }

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider-node.test.ts :: google-vertex-maas-provider-node > should not send credentials or custom headers to other origins
//
// TS asserts the manual-redirect init on the forwarded request; Go does not
// expose the redirect mode of the underlying client and it is not asserted.
func TestTSPortMaaSNodeNoCredentialsToOtherOrigins(t *testing.T) { tsmNoCredentialsToOtherOrigins(t) }

// TS: packages/google-vertex/src/maas/edge/google-vertex-maas-provider-edge.test.ts :: google-vertex-maas-provider-edge > should generate auth token and add to request headers
func TestTSPortMaaSEdgeGeneratesAuthToken(t *testing.T) { tsmGeneratesAuthToken(t) }

// TS: packages/google-vertex/src/maas/edge/google-vertex-maas-provider-edge.test.ts :: google-vertex-maas-provider-edge > should merge custom headers with auth header
func TestTSPortMaaSEdgeMergesHeaders(t *testing.T) { tsmMergesHeaders(t) }

// TS: packages/google-vertex/src/maas/edge/google-vertex-maas-provider-edge.test.ts :: google-vertex-maas-provider-edge > should use custom fetch when provided
func TestTSPortMaaSEdgeCustomFetch(t *testing.T) { tsmGeneratesAuthToken(t) }

// TS: packages/google-vertex/src/maas/edge/google-vertex-maas-provider-edge.test.ts :: google-vertex-maas-provider-edge > should handle async custom headers
func TestTSPortMaaSEdgeAsyncHeaders(t *testing.T) { tsmAsyncHeaders(t) }

// TS: packages/google-vertex/src/maas/edge/google-vertex-maas-provider-edge.test.ts :: google-vertex-maas-provider-edge > should preserve headers from init parameter
func TestTSPortMaaSEdgePreservesCallHeaders(t *testing.T) { tsmPreservesCallHeaders(t) }

// TS: packages/google-vertex/src/maas/edge/google-vertex-maas-provider-edge.test.ts :: google-vertex-maas-provider-edge > should not send credentials or custom headers to other origins
func TestTSPortMaaSEdgeNoCredentialsToOtherOrigins(t *testing.T) { tsmNoCredentialsToOtherOrigins(t) }

// Failure twin of the auth wrapper: an AuthToken error fails the call and
// nothing is sent (not a TS case; guards the helper above).
func TestTSPortMaaSAuthTokenFailureSendsNothing(t *testing.T) {
	p, tr := tsmProvider(t, MaaSConfig{Project: "p", AuthToken: func(context.Context) (string, error) { return "", errors.New("boom") }})
	m, _ := p.LanguageModel("test-model")
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if err == nil || !strings.Contains(err.Error(), "boom") || len(tr.reqs) != 0 {
		t.Fatalf("err = %v, requests = %d", err, len(tr.reqs))
	}
}

// TS: packages/google-vertex/src/maas/google-vertex-maas-provider-node.test.ts :: google-vertex-maas-provider-node > should export default googleVertexMaas instance
//
// TS asserts the export is defined and a function; the Go default instance is
// a non-nil provider named vertex.maas.
func TestTSPortMaaSNodeDefaultInstance(t *testing.T) {
	if VertexMaaS == nil || VertexMaaS.Name() != "vertex.maas" {
		t.Fatalf("VertexMaaS = %v", VertexMaaS)
	}
}

// TS: packages/google-vertex/src/maas/edge/google-vertex-maas-provider-edge.test.ts :: google-vertex-maas-provider-edge > should export default googleVertexMaas instance
func TestTSPortMaaSEdgeDefaultInstance(t *testing.T) {
	if VertexMaaS == nil || VertexMaaS.Name() != "vertex.maas" {
		t.Fatalf("VertexMaaS = %v", VertexMaaS)
	}
}
