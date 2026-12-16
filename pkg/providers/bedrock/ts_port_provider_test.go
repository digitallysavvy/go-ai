package bedrock

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts.
//
// TS mocks every model class, both fetch factories and loadSetting, and asserts
// constructor-call arguments (config.baseUrl(), config.headers()) and the
// fetch factory that was chosen (vi.mock call assertions). Go has no injectable
// constructors, so each case asserts what the provider's model sends through a
// capturing http.RoundTripper (tsfCapture): the request URL prefix, headers and
// authentication. The TS mocked `loadSetting` returning 'us-east-1' is a Go
// Region option / environment (t.Setenv); environment variables read through the
// TS loadOptionalSetting mock are the real environment variables here.

func tsvEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	for _, k := range []string{"AWS_BEARER_TOKEN_BEDROCK", "AWS_REGION", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_BEDROCK_RUNTIME",
		"AWS_ENDPOINT_URL_BEDROCK_AGENT_RUNTIME", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"} {
		t.Setenv(k, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func tsvChatRequest(t *testing.T, cfg Config, modelID string) (*tsfCapture, string) {
	t.Helper()
	c := &tsfCapture{}
	cfg.HTTPClient = &http.Client{Transport: c}
	m, err := New(cfg).LanguageModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	return c, c.url
}

func TestTSPortAmazonBedrockProvider(t *testing.T) {
	const m = "anthropic.claude-v2"
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > should create a provider instance with default options
	t.Run("default options", func(t *testing.T) {
		tsvEnv(t, nil)
		c, u := tsvChatRequest(t, Config{Region: "us-east-1", APIKey: "k"}, m)
		if !strings.HasPrefix(u, "https://bedrock-runtime.us-east-1.amazonaws.com/model/"+m+"/") || !strings.HasPrefix(c.header.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("url = %q headers = %v", u, c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > should create a provider instance with custom options
	t.Run("custom options", func(t *testing.T) {
		tsvEnv(t, nil)
		c, u := tsvChatRequest(t, Config{Region: "eu-west-1", APIKey: "k", BaseURL: "https://custom.url", Headers: map[string]string{"custom-header": "value"}}, m)
		if !strings.HasPrefix(u, "https://custom.url/model/") || c.header.Get("custom-header") != "value" || !strings.HasPrefix(c.header.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("url = %q headers = %v", u, c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > resolves the Bedrock Runtime endpoint for %s
	t.Run("endpoint per partition region", func(t *testing.T) {
		for _, tc := range [][2]string{{"cn-north-1", "amazonaws.com.cn"}, {"us-gov-west-1", "amazonaws.com"}, {"us-iso-east-1", "c2s.ic.gov"},
			{"us-isob-east-1", "sc2s.sgov.gov"}, {"eu-isoe-west-1", "cloud.adc-e.uk"}, {"us-isof-south-1", "csp.hci.ic.gov"}, {"eusc-de-east-1", "amazonaws.eu"}} {
			tsvEnv(t, nil)
			_, u := tsvChatRequest(t, Config{Region: tc[0], APIKey: "k"}, m)
			if !strings.HasPrefix(u, "https://bedrock-runtime."+tc[0]+"."+tc[1]+"/model/") {
				t.Fatalf("%s: url = %q", tc[0], u)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > uses an explicit base URL without loading a region
	t.Run("explicit base URL without region", func(t *testing.T) {
		tsvEnv(t, map[string]string{"AWS_ENDPOINT_URL_BEDROCK_RUNTIME": "https://runtime.example.com", "AWS_ENDPOINT_URL": "https://global.example.com"})
		_, u := tsvChatRequest(t, Config{APIKey: "test-api-key", BaseURL: "https://explicit.example.com/"}, m)
		if !strings.HasPrefix(u, "https://explicit.example.com/model/") {
			t.Fatalf("url = %q", u)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > prefers the service-specific Bedrock Runtime endpoint over the global endpoint
	t.Run("service endpoint over global", func(t *testing.T) {
		tsvEnv(t, map[string]string{"AWS_ENDPOINT_URL_BEDROCK_RUNTIME": "https://runtime.example.com/", "AWS_ENDPOINT_URL": "https://global.example.com"})
		_, u := tsvChatRequest(t, Config{APIKey: "test-api-key"}, m)
		if !strings.HasPrefix(u, "https://runtime.example.com/model/") {
			t.Fatalf("url = %q", u)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > uses the global endpoint override when no service-specific endpoint is set
	t.Run("global endpoint override", func(t *testing.T) {
		tsvEnv(t, map[string]string{"AWS_ENDPOINT_URL": "https://global.example.com/"})
		_, u := tsvChatRequest(t, Config{APIKey: "test-api-key"}, m)
		if !strings.HasPrefix(u, "https://global.example.com/model/") {
			t.Fatalf("url = %q", u)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > should accept a credentialProvider in options
	t.Run("credentialProvider accepted", func(t *testing.T) {
		tsvEnv(t, nil)
		cp := func(context.Context) (Credentials, error) {
			return Credentials{AccessKeyID: "dynamic-access-key", SecretAccessKey: "dynamic-secret-key", SessionToken: "dynamic-session-token"}, nil
		}
		c, u := tsvChatRequest(t, Config{Region: "us-east-1", CredentialProvider: cp}, m)
		if !strings.HasPrefix(u, "https://bedrock-runtime.us-east-1.amazonaws.com/model/") || !strings.HasPrefix(c.header.Get("User-Agent"), "ai-sdk-amazon-bedrock/") ||
			!strings.HasPrefix(c.header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=dynamic-access-key/") {
			t.Fatalf("url = %q headers = %v", u, c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > should prioritize credentialProvider over static credentials
	t.Run("credentialProvider over static credentials", func(t *testing.T) {
		tsvEnv(t, nil)
		cp := func(context.Context) (Credentials, error) {
			return Credentials{AccessKeyID: "dynamic-access-key", SecretAccessKey: "dynamic-secret-key", SessionToken: "dynamic-session-token"}, nil
		}
		c, _ := tsvChatRequest(t, Config{Region: "us-east-1", AWSAccessKeyID: "static-access-key", AWSSecretAccessKey: "static-secret-key", SessionToken: "static-session-token", CredentialProvider: cp}, m)
		// TS asserts only that the model is created with the model id; the precedence is asserted here on the wire.
		if !strings.HasPrefix(c.header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=dynamic-access-key/") || c.header.Get("X-Amz-Security-Token") != "dynamic-session-token" {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should use API key when provided in options
	t.Run("API key from options", func(t *testing.T) {
		tsvEnv(t, nil)
		c, u := tsvChatRequest(t, Config{Region: "us-east-1", APIKey: "test-api-key"}, m)
		if c.header.Get("Authorization") != "Bearer test-api-key" || c.header.Get("X-Amz-Date") != "" ||
			!strings.HasPrefix(u, "https://bedrock-runtime.us-east-1.amazonaws.com/model/"+m+"/") || !strings.HasPrefix(c.header.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("url = %q headers = %v", u, c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should use API key from environment variable
	t.Run("API key from environment", func(t *testing.T) {
		tsvEnv(t, map[string]string{"AWS_BEARER_TOKEN_BEDROCK": "env-api-key"})
		c, _ := tsvChatRequest(t, Config{Region: "us-east-1"}, m)
		if c.header.Get("Authorization") != "Bearer env-api-key" || c.header.Get("X-Amz-Date") != "" {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should prioritize options.apiKey over environment variable
	t.Run("options API key over environment", func(t *testing.T) {
		tsvEnv(t, map[string]string{"AWS_BEARER_TOKEN_BEDROCK": "env-api-key"})
		c, _ := tsvChatRequest(t, Config{Region: "us-east-1", APIKey: "options-api-key"}, m)
		if c.header.Get("Authorization") != "Bearer options-api-key" {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should fall back to SigV4 when no API key provided
	t.Run("fall back to SigV4", func(t *testing.T) {
		tsvEnv(t, nil)
		c, _ := tsvChatRequest(t, Config{Region: "us-east-1", AWSAccessKeyID: "test-access-key", AWSSecretAccessKey: "test-secret-key"}, m)
		if !strings.HasPrefix(c.header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-access-key/") {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should pass custom fetch function to API key authentication
	t.Run("custom HTTP client with API key", func(t *testing.T) {
		tsvEnv(t, nil)
		c, _ := tsvChatRequest(t, Config{Region: "us-east-1", APIKey: "test-api-key"}, m)
		// TS fetch = Go HTTPClient (tsvChatRequest installs the capturing transport as the client).
		if c.calls != 1 || c.header.Get("Authorization") != "Bearer test-api-key" {
			t.Fatalf("calls = %d headers = %v", c.calls, c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should pass custom fetch function to SigV4 authentication
	t.Run("custom HTTP client with SigV4", func(t *testing.T) {
		tsvEnv(t, nil)
		c, _ := tsvChatRequest(t, Config{Region: "us-east-1", AWSAccessKeyID: "test-access-key", AWSSecretAccessKey: "test-secret-key"}, m)
		if c.calls != 1 || c.header.Get("X-Amz-Date") == "" {
			t.Fatalf("calls = %d headers = %v", c.calls, c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should work with embedding models when using API key
	t.Run("embedding model with API key", func(t *testing.T) {
		tsvEnv(t, nil)
		c := &tsfCapture{}
		mdl, err := New(Config{Region: "us-east-1", APIKey: "test-api-key", Headers: map[string]string{"custom-header": "value"}, HTTPClient: &http.Client{Transport: c}}).EmbeddingModel("amazon.titan-embed-text-v1")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = mdl.DoEmbed(context.Background(), "hi", nil)
		if mdl.ModelID() != "amazon.titan-embed-text-v1" || c.header.Get("custom-header") != "value" || !strings.HasPrefix(c.header.Get("User-Agent"), "ai-sdk-amazon-bedrock/") || c.header.Get("Authorization") != "Bearer test-api-key" {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should work with image models when using API key
	t.Run("image model with API key", func(t *testing.T) {
		tsvEnv(t, nil)
		c := &tsfCapture{}
		mdl, err := New(Config{Region: "us-east-1", APIKey: "test-api-key", Headers: map[string]string{"custom-header": "value"}, HTTPClient: &http.Client{Transport: c}}).ImageModel("amazon.titan-image-generator")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = mdl.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"})
		if mdl.ModelID() != "amazon.titan-image-generator" || c.header.Get("custom-header") != "value" || !strings.HasPrefix(c.header.Get("User-Agent"), "ai-sdk-amazon-bedrock/") || c.header.Get("Authorization") != "Bearer test-api-key" {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should maintain backward compatibility with existing SigV4 authentication
	t.Run("SigV4 backward compatibility", func(t *testing.T) {
		tsvEnv(t, nil)
		c, u := tsvChatRequest(t, Config{Region: "eu-west-1", AWSAccessKeyID: "test-access-key", AWSSecretAccessKey: "test-secret-key", SessionToken: "test-session-token"}, m)
		if !strings.HasPrefix(u, "https://bedrock-runtime.eu-west-1.amazonaws.com/model/"+m+"/") || !strings.HasPrefix(c.header.Get("Authorization"), "AWS4-HMAC-SHA256 ") || c.header.Get("X-Amz-Security-Token") != "test-session-token" {
			t.Fatalf("url = %q headers = %v", u, c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > does not use AWS_SESSION_TOKEN from env when both access keys are passed as options
	t.Run("env session token ignored with option keys", func(t *testing.T) {
		tsvEnv(t, map[string]string{"AWS_SESSION_TOKEN": "env-session-token-should-not-be-used"})
		c, _ := tsvChatRequest(t, Config{Region: "us-east-1", AWSAccessKeyID: "from-options-ak", AWSSecretAccessKey: "from-options-sk"}, m)
		if !strings.HasPrefix(c.header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=from-options-ak/") || c.header.Get("X-Amz-Security-Token") != "" {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > uses options.sessionToken when both access keys are passed as options
	t.Run("option session token", func(t *testing.T) {
		tsvEnv(t, nil)
		c, _ := tsvChatRequest(t, Config{Region: "us-east-1", AWSAccessKeyID: "from-options-ak", AWSSecretAccessKey: "from-options-sk", SessionToken: "explicit-session"}, m)
		if c.header.Get("X-Amz-Security-Token") != "explicit-session" {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > API Key Authentication > should work with credential provider when no API key is provided
	t.Run("credential provider without API key", func(t *testing.T) {
		tsvEnv(t, nil)
		cp := func(context.Context) (Credentials, error) {
			return Credentials{AccessKeyID: "dynamic-access-key", SecretAccessKey: "dynamic-secret-key", SessionToken: "dynamic-session-token"}, nil
		}
		c, _ := tsvChatRequest(t, Config{Region: "us-east-1", CredentialProvider: cp}, m)
		if !strings.HasPrefix(c.header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=dynamic-access-key/") || strings.HasPrefix(c.header.Get("Authorization"), "Bearer") {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > should pass headers to embedding model
	t.Run("headers to embedding model", func(t *testing.T) {
		tsvEnv(t, nil)
		c := &tsfCapture{}
		mdl, err := New(Config{Region: "us-east-1", APIKey: "k", Headers: map[string]string{"custom-header": "value"}, HTTPClient: &http.Client{Transport: c}}).EmbeddingModel("amazon.titan-embed-text-v1")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = mdl.DoEmbed(context.Background(), "hi", nil)
		if c.header.Get("custom-header") != "value" || !strings.HasPrefix(c.header.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("headers = %v", c.header)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > uses a separate service-specific endpoint for Bedrock Agent Runtime
	t.Run("agent runtime service endpoint", func(t *testing.T) {
		tsvEnv(t, map[string]string{"AWS_ENDPOINT_URL_BEDROCK_RUNTIME": "https://runtime.example.com", "AWS_ENDPOINT_URL_BEDROCK_AGENT_RUNTIME": "https://agent-runtime.example.com"})
		c := &tsfCapture{}
		mdl, err := New(Config{Region: "us-east-1", APIKey: "k", HTTPClient: &http.Client{Transport: c}}).RerankingModel("amazon.rerank-v1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = mdl.DoRerank(context.Background(), &provider.RerankOptions{Documents: []string{"a"}, Query: "q"})
		if !strings.HasPrefix(c.url, "https://agent-runtime.example.com/") {
			t.Fatalf("url = %q", c.url)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > createAmazonBedrock > resolves the Bedrock Agent Runtime endpoint for a non-standard AWS partition
	t.Run("agent runtime partition endpoint", func(t *testing.T) {
		tsvEnv(t, nil)
		c := &tsfCapture{}
		mdl, err := New(Config{Region: "eu-isoe-west-1", APIKey: "k", HTTPClient: &http.Client{Transport: c}}).RerankingModel("amazon.rerank-v1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = mdl.DoRerank(context.Background(), &provider.RerankOptions{Documents: []string{"a"}, Query: "q"})
		if !strings.HasPrefix(c.url, "https://bedrock-agent-runtime.eu-isoe-west-1.cloud.adc-e.uk/") {
			t.Fatalf("url = %q", c.url)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > provider methods > should create an embedding model
	t.Run("create embedding model", func(t *testing.T) {
		tsvEnv(t, nil)
		mdl, err := New(Config{Region: "us-east-1", APIKey: "k"}).EmbeddingModel("amazon.titan-embed-text-v1")
		if err != nil || mdl.ModelID() != "amazon.titan-embed-text-v1" {
			t.Fatalf("model = %v err = %v", mdl, err)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-provider.test.ts :: AmazonBedrockProvider > provider methods > should create an image model
	t.Run("create image model", func(t *testing.T) {
		tsvEnv(t, nil)
		mdl, err := New(Config{Region: "us-east-1", APIKey: "k"}).ImageModel("amazon.titan-image-generator")
		if err != nil || mdl.ModelID() != "amazon.titan-image-generator" {
			t.Fatalf("model = %v err = %v", mdl, err)
		}
	})
}
