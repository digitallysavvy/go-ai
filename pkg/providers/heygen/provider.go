package heygen

import (
	"context"
	stdhttp "net/http"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// DefaultBaseURL is the default HeyGen API URL prefix.
const DefaultBaseURL = "https://api.heygen.com"

// VideoModelHeyGenVideo1 is the HeyGen video generation model.
const VideoModelHeyGenVideo1 = "heygen-video-1"

// Provider implements the provider.Provider interface for HeyGen.
type Provider struct {
	config Config
	client *internalhttp.Client
}

// Config contains configuration for the HeyGen provider.
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the key sent in the x-api-key header. If empty, it is read
	// from the HEYGEN_API_KEY environment variable lazily on each request
	// (mirrors TypeScript's lazy loadApiKey).
	APIKey string `json:"-"`

	// APIKeyFunc resolves the API key before each request (TS apiKey given as
	// a function, 7716e189ee). It cannot be combined with APIKey; the
	// environment variable is not read, and its result is sent as is (an empty or blank result fails the
	// request with a LoadAPIKeyError).
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// BaseURL is the API URL prefix. Defaults to https://api.heygen.com. A
	// trailing slash is stripped.
	BaseURL string `json:"baseURL,omitempty"`

	// Headers contains additional headers to include in requests.
	Headers map[string]string `json:"headers,omitempty"`

	// PollIntervalMillis overrides the interval between status checks used by
	// VideoModel.DoGenerate's synchronous start+poll wrapper. Defaults to
	// 5000ms. HeyGen's TS provider has no doGenerate of its own; this only
	// governs a direct DoGenerate call.
	PollIntervalMillis int `json:"pollIntervalMillis,omitempty"`

	// PollTimeoutMillis overrides the total polling timeout for
	// VideoModel.DoGenerate. Defaults to 600000ms (10 minutes).
	PollTimeoutMillis int `json:"pollTimeoutMillis,omitempty"`
}

// New creates a new HeyGen provider.
func New(cfg Config) *Provider {
	cfg.BaseURL = providerutils.WithoutTrailingSlash(cfg.BaseURL)
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	client := internalhttp.NewClient(internalhttp.Config{HTTPClient: cfg.HTTPClient, BaseURL: cfg.BaseURL})
	return &Provider{config: cfg, client: client}
}

// CreateHeyGen creates a new HeyGen provider. It mirrors the TypeScript SDK's
// createHeyGen export while New remains the idiomatic Go constructor.
func CreateHeyGen(cfg Config) *Provider {
	return New(cfg)
}

// Name returns the provider name.
func (p *Provider) Name() string { return "heygen" }

// resolveHeaders returns the headers for a call: the x-api-key (from
// Config.APIKey or HEYGEN_API_KEY, resolved per call) plus configured custom
// headers and the SDK user-agent suffix, then the per-request headers.
func (p *Provider) resolveHeaders(ctx context.Context, requestHeaders map[string]string) (map[string]string, error) {
	apiKey, err := providerutils.ResolveAPIKey(ctx, providerutils.ResolveAPIKeyOptions{
		APIKey: p.config.APIKey, APIKeyFunc: p.config.APIKeyFunc, EnvVar: "HEYGEN_API_KEY", Description: "HeyGen",
	})
	if err != nil {
		return nil, err
	}
	headers := internalhttp.MergeHeaders(map[string]string{"x-api-key": apiKey}, p.config.Headers)
	headers = version.WithUserAgentSuffix(headers, version.ProviderUserAgent("heygen"))
	return internalhttp.MergeHeaders(headers, requestHeaders), nil
}

// LanguageModel returns an error: HeyGen does not support language models.
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "languageModel")
}

// EmbeddingModel returns an error: HeyGen does not support embeddings.
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

// ImageModel returns an error: HeyGen does not support image generation.
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "imageModel")
}

// SpeechModel returns an error: HeyGen does not support speech synthesis.
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

// TranscriptionModel returns an error: HeyGen does not support transcription.
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

// RerankingModel returns an error: HeyGen does not support reranking.
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

// VideoModel returns a video generation model by ID.
func (p *Provider) VideoModel(modelID string) (provider.VideoModelV3, error) {
	if modelID == "" {
		modelID = VideoModelHeyGenVideo1
	}
	return NewVideoModel(p, modelID), nil
}

// Video returns a video generation model by ID. It mirrors the TypeScript
// SDK's heygen.video() alias.
func (p *Provider) Video(modelID string) (provider.VideoModelV3, error) {
	return p.VideoModel(modelID)
}

// Client returns the HTTP client used for API requests.
func (p *Provider) Client() *internalhttp.Client { return p.client }

// DecisionModel returns an experimental decision model backed by the HeyGen
// Decision API (TS heygen.decisionModel).
func (p *Provider) DecisionModel(modelID string) (provider.DecisionModel, error) {
	return NewDecisionModel(p, modelID), nil
}
