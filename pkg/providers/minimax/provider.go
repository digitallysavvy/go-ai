// Package minimax implements the MiniMax provider's chat/language-model, image
// (H3, TS c4c8523cc3) and video-generation surfaces. It mirrors @ai-sdk/minimax.
//
// MiniMax chat delegates to the Anthropic Messages protocol: TS
// createMiniMax constructs an AnthropicLanguageModel directly against
// MiniMax's Anthropic-compatible endpoint, with config.provider =
// "minimax.messages". This Go package does the same by constructing a single
// shared *anthropic.LanguageModel (Provider.Name() = "minimax") and
// delegating every call to it: pkg/providers/anthropic's per-call
// provider-options resolution (call_options.go) already derives the
// "minimax" providerOptionsName and reads providerOptions.minimax /
// providerOptions.anthropic fresh on every call, so this package adds no
// MiniMax-specific request-building logic of its own.
package minimax

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	stdhttp "net/http"
	"strings"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// DefaultBaseURL is MiniMax's Anthropic-compatible chat endpoint.
const DefaultBaseURL = "https://api.minimax.io/anthropic/v1"

// DefaultVideoBaseURL is MiniMax's video generation API root.
const DefaultVideoBaseURL = "https://api.minimax.io"

// Provider implements the provider.Provider interface for MiniMax chat
// models, plus a VideoModel method for MiniMax's video generation API.
type Provider struct {
	config            Config
	anthropicProvider *anthropic.Provider
	// anthropicConfig is the Anthropic transport configuration. Models with
	// the M3.1 capabilities get their own transport derived from it
	// (see newM31AnthropicProvider).
	anthropicConfig anthropic.Config

	// videoClient serves the video generation API (Authorization: Bearer
	// <apiKey>, no anthropic-version header, unlike the chat client). The
	// client itself carries no static headers: the API key is resolved fresh
	// on every call via resolveVideoHeaders (TS's `getVideoHeaders` closure,
	// re-invoked per request via `resolve(this.config.headers)`) rather than
	// baked in once at New() time, so a key that is only set in the
	// environment after New() runs (or rotated afterward) still takes effect
	// on the next request.
	videoClient  *internalhttp.Client
	videoBaseURL string
	// videoURLErr / imageURLErr record an invalid explicit VideoBaseURL /
	// ImageBaseURL: every request path of the model fails with it first.
	videoURLErr error
	imageURLErr error

	// imageClient serves the image API with the same per-request headers
	// as video (TS getMediaHeaders).
	imageClient  *internalhttp.Client
	imageBaseURL string
}

// Config contains configuration for the MiniMax provider.
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the MiniMax API key. Defaults to the MINIMAX_API_KEY
	// environment variable.
	APIKey string

	// BaseURL is the base URL for chat API calls. Defaults to MiniMax's
	// Anthropic-compatible endpoint (https://api.minimax.io/anthropic/v1).
	BaseURL string

	// VideoBaseURL is the base URL for video generation API calls. Defaults
	// to https://api.minimax.io.
	VideoBaseURL string

	// ImageBaseURL is the base URL for image generation and editing calls
	// (TS imageBaseURL). Defaults to https://api.minimax.io/v1.
	ImageBaseURL string

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string

	// APIKeyFunc resolves the API key before each request with the
	// request's context (TS `apiKey: Resolvable<string>`, 7716e189ee), for
	// chat, image and video calls. MINIMAX_API_KEY is not read when it is set;
	// setting both APIKey and APIKeyFunc fails every request with an
	// InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`
}

// New creates a new MiniMax provider with the given configuration. If
// Config.APIKey is empty, the API key is loaded from the MINIMAX_API_KEY
// environment variable.
func New(cfg Config) *Provider {
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	// TS withoutTrailingSlash: exactly one trailing slash is removed.
	// User input never panics and never falls back silently: an invalid video or
	// image base URL fails every request of that client before anything is sent.
	videoURLErr := providerutils.CheckBaseURLField("videoBaseURL", cfg.VideoBaseURL)
	imageURLErr := providerutils.CheckBaseURLField("imageBaseURL", cfg.ImageBaseURL)
	videoBaseURL := strings.TrimSuffix(cfg.VideoBaseURL, "/")
	if videoURLErr != nil {
		videoBaseURL = "" // never the default: every video request fails first
	} else if videoBaseURL == "" {
		videoBaseURL = DefaultVideoBaseURL
	}

	// MINIMAX_API_KEY is read per request (TS loadApiKey) by the Anthropic
	// sub-provider through APIKeyEnvVar and by resolveVideoHeaders.
	noMessageThreads := false
	anthropicConfig := anthropic.Config{
		APIKey:            cfg.APIKey,
		APIKeyFunc:        cfg.APIKeyFunc,
		APIKeyEnvVar:      "MINIMAX_API_KEY",
		APIKeyDescription: "MiniMax API key",
		Name:              "minimax",
		BaseURL:           baseURL,
		Headers:           cfg.Headers,
		HTTPClient:        cfg.HTTPClient,
		// TS sets supportedUrls: () => ({}) for MiniMax: unlike direct
		// Anthropic, it never accepts https image/PDF URLs directly and
		// always converts to base64.
		SupportedURLs: func(string) map[string][]string {
			return map[string][]string{}
		},
		UserAgentName: "minimax",
		NoAPIKey:      true,
		// TS createMiniMax does not opt in to message threads (6b101ac076).
		SupportsMessageThreads: &noMessageThreads,
	}
	anthropicProvider := anthropic.New(anthropicConfig)

	// No static headers: resolveVideoHeaders builds the Authorization header
	// fresh on every video request instead.
	videoClient := internalhttp.NewClient(internalhttp.Config{
		HTTPClient:  cfg.HTTPClient,
		BaseURL:     videoBaseURL,
		HeadersFunc: failingHeaders(videoURLErr),
	})
	imageBaseURL := strings.TrimSuffix(cfg.ImageBaseURL, "/")
	if imageURLErr != nil {
		imageBaseURL = "" // never the default: every image request fails first
	} else if imageBaseURL == "" {
		imageBaseURL = DefaultImageBaseURL
	}
	imageClient := internalhttp.NewClient(internalhttp.Config{HTTPClient: cfg.HTTPClient, BaseURL: imageBaseURL, HeadersFunc: failingHeaders(imageURLErr)})

	return &Provider{
		config:            cfg,
		anthropicProvider: anthropicProvider,
		anthropicConfig:   anthropicConfig,
		videoClient:       videoClient,
		videoBaseURL:      videoBaseURL,
		videoURLErr:       videoURLErr,
		imageURLErr:       imageURLErr,
		imageClient:       imageClient,
		imageBaseURL:      imageBaseURL,
	}
}

// failingHeaders is the headers function that fails every request with err
// (nil for no error).
func failingHeaders(err error) func() (map[string]string, error) {
	if err == nil {
		return nil
	}
	return func() (map[string]string, error) { return nil, err }
}

// resolveVideoHeaders builds the headers for a MiniMax video API request,
// resolving the API key fresh on every call (TS `getVideoHeaders`, a closure
// re-invoked per request via `resolve(this.config.headers)` — not resolved
// once and cached) and layering per-request headers over the provider's
// configured ones (TS `combineHeaders(await resolve(this.config.headers),
// options.headers)`: request headers win).
func (p *Provider) resolveVideoHeaders(ctx context.Context, requestHeaders map[string]string) (map[string]string, error) {
	// TS loadApiKey: a missing key is a LoadAPIKeyError.
	authHeaders, err := providerutils.RequestAuthHeaderFunc(ctx, p.config.Headers, providerutils.ResolveAPIKeyOptions{
		APIKey: p.config.APIKey, APIKeyFunc: p.config.APIKeyFunc, EnvVar: "MINIMAX_API_KEY", Description: "MiniMax API key",
	}, "Authorization", "Bearer ")
	if err != nil {
		return nil, err
	}
	// Later maps win over a header of any spelling (TS combineHeaders,
	// lower-cased in entry order).
	headers := internalhttp.MergeHeaders(authHeaders, p.config.Headers, requestHeaders)
	return version.WithUserAgentSuffix(headers, version.ProviderUserAgent("minimax")), nil
}

// CreateMiniMax creates a new MiniMax provider.
//
// It mirrors the TypeScript SDK createMiniMax export while New remains the
// idiomatic Go constructor.
func CreateMiniMax(cfg Config) *Provider {
	return New(cfg)
}

// Name returns the provider name.
func (p *Provider) Name() string {
	return "minimax"
}

// LanguageModel returns a MiniMax chat model by ID.
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return NewLanguageModel(p, modelID), nil
}

// ChatModel is an alias for LanguageModel (TS provider.chat).
func (p *Provider) ChatModel(modelID string) (provider.LanguageModel, error) {
	return p.LanguageModel(modelID)
}

// EmbeddingModel returns an error: MiniMax does not support embeddings (TS
// createMiniMax throws NoSuchModelError for embeddingModel).
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

// ImageModel returns a MiniMax image generation or editing model, such as
// ModelH3Image (TS provider.imageModel, c4c8523cc3).
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return newImageModel(p, modelID), nil
}

// Image is an alias for ImageModel (TS provider.image).
func (p *Provider) Image(modelID string) (provider.ImageModel, error) {
	return p.ImageModel(modelID)
}

// SpeechModel returns an error: MiniMax's chat surface does not support
// speech synthesis.
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

// TranscriptionModel returns an error: MiniMax's chat surface does not
// support transcription.
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

// RerankingModel returns an error: MiniMax does not support reranking.
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

// VideoModel returns a MiniMax video generation model by ID (TS
// provider.video / provider.videoModel).
func (p *Provider) VideoModel(modelID string) (provider.VideoModelV3, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID is required")
	}
	return newVideoModel(p, modelID), nil
}
