// Package googlevertex implements the Go equivalent of TS's
// @ai-sdk/google-vertex: Gemini, Anthropic (via the anthropic subpackage),
// and Grok (via the xai subpackage) models served through Google Vertex AI,
// alongside Vertex-hosted embedding, image, video, speech, and
// transcription models. Gemini-family chat/generation logic is shared with
// pkg/providers/google through pkg/providers/gemini; OAuth2 Bearer
// authentication (or Express Mode API-key auth) and Vertex's
// region/project-scoped base URLs are this package's own concern.

package googlevertex

import (
	"context"
	"fmt"
	stdhttp "net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	anthropicprovider "github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	googleprovider "github.com/digitallysavvy/go-ai/pkg/providers/google"
	vertexanthropic "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/anthropic"
	vertexinternal "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/internal"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
	"golang.org/x/oauth2"
)

const (
	// DefaultBaseURL is the default Google Vertex AI API base URL template
	// {region} and {project} will be replaced with actual values
	DefaultBaseURLTemplate = "https://{region}-aiplatform.googleapis.com/v1beta1/projects/{project}/locations/{region}/publishers/google"
)

// Provider implements the provider.Provider interface for Google Vertex AI
type Provider struct {
	config Config

	// mergedHeaders and httpClient are the project/location independent
	// pieces of every request client; the clients themselves are derived
	// lazily (see clients) because TS reads GOOGLE_VERTEX_PROJECT and
	// GOOGLE_VERTEX_LOCATION when a model is created, not when the provider
	// is.
	mergedHeaders map[string]string
	httpClient    *stdhttp.Client

	mu     sync.Mutex
	cached *vertexClients

	// liveWebSocketOrigin replaces the Gemini Live transcription WebSocket
	// origin ("wss://{vertexHost}"); tests only.
	liveWebSocketOrigin string
}

// vertexClients holds the request clients derived from the resolved project
// and location.
type vertexClients struct {
	project, location string

	client *http.Client

	// endpointClient targets the endpoint-style base URL (no
	// "/publishers/google" suffix), used for tuned models addressed as
	// "endpoints/{id}" (TS isEndpointModelId / loadBaseURL({endpoint: true})).
	// nil when the caller supplied an explicit BaseURL, matching TS: an
	// explicit baseURL is used verbatim regardless of the endpoint flag.
	endpointClient *http.Client

	// cloudTTSClient targets the (non-regional) Cloud Text-to-Speech
	// synthesize endpoint for Chirp 3: HD voices, reusing the same
	// OAuth-authenticated *stdhttp.Client as client/endpointClient. nil in
	// Express Mode (API key auth), which Chirp speech models reject outright.
	cloudTTSClient *http.Client
}

// defaultCloudTTSSynthesizeURL is the (non-regional) Cloud Text-to-Speech
// synthesize endpoint used by Chirp 3: HD voices
// (TS CLOUD_TTS_SYNTHESIZE_URL). Unlike Vertex AI and Speech-to-Text, Cloud
// Text-to-Speech has a single global host, not a per-region one.
const defaultCloudTTSSynthesizeURL = "https://texttospeech.googleapis.com/v1/text:synthesize"

// isEndpointModelID mirrors TS isEndpointModelId: tuned models are served
// from a deployed endpoint and addressed by their "endpoints/{id}" resource,
// which replaces "publishers/google/models/{id}".
// https://cloud.google.com/vertex-ai/generative-ai/docs/deploy/overview
func isEndpointModelID(modelID string) bool {
	return strings.HasPrefix(modelID, "endpoints/")
}

// Config contains configuration for the Google Vertex AI provider
type Config struct {
	// APIKey enables Vertex express-mode authentication (x-goog-api-key).
	// When set, AccessToken/AuthToken/TokenSource are ignored.
	APIKey string

	// APIKeyFunc enables Vertex express mode with a key resolved before each
	// request (TS apiKey given as a function, 7716e189ee). It must return a
	// non-empty key ("Google Vertex API key must be a non-empty string."
	// otherwise), wins over GOOGLE_VERTEX_API_KEY and cannot be combined with
	// APIKey.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// Project is the Google Cloud project ID
	Project string

	// Location is the Google Cloud location (e.g., "us-central1")
	Location string

	// AccessToken is the OAuth2 access token for authentication
	// This can be obtained from Google Cloud SDK or service account
	// Deprecated: prefer AuthToken or TokenSource for automatic refresh.
	AccessToken string

	// AuthToken returns a bearer token per request. When set, it overrides
	// AccessToken and TokenSource.
	AuthToken func(ctx context.Context) (string, error) `json:"-"`

	// TokenSource provides OAuth2 tokens. Used when AuthToken and AccessToken
	// are not set. When none of AuthToken, AccessToken and TokenSource is set,
	// Application Default Credentials are used (GOOGLE_APPLICATION_CREDENTIALS,
	// gcloud user credentials, or the metadata server), like TS createVertex.
	TokenSource oauth2.TokenSource `json:"-"`

	// BaseURL is the base URL for the Vertex AI API (optional, computed from project/location if not provided)
	BaseURL string

	// CloudTTSBaseURL overrides the Cloud Text-to-Speech synthesize endpoint
	// used by Chirp 3: HD voices (default: the real, non-regional
	// texttospeech.googleapis.com host). Primarily for tests.
	CloudTTSBaseURL string

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string `json:"headers,omitempty"`

	// HTTPClient overrides the HTTP client used for requests.
	HTTPClient *stdhttp.Client `json:"-"`

	// ToolResultDownloads configures downloading of remote files referenced
	// by tool-result content before sending them to Vertex as inline data
	// (Vertex function responses only accept inline data, unlike the Google
	// Generative AI API). Matches TS GoogleVertexProviderSettings.toolResultDownloads.
	ToolResultDownloads ToolResultDownloadsConfig

	// GenerateID generates the ids the chat, image and Interactions models
	// create (tool calls without an id, sources, processing steps). TS
	// `generateId`; defaults to a random id.
	GenerateID func() string `json:"-"`
}

// ToolResultDownloadsConfig configures the Vertex tool-result file downloader.
type ToolResultDownloadsConfig struct {
	// MaxBytes is the maximum size in bytes for each downloaded file.
	// Defaults to 7 MiB (TS toolResultDownloads.maxBytes default) when zero.
	MaxBytes int64
}

type cachedTokenSource struct {
	mu      sync.Mutex
	token   string
	expiry  time.Time
	resolve func(ctx context.Context) (string, time.Time, error)
}

// defaultADCToken returns a cached Application Default Credentials access
// token. It is a variable so tests can substitute it.
var defaultADCToken = func(ctx context.Context) (string, error) {
	return defaultMaasTokenCache.tokenFor(ctx)
}

func adcAccessToken(ctx context.Context) (string, time.Time, error) {
	token, err := defaultADCToken(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	// defaultADCToken already caches by expiry; keep this short so the
	// per-provider cache re-asks it frequently.
	return token, time.Now().Add(1 * time.Minute), nil
}

func (c *cachedTokenSource) tokenFor(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.token != "" && now.Before(c.expiry.Add(-5*time.Minute)) {
		return c.token, nil
	}
	token, expiry, err := c.resolve(ctx)
	if err != nil {
		return "", err
	}
	c.token = token
	c.expiry = expiry
	return token, nil
}

// New creates a new Google Vertex AI provider with the given configuration.
//
// Like TS createGoogleVertex, only the API key is read from the environment
// here. Project and location (GOOGLE_VERTEX_PROJECT / GOOGLE_VERTEX_LOCATION)
// are read lazily when a model is created, and a missing value is reported
// then (TS loadSetting inside loadBaseURL).
func New(cfg Config) (*Provider, error) {
	if cfg.APIKey == "" && cfg.APIKeyFunc == nil {
		cfg.APIKey = os.Getenv("GOOGLE_VERTEX_API_KEY")
	}
	express := cfg.APIKey != "" || cfg.APIKeyFunc != nil

	headers := map[string]string{
		"Content-Type": "application/json",
	}
	httpClient := cfg.HTTPClient

	if !express {
		// With no AuthToken, AccessToken or TokenSource, authentication falls
		// back to Application Default Credentials, resolved lazily on the
		// first request (TS createVertex defaults to google-auth-library).
		tokenCache := &cachedTokenSource{
			resolve: func(ctx context.Context) (string, time.Time, error) {
				if cfg.AuthToken != nil {
					token, err := cfg.AuthToken(ctx)
					if err != nil {
						return "", time.Time{}, err
					}
					return token, time.Now().Add(1 * time.Hour), nil
				}
				if cfg.AccessToken != "" {
					return cfg.AccessToken, time.Now().Add(24 * time.Hour), nil
				}
				if cfg.TokenSource != nil {
					token, err := cfg.TokenSource.Token()
					if err != nil {
						return "", time.Time{}, fmt.Errorf("failed to resolve vertex auth token: %w", err)
					}
					if token == nil || token.AccessToken == "" {
						return "", time.Time{}, fmt.Errorf("resolved empty vertex auth token")
					}
					return token.AccessToken, token.Expiry, nil
				}
				return adcAccessToken(ctx)
			},
		}
		baseTransport := stdhttp.RoundTripper(stdhttp.DefaultTransport)
		if httpClient != nil && httpClient.Transport != nil {
			baseTransport = httpClient.Transport
		}
		// A copy of the caller's client keeps its Timeout, Jar and
		// CheckRedirect; only the transport is wrapped.
		client := &stdhttp.Client{}
		if httpClient != nil {
			*client = *httpClient
		}
		client.Transport = &vertexinternal.AuthTransport{
			Base: baseTransport,
			TokenFunc: func(ctx context.Context) (string, error) {
				// Token override bypasses cached credentials.
				if cfg.AuthToken != nil {
					return cfg.AuthToken(ctx)
				}
				return tokenCache.tokenFor(ctx)
			},
		}
		httpClient = client
	}

	if cfg.APIKeyFunc != nil {
		// TS createExpressModeFetch resolves the key per request and sets
		// x-goog-api-key last.
		baseTransport := stdhttp.RoundTripper(stdhttp.DefaultTransport)
		if httpClient != nil && httpClient.Transport != nil {
			baseTransport = httpClient.Transport
		}
		client := &stdhttp.Client{}
		if httpClient != nil {
			*client = *httpClient
		}
		client.Transport = &vertexExpressTransport{base: baseTransport, apiKey: cfg.APIKey, apiKeyFunc: cfg.APIKeyFunc}
		httpClient = client
	}

	mergedHeaders := http.MergeHeaders(headers, cfg.Headers)
	if express {
		// TS express mode fetch sets x-goog-api-key last, so the key wins over
		// any header of the same name.
		for k := range mergedHeaders {
			if strings.EqualFold(k, "x-goog-api-key") {
				delete(mergedHeaders, k)
			}
		}
		if cfg.APIKeyFunc == nil {
			mergedHeaders["x-goog-api-key"] = cfg.APIKey
		}
	}
	mergedHeaders = version.WithUserAgentSuffix(mergedHeaders, version.ProviderUserAgent("google-vertex"))

	return &Provider{
		config:        cfg,
		mergedHeaders: mergedHeaders,
		httpClient:    httpClient,
	}, nil
}

// project returns the configured project, falling back to
// GOOGLE_VERTEX_PROJECT at call time (TS loadSetting).
func (p *Provider) project() string {
	if p.config.Project != "" {
		return p.config.Project
	}
	return os.Getenv("GOOGLE_VERTEX_PROJECT")
}

// location returns the configured location, falling back to
// GOOGLE_VERTEX_LOCATION at call time (TS loadSetting).
func (p *Provider) location() string {
	if p.config.Location != "" {
		return p.config.Location
	}
	return os.Getenv("GOOGLE_VERTEX_LOCATION")
}

// loadLocation ports TS loadGoogleVertexLocation: the location must be set
// and a single DNS label.
func (p *Provider) loadLocation() (string, error) {
	location := p.location()
	if location == "" {
		return "", providererrors.NewLoadSettingError("Google Vertex location", "location", "GOOGLE_VERTEX_LOCATION") // TS loadSetting
	}
	// Location is interpolated directly into the request host
	// (https://{location}-aiplatform.googleapis.com/...), so only a
	// single DNS label is accepted; a value like "user@internal:8080/#"
	// could otherwise rewrite the request destination. Ports TS
	// google-vertex-provider-base.ts (TS #21842).
	if !providerutils.IsValidHostnamePart(location) {
		return "", providererrors.NewArgumentError("location", "Invalid Google Vertex location. Expected a single DNS label (letters, digits, and hyphens). Use `baseURL` for custom endpoints.", nil)
	}
	return location, nil
}

// loadProject ports TS loadGoogleVertexProject.
func (p *Provider) loadProject() (string, error) {
	project := p.project()
	if project == "" {
		return "", providererrors.NewLoadSettingError("Google Vertex project", "project", "GOOGLE_VERTEX_PROJECT") // TS loadSetting
	}
	return project, nil
}

// clients derives the request clients, reading the project and location
// lazily like TS loadBaseURL (called from createConfig for every model).
// Project and location are only needed to derive the base URL; TS
// loadBaseURL returns an explicit baseURL before loading either. The result
// is cached while the resolved project and location are unchanged.
func (p *Provider) clients() (*vertexClients, error) {
	cfg := p.config
	// An explicit base URL that is invalid is an error on every request, never a
	// derived or default endpoint.
	if err := providerutils.CheckBaseURL(cfg.BaseURL); err != nil {
		return nil, err
	}
	// TS withoutTrailingSlash(options.baseURL): one trailing slash is dropped.
	baseURL := strings.TrimSuffix(cfg.BaseURL, "/")
	var project, location string
	var endpointBaseURL string

	switch {
	case cfg.APIKey != "" || cfg.APIKeyFunc != nil:
		// Vertex express mode (TS parity): API key auth and publishers/google
		// base URL. Tuned "endpoints/{id}" models are rejected in Express
		// Mode (checked in LanguageModel), so no endpoint-style base URL is
		// needed here.
		if baseURL == "" {
			baseURL = "https://aiplatform.googleapis.com/v1/publishers/google"
		}
	case baseURL == "":
		var err error
		if location, err = p.loadLocation(); err != nil {
			return nil, err
		}
		if project, err = p.loadProject(); err != nil {
			return nil, err
		}
		baseURL = fmt.Sprintf("https://%s/v1beta1/projects/%s/locations/%s/publishers/google",
			vertexHost(location), project, location)
		// Tuned models are addressed via their deployed endpoint
		// ".../locations/{region}/endpoints/{id}" instead of the
		// base-model ".../publishers/google/models/{id}" path, so they
		// omit the "/publishers/google" suffix (TS loadBaseURL({endpoint: true})).
		endpointBaseURL = fmt.Sprintf("https://%s/v1beta1/projects/%s/locations/%s",
			vertexHost(location), project, location)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.cached; c != nil && c.project == project && c.location == location {
		return c, nil
	}

	c := &vertexClients{project: project, location: location}
	c.client = http.NewClient(http.Config{
		BaseURL:    baseURL,
		Headers:    p.mergedHeaders,
		HTTPClient: p.httpClient,
	})
	// An explicit BaseURL is used verbatim for every model (TS: loadBaseURL
	// returns `options.baseURL` unconditionally when set, ignoring the
	// endpoint flag), so the alternate client only exists for auto-derived URLs.
	if endpointBaseURL != "" {
		c.endpointClient = http.NewClient(http.Config{
			BaseURL:    endpointBaseURL,
			Headers:    p.mergedHeaders,
			HTTPClient: p.httpClient,
		})
	}
	// Chirp speech models reject Express Mode outright (checked in
	// SpeechModel), so the Cloud TTS client is only built for OAuth auth.
	if cfg.APIKey == "" && cfg.APIKeyFunc == nil {
		cloudTTSBaseURL := cfg.CloudTTSBaseURL
		ttsErr := providerutils.CheckBaseURLField("cloudTTSBaseURL", cfg.CloudTTSBaseURL)
		if cloudTTSBaseURL == "" || ttsErr != nil {
			cloudTTSBaseURL = defaultCloudTTSSynthesizeURL
			if ttsErr != nil {
				cloudTTSBaseURL = "" // never the default: every request fails first
			}
		}
		ttsCfg := http.Config{
			BaseURL:    cloudTTSBaseURL,
			Headers:    p.mergedHeaders,
			HTTPClient: p.httpClient,
		}
		if ttsErr != nil {
			ttsCfg.HeadersFunc = func() (map[string]string, error) { return nil, ttsErr }
		}
		c.cloudTTSClient = http.NewClient(ttsCfg)
	}
	p.cached = c
	return c, nil
}

// failingRoundTripper reports a deferred configuration error (missing
// project/location) from requests of a model constructed through an exported
// New* constructor that has no error return.
type failingRoundTripper struct{ err error }

func (f failingRoundTripper) RoundTrip(req *stdhttp.Request) (*stdhttp.Response, error) {
	// A RoundTripper closes the request body, even on errors.
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return nil, http.RejectFetch(f.err)
}

// mainClient returns the base-model request client, or a client that fails
// every request with the project/location error.
func (p *Provider) mainClient() *http.Client {
	c, err := p.clients()
	if err != nil {
		return http.NewClient(http.Config{
			BaseURL:    "https://invalid.invalid",
			HTTPClient: &stdhttp.Client{Transport: failingRoundTripper{err}},
		})
	}
	return c.client
}

func vertexHost(location string) string {
	switch location {
	case "global":
		return "aiplatform.googleapis.com"
	case "eu", "us":
		return fmt.Sprintf("aiplatform.%s.rep.googleapis.com", location)
	default:
		return fmt.Sprintf("%s-aiplatform.googleapis.com", location)
	}
}

// CreateGoogleVertex creates a new Google Vertex AI provider.
//
// It mirrors the TypeScript SDK createGoogleVertex export while New remains the
// idiomatic Go constructor.
func CreateGoogleVertex(cfg Config) (*Provider, error) {
	return New(cfg)
}

// CreateVertex creates a new Google Vertex AI provider.
//
// Deprecated: use CreateGoogleVertex.
func CreateVertex(cfg Config) (*Provider, error) {
	return CreateGoogleVertex(cfg)
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "google-vertex"
}

// LanguageModel returns a language model by ID
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	// Validate model ID
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}
	if isEndpointModelID(modelID) && p.expressMode() {
		return nil, fmt.Errorf("Google Vertex tuned models do not support Express Mode API keys. Use standard Google Cloud credentials instead.") //nolint:staticcheck // matches TS SDK's exact error text
	}

	if _, err := p.clients(); err != nil {
		return nil, err
	}
	return NewLanguageModel(p, modelID), nil
}

// Interactions returns a language model backed by the Gemini Interactions
// API (`.../locations/{region}/interactions`) on Vertex. It reuses the base
// google package's InteractionsLanguageModel (TS: the exact same
// GoogleInteractionsLanguageModel class, just constructed with a
// Vertex-flavored config) with Vertex's OAuth-authenticated client and
// location-scoped, endpoint-style base URL (no "/publishers/google" suffix).
func (p *Provider) Interactions(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}
	if p.expressMode() {
		return nil, fmt.Errorf("Google Vertex Interactions models do not support Express Mode API keys. Use standard Google Cloud credentials instead.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	if _, err := p.clients(); err != nil {
		return nil, err
	}
	return googleprovider.NewInteractionsLanguageModelWithConfig(p.interactionsConfig(), modelID), nil
}

// InteractionsAgent returns a Vertex Interactions API model for a Gemini
// agent preset (e.g. Deep Research).
func (p *Provider) InteractionsAgent(agent string) (provider.LanguageModel, error) {
	if agent == "" {
		return nil, fmt.Errorf("agent cannot be empty")
	}
	if p.expressMode() {
		return nil, fmt.Errorf("Google Vertex Interactions models do not support Express Mode API keys. Use standard Google Cloud credentials instead.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	if _, err := p.clients(); err != nil {
		return nil, err
	}
	return googleprovider.NewInteractionsAgentModelWithConfig(p.interactionsConfig(), agent), nil
}

// InteractionsManagedAgent returns a Vertex Interactions API model for a
// user-defined agent created via the Agent Builder API.
func (p *Provider) InteractionsManagedAgent(id string) (provider.LanguageModel, error) {
	if id == "" {
		return nil, fmt.Errorf("managed agent id cannot be empty")
	}
	if p.expressMode() {
		return nil, fmt.Errorf("Google Vertex Interactions models do not support Express Mode API keys. Use standard Google Cloud credentials instead.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	if _, err := p.clients(); err != nil {
		return nil, err
	}
	return googleprovider.NewInteractionsManagedAgentModelWithConfig(p.interactionsConfig(), id), nil
}

// interactionsConfig builds the InteractionsConfig for Vertex: the
// endpoint-style client when available (no "/publishers/google" suffix,
// matching TS `createConfig('interactions', { endpoint: true })`), falling
// back to the regular client when the caller supplied an explicit BaseURL
// (TS loadBaseURL returns an explicit baseURL verbatim regardless of the
// endpoint flag, so there is no separate endpoint client in that case).
func (p *Provider) interactionsConfig() googleprovider.InteractionsConfig {
	client := p.mainClient()
	if c, err := p.clients(); err == nil && c.endpointClient != nil {
		client = c.endpointClient
	}
	return googleprovider.InteractionsConfig{
		ProviderName: "google.vertex.interactions",
		Client:       client,
		GenerateID:   p.config.GenerateID,
		SerializableConfig: func() map[string]interface{} {
			return provider.SerializableConfig(p.config)
		},
	}
}

// AnthropicModel returns a Claude language model routed through Vertex AI's
// Anthropic publisher endpoint.
func (p *Provider) AnthropicModel(modelID string, settings ...*anthropicprovider.ModelOptions) (provider.LanguageModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}
	var opts *anthropicprovider.ModelOptions
	if len(settings) > 0 {
		opts = settings[0]
	}
	vertexAnthropic := vertexanthropic.NewGoogleVertexAnthropicProvider(vertexanthropic.Options{
		Project:   p.project(),
		Location:  p.location(),
		BaseURL:   p.config.BaseURL,
		Headers:   p.config.Headers,
		AuthToken: p.vertexAuthToken,
	})
	return vertexAnthropic.LanguageModelWithOptions(modelID, opts)
}

// vertexAuthToken resolves a bearer token for any Vertex-authenticated
// sub-request using this provider's configured credentials (AuthToken,
// AccessToken, or TokenSource, in that order, then Application Default
// Credentials). Despite living on the path
// used to wire up the Anthropic sub-provider, it is provider-generic --
// also used by the Gemini live transcription WebSocket handshake (see
// gemini_transcription_stream.go) -- since Vertex's OAuth Bearer auth is
// shared across every model family, not specific to Anthropic.
func (p *Provider) vertexAuthToken(ctx context.Context) (string, error) {
	if p.config.AuthToken != nil {
		return p.config.AuthToken(ctx)
	}
	if p.config.AccessToken != "" {
		return p.config.AccessToken, nil
	}
	if p.config.TokenSource != nil {
		token, err := p.config.TokenSource.Token()
		if err != nil {
			return "", fmt.Errorf("failed to resolve vertex auth token: %w", err)
		}
		if token == nil || token.AccessToken == "" {
			return "", fmt.Errorf("resolved empty vertex auth token")
		}
		return token.AccessToken, nil
	}
	return defaultADCToken(ctx)
}

// EmbeddingModel returns an embedding model by ID
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}
	if _, err := p.clients(); err != nil {
		return nil, err
	}
	return NewEmbeddingModel(p, modelID), nil
}

// ImageModel returns an image generation model by ID
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	// Validate model ID
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}

	if _, err := p.clients(); err != nil {
		return nil, err
	}
	return NewImageModel(p, modelID), nil
}

// SpeechModel returns a Gemini TTS speech synthesis model by ID.
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	// Chirp 3: HD voices are served by the dedicated Cloud Text-to-Speech
	// API, not Vertex's generateContent endpoint (TS:
	// `modelId.startsWith('chirp')`).
	if strings.HasPrefix(modelID, "chirp") {
		if p.expressMode() {
			return nil, fmt.Errorf("Google Vertex Chirp speech models do not support Express Mode API keys. Use standard Google Cloud credentials instead.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		if _, err := p.clients(); err != nil {
			return nil, err
		}
		return NewCloudTTSSpeechModel(p, modelID), nil
	}
	if _, err := p.clients(); err != nil {
		return nil, err
	}
	return googleprovider.NewSpeechModelWithConfig(modelID, googleprovider.SpeechModelConfig{
		ProviderName:        "google.vertex.speech",
		MetadataKey:         "google",
		ProviderOptionsKeys: []string{"googleVertex", "vertex", "google"},
		OptionCycleKeys:     []string{"googlevertex"},
		GeneratePath: func(id string) string {
			return fmt.Sprintf("/models/%s:generateContent", id)
		},
		Client: p.mainClient(),
		// Kind/SerializableConfig let Serialize()/deserializeSpeechModel
		// (serialization.go) tell this Gemini TTS model apart from
		// CloudTTSSpeechModel, which shares the same "google.vertex.speech"
		// Provider() tag (see SER2 notes on SpeechModelConfig.Kind).
		Kind: "gemini-tts",
		SerializableConfig: func() map[string]interface{} {
			return provider.SerializableConfig(p.config)
		},
	}), nil
}

// Speech returns a speech synthesis model by ID (Gemini TTS via
// generateContent, or Chirp 3: HD via Cloud Text-to-Speech).
func (p *Provider) Speech(modelID string) (provider.SpeechModel, error) {
	return p.SpeechModel(modelID)
}

// TranscriptionModel returns a speech-to-text model by ID.
//
// Gemini-family model IDs (e.g. "gemini-3.5-transcribe",
// "gemini-3.5-transcribe-live") route to the generateContent/Live API
// surface via GeminiTranscriptionModel; everything else (Chirp, telephony)
// routes to Cloud Speech-to-Text v2 via TranscriptionModel. Mirrors TS
// createTranscriptionModel's `modelId.startsWith('gemini')` routing
// predicate exactly.
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	if p.expressMode() {
		return nil, fmt.Errorf("Google Vertex transcription models do not support Express Mode API keys. Use standard Google Cloud credentials instead.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	// TS createConfig (loadBaseURL) loads location then project when there is
	// no explicit baseURL; the transcription models then load both settings
	// again themselves (project first), which also covers an explicit baseURL.
	if _, err := p.clients(); err != nil {
		return nil, err
	}
	if _, err := p.loadProject(); err != nil {
		return nil, err
	}
	if _, err := p.loadLocation(); err != nil {
		return nil, err
	}
	if strings.HasPrefix(modelID, "gemini") {
		return NewGeminiTranscriptionModel(p, modelID), nil
	}
	return NewTranscriptionModel(p, modelID), nil
}

// RerankingModel returns a reranking model by ID
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

// VideoModel returns a video generation model by ID
func (p *Provider) VideoModel(modelID string) (provider.VideoModelV3, error) {
	// Validate model ID
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}

	if _, err := p.clients(); err != nil {
		return nil, err
	}
	return NewVideoModel(p, modelID), nil
}

// Client returns the HTTP client for making API requests
func (p *Provider) Client() *http.Client {
	return p.mainClient()
}

// Project returns the Google Cloud project ID
func (p *Provider) Project() string {
	return p.project()
}

// Location returns the Google Cloud location
func (p *Provider) Location() string {
	return p.location()
}

// expressMode reports Vertex express mode (an API key or key func).
func (p *Provider) expressMode() bool {
	return p.config.APIKey != "" || p.config.APIKeyFunc != nil
}

// vertexExpressTransport sets x-goog-api-key from the key func on every
// request (TS createExpressModeFetch with a resolvable apiKey).
type vertexExpressTransport struct {
	base       stdhttp.RoundTripper
	apiKey     string
	apiKeyFunc providerutils.APIKeyFunc
}

func (t *vertexExpressTransport) RoundTrip(req *stdhttp.Request) (*stdhttp.Response, error) {
	resp, err := t.roundTrip(req)
	// A RoundTripper closes the request body, even on errors (a
	// credential or signing failure returns before the base transport).
	if err != nil && req.Body != nil {
		_ = req.Body.Close()
	}
	return resp, err
}

func (t *vertexExpressTransport) roundTrip(req *stdhttp.Request) (*stdhttp.Response, error) {
	// A redirect hop to another origin gets no API key (credential
	// transport class sweep, S2).
	if providerutils.IsCrossOriginRedirectHop(req) {
		return t.base.RoundTrip(req.Clone(req.Context()))
	}
	key, err := providerutils.ResolveAPIKey(req.Context(), providerutils.ResolveAPIKeyOptions{
		APIKey: t.apiKey, APIKeyFunc: t.apiKeyFunc, Description: "Google Vertex", RequireNonEmpty: true,
	})
	if err != nil {
		return nil, http.RejectFetch(err)
	}
	clone := req.Clone(req.Context())
	clone.Header.Del("x-goog-api-key")
	clone.Header.Set("x-goog-api-key", key)
	return t.base.RoundTrip(clone)
}
