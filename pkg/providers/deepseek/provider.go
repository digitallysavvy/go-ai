package deepseek

import (
	"context"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	stdhttp "net/http"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Provider implements the provider.Provider interface for Deepseek
type Provider struct {
	config  Config
	client  *http.Client
	baseURL string
}

// Config contains configuration for the Deepseek provider
type Config struct {
	// APIKey is the Deepseek API key
	APIKey string

	// APIKeyFunc resolves the API key for every request instead of APIKey
	// (TS `apiKey` as a function, 7716e189ee). Its error fails the request;
	// its result is sent as is (an empty or blank result fails the request with a
	// LoadAPIKeyError before any request), and the
	// environment is not read. Setting both APIKey and APIKeyFunc fails
	// every request with an InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// BaseURL is the base URL for the Deepseek API (optional)
	BaseURL string

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string `json:"headers,omitempty"`

	// Name overrides the provider name surfaced by language models.
	Name string

	// ProviderOptionsName overrides the providerOptions namespace.
	ProviderOptionsName string

	// ChatCompletionsPath overrides the request path.
	ChatCompletionsPath string

	// SupportsThinking controls whether top-level reasoning also sends the
	// DeepSeek thinking field. Defaults to true.
	SupportsThinking *bool

	// SupportsPenaltySampling controls whether frequency_penalty/presence_penalty
	// are sent to the API. The upstream DeepSeek API deprecated these fields,
	// but Azure-hosted DeepSeek deployments still accept them. Defaults to
	// false (matching TypeScript's `this.config.supportsPenaltySampling === true`).
	SupportsPenaltySampling *bool

	// SupportsStructuredOutputs controls whether a JSON response format with a
	// schema is sent as `response_format:{type:"json_schema",...}` instead of
	// `response_format:{type:"json_object"}`. Azure-hosted DeepSeek deployments
	// support this; the upstream DeepSeek API does not. Defaults to false.
	SupportsStructuredOutputs *bool

	// UncheckedStrictToolCalls skips the strict tool call checks (a
	// `strict: true` tool needing a /beta base URL, and no mixing of strict
	// and non-strict tools), as TS DeepSeekChatLanguageModel does when its
	// supportsStrictToolCalls config is unset (Azure-hosted DeepSeek).
	// createDeepSeek derives it from the base URL, as New does by default.
	UncheckedStrictToolCalls bool

	// HTTPClient overrides the HTTP client used for requests.
	HTTPClient *stdhttp.Client `json:"-"`

	// NoAPIKey marks a wrapper that authenticates through its own Headers or
	// HTTP transport (Azure-hosted DeepSeek): no API key is loaded or required
	// and DEEPSEEK_API_KEY is never forwarded. It means "wrapper: no DeepSeek
	// environment or defaults": the default host is never used either, so a
	// Config with NoAPIKey MUST carry its own BaseURL (an empty one fails every
	// request with an InvalidArgumentError on baseURL before anything is sent).
	NoAPIKey bool

	// HeadersFunc, when set on a NoAPIKey wrapper, resolves its credential
	// headers for every request (Azure api-key). An error fails the request.
	HeadersFunc func() (map[string]string, error) `json:"-"`

	// HeadersFuncCtx is HeadersFunc with the request's context, for a
	// NoAPIKey wrapper whose credential comes from an APIKeyFunc (Azure,
	// TS 7716e189ee). It is called after HeadersFunc and layered over it.
	HeadersFuncCtx func(ctx context.Context) (map[string]string, error) `json:"-"`
}

// New creates a new Deepseek provider with the given configuration
func New(cfg Config) *Provider {
	// TS loadApiKey: the key defaults to the DEEPSEEK_API_KEY environment variable.
	if !cfg.NoAPIKey && cfg.APIKeyFunc == nil {
		cfg.APIKey = providerutils.APIKeyOrEnv(cfg.APIKey, "DEEPSEEK_API_KEY")
	}
	baseURL := cfg.BaseURL
	// A wrapper (NoAPIKey) never inherits the DeepSeek endpoint or key
	// variable: without a BaseURL of its own every request fails before
	// anything is sent.
	var wrapperErr error
	// Go is stricter than TS: a base URL must name a host; checked on the value
	// as given, before the trailing slash is removed.
	if err := providerutils.ValidateBaseURL(baseURL); err != nil {
		wrapperErr = err
	} else if err := providerutils.ValidateBaseURLHost(baseURL); err != nil {
		wrapperErr = err
	}
	if cfg.NoAPIKey {
		if baseURL == "" {
			wrapperErr = providererrors.NewArgumentError("baseURL", "a wrapper provider (Config.NoAPIKey) needs its own baseURL: it never uses the DeepSeek API URL", nil)
		}
	} else if baseURL == "" {
		baseURL = "https://api.deepseek.com"
	}
	// TS withoutTrailingSlash(baseURL).
	baseURL = providerutils.WithoutTrailingSlash(baseURL)

	headers := map[string]string{"Content-Type": "application/json"}
	if cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + cfg.APIKey
	}

	mergedHeaders := http.MergeHeaders(headers, cfg.Headers)
	// Azure-hosted DeepSeek (pkg/providers/azure.DeepSeekModel) reuses this
	// constructor but already tagged mergedHeaders with its own
	// `ai-sdk-azure/VERSION` (see azure's staticAuthHeaders); only add the
	// standalone-DeepSeek tag when no wrapping caller has already tagged it,
	// matching TS deepseek-provider.ts's own `ai-sdk-deepseek/VERSION`.
	if !providerutils.HasUserAgent(mergedHeaders) {
		mergedHeaders = version.WithUserAgentSuffix(mergedHeaders, version.ProviderUserAgent("deepseek"))
	}

	clientCfg := http.Config{
		BaseURL:    baseURL,
		Headers:    mergedHeaders,
		HTTPClient: cfg.HTTPClient,
	}
	if cfg.NoAPIKey {
		clientCfg.HeadersFunc = cfg.HeadersFunc
		clientCfg.HeadersFuncCtx = cfg.HeadersFuncCtx
	} else {
		// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
		clientCfg.HeadersFuncCtx = func(ctx context.Context) (map[string]string, error) {
			if cfg.APIKeyFunc != nil {
				return providerutils.RequestAuthHeaderFunc(ctx, cfg.Headers, providerutils.ResolveAPIKeyOptions{
					APIKey: cfg.APIKey, APIKeyFunc: cfg.APIKeyFunc, EnvVar: "DEEPSEEK_API_KEY", Description: "DeepSeek API key",
				}, "Authorization", "Bearer ")
			}
			return providerutils.RequestAuthHeader(cfg.Headers, cfg.APIKey, "DEEPSEEK_API_KEY", "DeepSeek API key", "Authorization", "Bearer ")
		}
	}
	if wrapperErr != nil { // a wrapper without its own baseURL, or an invalid baseURL: every request fails first
		clientCfg.HeadersFunc = func() (map[string]string, error) { return nil, wrapperErr }
	}
	client := http.NewClient(clientCfg)

	return &Provider{
		config:  cfg,
		client:  client,
		baseURL: baseURL,
	}
}

// CreateDeepSeek creates a new DeepSeek provider.
//
// It mirrors the TypeScript SDK createDeepSeek export while New remains the
// idiomatic Go constructor.
func CreateDeepSeek(cfg Config) *Provider {
	return New(cfg)
}

// Name returns the provider name
func (p *Provider) Name() string {
	if p.config.Name != "" {
		return p.config.Name
	}
	return "deepseek"
}

func (p *Provider) providerOptionsName() string {
	if p.config.ProviderOptionsName != "" {
		return p.config.ProviderOptionsName
	}
	return "deepseek"
}

func (p *Provider) chatCompletionsPath() string {
	if p.config.ChatCompletionsPath != "" {
		return p.config.ChatCompletionsPath
	}
	return "/chat/completions" // TS: ${baseURL}/chat/completions (beta: .../beta/chat/completions)
}

func (p *Provider) supportsThinking() bool {
	if p.config.SupportsThinking == nil {
		return true
	}
	return *p.config.SupportsThinking
}

func (p *Provider) supportsPenaltySampling() bool {
	return p.config.SupportsPenaltySampling != nil && *p.config.SupportsPenaltySampling
}

func (p *Provider) supportsStructuredOutputs() bool {
	return p.config.SupportsStructuredOutputs != nil && *p.config.SupportsStructuredOutputs
}

// supportsBeta reports whether the configured base URL points at DeepSeek's
// beta endpoint (a base URL ending in "/beta"). Several DeepSeek features
// (assistant prefix completion, strict tool calls) are only available there.
func (p *Provider) supportsBeta() bool {
	return strings.HasSuffix(p.baseURL, "/beta")
}

// LanguageModel returns a language model by ID
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		modelID = "deepseek-chat"
	}

	return NewLanguageModel(p, modelID), nil
}

// EmbeddingModel returns an embedding model by ID
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

// ImageModel returns an image generation model by ID
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "imageModel")
}

// SpeechModel returns a speech synthesis model by ID
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

// TranscriptionModel returns a speech-to-text model by ID
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

// RerankingModel returns a reranking model by ID
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

// Client returns the HTTP client for making API requests
func (p *Provider) Client() *http.Client {
	return p.client
}

// Files returns the DeepSeek Files API for uploading images referenced by
// file_id in chat messages.
func (p *Provider) Files() provider.FilesAPI {
	return &FilesAPI{provider: p}
}
