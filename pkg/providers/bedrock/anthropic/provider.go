// Package anthropic implements the Bedrock-Anthropic provider: the native
// Anthropic Messages API surfaced through AWS Bedrock's InvokeModel /
// InvokeModelWithResponseStream endpoints (as opposed to the Bedrock Converse
// API used by pkg/providers/bedrock).
//
// This is a thin wrapper around pkg/providers/anthropic.LanguageModel, mirroring
// pkg/providers/googlevertex/anthropic and TS createAmazonBedrockAnthropic
// (amazon-bedrock-anthropic-provider.ts): the Bedrock-specific request/response
// transforms are supplied via anthropic.Config's Transform* hooks so that the
// shared Anthropic prompt converter, capability table and streaming state
// machine are reused as-is. This also fixes a review finding in the previous
// standalone implementation: in-prompt system messages were silently dropped
// whenever Prompt.System was also set, and converter betas/warnings were
// never propagated (see the wg_b2_system_prompt_test.go proof).
package anthropic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	anthropicprovider "github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	anthropictools "github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
	bedrock "github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
)

const (
	// AnthropicVersion is the Bedrock Anthropic API version, sent as
	// anthropic_version in the request body (Bedrock does not use the
	// anthropic-version HTTP header).
	AnthropicVersion = "bedrock-2023-05-31"

	// providerName is reported by Name(), matching TS 'bedrock.anthropic.messages'.
	providerName = "bedrock.anthropic.messages"
)

// AWSCredentials contains AWS authentication information for SigV4 signing.
type AWSCredentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string // Optional for temporary credentials
}

// Config for the Bedrock Anthropic provider.
type Config struct {
	// Region is the AWS region (e.g., "us-east-1"). Defaults to AWS_REGION.
	Region string

	// Credentials for AWS SigV4 authentication. If nil, environment
	// variables are used, unless BearerToken/CredentialProvider are set.
	Credentials *AWSCredentials

	// CredentialProvider returns dynamic AWS credentials for SigV4 signing.
	// When set, it takes precedence over Credentials and environment variables.
	CredentialProvider bedrock.CredentialProvider

	// BearerToken enables API-key authentication instead of SigV4. Defaults
	// to the AWS_BEARER_TOKEN_BEDROCK environment variable. Takes precedence
	// over SigV4 credentials when non-empty.
	BearerToken string

	// BearerTokenFunc resolves the bearer API key before each request (TS apiKey given
	// as a function, 7716e189ee). It must return a non-empty key ("Amazon
	// Bedrock API key must be a non-empty string." otherwise), is trimmed,
	// wins over the environment and SigV4, and cannot be combined with BearerToken.
	BearerTokenFunc providerutils.APIKeyFunc `json:"-"`

	// BaseURL overrides the default Bedrock endpoint
	// (default: https://bedrock-runtime.{region}.amazonaws.com).
	BaseURL string

	// Headers are custom HTTP headers to include in every request.
	Headers map[string]string

	// HTTPClient allows custom HTTP client configuration. Its Transport (or
	// http.DefaultTransport) is wrapped with SigV4/bearer-token
	// authentication; do not set Transport expecting it to see unsigned
	// requests.
	HTTPClient *http.Client
}

// BedrockAnthropicProvider implements native Anthropic Messages API access
// via AWS Bedrock.
type BedrockAnthropicProvider struct {
	config Config
	// bearerToken is the trimmed bearer API key (Config.BearerToken, else
	// AWS_BEARER_TOKEN_BEDROCK), read once when the provider is created like
	// TS createAmazonBedrockAnthropic (loadOptionalSetting); "" selects SigV4.
	bearerToken string
}

// New creates a new Bedrock Anthropic provider.
func New(config Config) *BedrockAnthropicProvider {
	p := &BedrockAnthropicProvider{config: config}
	if config.BearerTokenFunc == nil {
		// TS rawApiKey.trim() is a JavaScript trim.
		p.bearerToken = providerutils.JSTrim(firstNonEmpty(config.BearerToken, os.Getenv("AWS_BEARER_TOKEN_BEDROCK")))
	}
	return p
}

// awsRegion resolves the region on every use (TS loadSetting reads AWS_REGION
// lazily), so a region exported after New is still honored.
func (p *BedrockAnthropicProvider) awsRegion() string {
	return firstNonEmpty(p.config.Region, os.Getenv("AWS_REGION"))
}

// CreateAmazonBedrockAnthropic mirrors the TypeScript SDK's
// createAmazonBedrockAnthropic export.
func CreateAmazonBedrockAnthropic(config Config) *BedrockAnthropicProvider {
	return New(config)
}

// Tools exposes the Anthropic-specific tool factories (TS provider.tools).
var Tools = anthropictools.AnthropicTools

// Name returns the provider name.
func (p *BedrockAnthropicProvider) Name() string { return providerName }

// runtimeBaseURL resolves the Bedrock runtime endpoint using the shared
// partition-aware resolver (pkg/providers/bedrock.ResolveAmazonBedrockBaseURL),
// so Bedrock-Anthropic gets the same precedence (explicit BaseURL, then
// AWS_ENDPOINT_URL_BEDROCK_RUNTIME, then AWS_ENDPOINT_URL, then a generated
// URL with the correct partition DNS suffix) as the Converse client.
func (p *BedrockAnthropicProvider) runtimeBaseURL() (string, error) {
	return bedrock.ResolveAmazonBedrockBaseURL(bedrock.ResolveBaseURLOptions{
		BaseURL:                              p.config.BaseURL,
		Region:                               p.awsRegion(),
		Service:                              "bedrock-runtime",
		ServiceEndpointURLEnvironmentVarName: "AWS_ENDPOINT_URL_BEDROCK_RUNTIME",
	})
}

// LanguageModel returns a language model by ID.
func (p *BedrockAnthropicProvider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return p.LanguageModelWithOptions(modelID, nil)
}

// LanguageModelWithOptions returns a language model with Anthropic
// provider-specific settings (the same ModelOptions surface as the direct
// Anthropic provider, e.g. Thinking, Safeguards, CacheControl/AutomaticCaching).
func (p *BedrockAnthropicProvider) LanguageModelWithOptions(modelID string, options *anthropicprovider.ModelOptions) (provider.LanguageModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}

	baseURL, err := p.runtimeBaseURL()
	if err != nil {
		return nil, err
	}

	nativeStructuredOutput := supportsNativeStructuredOutput(modelID)
	strictTools := supportsStrictTools(modelID)
	supportsImageInput := true
	noMessageThreads := false

	inner := anthropicprovider.New(anthropicprovider.Config{
		Name:                           providerName,
		BaseURL:                        baseURL,
		Headers:                        p.config.Headers,
		HTTPClient:                     p.httpClient(),
		OmitAPIVersionHeader:           true, // anthropic_version goes in the body, not a header.
		SupportsNativeStructuredOutput: &nativeStructuredOutput,
		SupportsStrictTools:            &strictTools,
		// Not a platform with Anthropic message threads (TS 6b101ac076).
		SupportsMessageThreads: &noMessageThreads,
		SupportsImageInput:     &supportsImageInput,
		// TS amazon-bedrock-anthropic-provider.ts tags requests
		// "ai-sdk-amazon-bedrock/VERSION" (its own package's tag, shared with
		// the Converse-API amazon-bedrock provider), not "ai-sdk-anthropic".
		UserAgentName: "amazon-bedrock",
		NoAPIKey:      true,
		// Bedrock-Anthropic forces base64 conversion instead of passing URLs
		// through, matching TS amazon-bedrock-anthropic-provider.ts
		// (`supportedUrls: () => ({})`).
		SupportedURLs: func(string) map[string][]string { return map[string][]string{} },
		MessagesPath: func(id string, stream bool) string {
			action := "invoke"
			if stream {
				action = "invoke-with-response-stream"
			}
			return fmt.Sprintf("/model/%s/%s", encodeURIComponent(id), action)
		},
		TransformRequestBodyWithBetas: transformRequestBodyWithBetas,
		TransformStreamBody:           transformStreamBody,
		TransformErrorBody:            transformErrorBody,
	})

	return anthropicprovider.NewLanguageModel(inner, modelID, options), nil
}

// EmbeddingModel returns an embedding model (not supported).
func (p *BedrockAnthropicProvider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, noSuchModelError(modelID, "embeddingModel")
}

// ImageModel returns an image model (not supported).
func (p *BedrockAnthropicProvider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, noSuchModelError(modelID, "imageModel")
}

// SpeechModel returns a speech model (not supported).
func (p *BedrockAnthropicProvider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

// TranscriptionModel returns a transcription model (not supported).
func (p *BedrockAnthropicProvider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

// RerankingModel returns a reranking model (not supported).
func (p *BedrockAnthropicProvider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

func noSuchModelError(modelID, modelType string) error {
	return providererrors.NewNoSuchModelError(modelID, modelType)
}

// --- authentication ---------------------------------------------------------

// httpClient wraps the configured (or default) HTTP client with a transport
// that authenticates every request: bearer-token if configured, otherwise
// AWS SigV4.
func (p *BedrockAnthropicProvider) httpClient() *http.Client {
	base := p.config.HTTPClient
	if base == nil {
		base = &http.Client{}
	}
	clone := *base
	baseTransport := clone.Transport
	if baseTransport == nil {
		baseTransport = http.DefaultTransport
	}
	clone.Transport = &bedrockAnthropicTransport{base: baseTransport, provider: p}
	return &clone
}

// bedrockAnthropicTransport authenticates outgoing requests and forces the
// correct Accept header for the streaming invoke action (the shared
// anthropic.LanguageModel sets "text/event-stream", but Bedrock's
// invoke-with-response-stream endpoint returns
// application/vnd.amazon.eventstream regardless).
type bedrockAnthropicTransport struct {
	base     http.RoundTripper
	provider *BedrockAnthropicProvider
}

func (t *bedrockAnthropicTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.roundTrip(req)
	// A RoundTripper closes the request body, even on errors (a
	// credential or signing failure returns before the base transport).
	if err != nil && req.Body != nil {
		_ = req.Body.Close()
	}
	return resp, err
}

func (t *bedrockAnthropicTransport) roundTrip(req *http.Request) (*http.Response, error) {
	// Credentials go only to the Bedrock runtime origin: a redirect hop to
	// another origin is sent unchanged, without a bearer token or a SigV4
	// signature (fails closed when the endpoint cannot be resolved).
	if baseURL, err := t.provider.runtimeBaseURL(); err != nil || !providerutils.IsSameOrigin(req.URL.String(), baseURL) {
		return t.base.RoundTrip(req)
	}
	// A RoundTripper must not modify the caller's request.
	req = req.Clone(req.Context())
	if strings.Contains(req.URL.Path, "invoke-with-response-stream") {
		req.Header.Set("Accept", "application/vnd.amazon.eventstream")
	}
	// A hop back to the runtime origin after a foreign hop (A -> B -> A)
	// gets no bearer token or signature: fetch dropped Authorization on the
	// foreign hop and never adds it back.
	if providerutils.IsCrossOriginRedirectHop(req) {
		return t.base.RoundTrip(req)
	}

	if t.provider.config.BearerTokenFunc != nil {
		key, err := providerutils.ResolveAPIKey(req.Context(), providerutils.ResolveAPIKeyOptions{
			APIKey: t.provider.config.BearerToken, APIKeyFunc: t.provider.config.BearerTokenFunc,
			ParameterName: "bearerToken", Description: "Amazon Bedrock", RequireNonEmpty: true,
		})
		if err != nil {
			return nil, internalhttp.RejectFetch(err)
		}
		req.Header.Set("Authorization", "Bearer "+providerutils.JSTrim(key))
		return t.base.RoundTrip(req)
	}
	if bearerToken := t.provider.bearerToken; bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
		return t.base.RoundTrip(req)
	}

	// A same-origin redirect hop without a body (the GET a 302 turns a POST
	// into) is signed too: the signature covers the URL.
	hasBody := req.Body != nil
	var body []byte
	if hasBody {
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, internalhttp.RejectFetch(err)
		}
		_ = req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.ContentLength = int64(len(body))
	}

	// TS loads the region first (createSigV4FetchFunction's credentials
	// callback), so a missing region is reported before any credential
	// problem. It matters with an explicit BaseURL, which needs no region.
	region := t.provider.awsRegion()
	if region == "" {
		return nil, internalhttp.RejectFetch(providererrors.NewLoadSettingError("AWS region", "region", "AWS_REGION"))
	}

	creds, err := t.provider.resolveCredentials(req.Context())
	if err != nil {
		return nil, internalhttp.RejectFetch(err)
	}

	signer := bedrock.NewAWSSigner(creds.AccessKeyID, creds.SecretAccessKey, creds.SessionToken, region)
	if err := signer.SignRequest(req, body); err != nil {
		return nil, internalhttp.RejectFetch(err)
	}
	if hasBody {
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	return t.base.RoundTrip(req)
}

// resolveCredentials resolves SigV4 credentials: CredentialProvider first,
// then explicit Config.Credentials, then environment variables. The ambient
// AWS_SESSION_TOKEN is always the fallback when Config does not supply a
// session token (TS amazon-bedrock-anthropic-provider.ts loadOptionalSetting).
func (p *BedrockAnthropicProvider) resolveCredentials(ctx context.Context) (AWSCredentials, error) {
	if p.config.CredentialProvider != nil {
		creds, err := p.config.CredentialProvider(ctx)
		if err != nil {
			return AWSCredentials{}, fmt.Errorf("AWS credential provider failed: %v. Please ensure your credential provider returns valid AWS credentials with accessKeyId and secretAccessKey properties.", err) //nolint:staticcheck // message text matches TS
		}
		// TS signs with the provider's credentials as returned; aws4fetch's
		// AwsV4Signer then throws its TypeError for a missing key.
		if creds.AccessKeyID == "" {
			return AWSCredentials{}, errors.New("accessKeyId is a required option")
		}
		if creds.SecretAccessKey == "" {
			return AWSCredentials{}, errors.New("secretAccessKey is a required option")
		}
		return AWSCredentials{AccessKeyID: creds.AccessKeyID, SecretAccessKey: creds.SecretAccessKey, SessionToken: creds.SessionToken}, nil
	}

	var explicitAccessKeyID, explicitSecretAccessKey, explicitSessionToken string
	if p.config.Credentials != nil {
		explicitAccessKeyID = p.config.Credentials.AccessKeyID
		explicitSecretAccessKey = p.config.Credentials.SecretAccessKey
		explicitSessionToken = p.config.Credentials.SessionToken
	}

	accessKeyID := firstNonEmpty(explicitAccessKeyID, os.Getenv("AWS_ACCESS_KEY_ID"))
	secretAccessKey := firstNonEmpty(explicitSecretAccessKey, os.Getenv("AWS_SECRET_ACCESS_KEY"))
	// TS (amazon-bedrock-anthropic-provider.ts) always falls back to the
	// AWS_SESSION_TOKEN environment variable via loadOptionalSetting.
	sessionToken := firstNonEmpty(explicitSessionToken, os.Getenv("AWS_SESSION_TOKEN"))

	if accessKeyID == "" {
		return AWSCredentials{}, fmt.Errorf("AWS SigV4 authentication requires AWS credentials. Please provide either:\n" + //nolint:staticcheck // message text matches TS
			"1. Set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY environment variables\n" +
			"2. Provide accessKeyId and secretAccessKey in options\n" +
			"3. Use a credentialProvider function\n" +
			"4. Use API key authentication with AWS_BEARER_TOKEN_BEDROCK or apiKey option\n" +
			"Original error: AWS access key ID setting is missing. Pass it using the 'accessKeyId' parameter or the AWS_ACCESS_KEY_ID environment variable.") //nolint:staticcheck // message text matches TS
	}
	if secretAccessKey == "" {
		return AWSCredentials{}, fmt.Errorf("AWS SigV4 authentication requires both AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY. Please ensure both credentials are provided.\nOriginal error: AWS secret access key setting is missing. Pass it using the 'secretAccessKey' parameter or the AWS_SECRET_ACCESS_KEY environment variable.") //nolint:staticcheck // message text matches TS
	}

	return AWSCredentials{AccessKeyID: accessKeyID, SecretAccessKey: secretAccessKey, SessionToken: sessionToken}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// encodeURIComponent is JavaScript encodeURIComponent (the shared helper);
// unlike url.PathEscape it encodes ':' and '/', which matters for Bedrock
// model IDs/ARNs such as "anthropic.claude-3-sonnet-20240229-v1:0".
func encodeURIComponent(s string) string { return providerutils.EncodeURIComponent(s) }
