package deepinfra

import (
	"context"
	stdhttp "net/http"
	"strings"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// DefaultBaseURL is DeepInfra's OpenAI-compatible chat base URL. Image
// generation uses a sibling "/inference" root instead of "/openai"
// (deriveDeepInfraImageBaseURL); image editing shares this chat base URL
// (TS: baseURL ?? 'https://api.deepinfra.com/v1', with "/openai"/"/inference"
// suffixes — Config.BaseURL here is the already-suffixed chat URL, matching
// this package's pre-existing convention).
const DefaultBaseURL = "https://api.deepinfra.com/v1/openai"

// Provider implements the provider.Provider interface for DeepInfra.
// Chat is OpenAI-compatible, so it builds on the OpenAI implementation with
// custom fixes for token counting issues. Image generation is DeepInfra's
// own protocol; only image editing is OpenAI-compatible.
type Provider struct {
	*openai.Provider

	apiKey       string
	imageBaseURL string
	editBaseURL  string
	headers      map[string]string
	apiKeyFunc   providerutils.APIKeyFunc
	httpClient   *stdhttp.Client
}

// Config contains configuration for the DeepInfra provider
type Config struct {
	// APIKey is the DeepInfra API key
	APIKey string

	// BaseURL is the base URL for the DeepInfra chat API (optional).
	// Default: https://api.deepinfra.com/v1/openai
	BaseURL string

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string

	// APIKeyFunc resolves the API key before each request with the
	// request's context (TS `apiKey: Resolvable<string>`, 7716e189ee), for
	// chat, completion, embedding and image calls. DEEPINFRA_API_KEY is not
	// read when it is set; setting both APIKey and APIKeyFunc fails every
	// request with an InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting), for chat, completion, embedding and image calls. Nil uses
	// the SDK default client.
	HTTPClient *stdhttp.Client
}

// New creates a new DeepInfra provider
// DeepInfra uses OpenAI-compatible API
func New(cfg Config) *Provider {
	// TS loadApiKey: the key defaults to the DEEPINFRA_API_KEY environment variable.
	if cfg.APIKeyFunc == nil {
		cfg.APIKey = providerutils.APIKeyOrEnv(cfg.APIKey, "DEEPINFRA_API_KEY")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	structuredOutputs := true
	openaiProvider := openai.New(openai.Config{
		APIKey:            cfg.APIKey,
		APIKeyFunc:        cfg.APIKeyFunc,
		APIKeyEnvVar:      "DEEPINFRA_API_KEY",
		APIKeyDescription: "DeepInfra's API key",
		BaseURL:           baseURL,
		Headers:           cfg.Headers,
		// TS provider ids deepinfra.chat / .completion / .embedding: the
		// name keys providerOptions and providerMetadata.
		Name: "deepinfra",
		// TS DeepInfraChatLanguageModel extends OpenAICompatibleChatLanguageModel,
		// which supports video_url content parts (7dd9ec320c).
		AllowVideo:                true,
		OpenAICompatible:          true,
		SupportsStructuredOutputs: &structuredOutputs, // TS supportsStructuredOutputs: true
		// TS deepinfra models use defaultOpenAICompatibleErrorStructure.
		CompatErrorStructure: providerutils.OpenAICompatibleAPIError,
		UserAgentName:        "deepinfra",
		HTTPClient:           cfg.HTTPClient,
	})

	return &Provider{
		Provider:     openaiProvider,
		apiKey:       cfg.APIKey,
		apiKeyFunc:   cfg.APIKeyFunc,
		imageBaseURL: deriveDeepInfraImageBaseURL(baseURL),
		editBaseURL:  baseURL,
		headers:      cfg.Headers,
		httpClient:   cfg.HTTPClient,
	}
}

// deriveDeepInfraImageBaseURL swaps a chat base URL's "/openai" suffix for
// DeepInfra's image generation root, "/inference" (TS: baseURL + '/inference'
// vs. baseURL + '/openai', both built from the same root). When the chat
// base URL doesn't end in "/openai" (e.g. a caller pointed it at a custom
// endpoint entirely), "/inference" is appended to it as a best-effort default
// rather than guessing at an unrelated root.
func deriveDeepInfraImageBaseURL(chatBaseURL string) string {
	trimmed := strings.TrimRight(chatBaseURL, "/")
	if root, ok := strings.CutSuffix(trimmed, "/openai"); ok {
		return root + "/inference"
	}
	return trimmed + "/inference"
}

func (p *Provider) requestHeaders() map[string]string {
	// TS {Authorization, ...options.headers}: a config header of any
	// spelling wins.
	return internalhttp.MergeHeaders(map[string]string{
		"Authorization": "Bearer " + p.apiKey,
		"Content-Type":  "application/json",
	}, p.headers)
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "deepinfra"
}

// LanguageModel returns a language model with DeepInfra-specific fixes
// This includes token counting corrections for Gemini/Gemma models
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return NewLanguageModel(p.Provider, modelID), nil
}

// ImageModel returns a DeepInfra image generation model.
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return NewImageModel(p, modelID, p.imageBaseURL, p.editBaseURL), nil
}

// imageClient builds a client pointed at the given base URL, sharing this
// provider's API key/headers (TS getCommonModelConfig-equivalent for the
// image model, which is not OpenAI-compatible and so cannot reuse
// *openai.Provider's client).
func (p *Provider) imageClient(baseURL string) *internalhttp.Client {
	return internalhttp.NewClient(internalhttp.Config{
		BaseURL:    baseURL,
		HTTPClient: p.httpClient,
		Headers:    version.WithUserAgentSuffix(p.requestHeaders(), version.ProviderUserAgent("deepinfra")),
		// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
		HeadersFuncCtx: p.imageAuthHeader,
	})
}

// resolvedImageClient resolves the credential now and returns an
// imageClient that sends it without resolving it again: the TS edit request
// resolves config.headers before it downloads the input files.
func (p *Provider) resolvedImageClient(ctx context.Context, baseURL string) (*internalhttp.Client, error) {
	auth, err := p.imageAuthHeader(ctx)
	if err != nil {
		return nil, err
	}
	return internalhttp.NewClient(internalhttp.Config{
		BaseURL:    baseURL,
		HTTPClient: p.httpClient,
		Headers:    version.WithUserAgentSuffix(p.requestHeaders(), version.ProviderUserAgent("deepinfra")),
		HeadersFuncCtx: func(context.Context) (map[string]string, error) {
			return auth, nil
		},
	}), nil
}

func (p *Provider) imageAuthHeader(ctx context.Context) (map[string]string, error) {
	return providerutils.RequestAuthHeaderFunc(ctx, p.headers, providerutils.ResolveAPIKeyOptions{
		APIKey: p.apiKey, APIKeyFunc: p.apiKeyFunc, EnvVar: "DEEPINFRA_API_KEY", Description: "DeepInfra's API key",
	}, "Authorization", "Bearer ")
}

// SpeechModel returns a NoSuchModelError: TS createDeepInfra has no speech
// factory (provc-05).
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

// TranscriptionModel returns a NoSuchModelError: TS createDeepInfra has no
// transcription factory (provc-05).
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}
