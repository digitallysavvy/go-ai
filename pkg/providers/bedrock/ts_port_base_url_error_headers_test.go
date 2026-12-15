package bedrock

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of resolve-amazon-bedrock-base-url.test.ts, amazon-bedrock-error.test.ts
// and inject-fetch-headers.test.ts.

var tsbuEndpointEnv = []string{"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_BEDROCK_RUNTIME", "AWS_ENDPOINT_URL_BEDROCK_AGENT_RUNTIME"}

func tsbuClean(t *testing.T) {
	t.Helper()
	for _, k := range tsbuEndpointEnv {
		t.Setenv(k, "")
	}
}

func tsbuResolve(region, baseURL string) (string, error) {
	return ResolveAmazonBedrockBaseURL(ResolveBaseURLOptions{
		BaseURL: baseURL, Region: region, Service: "bedrock-runtime",
		ServiceEndpointURLEnvironmentVarName: "AWS_ENDPOINT_URL_BEDROCK_RUNTIME",
	})
}

func TestTSPortResolveBaseURL(t *testing.T) {
	// TS: packages/amazon-bedrock/src/resolve-amazon-bedrock-base-url.test.ts :: resolveAmazonBedrockBaseURL > generates the regional endpoint for a DNS-label region
	t.Run("regional endpoint", func(t *testing.T) {
		tsbuClean(t)
		if got, err := tsbuResolve("us-east-1", ""); err != nil || got != "https://bedrock-runtime.us-east-1.amazonaws.com" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
	// TS: packages/amazon-bedrock/src/resolve-amazon-bedrock-base-url.test.ts :: resolveAmazonBedrockBaseURL > uses the partition DNS suffix of the region
	t.Run("partition suffix", func(t *testing.T) {
		tsbuClean(t)
		for region, want := range map[string]string{
			"cn-north-1":     "https://bedrock-runtime.cn-north-1.amazonaws.com.cn",
			"us-iso-east-1":  "https://bedrock-runtime.us-iso-east-1.c2s.ic.gov",
			"eusc-de-east-1": "https://bedrock-runtime.eusc-de-east-1.amazonaws.eu",
		} {
			if got, err := tsbuResolve(region, ""); err != nil || got != want {
				t.Fatalf("%s: got %q, %v", region, got, err)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/resolve-amazon-bedrock-base-url.test.ts :: resolveAmazonBedrockBaseURL > prefers an explicit base URL over the generated endpoint
	t.Run("explicit base URL", func(t *testing.T) {
		tsbuClean(t)
		if got, err := tsbuResolve("us-east-1", "https://localhost:4566"); err != nil || got != "https://localhost:4566" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
	// TS: packages/amazon-bedrock/src/resolve-amazon-bedrock-base-url.test.ts :: resolveAmazonBedrockBaseURL > prefers the service endpoint environment variable over the generated endpoint
	t.Run("service endpoint env var", func(t *testing.T) {
		tsbuClean(t)
		t.Setenv("AWS_ENDPOINT_URL_BEDROCK_RUNTIME", "https://runtime.example.com/")
		if got, err := tsbuResolve("us-east-1", ""); err != nil || got != "https://runtime.example.com" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
	// TS: packages/amazon-bedrock/src/resolve-amazon-bedrock-base-url.test.ts :: resolveAmazonBedrockBaseURL > rejects region %j because it would rewrite the request host
	t.Run("rejects region that would rewrite the host", func(t *testing.T) {
		tsbuClean(t)
		// '' is an invalid region in TS; Go's ResolveBaseURLOptions.Region "" is the same single value here (the
		// resolver itself has no unset concept), so all six TS inputs are run.
		for _, region := range []string{"evil.example.com/#", "user@internal:8080/#", "169.254.169.254:80/x#", "us-east-1/../..", "us east 1", ""} {
			_, err := tsbuResolve(region, "")
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) || invalid.Field != "region" {
				t.Fatalf("region %q: error = %v", region, err)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/resolve-amazon-bedrock-base-url.test.ts :: resolveAmazonBedrockBaseURL > does not reject the region when an explicit endpoint is configured
	t.Run("unused region with AWS_ENDPOINT_URL", func(t *testing.T) {
		tsbuClean(t)
		t.Setenv("AWS_ENDPOINT_URL", "https://localhost:4566")
		if got, err := tsbuResolve("not a region", ""); err != nil || got != "https://localhost:4566" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
	// TS: packages/amazon-bedrock/src/resolve-amazon-bedrock-base-url.test.ts :: custom endpoints and agent runtime > does not validate an unused region with %s
	t.Run("unused region with endpoint env vars", func(t *testing.T) {
		for _, name := range []string{"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_BEDROCK_RUNTIME"} {
			tsbuClean(t)
			t.Setenv(name, "https://proxy.example/")
			if got, err := tsbuResolve("user@internal/#", ""); err != nil || got != "https://proxy.example" {
				t.Fatalf("%s: got %q, %v", name, got, err)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/resolve-amazon-bedrock-base-url.test.ts :: custom endpoints and agent runtime > validates the agent runtime region
	t.Run("agent runtime region validated", func(t *testing.T) {
		tsbuClean(t)
		_, err := ResolveAmazonBedrockBaseURL(ResolveBaseURLOptions{Region: "user@internal/#", Service: "bedrock-agent-runtime",
			ServiceEndpointURLEnvironmentVarName: "AWS_ENDPOINT_URL_BEDROCK_AGENT_RUNTIME"})
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestTSPortBedrockErrorHandler(t *testing.T) {
	msg := func(body string) string {
		e := bedrockAPIErrorText(400, "Bad Request", []byte(body), map[string]string{"content-type": "application/json"})
		return e.Message
	}
	// TS: packages/amazon-bedrock/src/amazon-bedrock-error.test.ts :: amazonBedrockFailedResponseHandler > preserves the provider message when the error type is omitted
	t.Run("message without type", func(t *testing.T) {
		if got := msg(`{"message":"boom"}`); got != "boom" {
			t.Fatalf("message = %q", got)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-error.test.ts :: amazonBedrockFailedResponseHandler > prefixes the provider message when the error type is present
	t.Run("message with type", func(t *testing.T) {
		if got := msg(`{"type":"ValidationException","message":"boom"}`); got != "ValidationException: boom" {
			t.Fatalf("message = %q", got)
		}
	})
}

type tsbuCapture struct{ req *http.Request }

func (c *tsbuCapture) RoundTrip(req *http.Request) (*http.Response, error) {
	c.req = req
	return nil, errors.New("captured")
}

func TestTSPortInjectFetchHeaders(t *testing.T) {
	call := func(t *testing.T, headers map[string]string) http.Header {
		t.Helper()
		c := &tsbuCapture{}
		m, err := New(Config{Region: "us-east-1", APIKey: "test-key", Headers: headers, HTTPClient: &http.Client{Transport: c}}).LanguageModel("test-model")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		if c.req == nil {
			t.Fatal("no request")
		}
		return c.req.Header
	}
	// Not a settling unit for 'should inject custom headers into fetch request': the TS input authorization 'Bearer token' is
	// not made here; the unchanged-input port is TestTSPortRedAuthorization (tag tsportred).
	t.Run("custom headers and user agent", func(t *testing.T) {
		// TS injectFetchHeaders is a test helper over a fetch; Go's counterpart is the provider's Headers option
		// sent with the request plus the ai-sdk-amazon-bedrock user agent. The user agent text is checked by prefix
		// (TS pins the version 0.0.0-test and the runtime string 'testenv').
		// The TS input also carries authorization 'Bearer token'; Go's provider sets the Authorization header itself
		// (the API key wins over a custom header), so that input and its assertion are not made.
		h := call(t, map[string]string{"x-custom-header": "custom-value"})
		if h.Get("x-custom-header") != "custom-value" || !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("headers = %v", h)
		}
	})
	// TS: packages/amazon-bedrock/src/inject-fetch-headers.test.ts :: injectFetchHeaders > should merge custom headers with existing headers
	t.Run("merge with existing headers", func(t *testing.T) {
		// The existing header of TS ('Content-Type: application/json') is the request's own content type in Go.
		h := call(t, map[string]string{"x-custom-header": "custom-value"})
		if h.Get("Content-Type") != "application/json" || h.Get("x-custom-header") != "custom-value" || !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("headers = %v", h)
		}
	})
}
