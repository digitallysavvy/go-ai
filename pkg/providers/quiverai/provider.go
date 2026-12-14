package quiverai

import (
	"context"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	stdhttp "net/http"
	"os"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

const defaultBaseURL = "https://api.quiver.ai/v1"

// customToolID identifies QuiverAI's caller-executed custom tool, mirroring
// TS's `customToolId: 'quiverai.custom'` provider setting.
const customToolID = "quiverai.custom"

// Config contains configuration for the QuiverAI provider.
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	APIKey  string            `json:"apiKey,omitempty"`
	BaseURL string            `json:"baseURL,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`

	// APIKeyFunc resolves the key per request instead of APIKey (TS
	// `apiKey: Resolvable<string>`, 7716e189ee). The environment is not
	// read when it is set; setting both is an InvalidArgumentError. The func
	// gets the request's context.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`
}

// quiverAIAuthHeader is the per-request Authorization header: from
// APIKeyFunc when set, else APIKey or QUIVERAI_API_KEY.
func quiverAIAuthHeader(ctx context.Context, cfg Config) (map[string]string, error) {
	if cfg.APIKeyFunc != nil {
		return providerutils.RequestAuthHeaderFunc(ctx, cfg.Headers, providerutils.ResolveAPIKeyOptions{
			APIKey: cfg.APIKey, APIKeyFunc: cfg.APIKeyFunc, EnvVar: "QUIVERAI_API_KEY", Description: "QuiverAI",
		}, "Authorization", "Bearer ")
	}
	return providerutils.RequestAuthHeader(cfg.Headers, cfg.APIKey, "QUIVERAI_API_KEY", "QuiverAI", "Authorization", "Bearer ")
}

// Provider implements SVG generation and vectorization for QuiverAI.
type Provider struct {
	config Config
	client *internalhttp.Client
}

// resolveQuiverAIConfig resolves APIKey/BaseURL against the QUIVERAI_API_KEY
// / QUIVERAI_BASE_URL environment variables and the package default base
// URL, shared by New (image model client) and LanguageModel (Open Responses
// transport) so both use identical credentials/endpoint resolution.
func resolveQuiverAIConfig(cfg Config) (apiKey, baseURL string) {
	apiKey = cfg.APIKey
	if apiKey == "" && cfg.APIKeyFunc == nil {
		apiKey = os.Getenv("QUIVERAI_API_KEY")
	}
	baseURL = cfg.BaseURL
	if baseURL == "" {
		baseURL = os.Getenv("QUIVERAI_BASE_URL")
	}
	// TS withoutTrailingSlash(loadOptionalSetting(...)) ?? defaultBaseURL.
	baseURL = providerutils.WithoutTrailingSlash(baseURL)
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	return apiKey, baseURL
}

// New creates a QuiverAI provider. APIKey and BaseURL fall back to
// QUIVERAI_API_KEY and QUIVERAI_BASE_URL to mirror the TypeScript SDK.
func New(cfg Config) *Provider {
	apiKey, baseURL := resolveQuiverAIConfig(cfg)
	headers := version.WithUserAgentSuffix(internalhttp.MergeHeaders(map[string]string{
		"Authorization": "Bearer " + apiKey,
		"Content-Type":  "application/json",
	}, cfg.Headers), version.ProviderUserAgent("quiverai"))
	return &Provider{
		config: cfg,
		client: internalhttp.NewClient(internalhttp.Config{
			HTTPClient: cfg.HTTPClient,
			BaseURL:    baseURL,
			Headers:    headers,
			// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
			HeadersFuncCtx: func(ctx context.Context) (map[string]string, error) {
				return quiverAIAuthHeader(ctx, cfg)
			},
		}),
	}
}

// CreateQuiverAI mirrors the TypeScript createQuiverAI export.
func CreateQuiverAI(cfg Config) *Provider {
	return New(cfg)
}

func (p *Provider) Name() string { return "quiverai" }

// LanguageModel creates a language model for the QuiverAI Responses API
// (Arrow 2 / Arrow 2 Telos), reusing the Open Responses transport with
// QuiverAI's request policy layered on top. Mirrors the TS SDK's
// createQuiverAI().languageModel.
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		modelID = ModelArrow2
	}
	apiKey, baseURL := resolveQuiverAIConfig(p.config)
	structuredOutputsDisabled := false
	var headersFunc func() (map[string]string, error)
	if p.config.APIKeyFunc == nil {
		headersFunc = func() (map[string]string, error) {
			return quiverAIAuthHeader(context.Background(), p.config)
		}
	}
	orProvider := openresponses.New(openresponses.Config{
		BaseURL: baseURL + "/responses",
		APIKey:  apiKey,
		// An APIKeyFunc is resolved by the Open Responses client with the
		// request's context (both set fails the request, as in New).
		APIKeyFunc:               requireQuiverAIKey(p.config.APIKeyFunc),
		Headers:                  p.config.Headers,
		HeadersFunc:              headersFunc,
		Name:                     "quiverai",
		HTTPClient:               p.config.HTTPClient,
		StrictResponseInput:      true,
		CustomToolID:             customToolID,
		StructuredOutputs:        &structuredOutputsDisabled,
		FailedResponseHandler:    quiverAIFailedResponseHandler,
		GetResponseErrorMetadata: quiverAIResponseErrorMetadata,
		UserAgentSuffix:          version.ProviderUserAgent("quiverai"),
	})
	inner, err := orProvider.LanguageModel(modelID)
	if err != nil {
		return nil, err
	}
	return NewLanguageModel(inner, modelID, p.config), nil
}

func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	if modelID == "" {
		modelID = ModelArrow11
	}
	return NewImageModel(p, modelID), nil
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

func (p *Provider) Client() *internalhttp.Client { return p.client }

// Tools returns a factory for QuiverAI's caller-executed tools (currently
// just CustomTool), mirroring the TS SDK's `quiverai.tools` (aliased from
// the underlying Open Responses provider's `tools`).
func (p *Provider) Tools() *openresponses.Tools {
	return openresponses.NewTools(customToolID)
}

// requireQuiverAIKey makes the QuiverAI key required where the Open Responses
// client treats its key as optional: an empty or blank result of the caller's
// function is a LoadAPIKeyError, never an unauthenticated request (round 118;
// the Open Responses client sends no Authorization header for an empty key).
// The wrapper runs inside the client's isolated credential call, so a panic in
// fn is routed there.
func requireQuiverAIKey(fn providerutils.APIKeyFunc) providerutils.APIKeyFunc {
	if fn == nil {
		return nil
	}
	return func(ctx context.Context) (string, error) {
		key, err := fn(ctx)
		if err != nil {
			return "", err
		}
		if providerutils.JSTrim(key) == "" {
			return "", &providererrors.LoadAPIKeyError{Message: "QuiverAI API key must be a non-empty string."}
		}
		return key, nil
	}
}
