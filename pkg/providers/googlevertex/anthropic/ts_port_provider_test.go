package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"golang.org/x/oauth2"
)

// Go has one entry point (New) for what TS splits into the provider, the node
// wrapper (google-auth-library) and the edge wrapper (hand-written JWT). The
// TS wrapper tests assert, through vi.mock of the wrapped provider, the
// headers function the wrapper builds. The Go observable is the request: the
// Authorization header (from AuthToken, TokenSource or ADC) and the merged
// custom headers. Constructor-mock assertions (googleAuthOptions,
// googleCredentials, constructor call counts) are proposed N/A.

type tsapRec struct {
	mu     sync.Mutex
	reqs   []*http.Request
	bodies []map[string]interface{}
}

func (r *tsapRec) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(req.Body)
	_ = req.Body.Close()
	var body map[string]interface{}
	_ = json.Unmarshal(raw, &body)
	r.mu.Lock()
	r.reqs = append(r.reqs, req.Clone(context.Background()))
	r.bodies = append(r.bodies, body)
	r.mu.Unlock()
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Request: req,
		Body: io.NopCloser(strings.NewReader(`{"id":"msg","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))}, nil
}

func tsapModel(t *testing.T, opts Options, modelID string) (provider.LanguageModel, *tsapRec) {
	t.Helper()
	t.Setenv("GOOGLE_VERTEX_PROJECT", "")
	t.Setenv("GOOGLE_VERTEX_LOCATION", "")
	rec := &tsapRec{}
	opts.HTTPClient = &http.Client{Transport: rec}
	if opts.AuthToken == nil && opts.TokenSource == nil {
		opts.AuthToken = func(context.Context) (string, error) { return "mock-auth-token", nil }
	}
	m, err := New(opts).LanguageModel(modelID)
	if err != nil {
		t.Fatalf("LanguageModel: %v", err)
	}
	return m, rec
}

func tsapGenerate(m provider.LanguageModel, rf *provider.ResponseFormat) error {
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ResponseFormat: rf})
	return err
}

func tsapSend(t *testing.T, opts Options) *tsapRec {
	t.Helper()
	m, rec := tsapModel(t, opts, "claude-sonnet-4-6")
	if err := tsapGenerate(m, nil); err != nil {
		t.Fatal(err)
	}
	return rec
}

func tsapTestOptions() Options { return Options{Project: "test-project", Location: "us-east5"} }

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should create a language model with default settings
//
// TS asserts the mocked constructor config: baseURL path, provider name, a
// headers object, buildRequestUrl and transformRequestBody functions, and
// supportsNativeStructuredOutput / supportsStrictTools false. Observed here:
// the request URL, Provider(), the request-body transform (anthropic_version
// added, model removed) and that no native output_config is sent without an
// opt-in (the strict-tool half is covered by TestVertexAnthropicStrictToolWarningAndOmission).
func TestTSPortAnthropicProviderDefaultSettings(t *testing.T) {
	opts := tsapTestOptions()
	opts.Location = "test-location"
	m, rec := tsapModel(t, opts, "test-model-id")
	if m.Provider() != "googleVertex.anthropic.messages" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	if err := tsapGenerate(m, &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object"}}); err != nil {
		t.Fatal(err)
	}
	if got, want := rec.reqs[0].URL.String(), "https://test-location-aiplatform.googleapis.com/v1/projects/test-project/locations/test-location/publishers/anthropic/models/test-model-id:rawPredict"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
	b := rec.bodies[0]
	if b["anthropic_version"] != "vertex-2023-10-16" {
		t.Fatalf("anthropic_version = %v", b["anthropic_version"])
	}
	if _, ok := b["model"]; ok {
		t.Fatal("model must be removed from the body")
	}
	if _, ok := b["output_config"]; ok {
		t.Fatal("native structured output sent without an opt-in")
	}
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should gate the native-output opt-in by Vertex model support: %s
//
// The opt-in is observed in the request body: output_config.format is sent
// exactly for the models TS marks supported. supportsStrictTools false is
// covered by TestVertexAnthropicStrictToolWarningAndOmission.
func TestTSPortAnthropicProviderGatesNativeOutputByModel(t *testing.T) {
	cases := []struct {
		id        string
		supported bool
	}{
		{"claude-opus-4-5@20251101", true}, {"claude-sonnet-4-5@20250929", true}, {"claude-haiku-4-5@20251001", true},
		{"claude-sonnet-4-6", true}, {"claude-opus-4-8", true}, {"claude-opus-5", true}, {"claude-opus-5-5", true},
		{"claude-fable-5-1", true}, {"claude-fable-5-2", true}, {"claude-sonnet-6", true}, {"claude-sonnet-5", true},
		{"claude-sonnet-5-5", true}, {"claude-haiku-5-5", true}, {"claude-fable-5", true},
		{"claude-sonnet-4-5-20250929", false}, {"claude-3-5-sonnet-v2@20241022", false}, {"claude-opus-4-1@20250805", false},
		{"claude-opus-4@20250514", false}, {"claude-sonnet-4@20250514", false}, {"claude-3-7-sonnet@20250219", false},
		{"custom-deployment", false},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			opts := Options{BaseURL: "https://vertex.example.test", SupportsNativeStructuredOutput: true}
			m, rec := tsapModel(t, opts, c.id)
			if err := tsapGenerate(m, &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}, "additionalProperties": false}}); err != nil {
				t.Fatal(err)
			}
			if _, native := rec.bodies[0]["output_config"]; native != c.supported {
				t.Fatalf("native output sent = %v, want %v (body %v)", native, c.supported, rec.bodies[0])
			}
		})
	}
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should keep native output disabled without an opt-in (%s)
//
// TS runs undefined and false; Go has only the bool, so only false (the
// unset value) is run.
func TestTSPortAnthropicProviderNativeOutputDisabledWithoutOptIn(t *testing.T) {
	m, rec := tsapModel(t, Options{BaseURL: "https://vertex.example.test", SupportsNativeStructuredOutput: false}, "claude-sonnet-4-6")
	if err := tsapGenerate(m, &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object"}}); err != nil {
		t.Fatal(err)
	}
	if _, native := rec.bodies[0]["output_config"]; native {
		t.Fatal("native output sent without an opt-in")
	}
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should pass baseURL to the model when created
func TestTSPortAnthropicProviderPassesBaseURL(t *testing.T) {
	rec := tsapSend(t, Options{Project: "test-project", BaseURL: "https://custom-url.com"})
	if got, want := rec.reqs[0].URL.String(), "https://custom-url.com/claude-sonnet-4-6:rawPredict"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should throw NoSuchModelError for textEmbeddingModel
//
// Go returns the error instead of throwing.
func TestTSPortAnthropicProviderEmbeddingNoSuchModel(t *testing.T) {
	_, err := New(Options{Project: "test-project"}).EmbeddingModel("invalid-model-id")
	var nsm *providererrors.NoSuchModelError
	if !errors.As(err, &nsm) {
		t.Fatalf("err = %v (%T), want *NoSuchModelError", err, err)
	}
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should include googleVertexAnthropicTools (subset of anthropicTools)
//
// The TS provider.tools identity (toBe) is not expressible; the exported tools
// value is the one set. Property presence is asserted by struct field name,
// and absence of the code execution tools by the field list.
func TestTSPortAnthropicProviderToolsSubset(t *testing.T) {
	ty := reflect.TypeOf(GoogleVertexAnthropicTools)
	have := map[string]bool{}
	for i := 0; i < ty.NumField(); i++ {
		have[ty.Field(i).Name] = true
	}
	for _, name := range []string{"Bash20241022", "Bash20250124", "TextEditor20241022", "TextEditor20250124", "TextEditor20250429", "TextEditor20250728",
		"Computer20241022", "WebSearch20250305", "ToolSearchRegex20251119", "ToolSearchBm25_20251119"} {
		if !have[name] {
			t.Errorf("tools lack %s", name)
		}
	}
	for name := range have {
		if strings.HasPrefix(name, "CodeExecution") {
			t.Errorf("tools must not include %s", name)
		}
	}
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should pass custom headers to the model constructor
//
// TS compares the constructor config headers; observed here: the custom
// header reaches the request.
func TestTSPortAnthropicProviderCustomHeaders(t *testing.T) {
	opts := tsapTestOptions()
	opts.Headers = map[string]string{"Custom-Header": "custom-value"}
	rec := tsapSend(t, opts)
	if got := rec.reqs[0].Header.Get("Custom-Header"); got != "custom-value" {
		t.Fatalf("Custom-Header = %q", got)
	}
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should create a Google Vertex Anthropic provider instance with custom settings
//
// TS asserts the instance is a function with languageModel; the Go
// equivalent is a usable provider whose LanguageModel returns a model.
func TestTSPortAnthropicProviderCustomSettingsInstance(t *testing.T) {
	p := New(Options{Project: "custom-project", Location: "custom-location", BaseURL: "https://custom.base.url", Headers: map[string]string{"Custom-Header": "value"}})
	if p == nil {
		t.Fatal("provider is nil")
	}
	if m, err := p.LanguageModel("claude-sonnet-4-6"); err != nil || m == nil {
		t.Fatalf("LanguageModel = %v, %v", m, err)
	}
}

func tsapURLCase(t *testing.T, location, wantHost string) {
	t.Helper()
	m, rec := tsapModel(t, Options{Project: "test-project", Location: location}, "test-model-id")
	if m.Provider() != "googleVertex.anthropic.messages" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	if err := tsapGenerate(m, nil); err != nil {
		t.Fatal(err)
	}
	want := "https://" + wantHost + "/v1/projects/test-project/locations/" + location + "/publishers/anthropic/models/test-model-id:rawPredict"
	if got := rec.reqs[0].URL.String(); got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should use correct URL for global location
func TestTSPortAnthropicProviderGlobalURL(t *testing.T) {
	tsapURLCase(t, "global", "aiplatform.googleapis.com")
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should use region-prefixed URL for non-global locations
func TestTSPortAnthropicProviderRegionURL(t *testing.T) {
	tsapURLCase(t, "us-east5", "us-east5-aiplatform.googleapis.com")
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should use multi-region URL for eu location
//
// The TS inline snapshot also pins mock-function shapes and headers {}; the
// URL, provider name and the two false capability flags (see the default
// settings port) are what is asserted.
func TestTSPortAnthropicProviderEUURL(t *testing.T) {
	tsapURLCase(t, "eu", "aiplatform.eu.rep.googleapis.com")
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should use multi-region URL for us location
func TestTSPortAnthropicProviderUSURL(t *testing.T) {
	tsapURLCase(t, "us", "aiplatform.us.rep.googleapis.com")
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts :: google-vertex-anthropic-provider > should support combining tools with structured outputs (inherited from Anthropic)
//
// The only TS assertion is the provider name on the constructed model.
func TestTSPortAnthropicProviderToolsWithStructuredOutputsProviderName(t *testing.T) {
	m, _ := tsapModel(t, Options{Project: "test-project", Location: "us-east5"}, "claude-3-5-sonnet-v2@20241022")
	if m.Provider() != "googleVertex.anthropic.messages" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
}

// ---- node and edge wrappers ----

type tsapTokenSource struct{ token string }

func (s tsapTokenSource) Token() (*oauth2.Token, error) {
	return &oauth2.Token{AccessToken: s.token}, nil
}

func tsapDefaultHeaders(t *testing.T, opts Options) {
	t.Helper()
	opts.Project = "test-project"
	opts.Location = "us-east5"
	rec := tsapSend(t, opts)
	if got := rec.reqs[0].Header.Get("Authorization"); got != "Bearer mock-auth-token" {
		t.Fatalf("Authorization = %q", got)
	}
}

func tsapCustomHeaders(t *testing.T) {
	t.Helper()
	opts := tsapTestOptions()
	opts.Headers = map[string]string{"Custom-Header": "custom-value"}
	rec := tsapSend(t, opts)
	r := rec.reqs[0]
	if r.Header.Get("Authorization") != "Bearer mock-auth-token" || r.Header.Get("Custom-Header") != "custom-value" {
		t.Fatalf("Authorization = %q, Custom-Header = %q", r.Header.Get("Authorization"), r.Header.Get("Custom-Header"))
	}
}

func tsapCustomTokenSkipsDefault(t *testing.T) {
	t.Helper()
	calls := 0
	opts := tsapTestOptions()
	opts.AuthToken = func(context.Context) (string, error) { calls++; return "custom-token", nil }
	rec := tsapSend(t, opts)
	if got := rec.reqs[0].Header.Get("Authorization"); got != "Bearer custom-token" || calls != 1 {
		t.Fatalf("Authorization = %q, generator calls = %d", got, calls)
	}
}

func tsapCustomTokenMergesHeaders(t *testing.T) {
	t.Helper()
	opts := tsapTestOptions()
	opts.AuthToken = func(context.Context) (string, error) { return "custom-token", nil }
	opts.Headers = map[string]string{"Custom-Header": "custom-value"}
	rec := tsapSend(t, opts)
	r := rec.reqs[0]
	if r.Header.Get("Authorization") != "Bearer custom-token" || r.Header.Get("Custom-Header") != "custom-value" {
		t.Fatalf("Authorization = %q, Custom-Header = %q", r.Header.Get("Authorization"), r.Header.Get("Custom-Header"))
	}
}

func tsapTokenEachResolution(t *testing.T) {
	t.Helper()
	calls := 0
	opts := tsapTestOptions()
	opts.AuthToken = func(context.Context) (string, error) { calls++; return "token-" + string(rune('0'+calls)), nil }
	m, rec := tsapModel(t, opts, "claude-sonnet-4-6")
	for i := 0; i < 2; i++ {
		if err := tsapGenerate(m, nil); err != nil {
			t.Fatal(err)
		}
	}
	if rec.reqs[0].Header.Get("Authorization") != "Bearer token-1" || rec.reqs[1].Header.Get("Authorization") != "Bearer token-2" || calls != 2 {
		t.Fatalf("Authorization = %q, %q; generator calls = %d", rec.reqs[0].Header.Get("Authorization"), rec.reqs[1].Header.Get("Authorization"), calls)
	}
}

func tsapTokenErrorPropagates(t *testing.T) {
	t.Helper()
	opts := tsapTestOptions()
	opts.AuthToken = func(context.Context) (string, error) { return "", errors.New("token mint failed") }
	m, rec := tsapModel(t, opts, "claude-sonnet-4-6")
	err := tsapGenerate(m, nil)
	if err == nil || !strings.Contains(err.Error(), "token mint failed") || len(rec.reqs) != 0 {
		t.Fatalf("err = %v, requests = %d", err, len(rec.reqs))
	}
}

func tsapUserAuthorizationWins(t *testing.T) {
	t.Helper()
	opts := tsapTestOptions()
	opts.AuthToken = func(context.Context) (string, error) { return "custom-token", nil }
	opts.Headers = map[string]string{"Authorization": "Bearer user-override"}
	rec := tsapSend(t, opts)
	if got := rec.reqs[0].Header.Get("Authorization"); got != "Bearer user-override" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider-node.test.ts :: google-vertex-anthropic-provider-node > default headers function should return auth token
func TestTSPortAnthropicNodeDefaultHeaders(t *testing.T) {
	tsapDefaultHeaders(t, Options{TokenSource: tsapTokenSource{"mock-auth-token"}})
}

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider-node.test.ts :: google-vertex-anthropic-provider-node > should use custom headers in addition to auth token when provided
//
// Static header map instead of the TS async headers function.
func TestTSPortAnthropicNodeCustomHeaders(t *testing.T) { tsapCustomHeaders(t) }

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider-node.test.ts :: google-vertex-anthropic-provider-node > uses custom generateAuthToken when provided and skips the default
func TestTSPortAnthropicNodeCustomTokenSkipsDefault(t *testing.T) { tsapCustomTokenSkipsDefault(t) }

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider-node.test.ts :: google-vertex-anthropic-provider-node > merges custom generateAuthToken with user-provided headers
func TestTSPortAnthropicNodeCustomTokenMergesHeaders(t *testing.T) { tsapCustomTokenMergesHeaders(t) }

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider-node.test.ts :: google-vertex-anthropic-provider-node > invokes custom generateAuthToken on each headers resolution
func TestTSPortAnthropicNodeTokenEachResolution(t *testing.T) { tsapTokenEachResolution(t) }

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider-node.test.ts :: google-vertex-anthropic-provider-node > propagates errors thrown from custom generateAuthToken
func TestTSPortAnthropicNodeTokenErrorPropagates(t *testing.T) { tsapTokenErrorPropagates(t) }

// TS: packages/google-vertex/src/anthropic/google-vertex-anthropic-provider-node.test.ts :: google-vertex-anthropic-provider-node > user-provided Authorization in headers overrides the generated token
func TestTSPortAnthropicNodeUserAuthorizationWins(t *testing.T) { tsapUserAuthorizationWins(t) }

// TS: packages/google-vertex/src/anthropic/edge/google-vertex-anthropic-provider-edge.test.ts :: google-vertex-anthropic-provider-edge > default headers function should return auth token
func TestTSPortAnthropicEdgeDefaultHeaders(t *testing.T) {
	tsapDefaultHeaders(t, Options{AuthToken: func(context.Context) (string, error) { return "mock-auth-token", nil }})
}

// TS: packages/google-vertex/src/anthropic/edge/google-vertex-anthropic-provider-edge.test.ts :: google-vertex-anthropic-provider-edge > should use custom headers in addition to auth token when provided
func TestTSPortAnthropicEdgeCustomHeaders(t *testing.T) { tsapCustomHeaders(t) }

// TS: packages/google-vertex/src/anthropic/edge/google-vertex-anthropic-provider-edge.test.ts :: google-vertex-anthropic-provider-edge > should use edge auth token generator
//
// TS asserts the mocked generateAuthToken is called when headers resolve; Go
// twin: the token generator is called and its token is sent.
func TestTSPortAnthropicEdgeUsesTokenGenerator(t *testing.T) { tsapCustomTokenSkipsDefault(t) }

// TS: packages/google-vertex/src/anthropic/edge/google-vertex-anthropic-provider-edge.test.ts :: google-vertex-anthropic-provider-edge > uses custom generateAuthToken when provided and skips the default
func TestTSPortAnthropicEdgeCustomTokenSkipsDefault(t *testing.T) { tsapCustomTokenSkipsDefault(t) }

// TS: packages/google-vertex/src/anthropic/edge/google-vertex-anthropic-provider-edge.test.ts :: google-vertex-anthropic-provider-edge > merges custom generateAuthToken with user-provided headers
func TestTSPortAnthropicEdgeCustomTokenMergesHeaders(t *testing.T) { tsapCustomTokenMergesHeaders(t) }

// TS: packages/google-vertex/src/anthropic/edge/google-vertex-anthropic-provider-edge.test.ts :: google-vertex-anthropic-provider-edge > invokes custom generateAuthToken on each headers resolution
func TestTSPortAnthropicEdgeTokenEachResolution(t *testing.T) { tsapTokenEachResolution(t) }

// TS: packages/google-vertex/src/anthropic/edge/google-vertex-anthropic-provider-edge.test.ts :: google-vertex-anthropic-provider-edge > propagates errors thrown from custom generateAuthToken
func TestTSPortAnthropicEdgeTokenErrorPropagates(t *testing.T) { tsapTokenErrorPropagates(t) }

// TS: packages/google-vertex/src/anthropic/edge/google-vertex-anthropic-provider-edge.test.ts :: google-vertex-anthropic-provider-edge > user-provided Authorization in headers overrides the generated token
func TestTSPortAnthropicEdgeUserAuthorizationWins(t *testing.T) { tsapUserAuthorizationWins(t) }
