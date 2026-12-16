package bedrock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	stdhttp "net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Provider implements the provider.Provider interface for AWS Bedrock
type Provider struct {
	config Config
	client *internalhttp.Client
	// bearerToken is the trimmed bearer API key (Config.APIKey, else
	// AWS_BEARER_TOKEN_BEDROCK), read once when the provider is created like
	// TS createAmazonBedrock (loadOptionalSetting); "" selects SigV4.
	bearerToken string

	credMu    sync.Mutex
	creds     awsCredentials
	credsFrom string
	credExp   time.Time

	// fileCreds caches the parsed shared credentials file, keyed by path,
	// profile, modification time and size, so a request costs one stat
	// unless the file was rewritten (rotation takes effect at once). The
	// entry is also re-parsed after sharedFileCacheTTL, in case a rewrite
	// kept the size within one coarse file-system timestamp tick.
	fileCredsKey sharedFileKey
	fileCreds    awsCredentials
	fileCredsAt  time.Time
}

const sharedFileCacheTTL = time.Second

type sharedFileKey struct {
	path, profile string
	mod           time.Time
	size          int64
}

// Config contains configuration for the AWS Bedrock provider
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey authenticates requests with Bedrock bearer token authentication.
	// Defaults to AWS_BEARER_TOKEN_BEDROCK. When set, it takes precedence over SigV4 credentials.
	APIKey string

	// APIKeyFunc resolves the bearer API key before each request (TS apiKey given
	// as a function, 7716e189ee). It must return a non-empty key ("Amazon
	// Bedrock API key must be a non-empty string." otherwise), is trimmed,
	// wins over the environment and SigV4, and cannot be combined with APIKey.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// AWSAccessKeyID is the AWS access key ID
	AWSAccessKeyID string

	// AWSSecretAccessKey is the AWS secret access key
	AWSSecretAccessKey string

	// Region is the AWS region (e.g., "us-east-1")
	Region string

	// BaseURL overrides Bedrock runtime and agent-runtime API calls.
	BaseURL string

	// SessionToken is an optional AWS session token for temporary credentials
	SessionToken string

	// CredentialProvider returns dynamic AWS credentials for SigV4 signing.
	// When set, it takes precedence over AWSAccessKeyID, AWSSecretAccessKey,
	// SessionToken, environment variables, shared credentials, and instance roles.
	CredentialProvider CredentialProvider `json:"-"`

	// SharedCredentialsFile overrides the shared credentials file path.
	// Defaults to AWS_SHARED_CREDENTIALS_FILE, then ~/.aws/credentials.
	SharedCredentialsFile string

	// Profile selects the shared credentials profile.
	// Defaults to AWS_PROFILE, then "default".
	Profile string

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string `json:"headers,omitempty"`
}

// Credentials contains AWS authentication information for Bedrock SigV4 signing.
type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	Expiration      time.Time
}

// CredentialProvider returns dynamic AWS credentials for SigV4 authentication.
type CredentialProvider func(context.Context) (Credentials, error)

type awsCredentials = Credentials

func (c Credentials) valid() bool {
	return c.AccessKeyID != "" && c.SecretAccessKey != ""
}

// New creates a new AWS Bedrock provider with the given configuration
func New(cfg Config) *Provider {
	// AWS_REGION is not copied into cfg: Region() reads it on every use like
	// TS loadSetting, so a region exported (or changed) after New is honored.
	// Requests resolve their URL per call (runtimeBaseURL); the client's base
	// URL is only a default.
	region := firstNonEmpty(cfg.Region, os.Getenv("AWS_REGION"))
	baseURL := cfg.BaseURL
	if baseURL == "" && region != "" {
		baseURL = fmt.Sprintf("https://bedrock-runtime.%s.amazonaws.com", region)
	}

	client := internalhttp.NewClient(internalhttp.Config{
		HTTPClient: cfg.HTTPClient,
		BaseURL:    baseURL,
		Headers: version.WithUserAgentSuffix(internalhttp.MergeHeaders(map[string]string{
			"Content-Type": "application/json",
		}, cfg.Headers), version.ProviderUserAgent("amazon-bedrock")),
	})

	p := &Provider{
		config: cfg,
		client: client,
	}
	if cfg.APIKeyFunc == nil {
		p.bearerToken = providerutils.JSTrim(firstNonEmpty(cfg.APIKey, os.Getenv("AWS_BEARER_TOKEN_BEDROCK")))
	}
	return p
}

// CreateAmazonBedrock creates a new AWS Bedrock provider.
//
// It mirrors the TypeScript SDK createAmazonBedrock export while New remains
// the idiomatic Go constructor.
func CreateAmazonBedrock(cfg Config) *Provider {
	return New(cfg)
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "amazon-bedrock"
}

// LanguageModel returns a language model by ID
// Model IDs for Bedrock look like: "anthropic.claude-3-sonnet-20240229-v1:0"
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID is required for AWS Bedrock")
	}

	return NewLanguageModel(p, modelID), nil
}

// LanguageModelWithOptions returns a language model with custom options
func (p *Provider) LanguageModelWithOptions(modelID string, options *ModelOptions) (provider.LanguageModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID is required for AWS Bedrock")
	}

	return NewLanguageModel(p, modelID, options), nil
}

// EmbeddingModel returns an embedding model by ID with default options
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID is required for AWS Bedrock")
	}

	return NewEmbeddingModel(p, modelID), nil
}

// EmbeddingModelWithOptions returns an embedding model by ID with custom options
func (p *Provider) EmbeddingModelWithOptions(modelID string, options *EmbeddingOptions) (provider.EmbeddingModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID is required for AWS Bedrock")
	}

	return NewEmbeddingModel(p, modelID, options), nil
}

// ImageModel returns an image generation model by ID
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return NewImageModel(p, modelID), nil
}

// SpeechModel returns a speech synthesis model by ID
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	// Bedrock doesn't provide TTS models directly
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

// TranscriptionModel returns a speech-to-text model by ID
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	// Bedrock doesn't provide STT models directly
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

// RerankingModel returns a reranking model by ID
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID is required for AWS Bedrock reranking")
	}
	// TS createRerankingModel loads the region when the model is created.
	if p.Region() == "" {
		return nil, errRegionMissing()
	}
	return NewRerankingModel(p, modelID), nil
}

// Client returns the HTTP client for making API requests
func (p *Provider) Client() *internalhttp.Client {
	return p.client
}

func (p *Provider) applyRequestHeaders(req *stdhttp.Request, overrides map[string]string) {
	headers := map[string]string{}
	for k, values := range req.Header {
		if len(values) > 0 {
			headers[k] = values[0]
		}
	}
	// TS combineHeaders(getHeaders(), options.headers) then lower-cases the
	// keys in insertion order (withUserAgentSuffix in postJsonToApi), so a
	// later header replaces an earlier one whatever the spelling of either.
	headers = internalhttp.MergeHeaders(headers, p.config.Headers, overrides)
	headers = version.WithUserAgentSuffix(headers, version.ProviderUserAgent("amazon-bedrock"))
	// TS postJsonToApi then appends getRuntimeEnvironmentUserAgent() (the
	// internal client adds it for client requests; these go through the raw
	// HTTP client, so it is added here, before SigV4 signing).
	headers = providerutils.WithUserAgentSuffix(headers, providerutils.RuntimeEnvironmentUserAgent())
	for k, v := range headers {
		req.Header.Set(k, v)
	}
}

// Region returns the AWS region
func (p *Provider) Region() string {
	// TS loadSetting reads AWS_REGION on every use, so a region exported
	// after the provider was created is still honored.
	return firstNonEmpty(p.config.Region, os.Getenv("AWS_REGION"))
}

func (p *Provider) runtimeBaseURL() (string, error) {
	if p.Region() == "" && p.config.BaseURL == "" && os.Getenv("AWS_ENDPOINT_URL_BEDROCK_RUNTIME") == "" && os.Getenv("AWS_ENDPOINT_URL") == "" {
		return "", errRegionMissing()
	}
	return ResolveAmazonBedrockBaseURL(ResolveBaseURLOptions{
		BaseURL:                              p.config.BaseURL,
		Region:                               p.Region(),
		Service:                              "bedrock-runtime",
		ServiceEndpointURLEnvironmentVarName: "AWS_ENDPOINT_URL_BEDROCK_RUNTIME",
	})
}

func (p *Provider) agentRuntimeBaseURL() (string, error) {
	if p.Region() == "" && p.config.BaseURL == "" && os.Getenv("AWS_ENDPOINT_URL_BEDROCK_AGENT_RUNTIME") == "" && os.Getenv("AWS_ENDPOINT_URL") == "" {
		return "", errRegionMissing()
	}
	return ResolveAmazonBedrockBaseURL(ResolveBaseURLOptions{
		BaseURL:                              p.config.BaseURL,
		Region:                               p.Region(),
		Service:                              "bedrock-agent-runtime",
		ServiceEndpointURLEnvironmentVarName: "AWS_ENDPOINT_URL_BEDROCK_AGENT_RUNTIME",
	})
}

func (p *Provider) authenticateRequest(ctx context.Context, req *stdhttp.Request, payload []byte) error {
	if p.config.APIKeyFunc != nil {
		key, err := providerutils.ResolveAPIKey(ctx, providerutils.ResolveAPIKeyOptions{
			APIKey: p.config.APIKey, APIKeyFunc: p.config.APIKeyFunc, Description: "Amazon Bedrock", RequireNonEmpty: true,
		})
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+providerutils.JSTrim(key))
		return nil
	}
	if p.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+p.bearerToken)
		return nil
	}

	// TS loads the region first (createSigV4FetchFunction's credentials
	// callback), then the credentials.
	region := p.Region()
	if region == "" {
		return errRegionMissing()
	}
	creds, err := p.resolveCredentials(ctx)
	if err != nil {
		return err
	}

	signer := NewAWSSigner(
		creds.AccessKeyID,
		creds.SecretAccessKey,
		creds.SessionToken,
		region,
	)
	if err := signer.SignRequest(req, payload); err != nil {
		return fmt.Errorf("failed to sign request: %w", err)
	}
	return nil
}

func (p *Provider) resolveCredentials(ctx context.Context) (awsCredentials, error) {
	p.credMu.Lock()
	defer p.credMu.Unlock()

	if p.config.CredentialProvider != nil {
		creds, err := p.config.CredentialProvider(ctx)
		if err != nil {
			return awsCredentials{}, fmt.Errorf("AWS credential provider failed: %v. Please ensure your credential provider returns valid AWS credentials with accessKeyId and secretAccessKey properties.", err) //nolint:staticcheck // message text matches TS
		}
		// TS signs with the provider's credentials as returned; aws4fetch's
		// AwsV4Signer then throws its TypeError for a missing key.
		if creds.AccessKeyID == "" {
			return awsCredentials{}, errors.New("accessKeyId is a required option")
		}
		if creds.SecretAccessKey == "" {
			return awsCredentials{}, errors.New("secretAccessKey is a required option")
		}
		p.credsFrom = "credential-provider"
		return creds, nil
	}

	if p.config.AWSAccessKeyID != "" || p.config.AWSSecretAccessKey != "" || p.config.SessionToken != "" {
		creds := awsCredentials{
			AccessKeyID:     firstNonEmpty(p.config.AWSAccessKeyID, os.Getenv("AWS_ACCESS_KEY_ID")),
			SecretAccessKey: firstNonEmpty(p.config.AWSSecretAccessKey, os.Getenv("AWS_SECRET_ACCESS_KEY")),
			SessionToken:    p.config.SessionToken,
		}
		if creds.SessionToken == "" && (p.config.AWSAccessKeyID == "" || p.config.AWSSecretAccessKey == "") {
			creds.SessionToken = os.Getenv("AWS_SESSION_TOKEN")
		}
		if !creds.valid() {
			return awsCredentials{}, missingSigV4CredentialsError(creds.AccessKeyID, creds.SecretAccessKey)
		}
		p.credsFrom = "config"
		return creds, nil
	}
	if creds := envCredentials(); creds.valid() {
		p.credsFrom = "env"
		return creds, nil
	}
	if creds, err := p.cachedSharedFileCredentials(); err == nil && creds.valid() {
		p.credsFrom = "shared-credentials"
		return creds, nil
	} else if err != nil && p.config.SharedCredentialsFile != "" {
		return awsCredentials{}, err
	}
	// Environment and shared-file credentials are re-read on every request
	// (TS loadSetting reads the environment per request), so rotated STS
	// credentials are picked up. Only the instance-role lookup, a network
	// round trip, is cached until shortly before it expires.
	if p.credsFrom == "instance-role" && p.creds.valid() && time.Now().Before(p.credExp.Add(-5*time.Minute)) {
		return p.creds, nil
	}
	if creds, err := instanceRoleCredentials(ctx); err == nil && creds.valid() {
		p.creds, p.credsFrom, p.credExp = creds, "instance-role", creds.Expiration
		return creds, nil
	}

	return awsCredentials{}, missingSigV4CredentialsError(os.Getenv("AWS_ACCESS_KEY_ID"), os.Getenv("AWS_SECRET_ACCESS_KEY"))
}

// errRegionMissing is TS loadSetting's error for the AWS region.
func errRegionMissing() error {
	return providererrors.NewLoadSettingError("AWS region", "region", "AWS_REGION")
}

// missingSigV4CredentialsError mirrors the TS createAmazonBedrock error when
// the access key ID or the secret access key cannot be loaded.
func missingSigV4CredentialsError(accessKeyID, secretAccessKey string) error {
	if accessKeyID == "" {
		return fmt.Errorf("AWS SigV4 authentication requires AWS credentials. Please provide either:\n" + //nolint:staticcheck // message text matches TS
			"1. Set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY environment variables\n" +
			"2. Provide accessKeyId and secretAccessKey in options\n" +
			"3. Use a credentialProvider function\n" +
			"4. Use API key authentication with AWS_BEARER_TOKEN_BEDROCK or apiKey option\n" +
			"Original error: AWS access key ID setting is missing. Pass it using the 'accessKeyId' parameter or the AWS_ACCESS_KEY_ID environment variable.")
	}
	return fmt.Errorf("AWS SigV4 authentication requires both AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY. Please ensure both credentials are provided.\nOriginal error: AWS secret access key setting is missing. Pass it using the 'secretAccessKey' parameter or the AWS_SECRET_ACCESS_KEY environment variable.") //nolint:staticcheck // message text matches TS
}

func envCredentials() awsCredentials {
	return awsCredentials{
		AccessKeyID:     os.Getenv("AWS_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
		SessionToken:    os.Getenv("AWS_SESSION_TOKEN"),
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// cachedSharedFileCredentials returns sharedFileCredentials for the
// provider's file and profile, parsing the file again only when its
// modification time or size changed. The caller holds credMu.
func (p *Provider) cachedSharedFileCredentials() (awsCredentials, error) {
	path, profile, err := sharedFileLocation(p.config.SharedCredentialsFile, p.config.Profile)
	if err != nil {
		return awsCredentials{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return awsCredentials{}, nil
		}
		return awsCredentials{}, err
	}
	key := sharedFileKey{path: path, profile: profile, mod: info.ModTime(), size: info.Size()}
	if key == p.fileCredsKey && p.fileCreds.valid() && time.Since(p.fileCredsAt) < sharedFileCacheTTL {
		return p.fileCreds, nil
	}
	creds, err := sharedFileCredentials(path, profile)
	if err != nil {
		return awsCredentials{}, err
	}
	p.fileCredsKey, p.fileCreds, p.fileCredsAt = key, creds, time.Now()
	return creds, nil
}

// sharedFileLocation resolves the shared credentials file path and profile
// (explicit values, then AWS_SHARED_CREDENTIALS_FILE / AWS_PROFILE, then
// ~/.aws/credentials and "default").
func sharedFileLocation(path, profile string) (string, string, error) {
	if path == "" {
		path = os.Getenv("AWS_SHARED_CREDENTIALS_FILE")
	}
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", err
		}
		path = filepath.Join(home, ".aws", "credentials")
	}
	if profile == "" {
		profile = os.Getenv("AWS_PROFILE")
	}
	if profile == "" {
		profile = "default"
	}
	return path, profile, nil
}

func sharedFileCredentials(path, profile string) (awsCredentials, error) {
	if path == "" {
		path = os.Getenv("AWS_SHARED_CREDENTIALS_FILE")
	}
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return awsCredentials{}, err
		}
		path = filepath.Join(home, ".aws", "credentials")
	}
	if profile == "" {
		profile = os.Getenv("AWS_PROFILE")
	}
	if profile == "" {
		profile = "default"
	}

	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return awsCredentials{}, nil
		}
		return awsCredentials{}, err
	}
	defer file.Close() //nolint:errcheck

	values := map[string]map[string]string{}
	current := ""
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			current = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "["), "]"))
			if values[current] == nil {
				values[current] = map[string]string{}
			}
			continue
		}
		if current == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		values[current][strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	if err := scanner.Err(); err != nil {
		return awsCredentials{}, err
	}

	section := values[profile]
	return awsCredentials{
		AccessKeyID:     section["aws_access_key_id"],
		SecretAccessKey: section["aws_secret_access_key"],
		SessionToken:    section["aws_session_token"],
	}, nil
}

// imdsBaseURL is the EC2 instance metadata endpoint (a variable so tests can
// point it at a local server).
var imdsBaseURL = "http://169.254.169.254"

func instanceRoleCredentials(ctx context.Context) (awsCredentials, error) {
	client := &stdhttp.Client{Timeout: 2 * time.Second}
	tokenReq, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodPut, imdsBaseURL+"/latest/api/token", nil)
	if err != nil {
		return awsCredentials{}, err
	}
	tokenReq.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "21600")
	tokenResp, err := internalhttp.WithFetchRedirects(client).Do(tokenReq)
	if err != nil {
		return awsCredentials{}, err
	}
	tokenBytes, err := readAndClose(tokenResp)
	if err != nil {
		return awsCredentials{}, err
	}
	if tokenResp.StatusCode < 200 || tokenResp.StatusCode >= 300 {
		return awsCredentials{}, imdsStatusError("token", tokenResp, tokenBytes)
	}
	token := string(tokenBytes)

	roleReq, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodGet, imdsBaseURL+"/latest/meta-data/iam/security-credentials/", nil)
	if err != nil {
		return awsCredentials{}, err
	}
	roleReq.Header.Set("X-aws-ec2-metadata-token", token)
	roleResp, err := internalhttp.WithFetchRedirects(client).Do(roleReq)
	if err != nil {
		return awsCredentials{}, err
	}
	roleBytes, err := readAndClose(roleResp)
	if err != nil {
		return awsCredentials{}, err
	}
	if roleResp.StatusCode < 200 || roleResp.StatusCode >= 300 {
		return awsCredentials{}, imdsStatusError("role", roleResp, roleBytes)
	}
	roleName := strings.TrimSpace(string(roleBytes))
	if roleName == "" {
		return awsCredentials{}, fmt.Errorf("IMDS returned empty role name")
	}

	credReq, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodGet, imdsBaseURL+"/latest/meta-data/iam/security-credentials/"+roleName, nil)
	if err != nil {
		return awsCredentials{}, err
	}
	credReq.Header.Set("X-aws-ec2-metadata-token", token)
	credResp, err := internalhttp.WithFetchRedirects(client).Do(credReq)
	if err != nil {
		return awsCredentials{}, err
	}
	credBytes, err := readAndClose(credResp)
	if err != nil {
		return awsCredentials{}, err
	}
	if credResp.StatusCode < 200 || credResp.StatusCode >= 300 {
		return awsCredentials{}, imdsStatusError("credential", credResp, credBytes)
	}

	var payload struct {
		AccessKeyID     string `json:"AccessKeyId"`
		SecretAccessKey string `json:"SecretAccessKey"`
		Token           string `json:"Token"`
		Expiration      string `json:"Expiration"`
	}
	if err := jsonexact.Unmarshal(credBytes, &payload); err != nil {
		return awsCredentials{}, err
	}
	exp, _ := time.Parse(time.RFC3339, payload.Expiration)
	return awsCredentials{
		AccessKeyID:     payload.AccessKeyID,
		SecretAccessKey: payload.SecretAccessKey,
		SessionToken:    payload.Token,
		Expiration:      exp,
	}, nil
}

// imdsStatusError is the typed failure of a non-2xx IMDS response: a
// *ProviderError carrying the status code, response headers and body, so
// errors.As reaches them like any other provider HTTP failure. TS has no
// IMDS credential lookup, so the default APICallError retry rule applies.
func imdsStatusError(what string, resp *stdhttp.Response, body []byte) error {
	return providererrors.NewProviderError("bedrock", 0, "",
		fmt.Sprintf("IMDS %s request failed with status %d", what, resp.StatusCode),
		internalhttp.StatusErrorFromRaw(resp, body))
}

func readAndClose(resp *stdhttp.Response) ([]byte, error) {
	defer resp.Body.Close() //nolint:errcheck
	return readResponseBody(resp.Body)
}
