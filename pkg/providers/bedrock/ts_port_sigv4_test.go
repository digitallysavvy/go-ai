package bedrock

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts.
//
// TS createSigV4FetchFunction / createApiKeyFetchFunction are standalone fetch
// wrappers around aws4fetch (mocked in TS). Go has no standalone wrapper: the
// same decisions are made by Provider.authenticateRequest and applyRequestHeaders
// on every request the provider builds, so each case is driven through
// DoGenerate with a capturing http.RoundTripper. Differences common to all
// cases:
//   - TS mocks AwsV4Signer and asserts the mock's fixed headers; Go runs the
//     real signer, so x-amz-date is checked by shape and authorization by its
//     "AWS4-HMAC-SHA256 Credential=<access key id>/<date>/<region>/<service>/aws4_request" prefix.
//   - There is no seam for the signing time (AWSSigner.SignRequest calls
//     time.Now); a fixed-time signature comparison is therefore not possible.
//   - The user agent text is checked by the "ai-sdk-amazon-bedrock/" prefix
//     (TS pins version 0.0.0-test and the runtime string testenv).
//   - TS init.headers (Content-Type, Custom-Header, ...) are the provider's
//     Headers option in Go; the content type is the request's own.

// tsfFakeSecret builds a fake secret access key from parts (AGENTS.md mock
// credentials rule). Generated test fixture, not a credential.
func tsfFakeSecret() string { return "wJalrXUtnFEMI/" + "K7MDENG/bPxRfiCYEXAMPLEKEY" }

// AWS documented example access key id (the one allowed literal).
const tsfAccessKeyID = "AKIAIOSFODNN7EXAMPLE"

type tsfCapture struct {
	calls  int
	url    string
	header http.Header
	body   []byte
}

func (c *tsfCapture) RoundTrip(req *http.Request) (*http.Response, error) {
	c.calls++
	c.url = req.URL.Scheme + "://" + req.URL.Host + req.URL.RequestURI()
	c.header = req.Header.Clone()
	if req.Body != nil {
		c.body, _ = io.ReadAll(req.Body)
	}
	return nil, errors.New("captured")
}

func tsfCall(t *testing.T, cfg Config) (*tsfCapture, error) {
	t.Helper()
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	c := &tsfCapture{}
	cfg.HTTPClient = &http.Client{Transport: c}
	m, err := New(cfg).LanguageModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	return c, err
}

var tsfAmzDate = regexp.MustCompile(`^\d{8}T\d{6}Z$`)

func tsfSigV4Config() Config {
	return Config{Region: "us-west-2", AWSAccessKeyID: tsfAccessKeyID, AWSSecretAccessKey: tsfFakeSecret()}
}

func TestTSPortSigV4Fetch(t *testing.T) {
	// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should handle a POST request with a string body and merge signed headers including user-agent
	t.Run("string body merge signed headers", func(t *testing.T) {
		cfg := tsfSigV4Config()
		cfg.SessionToken = "FAKE-test-session-token"
		cfg.Headers = map[string]string{"Custom-Header": "value"}
		c, _ := tsfCall(t, cfg)
		h := c.header
		if h.Get("Content-Type") != "application/json" || h.Get("Custom-Header") != "value" {
			t.Fatalf("headers = %v", h)
		}
		if _, ok := h["Empty-Header"]; ok {
			t.Fatalf("empty-header present: %v", h)
		}
		if !tsfAmzDate.MatchString(h.Get("X-Amz-Date")) {
			t.Fatalf("x-amz-date = %q", h.Get("X-Amz-Date"))
		}
		if !strings.HasPrefix(h.Get("Authorization"), "AWS4-HMAC-SHA256 Credential="+tsfAccessKeyID+"/") {
			t.Fatalf("authorization = %q", h.Get("Authorization"))
		}
		if h.Get("X-Amz-Security-Token") != "FAKE-test-session-token" {
			t.Fatalf("security token = %q", h.Get("X-Amz-Security-Token"))
		}
		if !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("user-agent = %q", h.Get("User-Agent"))
		}
		// TS: the body is left unmodified for a string body. Go builds the body itself; the assertion made is that
		// the signed body is the request body (non-empty JSON object) the transport received.
		if len(c.body) == 0 || c.body[0] != '{' {
			t.Fatalf("body = %q", c.body)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should correctly handle async credential providers
	t.Run("async credential provider", func(t *testing.T) {
		cfg := Config{Region: "us-east-1", CredentialProvider: func(context.Context) (Credentials, error) {
			return Credentials{AccessKeyID: "async-access-key", SecretAccessKey: "async-secret-key", SessionToken: "async-session-token"}, nil
		}}
		c, _ := tsfCall(t, cfg)
		h := c.header
		if !tsfAmzDate.MatchString(h.Get("X-Amz-Date")) ||
			!strings.HasPrefix(h.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=async-access-key/") ||
			h.Get("X-Amz-Security-Token") != "async-session-token" || h.Get("Content-Type") != "application/json" {
			t.Fatalf("headers = %v", h)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should handle async credential providers that reject
	t.Run("credential provider rejects", func(t *testing.T) {
		cfg := Config{Region: "us-east-1", CredentialProvider: func(context.Context) (Credentials, error) {
			return Credentials{}, errors.New("Failed to get credentials")
		}}
		c, err := tsfCall(t, cfg)
		if err == nil || !strings.Contains(err.Error(), "Failed to get credentials") {
			t.Fatalf("err = %v", err)
		}
		if c.calls != 0 {
			t.Fatalf("transport called %d times, want 0", c.calls)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should use default service name "bedrock" when no service parameter is provided
	t.Run("default service name", func(t *testing.T) {
		// TS reads the mocked signer's constructor option service; Go exposes it as the credential scope of the
		// signed Authorization header (region us-west-2 as in the TS credentials).
		c, _ := tsfCall(t, tsfSigV4Config())
		if auth := c.header.Get("Authorization"); !strings.Contains(auth, "/us-west-2/bedrock/aws4_request") {
			t.Fatalf("authorization = %q", auth)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should send non-ASCII header values without signing them
	t.Run("non-ASCII header sent but not signed", func(t *testing.T) {
		cfg := tsfSigV4Config()
		cfg.Headers = map[string]string{"x-ascii": "plain", "x-title": "Example · App"}
		c, _ := tsfCall(t, cfg)
		h := c.header
		// TS pins the exact signed list [user-agent, x-ascii]; the Go signer also signs content-type, host and
		// x-amz-date, so the assertion is made on membership: x-ascii and user-agent signed, x-title not.
		auth := h.Get("Authorization")
		i := strings.Index(auth, "SignedHeaders=")
		if i < 0 {
			t.Fatalf("authorization = %q", auth)
		}
		signed := strings.SplitN(auth[i+len("SignedHeaders="):], ",", 2)[0]
		set := map[string]bool{}
		for _, n := range strings.Split(signed, ";") {
			set[n] = true
		}
		if !set["x-ascii"] || !set["user-agent"] || set["x-title"] {
			t.Fatalf("signed headers = %q", signed)
		}
		if h.Get("x-ascii") != "plain" || h.Get("x-title") != "Example · App" {
			t.Fatalf("headers = %v", h)
		}
	})
}

func TestTSPortAPIKeyFetch(t *testing.T) {
	apiKeyConfig := func(key string, headers map[string]string) Config {
		return Config{Region: "us-east-1", APIKey: key, Headers: headers}
	}
	// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createApiKeyFetchFunction > should add Authorization header with Bearer token and user-agent
	t.Run("bearer and user agent", func(t *testing.T) {
		c, _ := tsfCall(t, apiKeyConfig("test-api-key-123", nil))
		h := c.header
		if h.Get("Content-Type") != "application/json" || h.Get("Authorization") != "Bearer test-api-key-123" ||
			!strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("headers = %v", h)
		}
		if h.Get("X-Amz-Date") != "" {
			t.Fatalf("api key request must not be signed: %v", h)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createApiKeyFetchFunction > should merge Authorization header with existing headers
	t.Run("merge with existing headers", func(t *testing.T) {
		c, _ := tsfCall(t, apiKeyConfig("test-api-key-456", map[string]string{"Custom-Header": "custom-value", "X-Request-ID": "req-123"}))
		h := c.header
		if h.Get("Content-Type") != "application/json" || h.Get("Custom-Header") != "custom-value" || h.Get("X-Request-Id") != "req-123" ||
			h.Get("Authorization") != "Bearer test-api-key-456" || !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("headers = %v", h)
		}
	})
	// Go idiom: the TS expectation keeps both 'Authorization' (new) and 'authorization' (old) because JS object keys differ
	// by case; an HTTP header map has one Authorization, which is the API key's.
	// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createApiKeyFetchFunction > should override existing Authorization header
	t.Run("override existing Authorization", func(t *testing.T) {
		c, _ := tsfCall(t, apiKeyConfig("test-api-key-override", map[string]string{"Authorization": "Bearer old-token"}))
		h := c.header
		if got := h.Values("Authorization"); len(got) != 1 || got[0] != "Bearer test-api-key-override" ||
			h.Get("Content-Type") != "application/json" || !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("headers = %v", h)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createApiKeyFetchFunction > should work when no headers are provided
	t.Run("no custom headers", func(t *testing.T) {
		c, _ := tsfCall(t, apiKeyConfig("test-api-key-no-headers", nil))
		h := c.header
		if h.Get("Authorization") != "Bearer test-api-key-no-headers" || !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("headers = %v", h)
		}
	})
}
