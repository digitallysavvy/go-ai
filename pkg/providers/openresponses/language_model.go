package openresponses

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	providertool "github.com/digitallysavvy/go-ai/pkg/providerutils/tool"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// LanguageModel implements the provider.LanguageModel interface for Open Responses
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// OpenResponsesProviderOptions holds providerOptions.openai for the Open
// Responses model. Unlike the OpenAI chat/Responses packages, Open Responses
// has no "forceReasoning" concept — reasoning.effort/summary are always sent
// when resolved, with no reasoning-model gating (row 3b9f025/e69a836), so
// there is nothing to force.
type OpenResponsesProviderOptions struct {
	ReasoningSummary    string                 `json:"reasoningSummary,omitempty"`
	ReasoningSummarySet bool                   `json:"-"`
	ReasoningEffort     string                 `json:"reasoningEffort,omitempty"`
	StrictJSONSchema    *bool                  `json:"strictJsonSchema,omitempty"`
	TextVerbosity       string                 `json:"textVerbosity,omitempty"`
	Raw                 map[string]interface{} `json:"-"`
}

// MarshalJSON writes the options object the TS schema sees (reasoningEffort,
// reasoningSummary, plus the Go textVerbosity / strictJsonSchema extras) with
// Raw spread beside them, so a typed OpenResponsesProviderOptions put into
// ProviderOptions is validated and sent like the equivalent map. A
// ReasoningSummarySet empty summary is written as "" (the map form fails
// validation for it too).
func (o OpenResponsesProviderOptions) MarshalJSON() ([]byte, error) {
	out := make(map[string]interface{}, len(o.Raw)+4)
	for k, v := range o.Raw {
		out[k] = v
	}
	if o.ReasoningSummary != "" || o.ReasoningSummarySet {
		out["reasoningSummary"] = o.ReasoningSummary
	}
	if o.ReasoningEffort != "" {
		out["reasoningEffort"] = o.ReasoningEffort
	}
	if o.StrictJSONSchema != nil {
		out["strictJsonSchema"] = *o.StrictJSONSchema
	}
	if o.TextVerbosity != "" {
		out["textVerbosity"] = o.TextVerbosity
	}
	return jsonstr.StdMarshalRecovering(out)
}

// NewLanguageModel creates a new Open Responses language model
func NewLanguageModel(provider *Provider, modelID string) *LanguageModel {
	return &LanguageModel{
		provider: provider,
		modelID:  modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *LanguageModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *LanguageModel) Provider() string {
	return m.provider.config.Name + ".responses"
}

// ModelID returns the model ID
func (m *LanguageModel) ModelID() string {
	return m.modelID
}

// SupportsTools returns whether the model supports tool calling
func (m *LanguageModel) SupportsTools() bool {
	// Tool support depends on the underlying model
	// Return true as many local models support tools
	return true
}

// SupportsStructuredOutput returns whether the model supports structured output
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return true
}

// SupportsImageInput returns whether the model accepts image inputs
func (m *LanguageModel) SupportsImageInput() bool {
	// Image support depends on the underlying model
	// Return true for vision models (users need to verify their model supports it)
	return true
}

// SupportedURLs reports the URL patterns this model can receive directly.
func (m *LanguageModel) SupportedURLs() map[string][]string {
	return map[string][]string{
		"image/*": {`^https?://.*$`},
	}
}

// DoGenerate performs non-streaming text generation
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := m.checkOptionCycles(opts); err != nil {
		return nil, err
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	// Build request body
	reqBody, warnings, err := m.buildRequestBody(opts, false)
	if err != nil {
		return nil, err
	}

	// Make API request
	var wire openResponsesResponseWire
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "",
		Body:    reqBody,
		Headers: opts.Headers,
	}, &wire)
	if err != nil {
		return nil, m.handleError(err)
	}
	response := wire.response()

	// Row 75f86f4: a 200 response with an embedded error object maps to a
	// ProviderError, classified via Config.GetResponseErrorMetadata when set
	// (default: status 400, no retryable override).
	if response.Error != nil {
		statusCode, retryable := m.responseErrorMetadata(response.Error)
		perr := providererrors.NewProviderError(m.provider.config.Name, statusCode, response.Error.Code, response.Error.Message, nil)
		perr.Retryable = retryable
		perr.Data = response.Error
		perr.ResponseHeaders, perr.ResponseBody = openResponsesErrorResponse(httpResp)
		return nil, perr
	}

	// Row 75f86f4: a 200 response with no `output` field is not a valid
	// (if unusual) result -- it means the API returned nothing to work
	// with, and must raise a descriptive error rather than silently
	// producing an empty result.
	if response.Output == nil {
		// TS `incomplete_details?.reason ?? status`: a present empty reason
		// is kept (and then adds no detail).
		detail := ""
		if response.IncompleteDetails != nil {
			detail = response.IncompleteDetails.Reason
		}
		if detail == "" && !openResponsesHasIncompleteReason(httpResp.Body) {
			detail = response.Status
		}
		message := "Responses API returned no output"
		if detail != "" {
			message = fmt.Sprintf("Responses API returned no output (%s)", detail)
		}
		// TS APICallError({statusCode: 500, isRetryable: false}).
		noOutput := providererrors.NewProviderError(m.provider.config.Name, 500, "", message, nil)
		notRetryable := false
		noOutput.Retryable = &notRetryable
		noOutput.ResponseHeaders, noOutput.ResponseBody = openResponsesErrorResponse(httpResp)
		return nil, noOutput
	}

	// Convert response to GenerateResult
	result, err := m.convertResponse(response)
	if err != nil {
		return nil, m.handleError(err)
	}
	result.Warnings = warnings
	if response.IncompleteDetails == nil || response.IncompleteDetails.Reason == "" {
		// TS incomplete_details?.reason: a present "" (or non-string) reason
		// is an unknown reason, not a missing one.
		result.FinishReason = mapOpenResponsesFinishReasonTS("", openResponsesHasIncompleteReason(httpResp.Body), len(result.ToolCalls) > 0)
	}
	result.ResponseHeaders = providerutils.ExtractHeaders(httpResp.Headers)
	// TS result.request.body: the request as sent.
	result.RawRequest = reqBody
	// TS response.body is the raw parsed JSON, not the schema-filtered value.
	if len(httpResp.Body) > 0 {
		result.RawResponse = providerutils.RawJSONBody(httpResp.Body)
	}
	result.ResponseMetadata = providerutils.BuildResponseMetadata(response.ID, response.Model, response.CreatedAt)
	if ts, ok := openResponsesCreatedAt(httpResp.Body); ok {
		// TS new Date(response.created_at * 1000): a present 0 is the epoch.
		result.ResponseMetadata.Timestamp = ts
	}
	result.ResponseMetadata.Headers = result.ResponseHeaders

	return result, nil
}

// DoStream performs streaming text generation
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := m.checkOptionCycles(opts); err != nil {
		return nil, err
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	// Build request body with streaming enabled
	reqBody, warnings, err := m.buildRequestBody(opts, true)
	if err != nil {
		return nil, err
	}

	// Make streaming API request
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "",
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.handleError(err)
	}

	// Create stream wrapper
	stream := newOpenResponsesStream(httpResp.Body, warnings, m.provider.config.Name)
	stream.extensionRegistry = m.provider.extensionRegistry
	stream.getResponseErrorMetadata = m.provider.config.GetResponseErrorMetadata
	stream.requestBody = reqBody
	stream.includeRawChunks = opts.IncludeRawChunks
	stream.responseHeaders = providerutils.ExtractHeaders(httpResp.Header)
	// TS enqueues stream-start with the warnings first.
	return providerutils.WithResponseMetadata(streaming.NewWarningsStream(stream, warnings), httpResp.Header, m.ModelID()), nil
}

// buildRequestBody builds the Open Responses API request body
func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning, error) {
	var warnings []types.Warning
	provOpts, optErr := extractOpenResponsesProviderOptions(opts.ProviderOptions, m.provider.config.Name)
	if optErr != nil {
		return nil, nil, optErr
	}
	// TS parseProviderOptions(openResponsesLanguageModelOptions): a mistyped
	// reasoningEffort / reasoningSummary is an InvalidArgumentError.
	if provOpts.Raw != nil {
		if _, err := providerutils.ParseProviderOptions(m.provider.config.Name, map[string]interface{}{m.provider.config.Name: provOpts.Raw}, openResponsesOptionsSchema); err != nil {
			return nil, nil, err
		}
	}
	if openResponsesTruthyString(provOpts.Raw["conversation"]) && openResponsesTruthyString(provOpts.Raw["previousResponseId"]) {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "conversation",
			Details: "conversation and previousResponseId cannot be used together",
		})
	}

	// These are ignored with warnings (TS reports them before the input
	// conversion warnings).
	if opts.StopSequences != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "stopSequences",
		})
	}
	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "topK",
		})
	}
	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "seed",
		})
	}

	// Convert messages to Open Responses format. A Go Prompt.Text prompt is
	// one user text message, as every other converter reads it (TS prompts
	// are always messages; Go sent input: null).
	promptMessages := opts.Prompt.Messages
	if opts.Prompt.IsSimple() {
		promptMessages = prompt.SimpleTextToMessages(opts.Prompt.Text)
	}
	input, instructions, conversionWarnings, err := ConvertToOpenResponsesInputForProviderStrict(promptMessages, opts.Prompt.System, m.provider.config.Name, m.provider.config.StrictResponseInput, openResponsesExtensionOptions{Registry: m.provider.extensionRegistry, Tools: opts.Tools, CustomToolID: m.provider.config.CustomToolID})
	if err != nil {
		return nil, warnings, err
	}
	warnings = append(warnings, conversionWarnings...)

	body := map[string]interface{}{
		"model": m.modelID,
		"input": input,
	}
	if stream {
		body["stream"] = true
	}

	// TS instructions: systemMessages.join('\n') whenever the prompt has a
	// system message, so a system message of "" sends instructions: "".
	if instructions != "" || openResponsesHasSystemMessage(promptMessages) {
		body["instructions"] = instructions
	}

	// Add optional parameters
	if opts.Temperature != nil {
		body["temperature"] = *opts.Temperature
	}
	if opts.MaxTokens != nil {
		body["max_output_tokens"] = *opts.MaxTokens
	}
	if opts.TopP != nil {
		body["top_p"] = *opts.TopP
	}
	// TS forwards presence_penalty / frequency_penalty; stopSequences, topK
	// and seed are ignored with warnings.
	if opts.PresencePenalty != nil {
		body["presence_penalty"] = *opts.PresencePenalty
	}
	if opts.FrequencyPenalty != nil {
		body["frequency_penalty"] = *opts.FrequencyPenalty
	}

	// Convert tools. Provider-defined tools are encoded via a registered
	// extension when one matches (row 9a68261, OR-EXT); otherwise they're
	// skipped with an "unsupported" warning, mirroring TS's getArgs behavior
	// when no matching extension is registered. Only send the tools field
	// when the resulting list is non-empty (TS: `tools: convertedTools.length
	// ? convertedTools : undefined`).
	if err := providerutils.ValidateUniqueToolNames(opts.Tools); err != nil {
		return nil, warnings, err
	}
	convertedTools, encodedProviderTools, toolWarnings, err := convertToolsToOpenResponses(opts.Tools, m.provider.extensionRegistry, m.provider.config.CustomToolID)
	if err != nil {
		return nil, warnings, err
	}
	warnings = append(warnings, toolWarnings...)
	if len(convertedTools) > 0 {
		body["tools"] = convertedTools
	}

	// Convert tool choice
	// Only the named-tool rule applies here (round 117 ruling: a tool choice
	// naming a tool missing from the list is an error). A tool choice TYPE
	// open-responses does not know is sent as given, as TS does
	// (tsfixture TestR83provbUnknownToolChoiceType).
	if opts.ToolChoice.Type == types.ToolChoiceTool {
		if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
			return nil, warnings, err
		}
	}
	allowedToolsChoice, allowedToolsErr := openResponsesAllowedToolsChoiceAnyKey(opts.ProviderOptions, m.provider.config.Name, provOpts.Raw)
	if allowedToolsErr != nil {
		return nil, warnings, allowedToolsErr
	}
	if allowedToolsChoice != nil {
		body["tool_choice"] = allowedToolsChoice
	} else if opts.ToolChoice.Type == "tool" && openResponsesToolChoiceTargetsProviderTool(opts.Tools, opts.ToolChoice.ToolName, encodedProviderTools) {
		// Targets a provider-defined tool we couldn't encode; omit tool_choice
		// like TS does when no extension is registered for it.
	} else if opts.ToolChoice.Type != "" {
		toolChoice, toolChoiceWarnings := convertToolChoiceToOpenResponses(opts.ToolChoice, encodedProviderTools)
		warnings = append(warnings, toolChoiceWarnings...)
		if toolChoice != nil {
			body["tool_choice"] = toolChoice
		}
	}

	// Add response format if present. TS only serializes responseFormat when
	// responseFormat.type === "json"; text verbosity may create text by itself.
	// structuredOutputsEnabled mirrors Config.StructuredOutputs (default
	// true): when explicitly false, a JSON responseFormat is unsupported.
	structuredOutputsEnabled := m.provider.config.StructuredOutputs == nil || *m.provider.config.StructuredOutputs
	hasJSONResponseFormat := opts.ResponseFormat != nil && opts.ResponseFormat.Type == "json" && structuredOutputsEnabled
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type == "json" && !structuredOutputsEnabled {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "responseFormat"})
	}
	if hasJSONResponseFormat || provOpts.TextVerbosity != "" {
		textConfig := map[string]interface{}{}
		if hasJSONResponseFormat {
			format := map[string]interface{}{"type": "json_object"}
			if opts.ResponseFormat.Schema != nil {
				format["type"] = "json_schema"
				name := opts.ResponseFormat.Name
				if name == "" {
					name = "response"
				}
				format["name"] = name
				if opts.ResponseFormat.Description != "" {
					format["description"] = opts.ResponseFormat.Description
				}
				format["schema"] = opts.ResponseFormat.Schema
				strict := true
				if provOpts.StrictJSONSchema != nil {
					strict = *provOpts.StrictJSONSchema
				}
				format["strict"] = strict
			}
			textConfig["format"] = format
		}
		if provOpts.TextVerbosity != "" {
			textConfig["verbosity"] = provOpts.TextVerbosity
		}
		body["text"] = textConfig
	}

	// Map top-level Reasoning to Open Responses reasoning.effort. The Open
	// Responses package (unlike the OpenAI chat/responses model packages)
	// applies no "is this a reasoning model" gating: reasoning.effort /
	// reasoning.summary are always sent to the endpoint when resolved,
	// regardless of the model ID (OR-CORE item 8/9). A resolved provider
	// option (reasoningEffort raw string) always takes precedence and is
	// passed through verbatim, matching TS's
	// `openResponsesOptions?.reasoningEffort ?? mapReasoningToProviderEffort(...)`.
	// TS 61a315e333: mapReasoningToProviderEffort with the provider option
	// (TS `!= null`: an empty string is a resolved value and is sent as is)
	// and the Open Responses efforts plus max; minimal rounds up to low with
	// a compatibility warning.
	var providerEffort *string
	if effortOption, ok := provOpts.Raw["reasoningEffort"].(string); ok {
		providerEffort = &effortOption
	}
	reasoningEffort, hasReasoningEffort := providerutils.MapReasoningToProviderEffort(opts.Reasoning, map[types.ReasoningLevel]string{
		types.ReasoningNone: "none", types.ReasoningLow: "low", types.ReasoningMedium: "medium",
		types.ReasoningHigh: "high", types.ReasoningXHigh: "xhigh", types.ReasoningMax: "max",
	}, providerEffort, &warnings)
	resolvedReasoningSummary := provOpts.ReasoningSummary
	if hasReasoningEffort || resolvedReasoningSummary != "" {
		reasoning := map[string]interface{}{}
		if hasReasoningEffort {
			reasoning["effort"] = reasoningEffort
		}
		if resolvedReasoningSummary != "" {
			reasoning["summary"] = resolvedReasoningSummary
		}
		body["reasoning"] = reasoning
	}
	addOpenResponsesProviderOptionBodyFields(body, provOpts.Raw)
	if store, ok := provOpts.Raw["store"].(bool); ok && !store {
		addOpenResponsesInclude(body, "reasoning.encrypted_content")
	}
	if serviceTier, ok := body["service_tier"].(string); ok {
		switch serviceTier {
		case "flex":
			if !openResponsesSupportsFlexProcessing(m.modelID) {
				delete(body, "service_tier")
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: "serviceTier",
					Details: "flex processing is only available for o3, o4-mini, and gpt-5 models",
				})
			}
		case "priority":
			if !openResponsesSupportsPriorityProcessing(m.modelID) {
				delete(body, "service_tier")
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: "serviceTier",
					Details: "priority processing is only available for supported models (gpt-4, gpt-5, gpt-5-mini, o3, o4-mini) and requires Enterprise access. gpt-5-nano is not supported",
				})
			}
		}
	}

	return body, warnings, nil
}

func openResponsesSupportsFlexProcessing(modelID string) bool {
	return strings.HasPrefix(modelID, "o3") ||
		strings.HasPrefix(modelID, "o4-mini") ||
		(strings.HasPrefix(modelID, "gpt-5") && !strings.HasPrefix(modelID, "gpt-5-chat"))
}

func openResponsesSupportsPriorityProcessing(modelID string) bool {
	return strings.HasPrefix(modelID, "gpt-4") ||
		(strings.HasPrefix(modelID, "gpt-5") &&
			!strings.HasPrefix(modelID, "gpt-5-nano") &&
			!strings.HasPrefix(modelID, "gpt-5-chat") &&
			!strings.HasPrefix(modelID, "gpt-5.4-nano")) ||
		strings.HasPrefix(modelID, "o3") ||
		strings.HasPrefix(modelID, "o4-mini")
}

func extractOpenResponsesProviderOptions(providerOptions map[string]interface{}, providerName string) (OpenResponsesProviderOptions, error) {
	if providerOptions == nil {
		return OpenResponsesProviderOptions{}, nil
	}
	// TS reads providerOptions[providerOptionsName]; the v0.5 aliases follow,
	// so the TS key wins when both are given (open-responses-language-model.ts:333).
	for _, key := range openResponsesProviderKeys(providerName) {
		raw, ok := providerOptions[key]
		if !ok {
			continue
		}
		data, err := jsonstr.StdMarshalOmittingUnsupported(raw)
		if err != nil {
			// A value JSON cannot hold (a cycle, NaN) must not silently drop
			// the options: the call fails before any request.
			return OpenResponsesProviderOptions{}, providererrors.NewArgumentError("providerOptions."+key, "invalid provider options: "+err.Error(), err)
		}
		// A nil value (untyped nil, typed nil pointer, nil map or slice) is
		// absent, like undefined in TS: the next key is tried.
		if string(data) == "null" {
			continue
		}
		var opts OpenResponsesProviderOptions
		// A member of the wrong type fails the struct decode; the raw map is
		// kept regardless so buildRequestBody can report it (TS
		// parseProviderOptions throws). Keys match exactly, as zod does.
		_ = json.Unmarshal(jsonexact.Filter(data, &opts), &opts)
		// Raw is read through the JSON form (TS options are JSON objects), so
		// a Go-typed literal (map[string]string, map[string][]string,
		// []map[string]string, int32) is read like the map form.
		if values, ok := providerutils.NormalizeProviderOptionsObject(raw); ok {
			opts.Raw = values
			if summary, ok := values["reasoningSummary"]; ok {
				opts.ReasoningSummarySet = true
				if text, ok := summary.(string); ok {
					opts.ReasoningSummary = text
				}
			}
		}
		return opts, nil
	}
	return OpenResponsesProviderOptions{}, nil
}

func addOpenResponsesProviderOptionBodyFields(body map[string]interface{}, raw map[string]interface{}) {
	if raw == nil {
		return
	}
	mappings := map[string]string{
		"conversation":         "conversation",
		"maxToolCalls":         "max_tool_calls",
		"metadata":             "metadata",
		"parallelToolCalls":    "parallel_tool_calls",
		"previousResponseId":   "previous_response_id",
		"store":                "store",
		"user":                 "user",
		"instructions":         "instructions",
		"serviceTier":          "service_tier",
		"include":              "include",
		"promptCacheKey":       "prompt_cache_key",
		"promptCacheRetention": "prompt_cache_retention",
		"safetyIdentifier":     "safety_identifier",
		"truncation":           "truncation",
	}
	for optionKey, bodyKey := range mappings {
		if value, ok := raw[optionKey]; ok {
			body[bodyKey] = value
		}
	}
	if topLogprobs, ok := openResponsesTopLogprobs(raw["logprobs"]); ok {
		body["top_logprobs"] = topLogprobs
		addOpenResponsesInclude(body, "message.output_text.logprobs")
	}
	if value, ok := raw["contextManagement"]; ok {
		if entries := openResponsesContextManagementEntries(value); len(entries) > 0 {
			out := make([]map[string]interface{}, 0, len(entries))
			for _, entry := range entries {
				mapped := map[string]interface{}{}
				if v, ok := entry["type"]; ok {
					mapped["type"] = v
				}
				if v, ok := entry["compactThreshold"]; ok {
					mapped["compact_threshold"] = v
				}
				out = append(out, mapped)
			}
			body["context_management"] = out
		}
	}
}

func openResponsesContextManagementEntries(value interface{}) []map[string]interface{} {
	switch entries := value.(type) {
	case []map[string]interface{}:
		return entries
	case []interface{}:
		out := make([]map[string]interface{}, 0, len(entries))
		for _, entry := range entries {
			if values, ok := entry.(map[string]interface{}); ok {
				out = append(out, values)
			}
		}
		return out
	default:
		return nil
	}
}

func openResponsesTopLogprobs(value interface{}) (interface{}, bool) {
	switch v := value.(type) {
	case bool:
		if v {
			return 20, true
		}
	case int:
		if v != 0 {
			return v, true
		}
	case int64:
		if v != 0 {
			return v, true
		}
	case float64:
		if v != 0 {
			return v, true
		}
	case json.Number:
		if i, err := v.Int64(); err == nil && i != 0 {
			return i, true
		}
	}
	return nil, false
}

func addOpenResponsesInclude(body map[string]interface{}, include string) {
	existing := openResponsesIncludeValues(body["include"])
	for _, value := range existing {
		if value == include {
			return
		}
	}
	body["include"] = append(existing, include)
}

func openResponsesIncludeValues(value interface{}) []interface{} {
	switch values := value.(type) {
	case []interface{}:
		return values
	case []string:
		out := make([]interface{}, 0, len(values))
		for _, value := range values {
			out = append(out, value)
		}
		return out
	default:
		return nil
	}
}

// openResponsesAllowedToolsChoiceAnyKey reads allowedTools from the options
// family extractOpenResponsesProviderOptions selected and, when that family has
// none, from every other recognized family key (openai, openResponses,
// open-responses, the provider name): the options of the first key present are
// the only ones the rest of the request reads, so an allowedTools written under
// a later key used to vanish and leave every tool allowed (round 117).
func openResponsesAllowedToolsChoiceAnyKey(providerOptions map[string]interface{}, providerName string, selected map[string]interface{}) (map[string]interface{}, error) {
	if choice, err := openResponsesAllowedToolsChoice(selected); err != nil || choice != nil {
		return choice, err
	}
	for _, key := range openResponsesProviderKeys(providerName) {
		raw, ok := providerOptions[key]
		if !ok {
			continue
		}
		values, ok := providerutils.NormalizeProviderOptionsObject(raw)
		if !ok {
			continue
		}
		if choice, err := openResponsesAllowedToolsChoice(values); err != nil || choice != nil {
			return choice, err
		}
	}
	return nil, nil
}

// openResponsesAllowedToolsChoice builds the allowed_tools tool_choice from
// providerOptions.openResponses.allowedTools. An absent or nil option means
// no rule; a present option that is malformed (not an object, a key other than
// toolNames / mode, toolNames not a non-empty list of non-empty strings, a
// mode other than auto / required) is an error: silently dropping it would
// send no restriction at all and let the model call every tool.
func openResponsesAllowedToolsChoice(raw map[string]interface{}) (map[string]interface{}, error) {
	if raw == nil {
		return nil, nil
	}
	value, ok := raw["allowedTools"]
	if !ok || value == nil {
		return nil, nil
	}
	bad := func(msg string) (map[string]interface{}, error) {
		return nil, providererrors.NewArgumentError("providerOptions.openResponses.allowedTools", "invalid allowedTools: "+msg, nil)
	}
	allowedTools, ok := value.(map[string]interface{})
	if !ok {
		return bad("expected an object with toolNames and an optional mode")
	}
	for key := range allowedTools {
		if key != "toolNames" && key != "mode" {
			return bad("unknown key " + strconv.Quote(key))
		}
	}
	rawNames, isList := allowedTools["toolNames"].([]interface{})
	if strs, ok := allowedTools["toolNames"].([]string); ok {
		isList = true
		rawNames = make([]interface{}, len(strs))
		for i, n := range strs {
			rawNames[i] = n
		}
	}
	if !isList || len(rawNames) == 0 {
		return bad("toolNames must be a non-empty list of tool names")
	}
	tools := make([]map[string]interface{}, 0, len(rawNames))
	for _, n := range rawNames {
		name, ok := n.(string)
		if !ok || name == "" {
			return bad("toolNames must hold non-empty strings")
		}
		tools = append(tools, map[string]interface{}{"type": "function", "name": name})
	}
	mode := "auto"
	if m, present := allowedTools["mode"]; present && m != nil {
		text, ok := m.(string)
		if !ok || (text != "auto" && text != "required") {
			return bad("mode must be \"auto\" or \"required\"")
		}
		mode = text
	}
	return map[string]interface{}{
		"type":  "allowed_tools",
		"mode":  mode,
		"tools": tools,
	}, nil
}

func openResponsesTruthyString(value interface{}) bool {
	text, ok := value.(string)
	return ok && text != ""
}

// convertToolsToOpenResponses converts AI SDK tools to Open Responses format.
// Provider-defined tools (Type == "provider") are encoded via a registered
// extension's EncodeTool when one is registered for the tool's ProviderID
// (row 9a68261, OR-EXT); otherwise they are skipped with an "unsupported"
// warning, mirroring TS's getArgs behavior when no matching extension is
// encodedProviderTool pairs a provider-defined tool's extension with the
// tool's own declared ProviderArgs, mirroring TS's
// encodedProviderToolsByName map (name -> the full LanguageModelV4ProviderTool,
// args included), so EncodeToolChoice below can be called with the same args
// TS passes it instead of always nil.
type encodedProviderTool struct {
	ext    *Extension
	args   map[string]interface{}
	custom bool
}

// registered for a provider tool. encodedProviderTools maps each
// successfully-encoded provider tool's SDK name to the extension (and its
// declared args) that encoded it, for tool_choice encoding below.
func convertToolsToOpenResponses(tools []types.Tool, registry *ExtensionRegistry, customToolID string) (result []interface{}, encodedProviderTools map[string]encodedProviderTool, warnings []types.Warning, err error) {
	result = make([]interface{}, 0, len(tools))
	encodedProviderTools = map[string]encodedProviderTool{}

	// A schema.Schema Parameters value is sent as its JSON Schema (TS
	// parameters: tool.inputSchema), not dropped.
	for _, t := range providertool.ResolveToolSchemas(tools) {
		if providerutils.IsProviderToolType(t) {
			// Caller-executed "custom" tool (Config.CustomToolID), matched by
			// provider-tool ID before the Extensions registry. Mirrors TS's
			// getArgs: description/format are forwarded only when they have
			// the expected shape, otherwise omitted (not defaulted).
			if customToolID != "" && providerutils.ProviderToolID(t) == customToolID {
				custom := CustomToolItem{Type: "custom", Name: t.Name}
				desc, hasDesc := t.ProviderArgs["description"].(string)
				custom.Description = desc
				custom.Format = openResponsesCustomToolFormat(t.ProviderArgs["format"])
				if hasDesc && desc == "" {
					// TS typeof description === 'string' keeps an empty
					// description, which CustomToolItem's omitempty drops.
					result = append(result, openResponsesCustomToolEmptyDescription{Type: custom.Type, Name: custom.Name, Format: custom.Format})
				} else {
					result = append(result, custom)
				}
				encodedProviderTools[t.Name] = encodedProviderTool{args: t.ProviderArgs, custom: true}
				continue
			}

			var ext *Extension
			if registry != nil {
				ext = registry.ByProviderToolID[providerutils.ProviderToolID(t)]
			}

			var encoded map[string]interface{}
			if ext != nil && ext.EncodeTool != nil {
				fields, err := ext.EncodeTool(t.Name, t.ProviderArgs)
				if err == nil && fields != nil {
					encoded = map[string]interface{}{}
					for k, v := range fields {
						encoded[k] = v
					}
					encoded["type"] = ExtensionToolType(ext)
				}
			}

			if encoded == nil {
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: fmt.Sprintf("provider-defined tool %s", providerutils.ProviderToolID(t)),
				})
				continue
			}

			result = append(result, encoded)
			encodedProviderTools[t.Name] = encodedProviderTool{ext: ext, args: t.ProviderArgs}
			continue
		}

		ft := FunctionTool{
			Type:        "function",
			Name:        t.Name,
			Description: t.Description,
		}

		if t.Parameters != nil {
			// Convert parameters to map if possible
			if paramsMap, ok := t.Parameters.(map[string]interface{}); ok {
				ft.Parameters = paramsMap
			} else if raw, ok := providerutils.RawJSONObject(t.Parameters); ok {
				ft.Parameters = providerutils.DecodeRawJSONObject(raw)
				ft.rawParameters = raw
			} else {
				// Any other value (a typed struct) is sent as the JSON it
				// encodes to, like every other converter; one that cannot
				// be encoded is an error, not a tool without its schema.
				enc, encErr := cycleguard.CatchMarshal("tool "+strconv.Quote(t.Name)+" parameters", func() ([]byte, error) { return jsonstr.Marshal(t.Parameters) })
				if encErr != nil {
					return nil, nil, nil, fmt.Errorf("tool %q: parameters cannot be encoded as JSON: %w", t.Name, encErr)
				}
				ft.rawParameters = enc
			}
		}

		// TS open-responses-language-model.ts: `...(tool.strict != null ?
		// {strict: tool.strict} : {})` — forward the explicit value,
		// including `false`, and omit the field entirely when unset.
		if t.Strict != nil {
			ft.Strict = t.Strict
		}

		result = append(result, ft)
	}

	return result, encodedProviderTools, warnings, nil
}

// openResponsesCustomToolFormat validates and converts a custom tool's raw
// `args.format` value into the wire {"type":"grammar",syntax,definition} or
// {"type":"text"} shape, mirroring TS's getArgs inline validation. Any other
// shape (missing, wrong type, unrecognized fields) is omitted entirely
// rather than defaulted, matching TS returning `undefined`.
func openResponsesCustomToolFormat(value interface{}) map[string]interface{} {
	m, ok := value.(map[string]interface{})
	if !ok {
		return nil
	}
	switch typ, _ := m["type"].(string); typ {
	case "grammar":
		syntax, _ := m["syntax"].(string)
		definition, hasDefinition := m["definition"].(string)
		if (syntax == "regex" || syntax == "lark") && hasDefinition {
			return map[string]interface{}{"type": "grammar", "syntax": syntax, "definition": definition}
		}
		return nil
	case "text":
		return map[string]interface{}{"type": "text"}
	default:
		return nil
	}
}

// openResponsesToolChoiceTargetsProviderTool reports whether toolName refers
// to a provider-defined tool this package couldn't encode (no extension
// registered for it), used to omit tool_choice entirely for it (item 7). A
// provider tool that WAS encoded via a registered extension is not reported
// here; it gets its own tool_choice encoding (row 9a68261, OR-EXT).
func openResponsesToolChoiceTargetsProviderTool(tools []types.Tool, toolName string, encodedProviderTools map[string]encodedProviderTool) bool {
	if _, encoded := encodedProviderTools[toolName]; encoded {
		return false
	}
	for _, t := range tools {
		if t.Name == toolName {
			return providerutils.IsProviderToolType(t)
		}
	}
	return false
}

// convertToolChoiceToOpenResponses converts tool choice to Open Responses
// format. When toolChoice targets a provider tool encoded via a registered
// extension, it's encoded via that extension's EncodeToolChoice (called with
// the tool's own declared ProviderArgs, matching TS's
// encodeToolChoice({name: tool.name, args: tool.args})); when
// EncodeToolChoice is unset, {"type": extension.ToolType} is used as
// before. When EncodeToolChoice IS set but fails or returns invalid output,
// TS emits an "unsupported: tool choice for provider-defined tool <id>"
// warning and omits tool_choice entirely rather than falling back to
// {"type": extension.ToolType} (row 9a68261, OR-EXT).
func convertToolChoiceToOpenResponses(toolChoice types.ToolChoice, encodedProviderTools map[string]encodedProviderTool) (interface{}, []types.Warning) {
	switch toolChoice.Type {
	case "auto":
		return "auto", nil
	case "required":
		return "required", nil
	case "none":
		return "none", nil
	case "tool":
		if encoded, ok := encodedProviderTools[toolChoice.ToolName]; ok && encoded.custom {
			return map[string]interface{}{
				"type": "custom",
				"name": toolChoice.ToolName,
			}, nil
		}
		if encoded, ok := encodedProviderTools[toolChoice.ToolName]; ok && encoded.ext != nil {
			ext := encoded.ext
			if ext.EncodeToolChoice != nil {
				fields, err := ext.EncodeToolChoice(toolChoice.ToolName, encoded.args)
				if err == nil && fields != nil {
					result := map[string]interface{}{}
					for k, v := range fields {
						result[k] = v
					}
					result["type"] = ExtensionToolType(ext)
					return result, nil
				}
				return nil, []types.Warning{{
					Type:    "unsupported",
					Feature: fmt.Sprintf("tool choice for provider-defined tool %s", ext.ID),
				}}
			}
			return map[string]interface{}{"type": ExtensionToolType(ext)}, nil
		}
		return map[string]interface{}{
			"type": "function",
			"name": toolChoice.ToolName,
		}, nil
	default:
		// TS convertedToolChoice = toolChoice?.type: any other type is sent
		// as given.
		return string(toolChoice.Type), nil
	}
}

// convertResponse converts an Open Responses response to GenerateResult. It
// returns an error (rather than a partial result) when a registered
// extension's DecodeItem fails on a known extension item type, matching TS's
// doGenerate: there, decodeExtensionItem has no surrounding try/catch, so a
// decode failure propagates and fails the whole generate call (row 9a68261 /
// P1-5c item 6).
func (m *LanguageModel) convertResponse(response OpenResponsesResponse) (*types.GenerateResult, error) {
	result := &types.GenerateResult{
		RawResponse: response,
	}

	// Convert usage information
	if response.Usage != nil {
		result.Usage = convertOpenResponsesUsage(response.Usage)
	} else {
		// TS doGenerate builds the usage from `response.usage?.x` with
		// `(inputTokens ?? 0) - ...` fallbacks, so a response without usage
		// still reports noCache 0 and text 0 (totals stay undefined).
		noCache, text := int64(0), int64(0)
		result.Usage = types.Usage{
			InputDetails:  &types.InputTokenDetails{NoCacheTokens: &noCache},
			OutputDetails: &types.OutputTokenDetails{TextTokens: &text},
		}
	}

	// Extract content from output items
	var textParts []string
	var toolCalls []types.ToolCall
	hasToolCalls := false

	for _, item := range response.Output {
		switch item.Type {
		case "message":
			// Extract text from message content. Each output_text content
			// part becomes its own types.TextContent in result.Content,
			// carrying {itemId, annotations?} provider metadata, mirroring
			// TS's `content.push({type: 'text', text: contentPart.text,
			// providerMetadata: {...}})` per content part -- not just the
			// plain-string accumulation into result.Text, which loses the
			// item id a later turn needs to replay this text under
			// Config.StrictResponseInput.
			itemCopy := item
			validAnnotations := openResponsesOutputTextAnnotations(item.Raw, item.Content)
			// TS pushes a text part for EVERY content part, whatever its
			// type: a refusal part has no `text`, so it becomes an empty
			// text part that still carries the item id.
			for i, part := range item.Content {
				textParts = append(textParts, part.Text)
				result.Content = append(result.Content, types.TextContent{
					Text:             part.Text,
					ProviderMetadata: openResponsesTextMetadataPayload(m.providerName(), &itemCopy, validAnnotations[i]),
				})
			}

		case "reasoning":
			// TS emits one reasoning part per reasoning_text content part, or a
			// single part with the joined summary when there is no content,
			// for every reasoning item (including one with no id and no
			// encrypted_content).
			itemCopy := item
			if len(item.Content) > 0 {
				for _, cp := range item.Content {
					one := itemCopy
					one.Content = []ContentPart{cp}
					result.Content = append(result.Content, types.ReasoningContent{
						Text:             cp.Text,
						EncryptedContent: item.EncryptedContent,
						ProviderMetadata: openResponsesReasoningProviderMetadata(m.providerName(), &one),
					})
				}
			} else {
				var summaryText string
				for _, part := range item.Summary {
					summaryText += part.Text
				}
				result.Content = append(result.Content, types.ReasoningContent{
					Text:             summaryText,
					EncryptedContent: item.EncryptedContent,
					ProviderMetadata: openResponsesReasoningProviderMetadata(m.providerName(), &itemCopy),
				})
			}

		case "function_call":
			// Extract tool call
			hasToolCalls = true

			var args map[string]interface{}
			if item.Arguments != "" {
				_ = jsonexact.Unmarshal([]byte(item.Arguments), &args) //nolint:errcheck
			}

			pushOpenResponsesCall(&toolCalls, &result.Content, types.ToolCall{
				ID:               item.CallID,
				ToolName:         item.Name,
				Arguments:        args,
				RawArguments:     item.Arguments,
				ProviderMetadata: openResponsesItemToolCallMetadata(m.providerName(), &item, item.Namespace),
			})

		case "custom_tool_call":
			// TS: `input: JSON.stringify(part.input)` -- the custom tool's raw
			// (already-decoded) string input is re-encoded as a JSON string
			// literal for RawArguments/ContentPart.Input, distinct from
			// Arguments (a synthetic {"input": ...} map used only internally).
			hasToolCalls = true
			rawArgs, _ := jsonstr.Marshal(item.Input) //nolint:errcheck // TS JSON.stringify: <, > and & stay literal
			pushOpenResponsesCall(&toolCalls, &result.Content, types.ToolCall{
				ID:               item.CallID,
				ToolName:         item.Name,
				Arguments:        map[string]interface{}{"input": item.Input},
				RawArguments:     string(rawArgs),
				ProviderMetadata: openResponsesItemToolCallMetadata(m.providerName(), &item, ""),
			})

		default:
			// Row 9a68261 (OR-EXT): an unrecognized item type may be a
			// registered extension's namespaced output item.
			decoded, handled, err := decodeExtensionItem(m.provider.extensionRegistry, item.Raw, "generate", m.providerName())
			if handled {
				if err != nil {
					// Matches TS doGenerate: decodeExtensionItem has no
					// surrounding try/catch there, so a decode failure
					// propagates and fails the whole generate call. The
					// streaming path (decodeExtensionEvent below) still
					// diverges intentionally: it downgrades a decode failure
					// to a per-event stream error without aborting the whole
					// stream, matching TS's doStream behavior.
					return nil, err
				}
				result.Content = append(result.Content, decoded...)
				for _, part := range decoded {
					tc, ok := part.(types.ToolCallContent)
					if !ok {
						continue
					}
					hasToolCalls = true
					// Core rebuilds the content's tool-call part from this
					// call, so it keeps every field of the decoded part (TS
					// pushes the part as is).
					toolCalls = append(toolCalls, types.ToolCall{
						ID:               tc.ToolCallID,
						ToolName:         tc.ToolName,
						Title:            tc.Title,
						Arguments:        tc.Arguments,
						RawArguments:     tc.Input,
						ProviderExecuted: tc.ProviderExecuted,
						Dynamic:          tc.Dynamic,
						ProviderMetadata: extensionToolCallProviderMetadata(tc.ProviderMetadata),
					})
				}
			}
		}
	}

	// Combine text parts
	if len(textParts) > 0 {
		result.Text = textParts[0]
		if len(textParts) > 1 {
			// Join multiple text parts
			fullText := ""
			for _, part := range textParts {
				fullText += part
			}
			result.Text = fullText
		}
	}

	// Set tool calls
	if len(toolCalls) > 0 {
		result.ToolCalls = toolCalls
	}

	// Determine finish reason
	finishReason := ""
	if response.IncompleteDetails != nil {
		finishReason = response.IncompleteDetails.Reason
	}
	// DoGenerate corrects the presence of a "" or non-string reason from
	// the body (openResponsesHasIncompleteReason).
	result.FinishReason = mapOpenResponsesFinishReasonTS(finishReason, finishReason != "", hasToolCalls)
	result.RawFinishReason = finishReason

	return result, nil
}

// pushOpenResponsesCall records a tool call and puts its tool-call part in
// the content at the output item's position (TS doGenerate pushes every part
// in output order; core would otherwise append the call after the text).
func pushOpenResponsesCall(calls *[]types.ToolCall, content *[]types.ContentPart, tc types.ToolCall) {
	*calls = append(*calls, tc)
	var meta json.RawMessage
	if len(tc.ProviderMetadata) > 0 {
		meta, _ = jsonstr.Marshal(tc.ProviderMetadata)
	}
	*content = append(*content, types.ToolCallContent{
		ToolCallID:       tc.ID,
		ToolName:         tc.ToolName,
		Input:            tc.RawArguments,
		Arguments:        tc.Arguments,
		ProviderMetadata: meta,
	})
}

// convertOpenResponsesUsage converts Open Responses usage to AI SDK usage
func convertOpenResponsesUsage(usage *Usage) types.Usage {
	inputTokens := int64(usage.InputTokens)
	outputTokens := int64(usage.OutputTokens)

	result := types.Usage{}
	// TS total: usage.input_tokens / output_tokens as read (absent stays
	// undefined); core's totalTokens adds the totals that are present.
	inputPresent, outputPresent := true, true
	if wire := usage.wire(); wire != nil {
		_, inputPresent = wire["input_tokens"].(float64)
		_, outputPresent = wire["output_tokens"].(float64)
	}
	if inputPresent {
		result.InputTokens = &inputTokens
	}
	if outputPresent {
		result.OutputTokens = &outputTokens
	}
	if inputPresent || outputPresent {
		totalTokens := inputTokens + outputTokens
		result.TotalTokens = &totalTokens
	}

	// TS reads cached_tokens / cache_write_tokens / reasoning_tokens as
	// optional values: absent stays undefined, a reported 0 stays 0. The
	// typed struct cannot tell them apart, so consult the wire object when
	// present (hand-built usage keeps the details it carries).
	cachedPresent, reasoningPresent := true, true
	if wire := usage.wire(); wire != nil {
		cachedPresent = wireNumberPresent(wire, "input_tokens_details", "cached_tokens")
		reasoningPresent = wireNumberPresent(wire, "output_tokens_details", "reasoning_tokens")
	}
	var cachedTokens, reasoningTokens int64
	if usage.InputTokensDetails != nil {
		cachedTokens = int64(usage.InputTokensDetails.CachedTokens)
	}
	if usage.OutputTokensDetails != nil {
		reasoningTokens = int64(usage.OutputTokensDetails.ReasoningTokens)
	}

	// TS: noCache = input - cached - cacheWrite, text = output - reasoning.
	{
		noCacheTokens := inputTokens - cachedTokens
		var cacheWrite *int64
		if usage.InputTokensDetails != nil && usage.InputTokensDetails.CacheWriteTokens != nil {
			cw := int64(*usage.InputTokensDetails.CacheWriteTokens)
			cacheWrite = &cw
			noCacheTokens -= cw
		}
		result.InputDetails = &types.InputTokenDetails{
			NoCacheTokens:    &noCacheTokens,
			CacheWriteTokens: cacheWrite,
		}
		if cachedPresent {
			result.InputDetails.CacheReadTokens = &cachedTokens
		}
	}
	{
		textTokens := outputTokens - reasoningTokens
		result.OutputDetails = &types.OutputTokenDetails{TextTokens: &textTokens}
		if reasoningPresent {
			result.OutputDetails.ReasoningTokens = &reasoningTokens
		}
	}

	// Store raw usage: the wire object verbatim (TS raw: response.usage).
	if wire := usage.wire(); wire != nil {
		result.Raw = wire
	} else {
		result.Raw = map[string]interface{}{
			"input_tokens":  usage.InputTokens,
			"output_tokens": usage.OutputTokens,
			"total_tokens":  usage.TotalTokens,
		}
	}

	return result
}

// handleError converts errors to provider errors. When Config.FailedResponseHandler
// is set and err is an HTTP-status failure, it is given the first chance to
// map the response into an endpoint-specific error (mirrors the TS SDK's
// `failedResponseHandler` provider setting); returning nil falls back to the
// default generic wrapping.
func (m *LanguageModel) handleError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	if providererrors.IsLoadAPIKeyError(err) {
		return err // TS throws LoadAPIKeyError unwrapped
	}
	if m.provider.config.FailedResponseHandler != nil {
		if statusErr, ok := err.(*internalhttp.HTTPStatusError); ok {
			if mapped := m.provider.config.FailedResponseHandler(statusErr); mapped != nil {
				return mapped
			}
		}
	}
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		return openResponsesStatusError(m.provider.config.Name, statusErr, err)
	}
	// TS handleFetchError: a failure without an HTTP response (abort, deadline, the "Cannot connect to API" error) is returned unchanged
	return err
}

// openResponsesStatusError is TS defaultFailedResponseHandler
// (createJsonErrorResponseHandler over openResponsesErrorSchema): a body
// {error: {message: string, type?, param?, code?: string | null}} gives
// error.message and the schema output as data; any other body gives the
// status text and no data.
func openResponsesStatusError(name string, statusErr *internalhttp.HTTPStatusError, err error) error {
	message := statusErr.Text()
	var data interface{}
	var raw map[string]interface{}
	if securejson.Unmarshal([]byte(textdecode.UTF8(statusErr.Body)), &raw) == nil {
		if errObj, ok := raw["error"].(map[string]interface{}); ok {
			msg, isString := errObj["message"].(string)
			valid := isString
			for _, k := range []string{"type", "param", "code"} {
				switch errObj[k].(type) {
				case nil, string:
				default:
					valid = false
				}
			}
			if valid {
				message = msg
				data = map[string]interface{}{"error": providerutils.PickSchemaKeys(errObj, "message", "type", "param", "code")}
			}
		}
	}
	pe := providererrors.NewProviderErrorFromResponse(name, 0, "", message, err)
	pe.Data = data
	return pe
}

// responseErrorMetadata classifies a `response.error` embedded in a
// successful (200) HTTP response, applying Config.GetResponseErrorMetadata
// when set. Defaults to status 400 with no retryable override, matching the
// TS SDK's `errorMetadata?.statusCode ?? 400`.
func (m *LanguageModel) responseErrorMetadata(respErr *ResponseError) (int, *bool) {
	statusCode := 400
	var retryable *bool
	if m.provider.config.GetResponseErrorMetadata != nil {
		sc, r := m.provider.config.GetResponseErrorMetadata(respErr)
		if sc != nil {
			statusCode = *sc
		}
		retryable = r
	}
	return statusCode, retryable
}

// openResponsesStream implements provider.TextStream for Open Responses streaming
type openResponsesStream struct {
	reader       io.ReadCloser
	parser       *streaming.SSEParser
	err          error
	warnings     []types.Warning
	providerName string

	// Track state for tool calls and finish reason
	toolCallsByItemID map[string]*toolCallState
	hasToolCalls      bool
	finishReason      types.FinishReason
	// rawFinishReason and finishUsage are what the last terminal event
	// recorded; flush() puts them on the finish chunk.
	rawFinishReason string
	finishUsage     *types.Usage

	// customToolCallsByItemID mirrors toolCallsByItemID for caller-executed
	// "custom" tool calls (Config.CustomToolID), whose input streams as raw
	// text via response.custom_tool_call_input.delta/.done rather than JSON
	// function-call arguments.
	customToolCallsByItemID map[string]*toolCallState

	// getResponseErrorMetadata classifies a streamed response.failed/error
	// event's embedded ResponseError, mirroring Config.GetResponseErrorMetadata.
	// Left nil for callers that don't need endpoint-specific classification.
	getResponseErrorMetadata func(*ResponseError) (statusCode *int, retryable *bool)

	// activeReasoningID tracks the item id of an in-progress reasoning block
	// (row a0d2e8c/6fe187f), so an unfinished reasoning block can be closed
	// with its original id if the stream ends before output_item.done fires.
	activeReasoningID string

	// pending holds chunks queued to be returned by subsequent Next() calls,
	// used when a single event must emit more than one chunk (e.g. a
	// reasoning-end synthesized before the finish chunk).
	pending []*provider.StreamChunk

	// extensionRegistry and extensionState support decoding registered Open
	// Responses extension items/events (row 9a68261, OR-EXT). extensionState
	// persists for the stream's lifetime, shared across all DecodeEvent
	// calls. Left nil (no-op) in most tests; only DoStream and tests
	// exercising extensions set extensionRegistry.
	extensionRegistry *ExtensionRegistry
	extensionState    map[string]interface{}

	// includeRawChunks emits a raw chunk before each event is processed
	// (LanguageModelV4CallOptions.includeRawChunks); pendingEventData holds the
	// event whose raw chunk was just returned.
	includeRawChunks bool
	pendingEventData string
	hasPendingEvent  bool

	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}

	// responseHeaders are the HTTP response headers, carried on the
	// response-metadata chunk of a response.created event so it does not
	// clear the headers the leading header chunk reported.
	responseHeaders map[string]string
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *openResponsesStream) RequestBody() interface{} { return s.requestBody }

// toolCallState tracks the state of a tool call during streaming
type toolCallState struct {
	ID       string
	ToolName string
	ArgsJSON string // Accumulated JSON string
	// hasID / hasToolName: output_item.added carried call_id / name (not
	// null), "" included, so TS `toolCall?.toolCallId ?? item.call_id`
	// keeps it.
	hasID       bool
	hasToolName bool
	// Namespace is the Go-only v0.5 namespace of the added item.
	Namespace string
}

// id / toolName return the accumulated value when TS `??` would keep it.
func (t *toolCallState) id() (string, bool) { return t.ID, t.hasID || t.ID != "" }
func (t *toolCallState) toolName() (string, bool) {
	return t.ToolName, t.hasToolName || t.ToolName != ""
}

// newOpenResponsesStream creates a new Open Responses stream
func newOpenResponsesStream(reader io.ReadCloser, warnings []types.Warning, providerName ...string) *openResponsesStream {
	name := "open-responses"
	if len(providerName) > 0 && providerName[0] != "" {
		name = providerName[0]
	}
	return &openResponsesStream{
		reader:                  reader,
		parser:                  streaming.NewSSEParser(reader),
		warnings:                warnings,
		providerName:            name,
		toolCallsByItemID:       make(map[string]*toolCallState),
		customToolCallsByItemID: make(map[string]*toolCallState),
		finishReason:            types.FinishReasonInterrupted,
		extensionState:          make(map[string]interface{}),
	}
}

// Close implements io.Closer
func (s *openResponsesStream) Close() error {
	return s.reader.Close()
}

// Next returns the next chunk in the stream
func (s *openResponsesStream) Next() (*provider.StreamChunk, error) {
	for {
		if len(s.pending) > 0 {
			chunk := s.pending[0]
			s.pending = s.pending[1:]
			return chunk, nil
		}
		if s.err != nil {
			return nil, s.err
		}

		var eventData string
		if s.hasPendingEvent {
			// The raw chunk for this event was returned by the previous call.
			eventData = s.pendingEventData
			s.pendingEventData, s.hasPendingEvent = "", false
		} else {
			// Get next SSE event
			event, err := s.parser.Next()
			if err != nil {
				if err == io.EOF {
					s.queueFlush()
					continue
				}
				s.err = err
				return nil, err
			}

			// TS parseJsonEventStream drops the [DONE] frame and keeps
			// reading; flush() runs at the end of the body (the io.EOF branch
			// above).
			if streaming.IsStreamDone(event) {
				continue
			}
			eventData = event.Data

			// TS enqueues {type: 'raw', rawValue} for every parse result
			// before processing it when includeRawChunks is set.
			if s.includeRawChunks {
				s.pendingEventData, s.hasPendingEvent = eventData, true
				raw := streaming.RawChunkValue(eventData)
				return &provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: raw}, nil
			}
		}

		// TS parseJsonEventStream parses each frame with safeParseJSON
		// (secureJsonParse): a forbidden __proto__ / constructor.prototype key
		// at any depth is a JSONParseError part, also for a frame that is not
		// an object.
		if perr := securejson.Check([]byte(eventData)); perr != nil {
			parseErr := providererrors.NewJSONParseError(eventData, perr)
			s.finishReason = types.FinishReasonError
			s.rawFinishReason = ""
			return &provider.StreamChunk{Type: provider.ChunkTypeError, Text: parseErr.Error(), Err: parseErr}, nil
		}

		// TS validates each chunk with z.any(), so JSON that is not an object
		// (a number, string, array or boolean) passes and matches no event
		// type; null passes validation too but `chunk.type` then throws a
		// TypeError that errors the whole stream.
		if trimmed := strings.TrimLeft(eventData, " \t\r\n"); trimmed != "" && trimmed[0] != '{' {
			var probe interface{}
			if jsonexact.Unmarshal([]byte(eventData), &probe) == nil {
				if probe == nil {
					s.err = errors.New("Cannot read properties of null (reading 'type')") //nolint:staticcheck // ST1005: TypeError text from TS
					return nil, s.err
				}
				continue
			}
		}

		// Parse the event data as JSON. TS enqueues an error part for an
		// event that does not parse and keeps reading.
		var streamEvent StreamEvent
		if err := json.Unmarshal([]byte(eventData), &streamEvent); err != nil {
			msg, perr := providerutils.ChunkParseFailure(eventData, err)
			s.finishReason = types.FinishReasonError
			s.rawFinishReason = ""
			return &provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: msg,
				Err:  perr,
			}, nil
		}

		// Handle different event types
		chunk, ok := s.handleStreamEvent(&streamEvent)
		if ok {
			return chunk, nil
		}
		continue

	}
}

// openResponsesConcatDelta is the text TS appends to an existing
// accumulator (`acc + chunk.delta` after `?? ""`): JS string concatenation, so an absent delta appends
// "undefined" and a null one "null" (StreamEvent.Delta holds "" for both).
func openResponsesConcatDelta(event *StreamEvent) string {
	if event.Delta != "" || len(event.Raw) == 0 {
		return event.Delta
	}
	var w struct {
		Delta json.RawMessage `json:"delta"`
	}
	if jsonexact.Unmarshal(event.Raw, &w) != nil {
		return ""
	}
	switch string(w.Delta) {
	case "":
		return "undefined"
	case "null":
		return "null"
	}
	return ""
}

// handleStreamEvent processes a stream event and returns appropriate chunk
func (s *openResponsesStream) handleStreamEvent(event *StreamEvent) (*provider.StreamChunk, bool) {
	// TS validates chunks with z.any() and then reads chunk.item.type,
	// chunk.response.* or chunk.error.code: a missing or null member is a
	// TypeError that errors the stream.
	member, prop := "", ""
	switch event.Type {
	case "response.output_item.added", "response.output_item.done":
		member, prop = "item", "type"
	case "response.completed", "response.incomplete":
		member, prop = "response", "incomplete_details"
	case "response.failed":
		member, prop = "response", "error"
	case "error":
		member, prop = "error", "code"
	}
	if member != "" {
		if what, missing := openResponsesMissingMember(event.Raw, member); missing {
			s.err = fmt.Errorf("Cannot read properties of %s (reading '%s')", what, prop) //nolint:staticcheck // ST1005: TypeError text from TS
			return nil, false
		}
	}
	// TS doStream asks the extension registry first: a registered event type
	// is decoded by its extension even when the Go decoder below also knows
	// the type (a bare extension may claim response.custom_tool_call_input.delta).
	if s.extensionRegistry != nil {
		if ext, ok := s.extensionRegistry.ByEventType[event.Type]; ok && ext.DecodeEvent != nil {
			return s.decodeExtensionStreamEvent(event)
		}
	}
	switch event.Type {
	case "response.created":
		// TS 4b16915083: {type: 'response-metadata', id: chunk.response.id,
		// timestamp: new Date(chunk.response.created_at * 1000), modelId:
		// chunk.response.model}.
		return s.responseCreatedMetadata(event)

	case "response.output_item.added":
		// New output item started
		if event.Item != nil && event.Item.Type == "function_call" {
			// Initialize tool call tracking
			_, hasID := event.Item.rawField("call_id", event.Item.CallID)
			_, hasName := event.Item.rawField("name", event.Item.Name)
			s.toolCallsByItemID[event.Item.mapKey()] = &toolCallState{
				ID:       event.Item.CallID,
				ToolName: event.Item.Name,
				// TS seeds the accumulator with the item's own arguments;
				// later deltas append to them.
				ArgsJSON:    event.Item.Arguments,
				hasID:       hasID,
				hasToolName: hasName,
				Namespace:   event.Item.Namespace,
			}
			return nil, false
		}
		// Row a0d2e8c: a new reasoning block starts streaming its summary.
		if event.Item != nil && event.Item.Type == "reasoning" {
			s.activeReasoningID = event.Item.ID
			return &provider.StreamChunk{
				Type: provider.ChunkTypeReasoningStart,
				ID:   event.Item.ID,
			}, true
		}
		// A new message item starts streaming text content. Mirrors TS:
		// `chunk.type === 'response.output_item.added' && chunk.item.type ===
		// 'message'` -> `{type: 'text-start', id: chunk.item.id}`.
		if event.Item != nil && event.Item.Type == "message" {
			return &provider.StreamChunk{
				Type: provider.ChunkTypeTextStart,
				ID:   event.Item.ID,
			}, true
		}
		// A caller-executed "custom" tool call starts streaming its raw text
		// input. Keyed by item id, mirroring the function_call accumulator.
		if event.Item != nil && event.Item.Type == "custom_tool_call" {
			_, hasID := event.Item.rawField("call_id", event.Item.CallID)
			_, hasName := event.Item.rawField("name", event.Item.Name)
			s.customToolCallsByItemID[event.Item.mapKey()] = &toolCallState{
				ID:          event.Item.CallID,
				ToolName:    event.Item.Name,
				ArgsJSON:    event.Item.Input,
				hasID:       hasID,
				hasToolName: hasName,
			}
			return &provider.StreamChunk{
				Type:     provider.ChunkTypeToolInputStart,
				ID:       event.Item.CallID,
				ToolCall: &types.ToolCall{ID: event.Item.CallID, ToolName: event.Item.Name},
			}, true
		}
		// Don't emit a chunk for this event
		return nil, false

	case "response.output_text.delta":
		// Text delta. TS: `{type: 'text-delta', id: chunk.item_id, delta:
		// chunk.delta}`.
		return &provider.StreamChunk{
			Type: provider.ChunkTypeText,
			ID:   event.ItemID,
			Text: event.Delta,
		}, true

	// Row a0d2e8c: reasoning summary/text deltas. response.reasoning_text.delta
	// is an LM Studio extension not in the official Responses spec, but both
	// carry the same {item_id, delta} shape.
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		return &provider.StreamChunk{
			Type:      provider.ChunkTypeReasoning,
			ID:        event.ItemID,
			Reasoning: event.Delta,
		}, true

	case "response.function_call_arguments.delta":
		// Tool call arguments delta. Row fb82a6c: create the accumulator
		// lazily if a delta arrives without a prior output_item.added.
		state, ok := s.toolCallsByItemID[event.mapItemKey()]
		if !ok {
			state = &toolCallState{ArgsJSON: event.Delta}
			s.toolCallsByItemID[event.mapItemKey()] = state
			return nil, false
		}
		state.ArgsJSON += openResponsesConcatDelta(event)
		return nil, false

	case "response.function_call_arguments.done":
		// Tool call arguments complete. Row fb82a6c: create the accumulator
		// lazily if this arrives without a prior output_item.added.
		state, ok := s.toolCallsByItemID[event.mapItemKey()]
		if !ok {
			state = &toolCallState{}
			s.toolCallsByItemID[event.mapItemKey()] = state
		}
		// TS: toolCall.arguments = chunk.arguments, even when it is "".
		state.ArgsJSON = event.Arguments
		return nil, false

	case "response.custom_tool_call_input.delta":
		// Caller-executed custom tool input delta (raw text, not JSON).
		// Row fb82a6c-equivalent: create the accumulator lazily if a delta
		// arrives without a prior output_item.added.
		state, ok := s.customToolCallsByItemID[event.mapItemKey()]
		if !ok {
			state = &toolCallState{ArgsJSON: event.Delta}
			s.customToolCallsByItemID[event.mapItemKey()] = state
		} else {
			state.ArgsJSON += openResponsesConcatDelta(event)
		}
		// TS `toolCall?.toolCallId ?? chunk.item_id`.
		id, ok := state.id()
		if !ok {
			id = event.ItemID
		}
		return &provider.StreamChunk{
			Type: provider.ChunkTypeToolInputDelta,
			ID:   id,
			Text: event.Delta,
		}, true

	case "response.custom_tool_call_input.done":
		// Final raw input for a caller-executed custom tool call. No chunk is
		// emitted here (mirrors TS): the terminal tool-call chunk is built
		// from response.output_item.done below.
		state, ok := s.customToolCallsByItemID[event.mapItemKey()]
		if !ok {
			state = &toolCallState{}
			s.customToolCallsByItemID[event.mapItemKey()] = state
		}
		state.ArgsJSON = event.Input
		return nil, false

	case "response.output_item.done":
		// Output item complete
		if event.Item == nil {
			return nil, false
		}
		switch event.Item.Type {
		case "function_call":
			s.hasToolCalls = true
			// Row fb82a6c: the done item's own id/call_id/name are
			// authoritative; fall back to the accumulator (built from
			// output_item.added and/or delta events, if any were seen) only
			// for provider metadata and for arguments when the done event
			// itself doesn't carry them.
			state, ok := s.toolCallsByItemID[event.Item.mapKey()]
			id := event.Item.CallID
			toolName := event.Item.Name
			argsJSON := event.Item.Arguments
			namespace := event.Item.Namespace
			if ok {
				// TS: toolCall?.toolCallId ?? item.call_id and
				// toolCall?.toolName ?? item.name -- the id and name seen when
				// the item was added win over those of the done item, "" included.
				if v, has := state.id(); has {
					id = v
				}
				if v, has := state.toolName(); has {
					toolName = v
				}
				if argsJSON == "" {
					argsJSON = state.ArgsJSON
				}
				if namespace == "" {
					namespace = state.Namespace
				}
			}
			// TS {itemId: chunk.item.id} of the done item.
			providerMetadata := openResponsesItemToolCallMetadata(s.providerName, event.Item, namespace)
			var args map[string]interface{}
			if argsJSON != "" {
				_ = jsonexact.Unmarshal([]byte(argsJSON), &args) //nolint:errcheck
			}
			// TS toolCallsByItemId.delete(item.id): a repeated done event for
			// the same item must not reuse the accumulated arguments.
			delete(s.toolCallsByItemID, event.Item.mapKey())
			return &provider.StreamChunk{
				Type: provider.ChunkTypeToolCall,
				ToolCall: &types.ToolCall{
					ID:               id,
					ToolName:         toolName,
					Arguments:        args,
					RawArguments:     argsJSON,
					ProviderMetadata: providerMetadata,
				},
			}, true
		case "custom_tool_call":
			// Row fb82a6c-equivalent: the done item's own id/call_id/name/input
			// are authoritative; fall back to the accumulator (built from
			// output_item.added and/or custom_tool_call_input.delta/.done
			// events) only when the done event itself doesn't carry them.
			s.hasToolCalls = true
			custom, ok := s.customToolCallsByItemID[event.Item.mapKey()]
			customToolCallID := event.Item.CallID
			toolName := event.Item.Name
			input := event.Item.Input
			if ok {
				// TS: toolCall?.toolCallId ?? item.call_id (likewise the name).
				if v, has := custom.id(); has {
					customToolCallID = v
				}
				if v, has := custom.toolName(); has {
					toolName = v
				}
				if input == "" {
					input = custom.ArgsJSON
				}
			}
			delete(s.customToolCallsByItemID, event.Item.mapKey())
			rawArgs, _ := jsonstr.Marshal(input) //nolint:errcheck // TS JSON.stringify: <, > and & stay literal
			// TS enqueues tool-input-end then tool-call as two separate parts;
			// queue the tool-call chunk for the next Next() call and return
			// tool-input-end first, mirroring that ordering.
			s.pending = append(s.pending, &provider.StreamChunk{
				Type: provider.ChunkTypeToolCall,
				ToolCall: &types.ToolCall{
					ID:               customToolCallID,
					ToolName:         toolName,
					RawArguments:     string(rawArgs),
					ProviderMetadata: openResponsesItemToolCallMetadata(s.providerName, event.Item, ""),
					Arguments:        map[string]interface{}{"input": input},
				},
			})
			return &provider.StreamChunk{
				Type: provider.ChunkTypeToolInputEnd,
				ID:   customToolCallID,
			}, true
		case "reasoning":
			// Row a0d2e8c/6fe187f: close the reasoning block using its real
			// item id (not a synthesized "reasoning-"+id), carrying full
			// provider metadata ({itemId, reasoningSummary, reasoningContent,
			// reasoningEncryptedContent}) like createReasoningProviderMetadata.
			if s.activeReasoningID == event.Item.ID {
				s.activeReasoningID = ""
			}
			providerMeta := openResponsesReasoningProviderMetadata(s.providerName, event.Item)
			return &provider.StreamChunk{
				Type:             provider.ChunkTypeReasoningEnd,
				ID:               event.Item.ID,
				ProviderMetadata: providerMeta,
			}, true

		case "message":
			// Close the text block started by output_item.added, carrying
			// {itemId, annotations?} provider metadata built from the
			// completed item's content parts. Mirrors TS: `chunk.type ===
			// 'response.output_item.done' && chunk.item.type === 'message'`
			// -> `{type: 'text-end', id: chunk.item.id, providerMetadata:
			// {[providerOptionsName]: {itemId, ...(annotations.length > 0 &&
			// {annotations})}}}`.
			return &provider.StreamChunk{
				Type:             provider.ChunkTypeTextEnd,
				ID:               event.Item.ID,
				ProviderMetadata: openResponsesTextProviderMetadata(s.providerName, event.Item),
			}, true

		default:
			// Row 9a68261 (OR-EXT): an unrecognized item type may be a
			// registered extension's namespaced output item.
			decoded, handled, err := decodeExtensionItem(s.extensionRegistry, event.Item.Raw, "stream", s.providerName)
			if !handled {
				break
			}
			if err != nil {
				// Mirrors TS's try/catch around decodeExtensionItem: a
				// decode failure doesn't abort the whole stream, and the
				// finish reason is error (open-responses-language-model.ts:876).
				s.finishReason, s.rawFinishReason = types.FinishReasonError, ""
				return &provider.StreamChunk{Type: provider.ChunkTypeError, Text: err.Error(), Err: err}, true
			}
			for _, part := range decoded {
				if tc, ok := part.(types.ToolCallContent); ok {
					s.hasToolCalls = true
					s.pending = append(s.pending, &provider.StreamChunk{
						Type: provider.ChunkTypeToolCall,
						ToolCall: &types.ToolCall{
							ID:               tc.ToolCallID,
							ToolName:         tc.ToolName,
							Title:            tc.Title,
							Arguments:        tc.Arguments,
							RawArguments:     tc.Input,
							ProviderExecuted: tc.ProviderExecuted,
							Dynamic:          tc.Dynamic,
							ProviderMetadata: extensionToolCallProviderMetadata(tc.ProviderMetadata),
						},
					})
					continue
				}
				if tr, ok := part.(types.ToolResultContent); ok {
					// TS enqueues the decoded part as is: its providerMetadata
					// carries the {id, itemId} extension reference.
					s.pending = append(s.pending, &provider.StreamChunk{
						Type: provider.ChunkTypeToolResult,
						ToolResult: &types.ToolResult{
							ToolCallID:          tr.ToolCallID,
							ToolName:            tr.ToolName,
							Title:               tr.Title,
							Input:               tr.Input,
							Result:              tr.Result,
							IsError:             tr.IsError,
							ProviderExecuted:    tr.ProviderExecuted,
							ProviderExecutedSet: tr.ProviderExecuted,
							ProviderMetadata:    extensionToolCallProviderMetadata(tr.ProviderMetadata),
						},
					})
					continue
				}
				if cc, ok := part.(types.CustomContent); ok {
					// The replay carrier (or any other custom content an
					// extension's DecodeItem returns): passed through as-is
					// so it round-trips into the assistant message's content
					// like any other stream part, preserving the original
					// wire item for replay.
					s.pending = append(s.pending, &provider.StreamChunk{
						Type:          provider.ChunkTypeCustom,
						CustomContent: &cc,
					})
					continue
				}
				// Row 9a68261 (OR-EXT): TS forwards every part an
				// extension's decodeItem returns unconditionally
				// (controller.enqueue(part) for each of decoded ?? []); Go
				// must forward these remaining OpenResponsesExtensionContentPart
				// members too instead of silently dropping them, matching
				// the unconditional append the non-streaming path already
				// does in convertResponse.
				if fc, ok := part.(types.GeneratedFileContent); ok {
					s.pending = append(s.pending, &provider.StreamChunk{
						Type:                 provider.ChunkTypeFile,
						GeneratedFileContent: &fc,
					})
					continue
				}
				if rf, ok := part.(types.ReasoningFileContent); ok {
					s.pending = append(s.pending, &provider.StreamChunk{
						Type:                 provider.ChunkTypeReasoningFile,
						ReasoningFileContent: &rf,
					})
					continue
				}
				if sc, ok := part.(types.SourceContent); ok {
					s.pending = append(s.pending, &provider.StreamChunk{
						Type:          provider.ChunkTypeSource,
						SourceContent: &sc,
					})
				}
			}
			return nil, false
		}
		return nil, false

	case "response.completed", "response.incomplete":
		// TS only records the finish reason and usage here; `finish` is
		// enqueued by flush() when the stream ends.
		finishReason := ""
		if event.Response != nil && event.Response.IncompleteDetails != nil {
			finishReason = event.Response.IncompleteDetails.Reason
		}
		present := finishReason != "" || openResponsesEventHasIncompleteReason(event.Raw)
		s.finishReason = mapOpenResponsesFinishReasonTS(finishReason, present, s.hasToolCalls)
		s.rawFinishReason = finishReason
		if event.Response != nil && event.Response.Usage != nil {
			u := convertOpenResponsesUsage(event.Response.Usage)
			s.finishUsage = &u
		}
		return nil, false

	case "response.failed":
		// Response failed. The error lives inside the nested response object
		// (response.error), not a top-level event.error field. Mirrors TS: the
		// finish reason is recorded (finish itself comes from flush()); the
		// error, if present, is enqueued as a mid-stream error chunk.
		s.finishReason = types.FinishReasonError
		var respErr *ResponseError
		var status string
		if event.Response != nil {
			respErr = event.Response.Error
			status = event.Response.Status
			if event.Response.Usage != nil {
				u := convertOpenResponsesUsage(event.Response.Usage)
				s.finishUsage = &u
			}
		}
		// TS `chunk.response.error?.code ?? chunk.response.status`: a present
		// non-null code wins, an empty string included.
		s.rawFinishReason = status
		if respErr != nil && (respErr.Code != "" || responseFailedHasCode(event.Raw)) {
			s.rawFinishReason = respErr.Code
		}
		if respErr == nil {
			return nil, false
		}
		return &provider.StreamChunk{
			Type: provider.ChunkTypeError,
			Text: respErr.Message,
			Err:  s.streamProviderError(event, respErr),
		}, true

	case "error":
		// A bare error event (no response wrapper). Mirrors TS: the finish
		// reason becomes error and the error is enqueued as a mid-stream chunk.
		if event.Error == nil {
			return nil, false
		}
		s.finishReason = types.FinishReasonError
		s.rawFinishReason = event.Error.Code
		return &provider.StreamChunk{
			Type: provider.ChunkTypeError,
			Text: event.Error.Message,
			Err:  s.streamProviderError(event, event.Error),
		}, true

	default:
		// Row 9a68261 (OR-EXT): an unrecognized event type may be a
		// registered extension's namespaced streaming event.
		return s.decodeExtensionStreamEvent(event)
	}
}

// decodeExtensionStreamEvent hands event to the registered extension that
// claims its type (see decodeExtensionEvent) and queues the decoded chunks.
func (s *openResponsesStream) decodeExtensionStreamEvent(event *StreamEvent) (*provider.StreamChunk, bool) {
	decoded, handled, err := decodeExtensionEvent(s.extensionRegistry, event.Raw, s.extensionState)
	if !handled {
		return nil, false
	}
	if err != nil {
		// Mirrors TS's try/catch around extension.decodeEvent: a decode
		// failure doesn't abort the whole stream, and the finish reason
		// is error (open-responses-language-model.ts:716).
		s.finishReason, s.rawFinishReason = types.FinishReasonError, ""
		return &provider.StreamChunk{Type: provider.ChunkTypeError, Text: err.Error(), Err: err}, true
	}
	for _, chunk := range decoded {
		if chunk.Type == provider.ChunkTypeToolCall || chunk.Type == provider.ChunkTypeToolInputStart {
			s.hasToolCalls = true
		}
		s.pending = append(s.pending, chunk)
	}
	return nil, false
}

// openResponsesReasoningProviderMetadata builds the provider metadata for a
// reasoning content part / reasoning-end chunk, mirroring TS
// createReasoningProviderMetadata: {itemId, reasoningSummary:[{type,text}],
// reasoningContent:[{type,text}]|null, reasoningEncryptedContent?}.
func openResponsesReasoningProviderMetadata(providerName string, item *OutputItem) json.RawMessage {
	if item == nil {
		return nil
	}
	summary := make([]map[string]interface{}, 0, len(item.Summary))
	for _, part := range item.Summary {
		summary = append(summary, map[string]interface{}{"type": "summary_text", "text": part.Text})
	}
	// TS: reasoningContent == null ? null : [...]; an empty array stays [].
	var reasoningContent interface{}
	if item.Content != nil {
		content := make([]map[string]interface{}, 0, len(item.Content))
		for _, part := range item.Content {
			content = append(content, map[string]interface{}{"type": "reasoning_text", "text": part.Text})
		}
		reasoningContent = content
	}
	payload := map[string]interface{}{
		"reasoningSummary": summary,
		"reasoningContent": reasoningContent,
	}
	if id, ok := item.idValue(); ok {
		payload["itemId"] = id
	}
	// TS encrypted_content != null: an empty string is kept
	// (open-responses-language-model.ts:1012).
	if _, ok := item.rawField("encrypted_content", item.EncryptedContent); ok {
		payload["reasoningEncryptedContent"] = item.EncryptedContent
	}
	raw, err := jsonstr.Marshal(map[string]interface{}{providerName: payload})
	if err != nil {
		return nil
	}
	return raw
}

// openResponsesTextMetadataPayload builds the {itemId, annotations?}
// provider metadata payload shared by a completed text content part
// (convertResponse, one call per output_text content part) and a streamed
// text-end chunk (one call per message item, annotations flattened across
// all of the item's content parts), mirroring TS's
// `{[providerOptionsName]: {itemId, ...(annotations.length > 0 &&
// {annotations})}}`.
func openResponsesTextMetadataPayload(providerName string, item *OutputItem, annotations []Annotation) json.RawMessage {
	payload := map[string]interface{}{}
	if id, ok := item.idValue(); ok {
		payload["itemId"] = id
	}
	if len(annotations) > 0 {
		payload["annotations"] = annotations
	}
	raw, err := jsonstr.Marshal(map[string]interface{}{providerName: payload})
	if err != nil {
		return nil
	}
	return raw
}

// openResponsesTextProviderMetadata builds the provider metadata for a
// completed message item's text-end chunk, mirroring TS's
// `chunk.item.content.flatMap(getOutputTextAnnotations)` (annotations
// aggregated across every content part on the item, unlike the
// non-streaming path which attaches each content part's own annotations
// individually).
func openResponsesTextProviderMetadata(providerName string, item *OutputItem) json.RawMessage {
	if item == nil {
		return nil
	}
	var annotations []Annotation
	for _, partAnnotations := range openResponsesOutputTextAnnotations(item.Raw, item.Content) {
		annotations = append(annotations, partAnnotations...)
	}
	return openResponsesTextMetadataPayload(providerName, item, annotations)
}

// openResponsesOutputTextAnnotations is TS getOutputTextAnnotations applied to
// every content part of a message item: a part's annotations are kept only
// when every one of them is a well-formed url_citation (numeric start_index and
// end_index, string url and title), otherwise the whole part contributes none.
// The raw item JSON is consulted so a missing member is told apart from a zero
// value; an item built without raw JSON keeps its typed annotations.
func openResponsesOutputTextAnnotations(rawItem json.RawMessage, content []ContentPart) [][]Annotation {
	out := make([][]Annotation, len(content))
	var rawParts []struct {
		Annotations json.RawMessage `json:"annotations"`
	}
	if len(rawItem) > 0 {
		var item struct {
			Content []struct {
				Annotations json.RawMessage `json:"annotations"`
			} `json:"content"`
		}
		if jsonexact.Unmarshal(rawItem, &item) == nil {
			rawParts = item.Content
		}
	}
	if len(rawParts) != len(content) {
		for i, part := range content {
			out[i] = part.Annotations
		}
		return out
	}
	for i, rawPart := range rawParts {
		var entries []map[string]interface{}
		if len(rawPart.Annotations) == 0 || jsonexact.Unmarshal(rawPart.Annotations, &entries) != nil {
			continue
		}
		valid := make([]Annotation, 0, len(entries))
		for _, entry := range entries {
			startIndex, startOK := entry["start_index"].(float64)
			endIndex, endOK := entry["end_index"].(float64)
			url, urlOK := entry["url"].(string)
			title, titleOK := entry["title"].(string)
			if entry["type"] != "url_citation" || !startOK || !endOK || !urlOK || !titleOK {
				valid = nil
				break
			}
			valid = append(valid, Annotation{Type: "url_citation", URL: url, StartIndex: providerutils.WireInt(startIndex), EndIndex: providerutils.WireInt(endIndex), Title: title})
		}
		out[i] = valid
	}
	return out
}

// openResponsesItemToolCallMetadata is TS `{[providerOptionsName]: {itemId:
// item.id}}`: the id keeps its JSON value ("" and numbers included) and is
// left out only when the item has no id key (undefined). namespace is the
// Go-only v0.5 namespace (kept, known difference).
func openResponsesItemToolCallMetadata(providerName string, item *OutputItem, namespace string) map[string]interface{} {
	payload := map[string]interface{}{}
	if id, ok := item.idValue(); ok {
		payload["itemId"] = id
	}
	if namespace != "" {
		payload["namespace"] = namespace
	}
	return map[string]interface{}{providerName: payload}
}

func (m *LanguageModel) providerName() string {
	if m != nil && m.provider != nil && m.provider.config.Name != "" {
		return m.provider.config.Name
	}
	return "open-responses"
}

// Err returns any error that occurred during streaming
func (s *openResponsesStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

// queueFlush is TS flush(): close a still-open reasoning block, then enqueue
// `finish` with what the stream recorded (other / no usage when it ended
// without a terminal response event), and end the stream.
func (s *openResponsesStream) queueFlush() {
	if s.activeReasoningID != "" {
		s.pending = append(s.pending, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: s.activeReasoningID})
		s.activeReasoningID = ""
	}
	s.pending = append(s.pending, &provider.StreamChunk{
		Type:            provider.ChunkTypeFinish,
		FinishReason:    s.finishReason,
		RawFinishReason: s.rawFinishReason,
		Usage:           s.finishUsage,
	})
	s.err = io.EOF
}

// streamProviderError classifies a streamed response.failed/error event's
// embedded ResponseError into a *providererrors.StreamProviderError,
// applying getResponseErrorMetadata when set. Mirrors TS's
// createOpenResponsesStreamError.
func (s *openResponsesStream) streamProviderError(event *StreamEvent, respErr *ResponseError) *providererrors.StreamProviderError {
	var statusCode *int
	var retryable *bool
	if s.getResponseErrorMetadata != nil {
		statusCode, retryable = s.getResponseErrorMetadata(respErr)
	}
	// TS createProviderStreamError({message, type: chunk.type, code, ...metadata,
	// data: chunk}): the type is the event type and the data is the whole chunk.
	var data interface{} = respErr
	// TS `code: error.code`: an absent or null code is no code (an empty
	// string is kept).
	var code interface{} = respErr.Code
	if len(event.Raw) > 0 {
		var chunk interface{}
		if jsonexact.Unmarshal(event.Raw, &chunk) == nil {
			data = chunk
			errObj := chunk
			if event.Type == "response.failed" {
				errObj = openResponsesWireField(chunk, "response")
			}
			if respErr.Code == "" && openResponsesWireField(openResponsesWireField(errObj, "error"), "code") == nil {
				code = nil
			}
		}
	}
	return providererrors.NewStreamProviderError(respErr.Message, s.providerName, event.Type, code, statusCode, retryable, data)
}

// openResponsesCustomToolEmptyDescription is a CustomToolItem whose
// description is a present empty string (written as "description": "").
type openResponsesCustomToolEmptyDescription struct {
	Type        string                 `json:"type"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Format      map[string]interface{} `json:"format,omitempty"`
}

// openResponsesWireField is value[key] for a decoded JSON object (nil
// otherwise).
func openResponsesWireField(value interface{}, key string) interface{} {
	m, _ := value.(map[string]interface{})
	return m[key]
}

// wireNumberPresent reports whether raw[object][key] is a JSON number.
func wireNumberPresent(raw map[string]interface{}, object, key string) bool {
	m, ok := raw[object].(map[string]interface{})
	if !ok {
		return false
	}
	_, ok = m[key].(float64)
	return ok
}

// openResponsesOptionsSchema is openResponsesLanguageModelOptions: both
// members are nullish (a null summary suppresses it); other keys pass.
var openResponsesOptionsSchema = providerutils.OptionSchema{
	"reasoningEffort":  providerutils.OptNullable(providerutils.OptString),
	"reasoningSummary": providerutils.OptNullable(providerutils.OptEnum("concise", "detailed", "auto")),
	// Go extras (TS reads neither): read leniently below, so a value of the
	// wrong type used to vanish without a word (round 117).
	"logprobs":      providerutils.OptNullable(providerutils.OptBoolOrNumber),
	"textVerbosity": providerutils.OptNullable(providerutils.OptString),
}

// openResponsesHasIncompleteReason reports whether a response body carries a
// non-null incomplete_details.reason.
func openResponsesHasIncompleteReason(body []byte) bool {
	var w struct {
		IncompleteDetails struct {
			Reason json.RawMessage `json:"reason"`
		} `json:"incomplete_details"`
	}
	if jsonexact.Unmarshal(body, &w) != nil {
		return false
	}
	return len(w.IncompleteDetails.Reason) > 0 && string(w.IncompleteDetails.Reason) != "null"
}

// openResponsesEventHasIncompleteReason is openResponsesHasIncompleteReason
// for a stream event's response member.
func openResponsesEventHasIncompleteReason(raw json.RawMessage) bool {
	var w struct {
		Response json.RawMessage `json:"response"`
	}
	if jsonexact.Unmarshal(raw, &w) != nil || len(w.Response) == 0 {
		return false
	}
	return openResponsesHasIncompleteReason(w.Response)
}

// responseFailedHasCode reports whether a response.failed event carries a
// non-null response.error.code.
func responseFailedHasCode(raw json.RawMessage) bool {
	var w struct {
		Response struct {
			Error struct {
				Code json.RawMessage `json:"code"`
			} `json:"error"`
		} `json:"response"`
	}
	if jsonexact.Unmarshal(raw, &w) != nil {
		return false
	}
	return len(w.Response.Error.Code) > 0 && string(w.Response.Error.Code) != "null"
}

// openResponsesMissingMember reports whether raw (a JSON object) has no key
// member ("undefined") or a null one ("null"), the values whose property
// read throws in JS.
func openResponsesMissingMember(raw json.RawMessage, member string) (string, bool) {
	var fields map[string]json.RawMessage
	if len(raw) == 0 || jsonexact.Unmarshal(raw, &fields) != nil {
		return "", false
	}
	v, ok := fields[member]
	if !ok {
		return "undefined", true
	}
	if string(v) == "null" {
		return "null", true
	}
	return "", false
}

// responseCreatedMetadata maps a response.created event to the
// response-metadata chunk TS enqueues. A missing or null `response` is the
// TypeError TS throws reading `chunk.response.id`, which errors the stream.
func (s *openResponsesStream) responseCreatedMetadata(event *StreamEvent) (*provider.StreamChunk, bool) {
	var wire struct {
		Response json.RawMessage `json:"response"`
	}
	_ = jsonexact.Unmarshal(event.Raw, &wire)
	if event.Response == nil {
		what := "undefined"
		if string(wire.Response) == "null" {
			what = "null"
		}
		s.err = fmt.Errorf("Cannot read properties of %s (reading 'id')", what) //nolint:staticcheck // ST1005: TypeError text from TS
		return nil, false
	}
	meta := &provider.ResponseMetadata{
		ID:      event.Response.ID,
		ModelID: event.Response.Model,
		Headers: s.responseHeaders,
	}
	if ts, ok := openResponsesCreatedAt(wire.Response); ok {
		meta.Timestamp = ts
	}
	return &provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: meta}, true
}

// openResponsesCreatedAt reads `created_at` (unix seconds) from the raw
// response body, as TS `new Date(response.created_at * 1000)`: 0 is the
// epoch, which the int64 OpenResponsesResponse.CreatedAt cannot tell from an
// absent value, and null is the epoch too (null * 1000 is 0 in JS). An
// absent, non-numeric or out-of-range value is an Invalid Date in TS: no
// timestamp.
func openResponsesCreatedAt(body []byte) (time.Time, bool) {
	var v struct {
		CreatedAt json.RawMessage `json:"created_at"`
	}
	if len(body) == 0 || jsonexact.Unmarshal(body, &v) != nil || len(v.CreatedAt) == 0 {
		return time.Time{}, false
	}
	var f *float64
	if json.Unmarshal(v.CreatedAt, &f) != nil {
		return time.Time{}, false
	}
	if f == nil {
		return time.UnixMilli(0), true
	}
	ms := *f * 1000
	// TS TimeClip: NaN, ±Inf and |t| > 8.64e15 ms are an Invalid Date.
	if math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > 8.64e15 {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(ms)), true
}

// openResponsesErrorResponse is the responseHeaders (lower-case keys, TS
// extractResponseHeaders) and responseBody of an APICallError TS throws for a
// successful HTTP response.
func openResponsesErrorResponse(resp *internalhttp.Response) (map[string]string, string) {
	if resp == nil {
		return nil, ""
	}
	_, headers, _ := (&internalhttp.HTTPStatusError{Headers: resp.Headers}).HTTPStatusDetails()
	return headers, string(resp.Body)
}

// openResponsesHasSystemMessage reports whether the prompt has a system
// message (TS pushes each one's content, even "", into the instructions).
func openResponsesHasSystemMessage(messages []types.Message) bool {
	for _, msg := range messages {
		if msg.Role == types.RoleSystem {
			return true
		}
	}
	return false
}

// checkOptionCycles fails a call whose provider options hold a reference cycle
// under a key this model reads, before any option parsing or request: the
// option readers would otherwise skip the cyclic member.
func (m *LanguageModel) checkOptionCycles(opts *provider.GenerateOptions) error {
	if opts == nil || len(opts.ProviderOptions) == 0 {
		return nil
	}
	for _, key := range append(openResponsesProviderKeys(m.providerName()), "openresponses") {
		if err := providerutils.CheckOptionCycle(key, opts.ProviderOptions[key]); err != nil {
			return err
		}
	}
	return nil
}
