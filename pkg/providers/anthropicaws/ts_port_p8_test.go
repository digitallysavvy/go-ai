package anthropicaws

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// p8Key builds a mock credential.
// Generated test fixture, not a credential. Built from parts so that no source literal matches a token pattern.
func p8Key(prefix, body string) string { return prefix + body }

const p8MessageJSON = `{"type":"message","id":"msg_123","model":"claude-sonnet-4-6","content":[{"type":"text","text":"Hi"}],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`

// p8Rec records every request it is sent (headers, body, URL) and answers
// with body as contentType.
type p8Rec struct {
	mu          sync.Mutex
	reqs        []*http.Request
	bodies      []string
	body        string
	contentType string
	err         error
}

func (r *p8Rec) RoundTrip(req *http.Request) (*http.Response, error) {
	var b []byte
	if req.Body != nil {
		b, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
	}
	r.mu.Lock()
	r.reqs = append(r.reqs, req.Clone(context.Background()))
	r.bodies = append(r.bodies, string(b))
	r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	body, ct := r.body, r.contentType
	if body == "" {
		body, ct = p8MessageJSON, "application/json"
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func (r *p8Rec) only(t *testing.T) (*http.Request, string) {
	t.Helper()
	if len(r.reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(r.reqs))
	}
	return r.reqs[0], r.bodies[0]
}

// p8DefaultEnv is the TS stubDefaultEnv.
func p8DefaultEnv(t *testing.T) {
	t.Setenv("AWS_REGION", "us-west-2")
	t.Setenv("ANTHROPIC_AWS_WORKSPACE_ID", "wrkspc_default")
	for _, k := range []string{"ANTHROPIC_AWS_API_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"} {
		t.Setenv(k, "")
	}
}

var p8Prompt = types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}}

func p8Generate(t *testing.T, cfg Config) (*p8Rec, error) {
	t.Helper()
	rec := &p8Rec{}
	cfg.HTTPClient = &http.Client{Transport: rec}
	p, err := New(cfg)
	if err != nil {
		return rec, err
	}
	m, err := p.LanguageModel("claude-sonnet-4-6")
	if err != nil {
		return rec, err
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: p8Prompt})
	return rec, err
}

// p8Transport is the provider's fetch wrapper (TS createSigV4FetchFunction /
// createApiKeyFetchFunction) over a recording base transport, for the
// endpoint http://example.com.
func p8Transport(t *testing.T, cfg Config) (http.RoundTripper, *p8Rec) {
	t.Helper()
	rec := &p8Rec{}
	cfg.HTTPClient = &http.Client{Transport: rec}
	cfg.BaseURL = "http://example.com"
	if cfg.Region == "" {
		cfg.Region = "us-west-2"
	}
	if cfg.WorkspaceID == "" {
		cfg.WorkspaceID = "wrkspc_test"
	}
	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p.transport, rec
}

func p8Request(t *testing.T, method, body string, headers map[string]string) *http.Request {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, "http://example.com", rd)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req
}

func p8SigV4Config() Config {
	return Config{AccessKeyID: p8Key("test-", "access-key"), SecretAccessKey: p8Key("test-", "secret")}
}

var p8AmzDate = regexp.MustCompile(`^\d{8}T\d{6}Z$`)

// The Go signer is real (TS mocks aws4fetch with fixed values), so the
// signature headers are checked for their form and credential, not a fixed
// value.
func p8AssertSigned(t *testing.T, req *http.Request, accessKey string) {
	t.Helper()
	if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "AWS4-HMAC-SHA256 Credential="+accessKey+"/") {
		t.Fatalf("authorization = %q", got)
	}
	if got := req.Header.Get("X-Amz-Date"); !p8AmzDate.MatchString(got) {
		t.Fatalf("x-amz-date = %q", got)
	}
}

func p8AssertUnsigned(t *testing.T, req *http.Request) {
	t.Helper()
	if got := req.Header.Get("Authorization"); got != "" {
		t.Fatalf("authorization = %q, want none", got)
	}
	if got := req.Header.Get("X-Amz-Date"); got != "" {
		t.Fatalf("x-amz-date = %q, want none", got)
	}
}

func TestP8TSSigV4FetchFunction(t *testing.T) {
	p8DefaultEnv(t)

	// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should handle a POST request with a string body and merge signed headers including user-agent
	t.Run("POST string body merges signed headers", func(t *testing.T) {
		cfg := p8SigV4Config()
		cfg.SessionToken = p8Key("test-", "session-token")
		tr, rec := p8Transport(t, cfg)
		req := p8Request(t, http.MethodPost, `{"test": "data"}`, map[string]string{"Content-Type": "application/json", "Custom-Header": "value"})
		if _, err := tr.RoundTrip(req); err != nil {
			t.Fatal(err)
		}
		got, body := rec.only(t)
		if got.Header.Get("content-type") != "application/json" || got.Header.Get("custom-header") != "value" {
			t.Fatalf("headers = %v", got.Header)
		}
		if _, ok := got.Header["Empty-Header"]; ok {
			t.Fatal("empty-header is set")
		}
		p8AssertSigned(t, got, "test-access-key")
		if got.Header.Get("x-amz-security-token") != "test-session-token" {
			t.Fatalf("x-amz-security-token = %q", got.Header.Get("x-amz-security-token"))
		}
		if body != `{"test": "data"}` {
			t.Fatalf("body = %q", body)
		}
		// The user-agent tag is added by the provider's HTTP client in Go
		// (see the provider-level "sends x-api-key header" case), not by
		// this transport.
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should correctly handle async credential providers
	t.Run("credential provider", func(t *testing.T) {
		tr, rec := p8Transport(t, Config{CredentialProvider: func(context.Context) (Credentials, error) {
			return Credentials{AccessKeyID: p8Key("async-", "access-key"), SecretAccessKey: p8Key("async-", "secret-key"), SessionToken: p8Key("async-", "session-token")}, nil
		}})
		if _, err := tr.RoundTrip(p8Request(t, http.MethodPost, `{"test": "async"}`, map[string]string{"Content-Type": "application/json"})); err != nil {
			t.Fatal(err)
		}
		got, _ := rec.only(t)
		p8AssertSigned(t, got, "async-access-key")
		if got.Header.Get("x-amz-security-token") != "async-session-token" || got.Header.Get("content-type") != "application/json" {
			t.Fatalf("headers = %v", got.Header)
		}
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should handle async credential providers that reject
	t.Run("credential provider that fails", func(t *testing.T) {
		tr, rec := p8Transport(t, Config{CredentialProvider: func(context.Context) (Credentials, error) {
			return Credentials{}, errors.New("Failed to get credentials")
		}})
		_, err := tr.RoundTrip(p8Request(t, http.MethodPost, `{"test": "data"}`, nil))
		if err == nil || !strings.Contains(err.Error(), "Failed to get credentials") {
			t.Fatalf("err = %v", err)
		}
		if len(rec.reqs) != 0 {
			t.Fatal("the underlying transport was called")
		}
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should send non-ASCII header values without signing them
	t.Run("non-ASCII header values are sent unsigned", func(t *testing.T) {
		tr, rec := p8Transport(t, p8SigV4Config())
		if _, err := tr.RoundTrip(p8Request(t, http.MethodPost, `{"test": "data"}`, map[string]string{"x-ascii": "plain", "x-title": "Example · App"})); err != nil {
			t.Fatal(err)
		}
		got, _ := rec.only(t)
		auth := got.Header.Get("Authorization")
		// TS checks the signer's header list ([user-agent, x-ascii]); Go
		// checks the SignedHeaders of the real signature.
		if !strings.Contains(auth, "x-ascii") || strings.Contains(auth, "x-title") {
			t.Fatalf("authorization = %q", auth)
		}
		if got.Header.Get("x-ascii") != "plain" || got.Header.Get("x-title") != "Example · App" {
			t.Fatalf("headers = %v", got.Header)
		}
	})
}

func TestP8TSAPIKeyFetchFunction(t *testing.T) {
	p8DefaultEnv(t)
	cases := []struct {
		name    string
		key     string
		method  string
		body    string
		headers map[string]string
		want    map[string]string
	}{
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createApiKeyFetchFunction > should add x-api-key header with user-agent
		{"adds x-api-key", "test-api-key-123", http.MethodPost, `{"test": "data"}`, map[string]string{"Content-Type": "application/json"},
			map[string]string{"content-type": "application/json", "x-api-key": "test-api-key-123"}},
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createApiKeyFetchFunction > should merge x-api-key header with existing headers
		{"merges", "test-api-key-456", http.MethodPost, `{"test": "data"}`, map[string]string{"Content-Type": "application/json", "Custom-Header": "custom-value", "X-Request-ID": "req-123"},
			map[string]string{"content-type": "application/json", "custom-header": "custom-value", "x-request-id": "req-123", "x-api-key": "test-api-key-456"}},
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createApiKeyFetchFunction > should work with GET requests
		{"GET", "test-api-key-get", http.MethodGet, "", map[string]string{"Accept": "application/json"},
			map[string]string{"accept": "application/json", "x-api-key": "test-api-key-get"}},
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createApiKeyFetchFunction > should work when no headers are provided
		{"no headers", "test-api-key-no-headers", http.MethodPost, `{"test": "data"}`, nil,
			map[string]string{"x-api-key": "test-api-key-no-headers"}},
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createApiKeyFetchFunction > should override existing x-api-key header
		{"overrides x-api-key", "test-api-key-override", http.MethodPost, `{"test": "data"}`, map[string]string{"Content-Type": "application/json", "x-api-key": "old-token"},
			map[string]string{"content-type": "application/json", "x-api-key": "test-api-key-override"}},
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createApiKeyFetchFunction > should preserve request body and other properties
		{"PUT keeps body", "test-api-key-preserve", http.MethodPut, `{"data":"test"}`, map[string]string{"Content-Type": "application/json"},
			map[string]string{"content-type": "application/json", "x-api-key": "test-api-key-preserve"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, rec := p8Transport(t, Config{APIKey: tc.key})
			if _, err := tr.RoundTrip(p8Request(t, tc.method, tc.body, tc.headers)); err != nil {
				t.Fatal(err)
			}
			got, body := rec.only(t)
			if got.Method != tc.method || got.URL.String() != "http://example.com" || body != tc.body {
				t.Fatalf("method %s url %s body %q", got.Method, got.URL, body)
			}
			if len(got.Header) != len(tc.want) {
				t.Fatalf("headers = %v, want %v", got.Header, tc.want)
			}
			for k, v := range tc.want {
				if got.Header.Get(k) != v {
					t.Fatalf("%s = %q, want %q (headers %v)", k, got.Header.Get(k), v, got.Header)
				}
			}
		})
	}
}

// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createApiKeyFetchFunction > should use default fetch when no custom fetch provided
func TestP8TSAPIKeyDefaultTransport(t *testing.T) {
	p8DefaultEnv(t)
	var key, ua string
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, ua = r.Header.Get("x-api-key"), r.Header.Get("User-Agent")
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, p8MessageJSON)
	}))
	defer srv.Close()
	p, err := New(Config{Region: "us-west-2", WorkspaceID: "wrkspc_test", APIKey: "test-api-key-default", BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := p.LanguageModel("claude-sonnet-4-6")
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: p8Prompt}); err != nil {
		t.Fatal(err)
	}
	if key != "test-api-key-default" || !strings.Contains(ua, "ai-sdk-anthropic-aws/") || len(body) == 0 {
		t.Fatalf("x-api-key %q user-agent %q body %q", key, ua, body)
	}
}

func TestP8TSAnthropicAwsProvider(t *testing.T) {
	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: createAnthropicAws > supports thread %s requests
	t.Run("threads", func(t *testing.T) {
		p8DefaultEnv(t)
		for _, typ := range []string{"create", "continue"} {
			thread := map[string]interface{}{"type": "create"}
			want := `{"type":"create"}`
			if typ == "continue" {
				thread = map[string]interface{}{"type": "continue", "previousMessageId": "msg_previous"}
				want = `{"previous_message_id":"msg_previous","type":"continue"}`
			}
			rec := &p8Rec{}
			p, err := New(Config{Region: "us-east-1", WorkspaceID: "wrkspc_test", APIKey: "test-api-key", HTTPClient: &http.Client{Transport: rec}})
			if err != nil {
				t.Fatal(err)
			}
			m, _ := p.LanguageModel("claude-sonnet-4-6")
			prompt := p8Prompt
			prompt.System = "Be concise."
			if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt,
				ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"thread": thread}}}); err != nil {
				t.Fatalf("%s: %v", typ, err)
			}
			req, raw := rec.only(t)
			if req.URL.String() != "https://aws-external-anthropic.us-east-1.api.aws/v1/messages" {
				t.Fatalf("url = %s", req.URL)
			}
			var body map[string]json.RawMessage
			_ = json.Unmarshal([]byte(raw), &body)
			var gotThread interface{}
			_ = json.Unmarshal(body["thread"], &gotThread)
			gotJSON, _ := json.Marshal(gotThread)
			if string(gotJSON) != want {
				t.Fatalf("%s: thread = %s, want %s", typ, gotJSON, want)
			}
			if !strings.Contains(req.Header.Get("anthropic-beta"), "message-threads-2026-08-12") || req.Header.Get("anthropic-workspace-id") != "wrkspc_test" {
				t.Fatalf("%s: headers = %v", typ, req.Header)
			}
			if _, has := body["system"]; typ == "continue" && has {
				t.Fatal("continue: body has system")
			}
		}
	})

	urlCases := []struct {
		name   string
		region string
		envReg string
		base   string
		want   string
	}{
		// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: createAnthropicAws > baseURL configuration > uses the default Claude Platform on AWS base URL with region templating
		{"default URL", "us-east-1", "us-west-2", "", "https://aws-external-anthropic.us-east-1.api.aws/v1/messages"},
		// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: createAnthropicAws > baseURL configuration > reads AWS_REGION from the environment when region option is omitted
		{"env region", "", "eu-west-1", "", "https://aws-external-anthropic.eu-west-1.api.aws/v1/messages"},
		// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: createAnthropicAws > baseURL configuration > prefers the baseURL option over the default template
		{"baseURL wins", "us-west-2", "us-west-2", "https://proxy.example.com/v1/", "https://proxy.example.com/v1/messages"},
	}
	for _, tc := range urlCases {
		t.Run(tc.name, func(t *testing.T) {
			p8DefaultEnv(t)
			t.Setenv("AWS_REGION", tc.envReg)
			rec, err := p8Generate(t, Config{Region: tc.region, WorkspaceID: "wrkspc_test", APIKey: "test-api-key", BaseURL: tc.base})
			if err != nil {
				t.Fatal(err)
			}
			if req, _ := rec.only(t); req.URL.String() != tc.want {
				t.Fatalf("url = %s, want %s", req.URL, tc.want)
			}
		})
	}

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - authentication > apiKey option > sends x-api-key header when apiKey is provided
	t.Run("apiKey option", func(t *testing.T) {
		p8DefaultEnv(t)
		key := p8Key("sk-", "aws-platform-key")
		rec, err := p8Generate(t, Config{Region: "us-west-2", WorkspaceID: "wrkspc_test", APIKey: key})
		if err != nil {
			t.Fatal(err)
		}
		req, _ := rec.only(t)
		if req.Header.Get("x-api-key") != key || req.Header.Get("Authorization") != "" {
			t.Fatalf("headers = %v", req.Header)
		}
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - authentication > apiKey option > reads apiKey from ANTHROPIC_AWS_API_KEY when option is omitted
	t.Run("apiKey from env", func(t *testing.T) {
		p8DefaultEnv(t)
		key := p8Key("sk-", "from-env")
		t.Setenv("ANTHROPIC_AWS_API_KEY", key)
		rec, err := p8Generate(t, Config{Region: "us-west-2", WorkspaceID: "wrkspc_test"})
		if err != nil {
			t.Fatal(err)
		}
		if req, _ := rec.only(t); req.Header.Get("x-api-key") != key {
			t.Fatalf("x-api-key = %q", req.Header.Get("x-api-key"))
		}
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - authentication > SigV4 path > signs requests with SigV4 when apiKey is not provided
	t.Run("SigV4 without apiKey", func(t *testing.T) {
		p8DefaultEnv(t)
		rec, err := p8Generate(t, Config{Region: "us-west-2", WorkspaceID: "wrkspc_test", AccessKeyID: "akid", SecretAccessKey: p8Key("sec", "ret")})
		if err != nil {
			t.Fatal(err)
		}
		req, _ := rec.only(t)
		p8AssertSigned(t, req, "akid")
		if req.Header.Get("x-api-key") != "" {
			t.Fatalf("x-api-key = %q", req.Header.Get("x-api-key"))
		}
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - authentication > SigV4 path > honors a credentialProvider for dynamic SigV4 credentials
	t.Run("credentialProvider", func(t *testing.T) {
		p8DefaultEnv(t)
		called := 0
		rec, err := p8Generate(t, Config{Region: "us-west-2", WorkspaceID: "wrkspc_test", CredentialProvider: func(context.Context) (Credentials, error) {
			called++
			return Credentials{AccessKeyID: "dynamic-akid", SecretAccessKey: p8Key("dynamic-", "secret"), SessionToken: p8Key("dynamic-", "session")}, nil
		}})
		if err != nil || called == 0 {
			t.Fatalf("err %v, provider calls %d", err, called)
		}
		req, _ := rec.only(t)
		p8AssertSigned(t, req, "dynamic-akid")
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - authentication > SigV4 path > throws a guided error when SigV4 credentials are missing
	t.Run("missing SigV4 credentials", func(t *testing.T) {
		p8DefaultEnv(t)
		rec, err := p8Generate(t, Config{Region: "us-west-2", WorkspaceID: "wrkspc_test"})
		if err == nil || !strings.Contains(err.Error(), "AWS SigV4 authentication requires AWS credentials") || len(rec.reqs) != 0 {
			t.Fatalf("err = %v (requests %d)", err, len(rec.reqs))
		}
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - authentication > SigV4 path > wraps credentialProvider rejections with a guided message
	t.Run("credentialProvider rejection", func(t *testing.T) {
		p8DefaultEnv(t)
		_, err := p8Generate(t, Config{Region: "us-west-2", WorkspaceID: "wrkspc_test", CredentialProvider: func(context.Context) (Credentials, error) {
			return Credentials{}, errors.New("STS denied")
		}})
		if err == nil || !strings.Contains(err.Error(), "AWS credential provider failed: STS denied") {
			t.Fatalf("err = %v", err)
		}
	})

	headerCases := []struct {
		name      string
		workspace string
		envWS     string
		extra     map[string]string
		want      map[string]string
	}{
		// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - workspaceId > sends the anthropic-version header on every request
		{"anthropic-version", "wrkspc_test", "wrkspc_default", nil, map[string]string{"anthropic-version": "2023-06-01"}},
		// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - workspaceId > sends the anthropic-workspace-id header on every request
		{"workspace header", "wrkspc_unique", "wrkspc_default", nil, map[string]string{"anthropic-workspace-id": "wrkspc_unique"}},
		// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - workspaceId > reads workspaceId from ANTHROPIC_AWS_WORKSPACE_ID when option is omitted
		{"workspace from env", "", "wrkspc_from_env", nil, map[string]string{"anthropic-workspace-id": "wrkspc_from_env"}},
		// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - headers > merges custom headers with the workspace-id header
		{"custom headers", "wrkspc_test", "wrkspc_default", map[string]string{"x-custom": "value"}, map[string]string{"anthropic-workspace-id": "wrkspc_test", "x-custom": "value"}},
	}
	for _, tc := range headerCases {
		t.Run(tc.name, func(t *testing.T) {
			p8DefaultEnv(t)
			t.Setenv("ANTHROPIC_AWS_WORKSPACE_ID", tc.envWS)
			rec, err := p8Generate(t, Config{Region: "us-west-2", WorkspaceID: tc.workspace, APIKey: "test-api-key", Headers: tc.extra})
			if err != nil {
				t.Fatal(err)
			}
			req, _ := rec.only(t)
			for k, v := range tc.want {
				if req.Header.Get(k) != v {
					t.Fatalf("%s = %q, want %q", k, req.Header.Get(k), v)
				}
			}
		})
	}

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - workspaceId > throws when workspaceId is not resolvable at request time
	t.Run("no workspace", func(t *testing.T) {
		p8DefaultEnv(t)
		t.Setenv("ANTHROPIC_AWS_WORKSPACE_ID", "")
		// Go: New fails (TS fails at the request); no request is sent.
		rec, err := p8Generate(t, Config{Region: "us-west-2", APIKey: "test-api-key"})
		if err == nil || !regexp.MustCompile(`(?i)workspace`).MatchString(err.Error()) || len(rec.reqs) != 0 {
			t.Fatalf("err = %v", err)
		}
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - region > throws when region is not resolvable at model creation time
	t.Run("no region", func(t *testing.T) {
		p8DefaultEnv(t)
		t.Setenv("AWS_REGION", "")
		// Go: New fails (TS: creating the model fails).
		_, err := New(Config{WorkspaceID: "wrkspc_test", APIKey: "test-api-key"})
		if err == nil || !regexp.MustCompile(`(?i)region`).MatchString(err.Error()) {
			t.Fatalf("err = %v", err)
		}
	})

	newProvider := func(t *testing.T) *Provider {
		p8DefaultEnv(t)
		p, err := New(Config{Region: "us-west-2", WorkspaceID: "wrkspc_test", APIKey: "test-api-key"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	supportedURL := func(t *testing.T, mediaType, url string) {
		m, _ := newProvider(t).LanguageModel("claude-sonnet-4-6")
		patterns := m.(interface{ SupportedURLs() map[string][]string }).SupportedURLs()[mediaType]
		if len(patterns) == 0 || !regexp.MustCompile(patterns[0]).MatchString(url) {
			t.Fatalf("%s patterns = %v", mediaType, patterns)
		}
	}
	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - supportedUrls > should support image/* URLs
	t.Run("supportedUrls image", func(t *testing.T) { supportedURL(t, "image/*", "https://example.com/image.png") })
	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - supportedUrls > should support application/pdf URLs
	t.Run("supportedUrls pdf", func(t *testing.T) { supportedURL(t, "application/pdf", "https://arxiv.org/pdf/2401.00001") })

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - model identity > sets the provider name to anthropic-aws.messages on the model
	t.Run("model provider name", func(t *testing.T) {
		m, _ := newProvider(t).LanguageModel("claude-sonnet-4-6")
		if m.Provider() != "anthropic-aws.messages" {
			t.Fatalf("provider = %q", m.Provider())
		}
	})
	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - model identity > throws NoSuchModelError when embeddingModel is invoked
	t.Run("embeddingModel", func(t *testing.T) {
		_, err := newProvider(t).EmbeddingModel("any-model-id")
		var nsm *providererrors.NoSuchModelError
		if !errors.As(err, &nsm) || !regexp.MustCompile(`(?i)no such embeddingModel`).MatchString(err.Error()) {
			t.Fatalf("err = %v", err)
		}
	})
	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - model identity > throws NoSuchModelError when imageModel is invoked
	t.Run("imageModel", func(t *testing.T) {
		_, err := newProvider(t).ImageModel("any-model-id")
		var nsm *providererrors.NoSuchModelError
		if !errors.As(err, &nsm) || !regexp.MustCompile(`(?i)no such imageModel`).MatchString(err.Error()) {
			t.Fatalf("err = %v", err)
		}
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - auth precedence > prefers the API-key path when both apiKey and AWS SigV4 creds are present
	t.Run("apiKey wins over SigV4", func(t *testing.T) {
		p8DefaultEnv(t)
		t.Setenv("AWS_ACCESS_KEY_ID", "should-be-ignored")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "should-be-ignored")
		key := p8Key("sk-", "aws-platform-key")
		rec, err := p8Generate(t, Config{Region: "us-west-2", WorkspaceID: "wrkspc_test", APIKey: key})
		if err != nil {
			t.Fatal(err)
		}
		req, _ := rec.only(t)
		if req.Header.Get("x-api-key") != key || req.Header.Get("Authorization") != "" || req.Header.Get("X-Amz-Date") != "" {
			t.Fatalf("headers = %v", req.Header)
		}
	})

	// TS: packages/anthropic-aws/src/anthropic-aws-provider.test.ts :: anthropicAws provider - streaming > forwards doStream through the SigV4 / api-key fetch wrapper and yields stream events
	t.Run("streaming", func(t *testing.T) {
		p8DefaultEnv(t)
		sse := strings.Join([]string{
			"event: message_start",
			`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-6","role":"assistant","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
			"", "event: content_block_start",
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			"", "event: content_block_delta",
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi"}}`,
			"", "event: content_block_stop",
			`data: {"type":"content_block_stop","index":0}`,
			"", "event: message_delta",
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":1}}`,
			"", "event: message_stop",
			`data: {"type":"message_stop"}`, "",
		}, "\n")
		rec := &p8Rec{body: sse, contentType: "text/event-stream"}
		p, err := New(Config{Region: "us-west-2", WorkspaceID: "wrkspc_test", APIKey: "test-api-key", HTTPClient: &http.Client{Transport: rec}})
		if err != nil {
			t.Fatal(err)
		}
		m, _ := p.LanguageModel("claude-sonnet-4-6")
		stream, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: p8Prompt})
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close() //nolint:errcheck
		parts, sawText := 0, false
		for {
			chunk, err := stream.Next()
			if err != nil {
				break
			}
			parts++
			sawText = sawText || (chunk.Type == provider.ChunkTypeText && chunk.Text == "Hi")
		}
		if parts == 0 || !sawText {
			t.Fatalf("parts %d, text delta %v", parts, sawText)
		}
		req, _ := rec.only(t)
		if req.Header.Get("anthropic-version") != "2023-06-01" || req.Header.Get("anthropic-workspace-id") != "wrkspc_test" || req.Header.Get("x-api-key") != "test-api-key" {
			t.Fatalf("headers = %v", req.Header)
		}
	})
}

func TestP8TSAnthropicAwsRegionValidation(t *testing.T) {
	// TS: packages/anthropic-aws/src/region-validation.test.ts :: ${name} region validation > rejects %j before fetching
	t.Run("rejects invalid regions", func(t *testing.T) {
		p8DefaultEnv(t)
		for _, region := range []string{"evil.example.com/#", "user@internal:8080/#", "us-east-1/../..", "us east 1", "", "region\n"} {
			if region == "" {
				// Go: an empty Region is unset and falls back to AWS_REGION
				// (TS rejects the empty string itself); with AWS_REGION unset
				// creation still fails on the region before any request.
				t.Setenv("AWS_REGION", "")
			} else {
				t.Setenv("AWS_REGION", "us-west-2")
			}
			rec, err := p8Generate(t, Config{Region: region, APIKey: "test-key", WorkspaceID: "test-workspace"})
			if len(rec.reqs) != 0 {
				t.Fatalf("%q: a request was sent", region)
			}
			var invalid *providererrors.InvalidArgumentError
			if region == "" {
				if err == nil || !strings.Contains(err.Error(), "region") {
					t.Fatalf("%q: err = %v", region, err)
				}
				continue
			}
			if !errors.As(err, &invalid) || invalid.Field != "region" {
				t.Fatalf("%q: err = %v, want InvalidArgumentError(region)", region, err)
			}
		}
	})

	// TS: packages/anthropic-aws/src/region-validation.test.ts :: ${name} region validation > uses the environment region
	t.Run("environment region", func(t *testing.T) {
		p8DefaultEnv(t)
		t.Setenv("AWS_REGION", "user@internal/#")
		rec, err := p8Generate(t, Config{APIKey: "test-key", WorkspaceID: "test-workspace"})
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Field != "region" || len(rec.reqs) != 0 {
			t.Fatalf("err = %v (requests %d)", err, len(rec.reqs))
		}
	})

	// TS: packages/anthropic-aws/src/region-validation.test.ts :: ${name} region validation > sends to a custom endpoint regardless of unused region %j
	t.Run("custom endpoint ignores the region", func(t *testing.T) {
		p8DefaultEnv(t)
		for _, region := range []string{"us-east-1", "not a region"} {
			rec := &p8Rec{err: errors.New("captured")}
			p, err := New(Config{Region: region, APIKey: "test-key", WorkspaceID: "test-workspace", BaseURL: "https://proxy.example/v1", HTTPClient: &http.Client{Transport: rec}})
			if err != nil {
				t.Fatalf("%q: %v", region, err)
			}
			m, _ := p.LanguageModel("test-model")
			_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: p8Prompt})
			if err == nil || !strings.Contains(err.Error(), "captured") {
				t.Fatalf("%q: err = %v", region, err)
			}
			if req, _ := rec.only(t); !strings.Contains(req.URL.String(), "https://proxy.example/v1") {
				t.Fatalf("%q: url = %s", region, req.URL)
			}
		}
	})
}
