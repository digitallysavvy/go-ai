package anthropicaws

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	anthropictools "github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const (
	DefaultAPIVersion = anthropic.DefaultAPIVersion
	serviceName       = "aws-external-anthropic"
)

type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

type CredentialProvider func(context.Context) (Credentials, error)

type Config struct {
	Region             string
	WorkspaceID        string
	APIKey             string
	AccessKeyID        string
	SecretAccessKey    string
	SessionToken       string
	BaseURL            string
	Headers            map[string]string  `json:"headers,omitempty"`
	HTTPClient         *http.Client       `json:"-"`
	CredentialProvider CredentialProvider `json:"-"`
	// APIKeyFunc resolves the x-api-key credential before each request (TS
	// apiKey given as a function). It must return a non-empty key
	// ("Anthropic AWS API key must be a non-empty string." otherwise), wins
	// over the environment and SigV4, and cannot be combined with APIKey.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`
	// GenerateID creates the ids of generated sources (TS generateId
	// provider setting). Defaults to a random id.
	GenerateID func() string `json:"-"`
}

type Provider struct {
	config    Config
	inner     *anthropic.Provider
	region    string
	baseURL   string
	transport *sigV4Transport
}

func New(cfg Config) (*Provider, error) {
	// A base URL that names no host ("/", "https://") must not fall back to the
	// regional endpoint, and a malformed one must not reach the sub-provider.
	if err := providerutils.CheckBaseURL(cfg.BaseURL); err != nil {
		return nil, err
	}
	region := firstNonEmpty(cfg.Region, os.Getenv("AWS_REGION"))
	if cfg.BaseURL == "" && region == "" {
		// TS getRegion: loadSetting's LoadSettingError.
		return nil, providererrors.NewLoadSettingError("AWS region", "region", "AWS_REGION")
	}
	// The region is interpolated into the default endpoint host, so only a
	// single DNS label is accepted (TS anthropic-aws getRegion); a value such
	// as "evil.example.com/#" would otherwise redirect the request, including
	// its x-api-key header. Custom endpoints go through BaseURL.
	if cfg.BaseURL == "" && !providerutils.IsValidHostnamePart(region) {
		return nil, providererrors.NewArgumentError(
			"region",
			"Invalid AWS region. Expected a single DNS label (letters, digits, and hyphens). Use `baseURL` for custom endpoints.", //nolint:staticcheck // matches TS SDK's exact error text
			nil,
		)
	}
	workspaceID := firstNonEmpty(cfg.WorkspaceID, os.Getenv("ANTHROPIC_AWS_WORKSPACE_ID"))
	if workspaceID == "" {
		// TS getHeaders: loadSetting's LoadSettingError (Go checks it when
		// the provider is created, as v0.5 did).
		return nil, providererrors.NewLoadSettingError("Anthropic AWS workspace ID", "workspaceId", "ANTHROPIC_AWS_WORKSPACE_ID")
	}

	baseURL := strings.TrimSuffix(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = defaultEndpoint(region)
	}

	headers := internalhttp.MergeHeaders(map[string]string{
		"anthropic-version":      DefaultAPIVersion,
		"anthropic-workspace-id": workspaceID,
	}, cfg.Headers)

	// TS createAnthropicAws reads ANTHROPIC_AWS_API_KEY once, when the
	// provider is created (loadOptionalSetting), and picks x-api-key or SigV4
	// then; with no key, requests are SigV4-signed (credentials are loaded per
	// request). An APIKeyFunc is resolved per request instead.
	apiKey := cfg.APIKey
	if cfg.APIKeyFunc == nil {
		apiKey = providerutils.APIKeyOrEnv(cfg.APIKey, "ANTHROPIC_AWS_API_KEY")
	}
	httpClient := cloneHTTPClient(cfg.HTTPClient)
	transport := &sigV4Transport{
		base:               baseRoundTripper(cfg.HTTPClient),
		region:             region,
		apiKey:             apiKey,
		apiKeyFunc:         cfg.APIKeyFunc,
		accessKeyID:        cfg.AccessKeyID,
		secretAccessKey:    cfg.SecretAccessKey,
		sessionToken:       cfg.SessionToken,
		credentialProvider: cfg.CredentialProvider,
		baseURL:            baseURL,
	}
	httpClient.Transport = transport

	inner := anthropic.New(anthropic.Config{
		Name:          "anthropic-aws.messages",
		BaseURL:       baseURL,
		Headers:       headers,
		HTTPClient:    httpClient,
		UserAgentName: "anthropic-aws",
		NoAPIKey:      true,
		GenerateID:    cfg.GenerateID,
	})

	return &Provider{config: cfg, inner: inner, region: region, baseURL: baseURL, transport: transport}, nil
}

// defaultEndpoint is the regional endpoint of the AWS-hosted Anthropic API.
func defaultEndpoint(region string) string {
	return fmt.Sprintf("https://aws-external-anthropic.%s.api.aws/v1", region)
}

func CreateAnthropicAws(cfg Config) (*Provider, error) {
	return New(cfg)
}

func (p *Provider) Name() string { return "anthropic-aws.messages" }

func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return p.inner.LanguageModel(modelID)
}

func (p *Provider) LanguageModelWithOptions(modelID string, options *anthropic.ModelOptions) (provider.LanguageModel, error) {
	return p.inner.LanguageModelWithOptions(modelID, options)
}

func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "imageModel")
}

func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

func (p *Provider) Files() provider.FilesAPI {
	return p.inner.Files()
}

func (p *Provider) Skills() provider.SkillsAPI {
	return p.inner.Skills()
}

var Tools = anthropictools.AnthropicTools

func (p *Provider) BaseURL() string { return p.baseURL }

func (p *Provider) LastSigningCredentials() Credentials {
	if p.transport == nil {
		return Credentials{}
	}
	return p.transport.getLastCredentials()
}

type sigV4Transport struct {
	base               http.RoundTripper
	region             string
	apiKey             string
	apiKeyFunc         providerutils.APIKeyFunc
	accessKeyID        string
	secretAccessKey    string
	sessionToken       string
	credentialProvider CredentialProvider
	// baseURL is the endpoint: the API key or SigV4 signature goes only to
	// requests of its origin (a redirect hop to another origin gets none).
	baseURL string

	// lastCredentials and its mutex guard the diagnostic
	// LastSigningCredentials() accessor against concurrent RoundTrip calls.
	// Go's http.Client/http.Transport are documented safe for concurrent
	// use, so two in-flight requests through the same *http.Client can call
	// RoundTrip concurrently; without this mutex that was a data race on a
	// plain struct field.
	lastCredsMu     sync.Mutex
	lastCredentials Credentials
}

func (t *sigV4Transport) getLastCredentials() Credentials {
	t.lastCredsMu.Lock()
	defer t.lastCredsMu.Unlock()
	return t.lastCredentials
}

func (t *sigV4Transport) setLastCredentials(creds Credentials) {
	t.lastCredsMu.Lock()
	t.lastCredentials = creds
	t.lastCredsMu.Unlock()
}

// RoundTrip closes the request body on every error, as the
// http.RoundTripper contract requires (also before the base transport runs).
func (t *sigV4Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.roundTrip(req)
	if err != nil && req.Body != nil {
		_ = req.Body.Close()
	}
	return resp, err
}

func (t *sigV4Transport) roundTrip(req *http.Request) (*http.Response, error) {
	// A hop to another origin gets no credential, and neither does a hop back
	// to the API origin after one (A -> B -> A): the SDK drops every
	// credential header for the rest of a chain that left the first origin
	// (stricter than fetch, which keeps a vendor key header such as x-api-key).
	if !providerutils.IsSameOrigin(req.URL.String(), t.baseURL) || providerutils.IsCrossOriginRedirectHop(req) {
		return t.base.RoundTrip(req)
	}
	if t.apiKeyFunc != nil {
		// TS createApiKeyFetchFunction: a resolvable key is resolved per
		// request, must be a non-empty string and is sent as resolved.
		key, err := providerutils.ResolveAPIKey(req.Context(), providerutils.ResolveAPIKeyOptions{
			APIKey: t.apiKey, APIKeyFunc: t.apiKeyFunc, Description: "Anthropic AWS", RequireNonEmpty: true,
		})
		if err != nil {
			return nil, internalhttp.RejectFetch(err)
		}
		req = req.Clone(req.Context())
		req.Header.Set("x-api-key", key)
		return t.base.RoundTrip(req)
	}
	if t.apiKey != "" {
		req = req.Clone(req.Context())
		req.Header.Set("x-api-key", t.apiKey)
		return t.base.RoundTrip(req)
	}
	// A same-origin redirect hop (also the body-less GET a 302 turns a POST
	// into) is signed again: the signature covers the URL and the payload.
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, internalhttp.RejectFetch(err)
		}
		_ = req.Body.Close()
	}
	// Sign and send a clone: a RoundTripper must not modify the caller's
	// request.
	hasBody := req.Body != nil
	req = req.Clone(req.Context())
	if hasBody {
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		req.ContentLength = int64(len(body))
	}

	// TS loads the region first, at request time, and fails when it is
	// missing even if a custom baseURL made it unnecessary for routing.
	region := firstNonEmpty(t.region, os.Getenv("AWS_REGION"))
	if region == "" {
		return nil, internalhttp.RejectFetch(providererrors.NewLoadSettingError("AWS region", "region", "AWS_REGION"))
	}
	creds, err := t.credentials(req.Context())
	if err != nil {
		return nil, internalhttp.RejectFetch(err)
	}
	t.setLastCredentials(creds)
	signAWSRequest(req, body, region, creds)
	if hasBody {
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	return t.base.RoundTrip(req)
}

func (t *sigV4Transport) credentials(ctx context.Context) (Credentials, error) {
	if t.credentialProvider != nil {
		creds, err := t.credentialProvider(ctx)
		if err != nil {
			return Credentials{}, fmt.Errorf("AWS credential provider failed: %v. Please ensure your credential provider returns valid AWS credentials with accessKeyId and secretAccessKey properties.", err) //nolint:staticcheck // message text matches TS
		}
		// TS signs with the provider's credentials as returned; aws4fetch's
		// AwsV4Signer then throws its TypeError for a missing key.
		if creds.AccessKeyID == "" {
			return Credentials{}, errors.New("accessKeyId is a required option")
		}
		if creds.SecretAccessKey == "" {
			return Credentials{}, errors.New("secretAccessKey is a required option")
		}
		return creds, nil
	}

	accessKeyID := firstNonEmpty(t.accessKeyID, os.Getenv("AWS_ACCESS_KEY_ID"))
	secretAccessKey := firstNonEmpty(t.secretAccessKey, os.Getenv("AWS_SECRET_ACCESS_KEY"))
	sessionToken := firstNonEmpty(t.sessionToken, os.Getenv("AWS_SESSION_TOKEN"))
	if accessKeyID == "" {
		return Credentials{}, fmt.Errorf("AWS SigV4 authentication requires AWS credentials. Please provide either:\n1. Set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY environment variables\n2. Provide accessKeyId and secretAccessKey in options\n3. Use a credentialProvider function\n4. Use API key authentication with ANTHROPIC_AWS_API_KEY or apiKey option\nOriginal error: AWS access key ID setting is missing. Pass it using the 'accessKeyId' parameter or the AWS_ACCESS_KEY_ID environment variable.") //nolint:staticcheck // message text matches TS
	}
	if secretAccessKey == "" {
		return Credentials{}, fmt.Errorf("AWS SigV4 authentication requires both AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY. Please ensure both credentials are provided.\nOriginal error: AWS secret access key setting is missing. Pass it using the 'secretAccessKey' parameter or the AWS_SECRET_ACCESS_KEY environment variable.") //nolint:staticcheck // message text matches TS
	}
	return Credentials{AccessKeyID: accessKeyID, SecretAccessKey: secretAccessKey, SessionToken: sessionToken}, nil
}

// signAWSRequest signs req with AWS SigV4 for the aws-external-anthropic
// service, using the shared Bedrock signer, which canonicalizes like
// aws4fetch (the TS anthropic-aws-fetch.ts signer): the path is URI-encoded
// a second time, header values are trimmed with runs of whitespace
// collapsed, the query is canonicalized, and non-ASCII header values are not
// signed (TS #22265).
func signAWSRequest(req *http.Request, payload []byte, region string, creds Credentials) {
	_ = bedrock.NewAWSSignerForService(creds.AccessKeyID, creds.SecretAccessKey, creds.SessionToken, region, serviceName).SignRequest(req, payload)
}

func baseRoundTripper(client *http.Client) http.RoundTripper {
	if client != nil && client.Transport != nil {
		return client.Transport
	}
	return http.DefaultTransport
}

func cloneHTTPClient(client *http.Client) *http.Client {
	if client == nil {
		return &http.Client{}
	}
	clone := *client
	return &clone
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
