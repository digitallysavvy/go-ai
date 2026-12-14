package alibaba

import (
	"context"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"os"

	"github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Provider implements the provider.Provider interface for Alibaba Cloud (Qwen)
type Provider struct {
	config          Config
	client          *http.Client
	videoClient     *http.Client
	embeddingClient *http.Client
}

// New creates a new Alibaba Cloud provider with the given configuration
func New(cfg Config) *Provider {
	// TS withoutTrailingSlash(baseURL): a trailing "/" must not double up with request paths.
	// An explicit endpoint that is invalid is an error on every request that uses
	// it, never a default host.
	baseErr := providerutils.CheckBaseURLField("baseURL", cfg.BaseURL)
	videoErr := providerutils.CheckBaseURLField("videoBaseURL", cfg.VideoBaseURL)
	embeddingErr := providerutils.CheckBaseURLField("embeddingBaseURL", cfg.EmbeddingBaseURL)
	cfg.BaseURL = providerutils.WithoutTrailingSlash(cfg.BaseURL)
	cfg.VideoBaseURL = providerutils.WithoutTrailingSlash(cfg.VideoBaseURL)
	cfg.EmbeddingBaseURL = providerutils.WithoutTrailingSlash(cfg.EmbeddingBaseURL)
	if cfg.APIKey == "" && cfg.APIKeyFunc == nil {
		cfg.APIKey = os.Getenv("ALIBABA_API_KEY")
	}

	// Chat API base URL (OpenAI-compatible endpoint)
	baseURL := cfg.BaseURL
	if baseErr != nil {
		baseURL = cfg.BaseURL
	} else if baseURL == "" {
		baseURL = "https://dashscope-intl.aliyuncs.com/compatible-mode/v1"
	}

	// Video API base URL (DashScope native endpoint)
	videoBaseURL := cfg.VideoBaseURL
	if videoErr != nil {
		videoBaseURL = cfg.VideoBaseURL
	} else if videoBaseURL == "" {
		videoBaseURL = "https://dashscope-intl.aliyuncs.com"
	}
	embeddingBaseURL := cfg.EmbeddingBaseURL
	if embeddingErr != nil {
		embeddingBaseURL = cfg.EmbeddingBaseURL
	} else if embeddingBaseURL == "" {
		embeddingBaseURL = "https://dashscope-intl.aliyuncs.com/api/v1"
	}

	headers := version.WithUserAgentSuffix(http.MergeHeaders(map[string]string{
		"Authorization": "Bearer " + cfg.APIKey,
		"Content-Type":  "application/json",
	}, cfg.Headers), version.ProviderUserAgent("alibaba"))

	// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
	headersFunc := func(ctx context.Context) (map[string]string, error) {
		if cfg.APIKeyFunc != nil {
			return providerutils.RequestAuthHeaderFunc(ctx, cfg.Headers, providerutils.ResolveAPIKeyOptions{
				APIKey: cfg.APIKey, APIKeyFunc: cfg.APIKeyFunc, EnvVar: "ALIBABA_API_KEY", Description: "Alibaba Cloud (DashScope)",
			}, "Authorization", "Bearer ")
		}
		return providerutils.RequestAuthHeader(cfg.Headers, cfg.APIKey, "ALIBABA_API_KEY", "Alibaba Cloud (DashScope)", "Authorization", "Bearer ")
	}

	// Create HTTP client for chat API
	client := http.NewClient(http.Config{
		HTTPClient:     cfg.HTTPClient,
		BaseURL:        baseURL,
		Headers:        headers,
		HeadersFuncCtx: providerutils.FailingHeadersCtx(baseErr, headersFunc),
	})

	// Create HTTP client for video API
	videoClient := http.NewClient(http.Config{
		HTTPClient:     cfg.HTTPClient,
		BaseURL:        videoBaseURL,
		BaseURLField:   "videoBaseURL",
		Headers:        headers,
		HeadersFuncCtx: providerutils.FailingHeadersCtx(videoErr, headersFunc),
	})
	embeddingClient := http.NewClient(http.Config{
		HTTPClient:     cfg.HTTPClient,
		BaseURL:        embeddingBaseURL,
		BaseURLField:   "embeddingBaseURL",
		Headers:        headers,
		HeadersFuncCtx: providerutils.FailingHeadersCtx(embeddingErr, headersFunc),
	})

	return &Provider{
		config:          cfg,
		client:          client,
		videoClient:     videoClient,
		embeddingClient: embeddingClient,
	}
}

// CreateAlibaba creates a new Alibaba Cloud provider.
//
// It mirrors the TypeScript SDK createAlibaba export while New remains the
// idiomatic Go constructor.
func CreateAlibaba(cfg Config) *Provider {
	return New(cfg)
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "alibaba"
}

// LanguageModel returns a language model by ID.
// Alibaba's TypeScript SDK model ID type allows current known IDs and custom
// strings; mirror that here by accepting any non-empty model ID.
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		modelID = "qwen-plus" // Default model
	}

	return NewLanguageModel(p, modelID), nil
}

// VideoModel returns a video generation model by ID.
// Alibaba's TypeScript SDK model ID type allows current known IDs and custom
// strings; mirror that here by accepting any non-empty model ID (see
// AlibabaVideoModelId in video_model_ids.go for the documented set).
func (p *Provider) VideoModel(modelID string) (provider.VideoModelV3, error) {
	if modelID == "" {
		modelID = "wan2.6-t2v" // Default video model
	}

	return NewVideoModel(p, modelID), nil
}

// EmbeddingModel returns an embedding model by ID
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return NewEmbeddingModel(p, modelID), nil
}

// Embedding returns an embedding model by ID.
func (p *Provider) Embedding(modelID string) (provider.EmbeddingModel, error) {
	return p.EmbeddingModel(modelID)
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

// Client returns the HTTP client for chat API requests
func (p *Provider) Client() *http.Client {
	return p.client
}

// VideoClient returns the HTTP client for video API requests
func (p *Provider) VideoClient() *http.Client {
	return p.videoClient
}

// EmbeddingClient returns the HTTP client for embedding API requests.
func (p *Provider) EmbeddingClient() *http.Client {
	return p.embeddingClient
}
