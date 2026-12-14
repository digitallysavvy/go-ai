package xai

import (
	"context"
	stdhttp "net/http"
	"os"

	"github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Provider implements the provider.Provider interface for xAI (Grok)
type Provider struct {
	config          Config
	client          *http.Client
	realtimeBaseURL string
}

// Config contains configuration for the xAI provider
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the xAI API key
	APIKey string

	// APIKeyFunc resolves the API key for every request instead of APIKey
	// (TS `apiKey` as a function, 7716e189ee). Its error fails the request;
	// its result is sent as is (an empty or blank result fails the request with a
	// LoadAPIKeyError before any request), and the
	// environment is not read. Setting both APIKey and APIKeyFunc fails
	// every request with an InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// BaseURL is the base URL for the xAI API (optional)
	BaseURL string

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string `json:"headers,omitempty"`
}

// getAPIKey resolves the xAI API key.
// Resolution order:
//  1. Explicit value from cfg.APIKey
//  2. XAI_API_KEY environment variable
func getAPIKey(apiKey string) string {
	if apiKey != "" {
		return apiKey
	}
	return os.Getenv("XAI_API_KEY")
}

// New creates a new xAI provider with the given configuration.
// If Config.APIKey is empty, the API key is loaded from the XAI_API_KEY
// environment variable.
func New(cfg Config) *Provider {
	realtimeBaseURL := providerutils.WithoutTrailingSlash(cfg.BaseURL)
	if realtimeBaseURL == "" {
		realtimeBaseURL = "https://api.x.ai/v1"
	}

	baseURL := normalizeBaseURL(cfg.BaseURL)
	cfg.BaseURL = baseURL

	apiKey := cfg.APIKey
	if cfg.APIKeyFunc == nil {
		apiKey = getAPIKey(cfg.APIKey)
	}
	cfg.APIKey = apiKey

	client := http.NewClient(http.Config{
		HTTPClient: cfg.HTTPClient,
		BaseURL:    baseURL,
		Headers: version.WithUserAgentSuffix(http.MergeHeaders(map[string]string{
			"Authorization": "Bearer " + apiKey,
			"Content-Type":  "application/json",
		}, cfg.Headers), version.ProviderUserAgent("xai")),
		// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
		HeadersFuncCtx: func(ctx context.Context) (map[string]string, error) {
			if cfg.APIKeyFunc != nil {
				return providerutils.RequestAuthHeaderFunc(ctx, cfg.Headers, providerutils.ResolveAPIKeyOptions{
					APIKey: cfg.APIKey, APIKeyFunc: cfg.APIKeyFunc, EnvVar: "XAI_API_KEY", Description: "xAI API key",
				}, "Authorization", "Bearer ")
			}
			return providerutils.RequestAuthHeader(cfg.Headers, apiKey, "XAI_API_KEY", "xAI API key", "Authorization", "Bearer ")
		},
	})

	return &Provider{
		config:          cfg,
		client:          client,
		realtimeBaseURL: realtimeBaseURL,
	}
}

// resolvedClient resolves the provider headers (the API key or an
// APIKeyFunc) now and returns a client that sends them without resolving
// them again: TS resolves config.headers before it converts upload data.
// The error is returned as is.
func (p *Provider) resolvedClient(ctx context.Context) (*http.Client, error) {
	headers, err := p.client.RequestHeadersCtx(ctx)
	if err != nil {
		return nil, err
	}
	return http.NewClient(http.Config{BaseURL: p.config.BaseURL, Headers: headers, HTTPClient: p.client.HTTPClient()}), nil
}

func normalizeBaseURL(baseURL string) string {
	if baseURL == "" {
		baseURL = "https://api.x.ai/v1"
	}
	return providerutils.WithoutTrailingSlash(baseURL) // TS withoutTrailingSlash: one "/"
}

// CreateXai creates a new xAI provider.
//
// It mirrors the TypeScript SDK createXai export while New remains the
// idiomatic Go constructor.
func CreateXai(cfg Config) *Provider {
	return New(cfg)
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "xai"
}

// LanguageModel returns a language model by ID using the Responses API.
//
// BREAKING (row 1f20dba, ai@7.0.113): the xAI Chat Completions API
// (/v1/chat/completions) has been removed, matching the TypeScript SDK's
// removal of XaiChatLanguageModel. The Responses API is now the only
// language model path for xAI; ChatCompletionsLanguageModel() has been
// removed. See RELEASE_NOTES for migration guidance.
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		modelID = "grok-beta"
	}

	return NewResponsesLanguageModel(p, modelID), nil
}

// EmbeddingModel returns an embedding model by ID
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	// TS: provider.embeddingModel throws NoSuchModelError.
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

// ImageModel returns an image generation model by ID
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	if modelID == "" {
		modelID = ModelGrokImagineImage
	}
	return NewImageModel(p, modelID), nil
}

// SpeechModel returns the xAI speech synthesis model. The TypeScript provider
// has no speech model ID parameter, so Go ignores modelID for parity.
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return NewSpeechModel(p, ""), nil
}

// TranscriptionModel returns the xAI speech-to-text model. When modelID is
// empty, xAI's default transcription model is used; otherwise it is sent as
// the `model` request parameter (e.g. "grok-voice-transcribe-2.0").
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return NewTranscriptionModel(p, modelID), nil
}

// RerankingModel returns a reranking model by ID
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	// The TS xAI provider has no rerankingModel, so the registry resolves it
	// to NoSuchModelError.
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

// VideoModel returns a video generation model by ID
func (p *Provider) VideoModel(modelID string) (provider.VideoModelV3, error) {
	if modelID == "" {
		modelID = "grok-imagine-video"
	}
	return NewVideoModel(p, modelID), nil
}

// Client returns the HTTP client for making API requests
func (p *Provider) Client() *http.Client {
	return p.client
}

func (p *Provider) Files() provider.FilesAPI {
	return &FilesAPI{provider: p}
}
