package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"math"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

const (
	defaultInteractionsPollInitialDelay = time.Second
	defaultInteractionsPollMaxDelay     = 10 * time.Second
	defaultInteractionsPollTimeout      = 30 * time.Minute
)

// InteractionsConfig carries everything InteractionsLanguageModel needs to
// make HTTP requests, generalized (TS `GoogleInteractionsConfig`) so both the
// google and googlevertex packages can construct one: google.Provider points
// it at its own API-key-authenticated client, and googlevertex.Provider
// points it at a location-scoped, OAuth-authenticated client (the OAuth
// token is injected by Client's underlying *http.Client transport, not by
// this config) — see googlevertex's Interactions() constructor.
type InteractionsConfig struct {
	// ProviderName is the LanguageModel.Provider() string, e.g.
	// "google.generative-ai.interactions" or "google.vertex.interactions".
	ProviderName string
	// Client issues the actual /interactions HTTP requests.
	Client *internalhttp.Client
	// GenerateID generates fallback tool-call, processing and source ids (TS
	// `GoogleInteractionsConfig.generateId`). Defaults to a random id.
	GenerateID func() string

	// SerializableConfig returns a JSON-friendly copy of the constructing
	// provider's Config struct (credentials stripped), used for workflow
	// serialization (SER2). Set by the constructing provider
	// (interactionsConfigFromProvider here, or googlevertex.Provider's
	// interactionsConfig); nil if built without a provider back-reference,
	// in which case Serialize() returns an empty config.
	SerializableConfig func() map[string]interface{}
}

// InteractionsLanguageModel targets the Gemini Interactions API
// (POST /interactions) instead of the Gemini generateContent API.
type InteractionsLanguageModel struct {
	cfg     InteractionsConfig
	modelID string
	agent   string

	// pollInitialDelay and pollMaxDelay override the background polling
	// cadence for tests (TS pollGoogleInteractionUntilTerminal initialDelayMs
	// and maxDelayMs); zero means the defaults.
	pollInitialDelay time.Duration
	pollMaxDelay     time.Duration
}

// interactionsConfigFromProvider builds the InteractionsConfig for the base
// (API-key) Google provider: the Interactions API is served from the same
// host as generateContent, so it reuses the provider's own client verbatim.
func interactionsConfigFromProvider(p *Provider) InteractionsConfig {
	return InteractionsConfig{
		ProviderName: p.Name() + ".interactions",
		Client:       p.client,
		GenerateID:   p.config.GenerateID,
		SerializableConfig: func() map[string]interface{} {
			return provider.SerializableConfig(p.config)
		},
	}
}

func NewInteractionsLanguageModel(p *Provider, modelID string) *InteractionsLanguageModel {
	return NewInteractionsLanguageModelWithConfig(interactionsConfigFromProvider(p), modelID)
}

func NewInteractionsAgentModel(p *Provider, agent string) *InteractionsLanguageModel {
	return NewInteractionsAgentModelWithConfig(interactionsConfigFromProvider(p), agent)
}

// NewInteractionsManagedAgentModel creates an Interactions API model for a
// user-defined agent created via the Agent Builder API (TS
// `GoogleInteractionsModelInput`'s `{ managedAgent: string }` shape). On the
// wire it behaves identically to a preset agent: the request body sends
// `agent: <id>` and rejects `generation_config` the same way.
func NewInteractionsManagedAgentModel(p *Provider, id string) *InteractionsLanguageModel {
	return NewInteractionsManagedAgentModelWithConfig(interactionsConfigFromProvider(p), id)
}

// NewInteractionsLanguageModelWithConfig builds an Interactions model from an
// explicit InteractionsConfig, letting other packages (googlevertex) reuse
// this implementation with their own client/base URL/auth.
func NewInteractionsLanguageModelWithConfig(cfg InteractionsConfig, modelID string) *InteractionsLanguageModel {
	return &InteractionsLanguageModel{cfg: cfg, modelID: modelID}
}

// NewInteractionsAgentModelWithConfig is the InteractionsConfig-based
// counterpart of NewInteractionsAgentModel.
func NewInteractionsAgentModelWithConfig(cfg InteractionsConfig, agent string) *InteractionsLanguageModel {
	return &InteractionsLanguageModel{cfg: cfg, modelID: agent, agent: agent}
}

// NewInteractionsManagedAgentModelWithConfig is the InteractionsConfig-based
// counterpart of NewInteractionsManagedAgentModel.
func NewInteractionsManagedAgentModelWithConfig(cfg InteractionsConfig, id string) *InteractionsLanguageModel {
	return &InteractionsLanguageModel{cfg: cfg, modelID: id, agent: id}
}

func (m *InteractionsLanguageModel) SpecificationVersion() string { return "v4" }

func (m *InteractionsLanguageModel) Provider() string {
	return m.cfg.ProviderName
}

func (m *InteractionsLanguageModel) ModelID() string { return m.modelID }

func (m *InteractionsLanguageModel) SupportsTools() bool { return true }

func (m *InteractionsLanguageModel) SupportsStructuredOutput() bool { return true }

func (m *InteractionsLanguageModel) SupportsImageInput() bool { return true }

// SupportedURLs returns the URL media patterns accepted directly by the
// Interactions API, mirroring the TypeScript SDK supportedUrls capability.
func (m *InteractionsLanguageModel) SupportedURLs() map[string][]string {
	return map[string][]string{
		"*":               {`^https://generativelanguage\.googleapis\.com/v1beta/files/.*$`},
		"image/*":         {`^https?://.+`},
		"application/pdf": {`^https?://.+`},
		"audio/*":         {`^https?://.+`},
		"video/*": {
			`^https?://(www\.)?youtube\.com/watch\?v=.+`,
			`^https?://youtu\.be/.+`,
			`^gs://.+`,
		},
	}
}

func (m *InteractionsLanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	args, warnings, interactionsOpts, err := m.buildArgs(opts, false)
	if err != nil {
		return nil, err
	}

	var response interactionsResponse
	resp, err := m.cfg.Client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.NodeResponseValidator(m.Provider(), zGoogleInteractions),
		Method:           http.MethodPost,
		Path:             "/interactions",
		Body:             args,
		Headers:          requestHeaders(opts),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}

	// Agent calls and background: true calls (e.g. Gemini 4 long decode, where
	// the server runs every hop) may return a non-terminal status. Poll until
	// terminal so the result matches a synchronous call (TS #23261).
	isBackground := interactionsOpts.Background != nil && *interactionsOpts.Background
	if (m.agent != "" || isBackground) && !isTerminalInteractionStatus(response.Status) {
		response, resp, err = m.pollUntilTerminal(ctx, response.ID, requestHeaders(opts), interactionsOpts.PollingTimeoutMs)
		if err != nil {
			return nil, err
		}
	}

	if err := interactionsOutputsURLError(response.Steps); err != nil {
		return nil, err // TS new URL(uri) TypeError
	}
	result := m.convertResponse(response, resp, args, warnings)
	return result, nil
}

func (m *InteractionsLanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	args, warnings, interactionsOpts, err := m.buildArgs(opts, true)
	if err != nil {
		return nil, err
	}
	headers := requestHeaders(opts)

	// `background: true` is incompatible with `stream: true` on POST, so
	// background calls (TS isBackground) POST first and then stream the GET.
	if interactionsOpts.Background != nil && *interactionsOpts.Background {
		var response interactionsResponse
		resp, err := m.cfg.Client.DoJSONResponse(ctx, internalhttp.Request{
			ValidateResponse: providerutils.NodeResponseValidator(m.Provider(), zGoogleInteractions),
			Method:           http.MethodPost,
			Path:             "/interactions",
			Body:             args,
			Headers:          headers,
		}, &response)
		if err != nil {
			return nil, m.handleError(err)
		}
		if response.ID == "" {
			return nil, fmt.Errorf("google.interactions: background POST response did not include an interaction id; cannot stream the result.") //nolint:staticcheck // matches TS SDK exact error text
		}
		if isTerminalInteractionStatus(response.Status) {
			synth := newSynthesizedInteractionsStream(m, response, warnings, resp.Headers, opts.IncludeRawChunks)
			if s, ok := synth.(*sliceTextStream); ok {
				s.requestBody = args
			}
			return synth, nil
		}
		pollStream, err := newInteractionsStream(ctx, m.cfg.Client, response.ID, headers, warnings, providerutils.ExtractHeaders(resp.Headers), interactionsOpts.PollingTimeoutMs)
		if err != nil {
			return nil, err
		}
		if s, ok := pollStream.(*interactionsStream); ok {
			s.requestBody = args
			s.generateID = m.cfg.GenerateID
			s.includeRawChunks = opts.IncludeRawChunks
			s.mapError = m.handleError
		}
		return pollStream, nil
	}

	streamArgs := args
	streamArgs.Stream = true
	httpResp, err := m.cfg.Client.DoStream(ctx, internalhttp.Request{
		Method: http.MethodPost,
		Path:   "/interactions",
		Body:   streamArgs,
		Headers: internalhttp.MergeHeaders(headers, map[string]string{
			"Accept": "text/event-stream",
		}),
	})
	if err != nil {
		return nil, m.handleError(err)
	}
	eventStream := newInteractionsEventStream(ctx, m.cfg.Client, httpResp.Body, "", headers, warnings, providerutils.ExtractHeaders(httpResp.Header), 0)
	if s, ok := eventStream.(*interactionsStream); ok {
		s.requestBody = streamArgs
		s.generateID = m.cfg.GenerateID
		s.includeRawChunks = opts.IncludeRawChunks
		s.mapError = m.handleError
	}
	return eventStream, nil
}

func (m *InteractionsLanguageModel) buildArgs(opts *provider.GenerateOptions, _ bool) (interactionsRequest, []types.Warning, GoogleInteractionsProviderOptions, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	allowSystem := opts.AllowSystemMessages || opts.AllowSystemInMessages
	normalizedPrompt, err := prompt.NormalizePrompt(opts.Prompt, allowSystem)
	if err != nil {
		return interactionsRequest{}, nil, GoogleInteractionsProviderOptions{}, err
	}
	// Defensive, idempotent: pkg/ai's per-step NormalizePromptWithDownloadSupport
	// already merges consecutive tool messages before DoGenerate is called, but
	// buildArgs can also be reached directly (bypassing pkg/ai), and this model
	// builds one Interactions API turn per source message, so unmerged
	// consecutive tool-role messages would otherwise produce separate turns.
	normalizedPrompt.Messages = prompt.MergeConsecutiveToolMessages(normalizedPrompt.Messages)
	normalizedOpts := *opts
	normalizedOpts.Prompt = normalizedPrompt

	interactionsOpts, err := parseInteractionsProviderOptions(opts.ProviderOptions)
	if err != nil {
		// TS parseProviderOptions: InvalidArgumentError "invalid google
		// provider options" wrapping the schema failure.
		return interactionsRequest{}, nil, GoogleInteractionsProviderOptions{}, invalidGoogleFilesOptions(err)
	}
	isAgent := m.agent != ""
	warnings := make([]types.Warning, 0)

	// Agents keep tools (TS `hasTools` gate is unconditional on isAgent): the
	// Interactions API accepts `tools`/`tool_choice` on agent requests too
	// (e.g. `google.file_search` for Deep Research agents).
	// Warning order follows TS getArgs: penalties, tools, agent responseFormat,
	// prompt conversion, system instruction, dropped fields, imageConfig,
	// environment.
	if !isAgent {
		if opts.FrequencyPenalty != nil {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "frequencyPenalty"})
		}
		if opts.PresencePenalty != nil {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "presencePenalty"})
		}
	}
	// An unknown tool choice type used to send the tools with no choice at all
	// (round 117); TS cannot express one.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return interactionsRequest{}, nil, GoogleInteractionsProviderOptions{}, err
	}
	toolsForBody, toolChoice, toolWarnings := prepareInteractionsTools(opts.Tools, opts.ToolChoice)
	warnings = append(warnings, toolWarnings...)
	rfIsJSON := opts.ResponseFormat != nil && (opts.ResponseFormat.Type == "json" || opts.ResponseFormat.Type == "json_schema" || opts.ResponseFormat.Type == "json_object")
	if rfIsJSON && isAgent {
		const msg = "google.interactions: structured output (responseFormat) is not supported when an agent is set; responseFormat will be ignored."
		warnings = append(warnings, types.Warning{Type: "other", Message: msg, Details: msg})
	}

	input, systemInstruction, convWarnings, err := m.convertPrompt(normalizedOpts.Prompt, interactionsOpts)
	if err != nil {
		return interactionsRequest{}, nil, GoogleInteractionsProviderOptions{}, err
	}
	warnings = append(warnings, convWarnings...)
	// TS systemInstruction is defined whenever the prompt has a system
	// message (its text may be ""), so then the option is not used.
	hasSystem := normalizedOpts.Prompt.System != ""
	for _, msg := range normalizedOpts.Prompt.Messages {
		if msg.Role == types.RoleSystem {
			hasSystem = true
		}
	}
	var systemInstructionField *string
	if hasSystem {
		systemInstructionField = &systemInstruction
	}
	if hasSystem && interactionsOpts.hasSystemInstruction() {
		warnings = append(warnings, types.Warning{
			Type:    "other",
			Message: "google.interactions: both AI SDK system message and providerOptions.google.systemInstruction were set; using the AI SDK system message.",
			Details: "google.interactions: both AI SDK system message and providerOptions.google.systemInstruction were set; using the AI SDK system message.",
		})
	} else if !hasSystem && interactionsOpts.hasSystemInstruction() {
		systemInstructionField = &interactionsOpts.SystemInstruction
	}

	/*
	 * response_format is a polymorphic array of entries. Three sources
	 * contribute, in order:
	 *
	 *  1. AI SDK call-level responseFormat:{type:'json',schema} ->
	 *     {type:'text', mime_type:'application/json', schema?} (agent calls
	 *     drop this with a warning; the Interactions API cannot combine
	 *     structured output with an agent).
	 *  2. providerOptions.google.responseFormat entries (camelCase ->
	 *     snake_case), sent for both model and agent calls.
	 *  3. providerOptions.google.imageConfig (deprecated fallback), model
	 *     calls only: contributes an image entry only when responseFormat
	 *     didn't already supply one.
	 */
	var responseFormatEntries []map[string]interface{}
	if rfIsJSON && !isAgent {
		entry := map[string]interface{}{"type": "text", "mime_type": "application/json"}
		if opts.ResponseFormat.Schema != nil {
			entry["schema"] = providerutils.ResponseFormatJSONSchemaOrdered(opts.ResponseFormat.Schema)
		}
		responseFormatEntries = append(responseFormatEntries, entry)
	}
	hasImageEntry := false
	for _, entry := range interactionsOpts.ResponseFormat {
		// TS pruneUndefined drops only absent values: an empty mime_type or
		// an empty schema object is sent.
		switch stringValue(entry["type"]) {
		case "text":
			responseFormatEntries = append(responseFormatEntries, dropNilValues(map[string]interface{}{
				"type":      "text",
				"mime_type": entry["mimeType"],
				"schema":    entry["schema"],
			}))
		case "image":
			hasImageEntry = true
			responseFormatEntries = append(responseFormatEntries, dropNilValues(map[string]interface{}{
				"type":         "image",
				"mime_type":    entry["mimeType"],
				"aspect_ratio": entry["aspectRatio"],
				"image_size":   entry["imageSize"],
			}))
		case "audio":
			responseFormatEntries = append(responseFormatEntries, dropNilValues(map[string]interface{}{
				"type":      "audio",
				"mime_type": entry["mimeType"],
			}))
		case "video":
			responseFormatEntries = append(responseFormatEntries, dropNilValues(map[string]interface{}{
				"type":         "video",
				"aspect_ratio": entry["aspectRatio"],
				"resolution":   entry["resolution"],
				"duration":     entry["duration"],
				"delivery":     entry["delivery"],
				"gcs_uri":      entry["gcsUri"],
			}))
		}
	}

	var generationConfig map[string]interface{}
	if isAgent {
		dropped := droppedAgentGenerationFields(opts, interactionsOpts)
		// tool_choice lives in generation_config, which an agent request does not carry: a
		// tool choice the caller wrote would vanish without a word (TS drops it silently
		// too; round 118 warns, like every other generation field).
		if toolChoice != nil && toolChoice != "auto" { // "auto" restricts nothing
			dropped = append(dropped, "toolChoice")
		}
		if len(dropped) > 0 {
			msg := fmt.Sprintf("google.interactions: %s %s not supported when an agent is set; use providerOptions.google.agentConfig instead. Dropped from the request body.", strings.Join(dropped, ", "), pluralVerb(len(dropped)))
			warnings = append(warnings, types.Warning{Type: "other", Message: msg, Details: msg})
		}
	} else {
		generationConfig = pruneMap(map[string]interface{}{
			"temperature":        derefFloat(opts.Temperature),
			"top_p":              derefFloat(opts.TopP),
			"top_k":              derefInt(opts.TopK),
			"seed":               derefInt(opts.Seed),
			"stop_sequences":     nonEmptyStrings(opts.StopSequences),
			"max_output_tokens":  derefInt(opts.MaxTokens),
			"thinking_level":     emptyToNil(gemini.MapThinkingLevel(opts.Reasoning, interactionsOpts.ThinkingLevel, m.modelID, &warnings)),
			"thinking_summaries": emptyToNil(interactionsOpts.ThinkingSummaries),
			"tool_choice":        toolChoice,
		})

		// Deprecated fallback: imageConfig contributes an image entry only
		// when responseFormat didn't already supply one. Always warn.
		// TS `imageConfig != null`: an empty imageConfig warns and adds
		// the default image entry too.
		if interactionsOpts.ImageConfig != nil {
			msg := "google.interactions: providerOptions.google.imageConfig is deprecated. Use providerOptions.google.responseFormat with a { type: \"image\", ... } entry instead."
			if hasImageEntry {
				msg = "google.interactions: providerOptions.google.imageConfig is deprecated and was ignored because providerOptions.google.responseFormat already supplies an image entry. Use responseFormat exclusively."
			}
			warnings = append(warnings, types.Warning{Type: "other", Message: msg, Details: msg})
			if !hasImageEntry {
				snake := snakeImageConfig(interactionsOpts.ImageConfig)
				entry := map[string]interface{}{"type": "image", "mime_type": "image/png"}
				if v, ok := snake["aspect_ratio"]; ok {
					entry["aspect_ratio"] = v
				}
				if v, ok := snake["image_size"]; ok {
					entry["image_size"] = v
				}
				responseFormatEntries = append(responseFormatEntries, entry)
			}
		}
	}

	body := interactionsRequest{
		Input:                 input,
		SystemInstruction:     systemInstructionField,
		Tools:                 toolsForBody,
		ResponseFormat:        responseFormatEntries,
		ResponseModalities:    interactionsResponseModalities(interactionsOpts.ResponseModalities),
		PreviousInteractionID: interactionsPreviousID(interactionsOpts),
		ServiceTier:           interactionsOpts.ServiceTier,
		Store:                 interactionsOpts.Store,
		GenerationConfig:      generationConfig,
		AgentConfig:           interactionsAgentConfig(isAgent, interactionsOpts.AgentConfig),
		Background:            interactionsOpts.Background,
	}
	// TS a210a29f9b: labels go top-level, after input; an empty object is
	// still sent.
	if interactionsOpts.Labels != nil {
		labels := interactionsOpts.Labels
		body.Labels = &labels
	}
	// TS sends `background` only when providerOptions.google.background is
	// set: some agents require it, others reject it.
	if interactionsOpts.Environment != nil {
		if !isAgent {
			const msg = "google.interactions: environment is only supported when an agent is set; environment will be omitted from the request body."
			warnings = append(warnings, types.Warning{Type: "other", Message: msg, Details: msg})
		} else {
			body.Environment = interactionsEnvironment(interactionsOpts.Environment)
		}
	}
	// TS sends `agent` only for agent models; providerOptions.google.agent is
	// accepted by the schema but never read.
	if isAgent {
		body.Agent = m.agent
	} else {
		body.Model = m.modelID
	}
	return body, warnings, interactionsOpts, nil
}

// interactionsPreviousID is TS `previous_interaction_id:
// googleOptions?.previousInteractionId ?? undefined` (a present "" is sent).
func interactionsPreviousID(opts GoogleInteractionsProviderOptions) *string {
	if !opts.hasPreviousInteractionID() {
		return nil
	}
	id := opts.PreviousInteractionID
	return &id
}

// interactionsAgentConfig mirrors TS getArgs: agent_config is built only when
// an agent is set, from the deep-research fields or {type: 'dynamic'}.
func interactionsAgentConfig(isAgent bool, cfg map[string]interface{}) map[string]interface{} {
	if !isAgent || cfg == nil {
		return nil
	}
	switch cfg["type"] {
	case "deep-research":
		return dropNilValues(map[string]interface{}{
			"type":                   "deep-research",
			"thinking_summaries":     cfg["thinking_summaries"],
			"visualization":          cfg["visualization"],
			"collaborative_planning": cfg["collaborative_planning"],
		})
	case "dynamic":
		return map[string]interface{}{"type": "dynamic"}
	}
	return nil
}

func (m *InteractionsLanguageModel) convertResponse(response interactionsResponse, httpResp *internalhttp.Response, request interactionsRequest, warnings []types.Warning) *types.GenerateResult {
	content, toolCalls, hasFunctionCall := m.parseOutputs(response.Steps, normalizedInteractionID(response.ID))
	text, _, _, _ := splitContent(content)
	finishReason := mapInteractionsFinishReason(response.Status, hasFunctionCall)
	headers := map[string]string(nil)
	var rawBody interface{}
	if httpResp != nil {
		headers = providerutils.ExtractHeaders(httpResp.Headers)
		rawBody = json.RawMessage(httpResp.Body)
	}
	googleMeta := pruneMap(map[string]interface{}{
		"interactionId":          emptyToNil(normalizedInteractionID(response.ID)),
		"outputTokensByModality": outputTokensByModalityMap(response.Usage),
	})
	if googleMeta == nil {
		googleMeta = map[string]interface{}{}
	}
	if st := interactionsServiceTier(response.ServiceTier, headerServiceTier(headers)); st != nil {
		googleMeta["serviceTier"] = *st
	}
	providerMeta := map[string]interface{}{"google": googleMeta}
	created := parseInteractionsCreated(response.Created) // TS new Date(response.created), NaN dropped
	respMeta := &types.ResponseMetadata{
		ID:        normalizedInteractionID(response.ID),
		Timestamp: created,
		ModelID:   response.Model,
		Headers:   headers,
		Body:      rawBody,
	}
	return &types.GenerateResult{
		Text:             text,
		Content:          content,
		ToolCalls:        toolCalls,
		FinishReason:     finishReason,
		RawFinishReason:  response.Status,
		Usage:            convertInteractionsUsage(response.Usage),
		RawRequest:       request,
		RawResponse:      rawBody,
		Warnings:         warnings,
		ProviderMetadata: providerMeta,
		ResponseHeaders:  headers,
		ResponseMetadata: respMeta,
	}
}

func (m *InteractionsLanguageModel) pollUntilTerminal(ctx context.Context, interactionID string, headers map[string]string, timeoutMs int) (interactionsResponse, *internalhttp.Response, error) {
	if interactionID == "" {
		return interactionsResponse{}, nil, fmt.Errorf("google.interactions: cannot poll a background interaction without an id. The POST response did not include an interaction id.") //nolint:staticcheck // matches TS SDK exact error text
	}
	timeout := defaultInteractionsPollTimeout
	if timeoutMs > 0 {
		timeout = time.Duration(timeoutMs) * time.Millisecond
	}
	nextDelay, maxDelay := defaultInteractionsPollInitialDelay, defaultInteractionsPollMaxDelay
	if m.pollInitialDelay > 0 {
		nextDelay = m.pollInitialDelay
	}
	if m.pollMaxDelay > 0 {
		maxDelay = m.pollMaxDelay
	}
	startedAt := time.Now()
	for {
		if time.Since(startedAt) > timeout {
			// TS only cancels on abort; a timeout leaves the run going so the
			// caller can still retrieve it by id.
			return interactionsResponse{}, nil, fmt.Errorf("google.interactions: timed out polling interaction %s after %dms.", interactionID, timeout.Milliseconds()) //nolint:staticcheck // matches TS SDK's exact error text
		}
		timer := time.NewTimer(nextDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = m.cancelInteraction(context.WithoutCancel(ctx), interactionID, headers)
			return interactionsResponse{}, nil, ctx.Err()
		case <-timer.C:
		}

		var response interactionsResponse
		resp, err := m.cfg.Client.DoJSONResponse(ctx, internalhttp.Request{
			ValidateResponse: providerutils.NodeResponseValidator(m.Provider(), zGoogleInteractions),
			Method:           http.MethodGet,
			Path:             "/interactions/" + providerutils.EncodeURIComponent(interactionID),
			Headers:          headers,
		}, &response)
		if err != nil {
			if ctx.Err() != nil {
				_ = m.cancelInteraction(context.WithoutCancel(ctx), interactionID, headers)
			}
			return interactionsResponse{}, nil, m.handleError(err)
		}
		if isTerminalInteractionStatus(response.Status) {
			return response, resp, nil
		}
		nextDelay *= 2
		if nextDelay > maxDelay {
			nextDelay = maxDelay
		}
	}
}

func (m *InteractionsLanguageModel) cancelInteraction(ctx context.Context, interactionID string, headers map[string]string) error {
	if interactionID == "" {
		return nil
	}
	_, err := m.cfg.Client.Do(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/interactions/" + providerutils.EncodeURIComponent(interactionID) + "/cancel",
		Headers: headers,
		Body:    map[string]interface{}{},
	})
	return err
}

func (m *InteractionsLanguageModel) handleError(err error) error {
	if providerutils.IsInvalidJSONResponse(err) {
		return err // TS createJsonResponseHandler failure is an APICallError as is
	}
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		return gemini.GoogleHTTPError(m.Provider(), statusErr.StatusCode, statusErr.Headers, statusErr.Body, err)
	}
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	var loadKeyErr *providererrors.LoadAPIKeyError
	if errwalk.AsTarget(err, &loadKeyErr) {
		return err // TS getHeaders/loadApiKey throws LoadAPIKeyError unwrapped
	}
	return providererrors.NewProviderError(m.Provider(), 0, "", err.Error(), err)
}

func requestHeaders(opts *provider.GenerateOptions) map[string]string {
	if opts == nil {
		return nil
	}
	return opts.Headers
}

func parseInteractionsProviderOptions(providerOptions map[string]interface{}) (GoogleInteractionsProviderOptions, error) {
	var out GoogleInteractionsProviderOptions
	raw, ok := providerOptions["google"]
	if !ok || isNilOption(raw) {
		return out, nil
	}
	// Typed-option ruling: anything but the typed options struct is read in
	// its JSON form, so Go-typed nested literals ([]map[string]string,
	// map[string]string, int64) parse the way the TS zod schema parses them.
	switch raw.(type) {
	case GoogleInteractionsProviderOptions, *GoogleInteractionsProviderOptions:
	default:
		raw = providerutils.NormalizeOptionsJSON(map[string]interface{}{"google": raw})["google"]
	}
	switch v := raw.(type) {
	case GoogleInteractionsProviderOptions:
		out = v
		if err := checkTypedInteractionsShapes(out); err != nil {
			return out, err
		}
	case *GoogleInteractionsProviderOptions:
		if v == nil {
			return out, nil
		}
		out = *v
		if err := checkTypedInteractionsShapes(out); err != nil {
			return out, err
		}
	case map[string]interface{}:
		if env, ok := v["environment"].(map[string]interface{}); ok {
			// TS parses the JSON value: typed Go slices inside the
			// environment read like their JSON form.
			normalized := make(map[string]interface{}, len(v))
			for k, x := range v {
				normalized[k] = x
			}
			optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(env)
			if optsErr1 != nil {
				return GoogleInteractionsProviderOptions{}, optsErr1
			}
			normalized["environment"] = optsChecked1
			v = normalized
		}
		if err := checkInteractionsOptionTypes(v); err != nil {
			return out, err
		}
		out.PreviousInteractionID, out.previousInteractionIDSet = v["previousInteractionId"].(string)
		out.MediaResolution, _ = v["mediaResolution"].(string)
		out.SystemInstruction, out.systemInstructionSet = v["systemInstruction"].(string)
		out.ServiceTier, _ = v["serviceTier"].(string)
		out.ThinkingLevel, _ = v["thinkingLevel"].(string)
		out.ThinkingSummaries, _ = v["thinkingSummaries"].(string)
		out.Agent, _ = v["agent"].(string)
		out.Environment = v["environment"]
		if background, ok := v["background"].(bool); ok {
			out.Background = &background
		}
		if store, ok := v["store"].(bool); ok {
			out.Store = &store
		}
		if modalities, ok := v["responseModalities"].([]string); ok {
			out.ResponseModalities = modalities
		} else if modalities, ok := v["responseModalities"].([]interface{}); ok {
			out.ResponseModalities = []string{}
			for _, item := range modalities {
				if s, ok := item.(string); ok {
					out.ResponseModalities = append(out.ResponseModalities, s)
				}
			}
		}
		if imageConfig, ok := v["imageConfig"].(map[string]interface{}); ok {
			out.ImageConfig = snakeImageConfig(imageConfig)
		}
		if rf, ok := v["responseFormat"].([]interface{}); ok {
			for _, item := range rf {
				if m, ok := item.(map[string]interface{}); ok {
					out.ResponseFormat = append(out.ResponseFormat, m)
				}
			}
		} else if rf, ok := v["responseFormat"].([]map[string]interface{}); ok {
			out.ResponseFormat = rf
		}
		if agentConfig, ok := v["agentConfig"].(map[string]interface{}); ok {
			out.AgentConfig = snakeAgentConfig(agentConfig)
		}
		if n, ok := numberToInt(v["pollingTimeoutMs"]); ok {
			out.PollingTimeoutMs = n
		}
		switch labels := v["labels"].(type) {
		case map[string]string:
			out.Labels = labels
		case map[string]interface{}:
			out.Labels = make(map[string]string, len(labels))
			for k, x := range labels {
				out.Labels[k], _ = x.(string) // checked above
			}
		}
	default:
		return out, fmt.Errorf("google interactions provider options must be GoogleInteractionsProviderOptions or map[string]interface{}, got %T", raw)
	}
	// TS parses the JSON value: an environment map holding typed Go slices
	// ([]map[string]interface{} sources or allowlist) reads like its JSON
	// form.
	if env, ok := out.Environment.(map[string]interface{}); ok {
		optsChecked2, optsErr2 := providerutils.NormalizeOptionsJSONChecked(env)
		if optsErr2 != nil {
			return GoogleInteractionsProviderOptions{}, optsErr2
		}
		out.Environment = optsChecked2
	}
	if err := validateInteractionsProviderOptions(out); err != nil {
		return out, err
	}
	return out, nil
}

// checkTypedInteractionsShapes applies the zod shape checks of the two
// free-form members of a typed GoogleInteractionsProviderOptions
// (responseFormat entries, environment) to their JSON form, as the map form
// gets them (typed option structs are validated like their map form, round
// 102 ruling). The other typed fields are checked by
// validateInteractionsProviderOptions.
func checkTypedInteractionsShapes(opts GoogleInteractionsProviderOptions) error {
	members := map[string]interface{}{}
	if opts.ResponseFormat != nil {
		members["responseFormat"] = opts.ResponseFormat
	}
	if opts.Environment != nil {
		members["environment"] = opts.Environment
	}
	if len(members) == 0 {
		return nil
	}
	return checkInteractionsOptionTypes(providerutils.NormalizeOptionsJSON(members))
}

// checkInteractionsOptionTypes mirrors the zod type checks of
// googleInteractionsLanguageModelOptions for a raw providerOptions.google map:
// a present, non-null value of the wrong type fails the call.
func checkInteractionsOptionTypes(v map[string]interface{}) error {
	for _, k := range []string{"previousInteractionId", "mediaResolution", "systemInstruction", "serviceTier", "thinkingLevel", "thinkingSummaries", "agent", "signature", "interactionId"} {
		if x, ok := v[k]; ok && x != nil {
			if _, isStr := x.(string); !isStr {
				return cycleguard.Errorf("google.interactions: %s: expected string, received %T", k, x)
			}
		}
	}
	// TS z.enum: a present "" is not one of the values.
	for _, k := range []string{"mediaResolution", "serviceTier", "thinkingLevel", "thinkingSummaries"} {
		if x, ok := v[k].(string); ok && x == "" {
			return fmt.Errorf("google.interactions: %s: invalid option \"\"", k)
		}
	}
	for _, k := range []string{"background", "store"} {
		if x, ok := v[k]; ok && x != nil {
			if _, isBool := x.(bool); !isBool {
				return cycleguard.Errorf("google.interactions: %s: expected boolean, received %T", k, x)
			}
		}
	}
	if x, ok := v["pollingTimeoutMs"]; ok && x != nil {
		n, isNum := numberToInt(x)
		if f, isF := x.(float64); isNum && isF && f != float64(n) {
			isNum = false
		}
		if !isNum || n <= 0 {
			return fmt.Errorf("google.interactions: pollingTimeoutMs: expected a positive integer, received %s", cycleguard.Sprint(x))
		}
	}
	if x, ok := v["responseModalities"]; ok && x != nil {
		switch list := x.(type) {
		case []string:
		case []interface{}:
			// TS z.array(z.enum(...)): every item must be one of the values.
			for i, item := range list {
				if _, isStr := item.(string); !isStr {
					return cycleguard.Errorf("google.interactions: responseModalities[%d]: expected string, received %T", i, item)
				}
			}
		default:
			return cycleguard.Errorf("google.interactions: responseModalities: expected array, received %T", x)
		}
	}
	// labels: z.record(z.string(), z.string()).nullish() (TS a210a29f9b).
	if x, ok := v["labels"]; ok && x != nil {
		switch m := x.(type) {
		case map[string]string:
		case map[string]interface{}:
			for _, item := range m {
				if _, isStr := item.(string); !isStr {
					return fmt.Errorf("google.interactions: labels: expected record of strings")
				}
			}
		default:
			return fmt.Errorf("google.interactions: labels: expected record of strings")
		}
	}
	if x, ok := v["imageConfig"]; ok && x != nil {
		if _, isMap := x.(map[string]interface{}); !isMap {
			return cycleguard.Errorf("google.interactions: imageConfig: expected object, received %T", x)
		}
	}
	if x, ok := v["agentConfig"]; ok && x != nil {
		m, isMap := x.(map[string]interface{})
		if !isMap {
			return cycleguard.Errorf("google.interactions: agentConfig: expected object, received %T", x)
		}
		if _, hasType := m["type"].(string); !hasType {
			return fmt.Errorf("google.interactions: agentConfig.type: invalid input")
		}
	}
	if x, ok := v["responseFormat"]; ok && x != nil {
		var entries []map[string]interface{}
		switch list := x.(type) {
		case []interface{}:
			for i, item := range list {
				m, isMap := item.(map[string]interface{})
				if !isMap {
					return cycleguard.Errorf("google.interactions: responseFormat[%d]: expected object, received %T", i, item)
				}
				entries = append(entries, m)
			}
		case []map[string]interface{}:
			entries = list
		default:
			return cycleguard.Errorf("google.interactions: responseFormat: expected array, received %T", x)
		}
		for i, e := range entries {
			if err := checkInteractionsResponseFormatEntry(i, e); err != nil {
				return err
			}
		}
	}
	if x, ok := v["environment"]; ok && x != nil {
		if err := checkInteractionsEnvironment(x); err != nil {
			return err
		}
	}
	return nil
}

func checkInteractionsResponseFormatEntry(i int, e map[string]interface{}) error {
	typ, _ := e["type"].(string)
	enum := func(key string, allowed ...string) error {
		x, ok := e[key]
		if !ok || x == nil {
			return nil
		}
		if s, isStr := x.(string); isStr && containsString(allowed, s) {
			return nil
		}
		return fmt.Errorf("google.interactions: responseFormat[%d].%s: invalid option %s", i, key, cycleguard.Sprint(x))
	}
	str := func(key string) error {
		if x, ok := e[key]; ok && x != nil {
			if _, isStr := x.(string); !isStr {
				return cycleguard.Errorf("google.interactions: responseFormat[%d].%s: expected string, received %T", i, key, x)
			}
		}
		return nil
	}
	ratios := []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9", "1:8", "8:1", "1:4", "4:1"}
	var errs []error
	switch typ {
	case "text", "audio":
		errs = append(errs, str("mimeType"))
	case "image":
		errs = append(errs, str("mimeType"), enum("aspectRatio", ratios...), enum("imageSize", "1K", "2K", "4K", "512"))
	case "video":
		errs = append(errs, enum("aspectRatio", "16:9", "9:16"), enum("resolution", "360p", "720p", "1080p", "4k"),
			str("duration"), enum("delivery", "inline", "uri"), str("gcsUri"))
	default:
		return fmt.Errorf("google.interactions: responseFormat[%d].type: invalid input", i)
	}
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func checkInteractionsEnvironment(x interface{}) error {
	if _, isStr := x.(string); isStr {
		return nil
	}
	env, isMap := x.(map[string]interface{})
	if !isMap {
		return cycleguard.Errorf("google.interactions: environment: expected string or object, received %T", x)
	}
	if env["type"] != "remote" {
		return fmt.Errorf("google.interactions: environment.type: invalid input")
	}
	needStr := func(path string, m map[string]interface{}, key string, nullable bool) error {
		val, ok := m[key]
		if !ok || val == nil {
			if nullable {
				return nil
			}
			return fmt.Errorf("google.interactions: %s.%s: required", path, key)
		}
		if _, isStr := val.(string); !isStr {
			return cycleguard.Errorf("google.interactions: %s.%s: expected string, received %T", path, key, val)
		}
		return nil
	}
	if srcs, ok := env["sources"]; ok && srcs != nil {
		list, isList := srcs.([]interface{})
		if !isList {
			return cycleguard.Errorf("google.interactions: environment.sources: expected array, received %T", srcs)
		}
		for i, item := range list {
			path := fmt.Sprintf("environment.sources[%d]", i)
			m, isMap := item.(map[string]interface{})
			if !isMap {
				return cycleguard.Errorf("google.interactions: %s: expected object, received %T", path, item)
			}
			switch m["type"] {
			case "gcs", "repository":
				if err := needStr(path, m, "source", false); err != nil {
					return err
				}
				if err := needStr(path, m, "target", true); err != nil {
					return err
				}
			case "inline":
				if err := needStr(path, m, "content", false); err != nil {
					return err
				}
				if err := needStr(path, m, "target", false); err != nil {
					return err
				}
			default:
				return fmt.Errorf("google.interactions: %s.type: invalid input", path)
			}
		}
	}
	if net, ok := env["network"]; ok && net != nil {
		switch n := net.(type) {
		case string:
			if n != "disabled" {
				return fmt.Errorf("google.interactions: environment.network: invalid input")
			}
		case map[string]interface{}:
			list, isList := n["allowlist"].([]interface{})
			if !isList {
				return fmt.Errorf("google.interactions: environment.network.allowlist: expected array")
			}
			for i, item := range list {
				path := fmt.Sprintf("environment.network.allowlist[%d]", i)
				m, isMap := item.(map[string]interface{})
				if !isMap {
					return cycleguard.Errorf("google.interactions: %s: expected object, received %T", path, item)
				}
				if err := needStr(path, m, "domain", false); err != nil {
					return err
				}
				// transform: z.array(z.record(z.string(), z.string())).nullish().
				if tr, ok := m["transform"]; ok && tr != nil {
					records, isList := tr.([]interface{})
					if !isList {
						return cycleguard.Errorf("google.interactions: %s.transform: expected array, received %T", path, tr)
					}
					for j, rec := range records {
						rm, isMap := rec.(map[string]interface{})
						if !isMap {
							return fmt.Errorf("google.interactions: %s.transform[%d]: expected record of strings", path, j)
						}
						for _, val := range rm {
							if _, isStr := val.(string); !isStr {
								return fmt.Errorf("google.interactions: %s.transform[%d]: expected record of strings", path, j)
							}
						}
					}
				}
			}
		default:
			return fmt.Errorf("google.interactions: environment.network: invalid input")
		}
	}
	return nil
}

func validateInteractionsProviderOptions(opts GoogleInteractionsProviderOptions) error {
	if opts.MediaResolution != "" && !containsString([]string{"low", "medium", "high", "ultra_high"}, opts.MediaResolution) {
		return fmt.Errorf("google.interactions: mediaResolution %q is not supported", opts.MediaResolution)
	}
	if opts.ServiceTier != "" && !containsString([]string{"flex", "standard", "priority"}, opts.ServiceTier) {
		return fmt.Errorf("google.interactions: serviceTier %q is not supported", opts.ServiceTier)
	}
	if opts.ThinkingLevel != "" && !containsString([]string{"minimal", "low", "medium", "high", "xhigh"}, opts.ThinkingLevel) {
		return fmt.Errorf("google.interactions: thinkingLevel %q is not supported", opts.ThinkingLevel)
	}
	if opts.ThinkingSummaries != "" && !containsString([]string{"auto", "none"}, opts.ThinkingSummaries) {
		return fmt.Errorf("google.interactions: thinkingSummaries %q is not supported", opts.ThinkingSummaries)
	}
	for _, modality := range opts.ResponseModalities {
		if !containsString([]string{"text", "image", "audio", "video", "document"}, modality) {
			return fmt.Errorf("google.interactions: responseModalities value %q is not supported", modality)
		}
	}
	// TS z.enum(...).nullish(): a present, non-null value must be one of
	// the values ("" and non-strings included).
	if err := interactionsOptionEnum("imageConfig.aspectRatio", firstMapValue(opts.ImageConfig, "aspectRatio", "aspect_ratio"), "1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9", "1:8", "8:1", "1:4", "4:1"); err != nil {
		return err
	}
	if err := interactionsOptionEnum("imageConfig.imageSize", firstMapValue(opts.ImageConfig, "imageSize", "image_size"), "1K", "2K", "4K", "512"); err != nil {
		return err
	}
	// TS agentConfig is a union of a loose {type: 'dynamic'} and a
	// {type: 'deep-research', ...} object: any other type (an empty or
	// missing one included) fails, and only the deep-research member checks
	// its fields.
	if opts.AgentConfig != nil {
		switch typ, _ := opts.AgentConfig["type"].(string); typ {
		case "dynamic":
		case "deep-research":
			if err := interactionsOptionEnum("agentConfig.thinkingSummaries", firstMapValue(opts.AgentConfig, "thinkingSummaries", "thinking_summaries"), "auto", "none"); err != nil {
				return err
			}
			if err := interactionsOptionEnum("agentConfig.visualization", opts.AgentConfig["visualization"], "off", "auto"); err != nil {
				return err
			}
			if c := firstMapValue(opts.AgentConfig, "collaborativePlanning", "collaborative_planning"); c != nil {
				if _, isBool := c.(bool); !isBool {
					return cycleguard.Errorf("google.interactions: agentConfig.collaborativePlanning: expected boolean, received %T", c)
				}
			}
		default:
			return fmt.Errorf("google.interactions: agentConfig.type %q is not supported", typ)
		}
	}
	return nil
}

// interactionsOptionEnum is a zod `z.enum(values).nullish()` check: nil
// passes, anything else must be one of the string values.
func interactionsOptionEnum(path string, v interface{}, values ...string) error {
	if v == nil {
		return nil
	}
	if s, ok := v.(string); ok && containsString(values, s) {
		return nil
	}
	return fmt.Errorf("google.interactions: %s %s is not supported", path, cycleguard.Sprint(v))
}

// dropNilValues is TS pruneUndefined: only nil values are dropped.
func dropNilValues(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		if v != nil {
			out[k] = v
		}
	}
	return out
}

// interactionsEnvironment maps providerOptions.google.environment to the wire
// value (TS getArgs): a string is sent as is; an object becomes
// {type:"remote", sources?, network?}.
func interactionsEnvironment(raw interface{}) interface{} {
	if s, ok := raw.(string); ok {
		return s
	}
	var env map[string]interface{}
	switch v := raw.(type) {
	case map[string]interface{}:
		env = v
	default:
		b, err := jsonstr.StdMarshalOmittingUnsupported(raw)
		if err != nil || json.Unmarshal(b, &env) != nil {
			return raw
		}
	}
	out := map[string]interface{}{"type": "remote"}
	if sources, ok := env["sources"].([]interface{}); ok && len(sources) > 0 {
		mapped := make([]interface{}, 0, len(sources))
		for _, src := range sources {
			m, _ := src.(map[string]interface{})
			if m == nil {
				mapped = append(mapped, src)
				continue
			}
			if m["type"] == "inline" {
				mapped = append(mapped, map[string]interface{}{"type": "inline", "content": m["content"], "target": m["target"]})
				continue
			}
			mapped = append(mapped, dropNilValues(map[string]interface{}{"type": m["type"], "source": m["source"], "target": m["target"]}))
		}
		out["sources"] = mapped
	}
	switch n := env["network"].(type) {
	case string:
		if n == "disabled" {
			out["network"] = "disabled"
		}
	case map[string]interface{}:
		var allow []interface{}
		entries, _ := n["allowlist"].([]interface{})
		for _, e := range entries {
			m, _ := e.(map[string]interface{})
			if m == nil {
				allow = append(allow, e)
				continue
			}
			allow = append(allow, dropNilValues(map[string]interface{}{"domain": m["domain"], "transform": m["transform"]}))
		}
		if allow == nil {
			allow = []interface{}{}
		}
		out["network"] = map[string]interface{}{"allowlist": allow}
	}
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func snakeImageConfig(in map[string]interface{}) map[string]interface{} {
	aspectRatio := firstMapValue(in, "aspectRatio", "aspect_ratio")
	imageSize := firstMapValue(in, "imageSize", "image_size")
	// TS reads each field `!= null`; an empty imageConfig stays an object.
	return dropNilValues(map[string]interface{}{
		"aspect_ratio": aspectRatio,
		"image_size":   imageSize,
	})
}

func snakeAgentConfig(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		switch k {
		case "thinkingSummaries":
			out["thinking_summaries"] = v
		case "collaborativePlanning":
			out["collaborative_planning"] = v
		default:
			out[k] = v
		}
	}
	return out
}

func firstMapValue(in map[string]interface{}, keys ...string) interface{} {
	for _, key := range keys {
		if v, ok := in[key]; ok {
			return v
		}
	}
	return nil
}

func droppedAgentGenerationFields(opts *provider.GenerateOptions, googleOpts GoogleInteractionsProviderOptions) []string {
	var dropped []string
	if opts.Temperature != nil {
		dropped = append(dropped, "temperature")
	}
	if opts.TopP != nil {
		dropped = append(dropped, "topP")
	}
	if opts.TopK != nil {
		dropped = append(dropped, "topK")
	}
	if opts.FrequencyPenalty != nil {
		dropped = append(dropped, "frequencyPenalty")
	}
	if opts.PresencePenalty != nil {
		dropped = append(dropped, "presencePenalty")
	}
	if opts.Seed != nil {
		dropped = append(dropped, "seed")
	}
	if len(opts.StopSequences) > 0 {
		dropped = append(dropped, "stopSequences")
	}
	if opts.MaxTokens != nil {
		dropped = append(dropped, "maxOutputTokens")
	}
	if providerutils.IsCustomReasoning(opts.Reasoning) {
		dropped = append(dropped, "reasoning")
	}
	if googleOpts.ThinkingLevel != "" {
		dropped = append(dropped, "thinkingLevel")
	}
	if googleOpts.ThinkingSummaries != "" {
		dropped = append(dropped, "thinkingSummaries")
	}
	if googleOpts.ImageConfig != nil {
		dropped = append(dropped, "imageConfig")
	}
	return dropped
}

func pluralVerb(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func derefFloat(v *float64) interface{} {
	if v == nil {
		return nil
	}
	return *v
}

func derefInt(v *int) interface{} {
	if v == nil {
		return nil
	}
	return *v
}

func nonEmptyStrings(v []string) interface{} {
	if len(v) == 0 {
		return nil
	}
	return v
}

// interactionsServiceTier is TS `response.service_tier ?? headerServiceTier`:
// a body value ("" included) wins, else the header's ("" included; nil when absent).
func interactionsServiceTier(body *string, header *string) *string {
	if body != nil {
		return body
	}
	return header
}

func emptyToNil(v string) interface{} {
	if v == "" {
		return nil
	}
	return v
}

// stringValue extracts a string from an interface{}, returning "" for any
// other type (used to read the "type" discriminator out of a raw
// responseFormat entry map).
func stringValue(v interface{}) string {
	s, _ := v.(string)
	return s
}

func pruneMap(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok && s == "" {
			continue
		}
		if m, ok := v.(map[string]interface{}); ok && len(m) == 0 {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// numberToInt reads a number of any Go integer or float kind (typed-option
// ruling: numeric helpers accept every kind).
func numberToInt(v interface{}) (int, bool) {
	var f float64
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		f = float64(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		f = float64(rv.Uint())
	case reflect.Float32, reflect.Float64:
		f = math.Trunc(rv.Float())
	default:
		return 0, false
	}
	// zod v4 .int() accepts only safe integers (|n| <= 2^53-1); a larger
	// value is not a number this option can hold. Fractions are truncated
	// here and rejected by the caller's own comparison.
	if !providerutils.IsJSSafeInteger(f) {
		return 0, false
	}
	return providerutils.CoerceInt(f)
}

func normalizedInteractionID(id string) string {
	if id == "" {
		return ""
	}
	return id
}

func convertInteractionsUsage(usage *interactionsUsage) types.Usage {
	if usage == nil {
		return types.Usage{}
	}
	// TS convertGoogleInteractionsUsage: output total is output + thought
	// tokens, text is total_output_tokens, noCache is input - cached, raw is
	// the API's usage object untouched.
	var totalInput, totalCached int64
	if usage.TotalInputTokens != nil {
		totalInput = *usage.TotalInputTokens
	}
	if usage.TotalCachedTokens != nil {
		totalCached = *usage.TotalCachedTokens
	}
	out := types.Usage{
		InputTokens: usage.TotalInputTokens,
		TotalTokens: usage.TotalTokens,
		Raw:         usage.raw,
	}
	if usage.TotalOutputTokens != nil || usage.TotalThoughtTokens != nil {
		var total int64
		if usage.TotalOutputTokens != nil {
			total += *usage.TotalOutputTokens
		}
		if usage.TotalThoughtTokens != nil {
			total += *usage.TotalThoughtTokens
		}
		out.OutputTokens = &total
	}
	if out.Raw == nil {
		out.Raw = map[string]interface{}{
			"total_input_tokens":          usage.TotalInputTokens,
			"total_output_tokens":         usage.TotalOutputTokens,
			"total_thought_tokens":        usage.TotalThoughtTokens,
			"total_cached_tokens":         usage.TotalCachedTokens,
			"total_tool_use_tokens":       usage.TotalToolUseTokens,
			"total_tokens":                usage.TotalTokens,
			"input_tokens_by_modality":    usage.InputTokensByModality,
			"output_tokens_by_modality":   usage.OutputTokensByModality,
			"cached_tokens_by_modality":   usage.CachedTokensByModality,
			"tool_use_tokens_by_modality": usage.ToolUseTokensByModality,
			"grounding_tool_count":        usage.GroundingToolCount,
		}
	}
	// TS reports only total, noCache and cacheRead input details; the
	// per-modality input breakdown stays in raw.
	if usage.TotalInputTokens != nil || usage.TotalCachedTokens != nil {
		details := &types.InputTokenDetails{
			CacheReadTokens: usage.TotalCachedTokens,
		}
		if usage.TotalInputTokens != nil {
			noCache := totalInput - totalCached
			details.NoCacheTokens = &noCache
		}
		out.InputDetails = details
	}
	if usage.TotalThoughtTokens != nil || usage.TotalOutputTokens != nil {
		out.OutputDetails = &types.OutputTokenDetails{
			ReasoningTokens: usage.TotalThoughtTokens,
			TextTokens:      usage.TotalOutputTokens,
		}
	}
	return out
}

func mapInteractionsFinishReason(status string, hasFunctionCall bool) types.FinishReason {
	switch status {
	case InteractionStatusCompleted:
		if hasFunctionCall {
			return types.FinishReasonToolCalls
		}
		return types.FinishReasonStop
	case InteractionStatusRequiresAction:
		return types.FinishReasonToolCalls
	case InteractionStatusFailed:
		return types.FinishReasonError
	case InteractionStatusIncomplete:
		return types.FinishReasonLength
	case InteractionStatusCancelled:
		return types.FinishReasonOther
	default:
		return types.FinishReasonOther
	}
}

func splitContent(content []types.ContentPart) (string, []types.ReasoningContent, []types.GeneratedFileContent, []types.ToolCall) {
	var text strings.Builder
	var reasoning []types.ReasoningContent
	var files []types.GeneratedFileContent
	for _, part := range content {
		switch p := part.(type) {
		case types.TextContent:
			text.WriteString(p.Text)
		case types.ReasoningContent:
			reasoning = append(reasoning, p)
		case types.GeneratedFileContent:
			files = append(files, p)
		}
	}
	_ = reasoning
	_ = files
	return text.String(), reasoning, files, nil
}

// outputTokensByModalityMap extracts the per-modality output token
// breakdown from an Interactions usage record (e.g. {"video":57920,"text":12}),
// mirroring TS getGoogleInteractionsOutputTokensByModality. Returns nil
// (pruned by pruneMap) when there is no usage or no by-modality data.
func outputTokensByModalityMap(usage *interactionsUsage) map[string]interface{} {
	if usage == nil || len(usage.OutputTokensByModality) == 0 {
		return nil
	}
	out := map[string]interface{}{}
	for _, entry := range usage.OutputTokensByModality {
		if entry.Modality != nil && entry.Tokens != nil {
			out[*entry.Modality] = *entry.Tokens
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// withSignature adds a present signature (even "") to the google metadata.
func withSignature(google map[string]interface{}, signature *string) map[string]interface{} {
	if signature != nil {
		if google == nil {
			google = map[string]interface{}{}
		}
		google["signature"] = *signature
	}
	return google
}

// signaturePtr is a Go string signature as a response one ("" is absent).
func signaturePtr(signature string) *string {
	if signature == "" {
		return nil
	}
	return &signature
}

// signatureText is the signature string ("" when absent).
func signatureText(signature *string) string {
	if signature == nil {
		return ""
	}
	return *signature
}

func providerMetaRaw(signature *string, interactionID string) json.RawMessage {
	google := withSignature(pruneMap(map[string]interface{}{
		"interactionId": emptyToNil(interactionID),
	}), signature)
	if len(google) == 0 {
		return nil
	}
	raw, _ := jsonstr.StdMarshal(map[string]interface{}{"google": google})
	return raw
}

func providerMetaMap(signature *string, interactionID string) map[string]interface{} {
	google := withSignature(pruneMap(map[string]interface{}{
		"interactionId": emptyToNil(interactionID),
	}), signature)
	if len(google) == 0 {
		return nil
	}
	return map[string]interface{}{"google": google}
}

// processingMeta builds the providerMetadata.google payload for
// `google.processing_call`/`google.processing_result` custom content parts
// (TS googleProviderMetadata's processingId/processingCallId fields).
func processingMeta(signature *string, interactionID, processingID, processingCallID string) json.RawMessage {
	google := withSignature(pruneMap(map[string]interface{}{
		"interactionId":    emptyToNil(interactionID),
		"processingId":     emptyToNil(processingID),
		"processingCallId": emptyToNil(processingCallID),
	}), signature)
	if len(google) == 0 {
		return nil
	}
	raw, _ := jsonstr.StdMarshal(map[string]interface{}{"google": google})
	return raw
}

func extractGoogleMetadata(raw json.RawMessage) map[string]interface{} {
	if len(raw) == 0 {
		return nil
	}
	var root map[string]interface{}
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil
	}
	if google, ok := root["google"].(map[string]interface{}); ok {
		return google
	}
	return nil
}

func encodeData(data []byte, dataString string) string {
	if dataString != "" {
		return dataString
	}
	return base64.StdEncoding.EncodeToString(data)
}

// interactionsResponseModalities is the request's response_modalities: TS
// sends the option whenever it is not null, so a given empty list is sent as
// [] and only an absent (nil) one is left out.
func interactionsResponseModalities(modalities []string) *[]string {
	if modalities == nil {
		return nil
	}
	return &modalities
}
