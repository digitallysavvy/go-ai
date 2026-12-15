package minimax

import (
	"context"
	"regexp"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// LanguageModel implements the provider.LanguageModel interface for MiniMax
// chat completions over the Anthropic Messages protocol.
//
// TS's MiniMax provider reuses AnthropicLanguageModel directly, constructed
// with provider: "minimax.messages" (see minimax-provider.ts). Every call
// then resolves providerOptions.minimax (falling back to the canonical
// providerOptions.anthropic key) fresh via AnthropicLanguageModel's own
// prepareRequest, validated against the same shared
// anthropicLanguageModelOptions schema used for every other Anthropic
// wrapper — MiniMax's own MiniMaxLanguageModelOptions type (which narrows
// thinking.type to "adaptive"|"disabled") is a compile-time-only TypeScript
// export never consulted at runtime. Go mirrors this the same way:
// pkg/providers/anthropic's shared per-call provider-options merge
// (call_options.go) derives the "minimax" providerOptionsName from
// Provider.Name() (set to "minimax" in provider.go) and reads
// providerOptions.minimax / providerOptions.anthropic on every call with no
// MiniMax-specific narrowing, so this wrapper only needs to hold a single,
// shared *anthropic.LanguageModel and delegate to it.
type LanguageModel struct {
	provider *Provider
	modelID  string
	inner    *anthropic.LanguageModel

	// requestConfig is the request-config row of the model: for MiniMax M3.1
	// and later it declares effort-based reasoning, image and video input,
	// temperatures up to 2 (also with thinking) and prompt caching through
	// providerOptions.minimax.
	requestConfig minimaxLanguageModelRow
}

// minimaxVersionPattern matches the version of a MiniMax M-series model ID,
// like the regular expression in TS MiniMaxChatLanguageModel.
var minimaxVersionPattern = regexp.MustCompile(`(?i)^minimax-m(\d+)(?:\.(\d+))?(?:\.\d+)*(?:-|$)`)

// newM31AnthropicProvider derives the Anthropic transport of a model from the
// provider's, applying the request-config cells of its matrix row: custom
// media conversion and native image and video URLs (mediaUrls), the maximum
// temperature, sampling kept with thinking and the cache control namespace
// (the TS MiniMaxChatLanguageModel config overrides).
func (p *Provider) newM31AnthropicProvider(row minimaxLanguageModelRow) *anthropic.Provider {
	cfg := p.anthropicConfig
	cfg.NoAPIKey = true // a wrapper never falls back to ANTHROPIC_API_KEY (already set on the provider config)
	if row.mediaURLs {
		cfg.ConvertMediaPart = convertToMiniMaxMediaPart
		cfg.SupportedURLs = func(string) map[string][]string {
			return map[string][]string{
				"image/*": {`^https?://`},
				"video/*": {`^https?://`},
			}
		}
	}
	if row.maxTemperature != nil {
		maxTemperature := *row.maxTemperature
		cfg.MaxTemperature = &maxTemperature
	}
	if row.samplingWithThinking {
		cfg.SupportsTemperatureAndTopPWithThinking = true
	}
	if row.cacheControl == minimaxCacheControlMiniMax {
		cfg.CacheControlProviderOptionsName = "minimax"
	}
	return anthropic.New(cfg)
}

// NewLanguageModel creates a new MiniMax language model.
func NewLanguageModel(provider *Provider, modelID string) *LanguageModel {
	row := minimaxLanguageModelRowFor(modelID)
	transport := provider.anthropicProvider
	if row.overridesTransport() {
		transport = provider.newM31AnthropicProvider(row)
	}
	return &LanguageModel{
		provider:      provider,
		modelID:       modelID,
		inner:         anthropic.NewLanguageModel(transport, modelID, nil),
		requestConfig: row,
	}
}

// SpecificationVersion returns the specification version.
func (m *LanguageModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *LanguageModel) Provider() string { return "minimax.messages" }

// ModelID returns the model ID.
func (m *LanguageModel) ModelID() string { return m.modelID }

// SupportsTools returns whether the model supports tool calling.
func (m *LanguageModel) SupportsTools() bool { return true }

// SupportsStructuredOutput returns whether the model supports structured
// output, delegating to the underlying Anthropic model's capability
// detection for this model ID.
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return m.inner.SupportsStructuredOutput()
}

// SupportsImageInput returns whether the model accepts image inputs,
// delegating to the underlying Anthropic model's capability detection.
func (m *LanguageModel) SupportsImageInput() bool {
	return m.inner.SupportsImageInput()
}

// SupportedURLs returns the URL patterns the model accepts without a
// download: image and video URLs for M3.1 and later models, none otherwise.
func (m *LanguageModel) SupportedURLs() map[string][]string {
	return m.inner.SupportedURLs()
}

// minimaxEffortMap maps the portable reasoning levels to MiniMax effort
// (TS MiniMaxChatLanguageModel prepareCallOptions effortMap).
// "minimal" and "none" round to "low" (with a compatibility warning), the
// lowest supported level, because these models always reason.
var minimaxEffortMap = map[types.ReasoningLevel]string{
	types.ReasoningLow:    "low",
	types.ReasoningMedium: "medium",
	types.ReasoningHigh:   "high",
	types.ReasoningXHigh:  "xhigh",
	types.ReasoningMax:    "max",
}

// prepareCallOptions maps the top-level reasoning of M3.1 and later models to
// providerOptions.minimax.effort. An explicit minimax or anthropic effort wins.
// The input options are not modified.
func (m *LanguageModel) prepareCallOptions(opts *provider.GenerateOptions) (*provider.GenerateOptions, []types.Warning) {
	var warnings []types.Warning
	if opts == nil || m.requestConfig.reasoning != minimaxReasoningEffort || !providerutils.IsCustomReasoning(opts.Reasoning) {
		return opts, nil
	}
	// Go-typed literals read like their JSON form (OVC-01).
	normalized := providerutils.NormalizeOptionsJSON(opts.ProviderOptions)
	for _, namespace := range []string{"minimax", "anthropic"} {
		if ns, ok := normalized[namespace].(map[string]interface{}); ok && ns["effort"] != nil {
			return opts, nil
		}
	}

	effort, _ := providerutils.MapReasoningToProviderEffort(opts.Reasoning, minimaxEffortMap, nil, &warnings)

	prepared := *opts
	// M3.1 and later use effort instead of Anthropic thinking budgets.
	prepared.Reasoning = nil
	providerOptions := make(map[string]interface{}, len(opts.ProviderOptions)+1)
	for k, v := range opts.ProviderOptions {
		providerOptions[k] = v
	}
	minimaxOptions := map[string]interface{}{}
	if existing, ok := normalized["minimax"].(map[string]interface{}); ok {
		for k, v := range existing {
			minimaxOptions[k] = v
		}
	}
	if effort != "" {
		minimaxOptions["effort"] = effort
	}
	providerOptions["minimax"] = minimaxOptions
	prepared.ProviderOptions = providerOptions
	return &prepared, warnings
}

// DoGenerate performs non-streaming text generation.
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	prepared, warnings := m.prepareCallOptions(opts)
	result, err := m.inner.DoGenerate(ctx, prepared)
	if err != nil {
		return nil, err
	}
	result.Warnings = append(result.Warnings, warnings...)
	return result, nil
}

// DoStream performs streaming text generation.
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	prepared, warnings := m.prepareCallOptions(opts)
	stream, err := m.inner.DoStream(ctx, prepared)
	if err != nil {
		return nil, err
	}
	if len(warnings) == 0 {
		return stream, nil
	}
	return &warningsAppendStream{inner: stream, warnings: warnings}, nil
}

// warningsAppendStream appends warnings to the stream-start chunk of the
// wrapped stream (TS adds them in a TransformStream).
type warningsAppendStream struct {
	inner    provider.TextStream
	warnings []types.Warning
}

func (s *warningsAppendStream) Next() (*provider.StreamChunk, error) {
	chunk, err := s.inner.Next()
	if err == nil && chunk != nil && chunk.Type == provider.ChunkTypeStreamStart {
		merged := *chunk
		merged.Warnings = append(append([]types.Warning{}, chunk.Warnings...), s.warnings...)
		return &merged, nil
	}
	return chunk, err
}

func (s *warningsAppendStream) Err() error   { return s.inner.Err() }
func (s *warningsAppendStream) Close() error { return s.inner.Close() }

// RequestBody implements provider.StreamRequestBody by delegating to the
// wrapped stream.
func (s *warningsAppendStream) RequestBody() interface{} {
	if rb, ok := s.inner.(provider.StreamRequestBody); ok {
		return rb.RequestBody()
	}
	return nil
}

// RequestURL implements provider.StreamRequestURL by delegating to the
// wrapped stream.
func (s *warningsAppendStream) RequestURL() string {
	if ru, ok := s.inner.(provider.StreamRequestURL); ok {
		return ru.RequestURL()
	}
	return ""
}

// ResponseHeaders implements provider.StreamResponseHeaders by delegating to
// the wrapped stream (TS doStream response.headers, review round 87e).
func (s *warningsAppendStream) ResponseHeaders() map[string]string {
	if rh, ok := s.inner.(provider.StreamResponseHeaders); ok {
		return rh.ResponseHeaders()
	}
	return nil
}
