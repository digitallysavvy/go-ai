package xai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"golang.org/x/oauth2"
)

// Go has one xAI entry point (New) for the TS base provider and its node and
// edge wrappers, which only wire an auth fetch into the base provider. The
// observable is the request a model sends through Config.HTTPClient (the
// fetch twin). Assertions on vi.mock constructor arguments and call counts
// (createOpenAICompatible, createAuthTokenGenerator, generateAuthToken
// arguments, googleAuthOptions, googleCredentials) are proposed N/A.

type tsxRec struct {
	mu     sync.Mutex
	reqs   []*http.Request
	bodies []string
}

func (r *tsxRec) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(req.Body)
	_ = req.Body.Close()
	r.mu.Lock()
	r.reqs = append(r.reqs, req.Clone(context.Background()))
	r.bodies = append(r.bodies, string(raw))
	r.mu.Unlock()
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Request: req,
		Body: io.NopCloser(strings.NewReader(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))}, nil
}

func tsxSend(t *testing.T, cfg Config) (*tsxRec, *Provider) {
	t.Helper()
	t.Setenv("GOOGLE_VERTEX_PROJECT", "")
	t.Setenv("GOOGLE_VERTEX_LOCATION", "")
	rec := &tsxRec{}
	cfg.HTTPClient = &http.Client{Transport: rec}
	if cfg.AccessToken == "" && cfg.AuthToken == nil && cfg.TokenSource == nil {
		cfg.AccessToken = "mock-auth-token"
	}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.LanguageModel(ModelGrok41FastReasoning)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if len(rec.reqs) != 1 {
		t.Fatalf("requests = %d", len(rec.reqs))
	}
	return rec, p
}

func tsxURLCase(t *testing.T, cfg Config, wantBase string) {
	t.Helper()
	rec, p := tsxSend(t, cfg)
	if p.Name() != "googleVertex.xai" {
		t.Fatalf("Name() = %q", p.Name())
	}
	if got, want := rec.reqs[0].URL.String(), wantBase+"/chat/completions"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/xai/google-vertex-xai-provider.test.ts :: google-vertex-xai-provider > should create a provider with correct base URL for global location
//
// The TS snapshot also pins the OpenAI-compatible knobs; those are asserted
// by the configure-behaviour port below, the usage port and the supported-URL
// and reasoning_effort cites.
func TestTSPortXaiProviderGlobalBaseURL(t *testing.T) {
	tsxURLCase(t, Config{Project: "test-project", Location: "global"}, "https://aiplatform.googleapis.com/v1/projects/test-project/locations/global/endpoints/openapi")
}

// TS: packages/google-vertex/src/xai/google-vertex-xai-provider.test.ts :: google-vertex-xai-provider > should create a provider with correct base URL for regional location
//
// The TS expected host is the global one (aiplatform.googleapis.com) with the
// regional location only in the path; Go matches.
func TestTSPortXaiProviderRegionalBaseURL(t *testing.T) {
	tsxURLCase(t, Config{Project: "test-project", Location: "us-central1"}, "https://aiplatform.googleapis.com/v1/projects/test-project/locations/us-central1/endpoints/openapi")
}

// TS: packages/google-vertex/src/xai/google-vertex-xai-provider.test.ts :: google-vertex-xai-provider > should configure OpenAI-compatible behavior for Vertex Grok
//
// Mocked createOpenAICompatible config in TS; observed here: provider name,
// base URL, structured output support, and include_usage on streaming
// requests. convertUsage, supportedUrls and transformRequestBody are
// asserted by the usage, supported-URL and reasoning_effort cites.
func TestTSPortXaiProviderConfiguresOpenAICompatibleBehavior(t *testing.T) {
	rec, p := tsxSend(t, Config{Project: "test-project", Location: "global"})
	if p.Name() != "googleVertex.xai" {
		t.Fatalf("Name() = %q", p.Name())
	}
	if got, want := rec.reqs[0].URL.String(), "https://aiplatform.googleapis.com/v1/projects/test-project/locations/global/endpoints/openapi/chat/completions"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
	m, _ := p.LanguageModel(ModelGrok41FastReasoning)
	if !m.SupportsStructuredOutput() {
		t.Fatal("supportsStructuredOutputs must be true")
	}
	s, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if err == nil {
		_ = s.Close()
	}
	last := rec.bodies[len(rec.bodies)-1]
	if !strings.Contains(last, `"stream_options":{"include_usage":true}`) {
		t.Fatalf("stream request body lacks include_usage: %s", last)
	}
}

func tsxGeneratesAuthToken(t *testing.T) {
	t.Helper()
	calls := 0
	rec, _ := tsxSend(t, Config{Project: "test-project", BaseURL: "https://example.com", AuthToken: func(context.Context) (string, error) { calls++; return "mock-auth-token", nil }})
	r := rec.reqs[0]
	if r.Header.Get("Authorization") != "Bearer mock-auth-token" || r.Header.Get("Content-Type") != "application/json" || r.Method != http.MethodPost || calls != 1 {
		t.Fatalf("Authorization = %q, Content-Type = %q, method = %s, generator calls = %d", r.Header.Get("Authorization"), r.Header.Get("Content-Type"), r.Method, calls)
	}
}

func tsxMergesHeaders(t *testing.T) {
	t.Helper()
	rec, _ := tsxSend(t, Config{Project: "test-project", BaseURL: "https://example.com", Headers: map[string]string{"X-Custom": "header-value"}})
	r := rec.reqs[0]
	if r.Header.Get("Authorization") != "Bearer mock-auth-token" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Custom") != "header-value" {
		t.Fatalf("headers = %v", r.Header)
	}
}

func tsxCustomFetch(t *testing.T) {
	t.Helper()
	rec, _ := tsxSend(t, Config{Project: "test-project", BaseURL: "https://example.com"})
	if len(rec.reqs) != 1 || rec.reqs[0].Header.Get("Authorization") != "Bearer mock-auth-token" {
		t.Fatalf("custom fetch saw %d requests, Authorization = %q", len(rec.reqs), rec.reqs[0].Header.Get("Authorization"))
	}
}

// TS: packages/google-vertex/src/xai/google-vertex-xai-provider-node.test.ts :: google-vertex-xai-provider-node > should generate auth token and add to request headers
func TestTSPortXaiNodeGeneratesAuthToken(t *testing.T) { tsxGeneratesAuthToken(t) }

// TS: packages/google-vertex/src/xai/google-vertex-xai-provider-node.test.ts :: google-vertex-xai-provider-node > should merge custom headers with auth header
func TestTSPortXaiNodeMergesHeaders(t *testing.T) { tsxMergesHeaders(t) }

// TS: packages/google-vertex/src/xai/google-vertex-xai-provider-node.test.ts :: google-vertex-xai-provider-node > should use custom fetch when provided
func TestTSPortXaiNodeCustomFetch(t *testing.T) { tsxCustomFetch(t) }

// TS: packages/google-vertex/src/xai/google-vertex-xai-provider-node.test.ts :: google-vertex-xai-provider-node > should pass googleAuthOptions to createAuthTokenGenerator
//
// Go twin of googleAuthOptions is TokenSource; the token it yields is the
// bearer. The scopes value and the mocked generator's arguments are not
// asserted.
func TestTSPortXaiNodeGoogleAuthOptionsTokenSource(t *testing.T) {
	rec, _ := tsxSend(t, Config{Project: "test-project", BaseURL: "https://example.com", TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "mock-auth-token"})})
	if got := rec.reqs[0].Header.Get("Authorization"); got != "Bearer mock-auth-token" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/google-vertex/src/xai/edge/google-vertex-xai-provider-edge.test.ts :: google-vertex-xai-provider-edge > should generate auth token and add to request headers
func TestTSPortXaiEdgeGeneratesAuthToken(t *testing.T) { tsxGeneratesAuthToken(t) }

// TS: packages/google-vertex/src/xai/edge/google-vertex-xai-provider-edge.test.ts :: google-vertex-xai-provider-edge > should merge custom headers with auth header
func TestTSPortXaiEdgeMergesHeaders(t *testing.T) { tsxMergesHeaders(t) }

// TS: packages/google-vertex/src/xai/edge/google-vertex-xai-provider-edge.test.ts :: google-vertex-xai-provider-edge > should use custom fetch when provided
func TestTSPortXaiEdgeCustomFetch(t *testing.T) { tsxCustomFetch(t) }
