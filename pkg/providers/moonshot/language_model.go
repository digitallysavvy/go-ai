package moonshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// LanguageModel implements the provider.LanguageModel interface for Moonshot models
type LanguageModel struct {
	prov    *Provider
	modelID string
}

// NewLanguageModel creates a new Moonshot language model
func NewLanguageModel(prov *Provider, modelID string) *LanguageModel {
	return &LanguageModel{
		prov:    prov,
		modelID: modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *LanguageModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *LanguageModel) Provider() string {
	if m.prov != nil && m.prov.config.ProviderName != "" {
		return m.prov.config.ProviderName
	}
	return "moonshotai.chat"
}

// optionsName is TS providerOptionsName: config.provider.split('.')[0].trim().
func (m *LanguageModel) optionsName() string {
	name := m.Provider()
	if i := strings.Index(name, "."); i >= 0 {
		name = name[:i]
	}
	return strings.TrimSpace(name)
}

// ModelID returns the model ID
func (m *LanguageModel) ModelID() string {
	return m.modelID
}

// SupportsTools returns whether the model supports tool calling
func (m *LanguageModel) SupportsTools() bool {
	return true // Moonshot models support OpenAI-compatible tool calling
}

// SupportsStructuredOutput returns whether the model supports structured output
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return true // all models support at least json_object fallback
}

// SupportsImageInput returns whether the model accepts image inputs.
// Moonshot Chat Completions accepts image_url/video_url content parts on any
// model (no model-specific gating in the message converter); whether a given
// model actually attends to the image is a model-serving concern.
func (m *LanguageModel) SupportsImageInput() bool {
	return true
}

// SupportedURLs reports that Moonshot natively accepts ms:// file references
// (from the Moonshot Files API) as image/video URLs without the SDK
// downloading and inlining them first. Mirrors TS supportedUrls.
func (m *LanguageModel) SupportedURLs() map[string][]string {
	return map[string][]string{
		"image/*": {`^ms://`},
		"video/*": {`^ms://`},
	}
}

// DoGenerate performs non-streaming text generation
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("moonshot", opts.ProviderOptions["moonshot"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("moonshotai", opts.ProviderOptions["moonshotai"]); err != nil {
			return nil, err
		}
		if name := m.optionsName(); name != "moonshot" && name != "moonshotai" {
			if err := providerutils.CheckOptionCycle(name, opts.ProviderOptions[name]); err != nil {
				return nil, err
			}
		}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	reqBody, warnings, err := m.buildRequestBodyWithWarnings(opts, false)
	if err != nil {
		return nil, err
	}

	var response moonshotResponse
	resp, err := m.prov.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           http.MethodPost,
		Path:             "/chat/completions",
		Body:             reqBody,
		Headers:          opts.Headers,
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), providerutils.ResponseKindMoonshot),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}
	result, err := m.convertResponse(response)
	if err != nil {
		return nil, err
	}
	result.Warnings = append(warnings, result.Warnings...)
	if raw, ok := cacheWriteTokensByTTL(resp.Headers); ok {
		if meta, ok := result.ProviderMetadata[m.optionsName()].(map[string]json.RawMessage); ok {
			meta["cacheWriteTokens"] = raw
		}
	}
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Headers)
	// TS result.request.body: the request as sent.
	result.RawRequest = reqBody
	// TS response.body is the raw parsed JSON, not the schema-filtered value.
	if len(resp.Body) > 0 {
		result.RawResponse = providerutils.RawJSONBody(resp.Body)
	}
	responseMetadata := &types.ResponseMetadata{
		ID:      response.ID,
		ModelID: response.Model,
		Headers: result.ResponseHeaders,
	}
	if response.Created != nil { // TS created != null: 0 is the epoch
		responseMetadata.Timestamp = moonshotCreatedTimestamp(*response.Created)
	}
	result.ResponseMetadata = responseMetadata
	return result, nil
}

// DoStream performs streaming text generation
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("moonshot", opts.ProviderOptions["moonshot"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("moonshotai", opts.ProviderOptions["moonshotai"]); err != nil {
			return nil, err
		}
		if name := m.optionsName(); name != "moonshot" && name != "moonshotai" {
			if err := providerutils.CheckOptionCycle(name, opts.ProviderOptions[name]); err != nil {
				return nil, err
			}
		}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	reqBody, warnings, err := m.buildRequestBodyWithWarnings(opts, true)
	if err != nil {
		return nil, err
	}

	httpResp, err := m.prov.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/chat/completions",
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.handleError(err)
	}

	inner := newMoonshotStream(httpResp.Body, opts.IncludeRawChunks)
	inner.metaKey = m.optionsName()
	inner.requestBody = reqBody
	inner.responseHeaders = httpResp.Header
	return providerutils.WithResponseMetadata(streaming.NewWarningsStream(inner, warnings), httpResp.Header, m.ModelID()), nil
}

// buildRequestBodyWithWarnings builds the Moonshot Chat Completions request
// body. Mirrors TS MoonshotAIChatLanguageModel.getArgs.
func (m *LanguageModel) buildRequestBodyWithWarnings(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning, error) {
	moonshotOpts, resolveWarnings := providerutils.ResolveOpenAICompatibleProviderOptions("moonshot", opts.ProviderOptions)
	mergeMoonshotAIProviderOptions(moonshotOpts, opts.ProviderOptions, m.optionsName())
	modelOpts, err := parseMoonshotModelOptions(moonshotOpts)
	if err != nil {
		return nil, nil, err
	}

	var warnings []types.Warning
	warnings = append(warnings, resolveWarnings...)

	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}
	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "seed"})
	}

	modelRow := getLanguageModelRow(m.modelID)
	supportsSampling := modelRow.sampling
	if !supportsSampling && opts.Temperature != nil {
		warnings = append(warnings, moonshotFixedSamplingWarning("temperature", m.modelID))
	}
	if !supportsSampling && opts.TopP != nil {
		warnings = append(warnings, moonshotFixedSamplingWarning("topP", m.modelID))
	}
	if !supportsSampling && opts.FrequencyPenalty != nil {
		warnings = append(warnings, moonshotFixedSamplingWarning("frequencyPenalty", m.modelID))
	}
	if !supportsSampling && opts.PresencePenalty != nil {
		warnings = append(warnings, moonshotFixedSamplingWarning("presencePenalty", m.modelID))
	}

	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, nil, err
	}
	moonshotTools, moonshotToolChoice, toolWarnings, err := prepareMoonshotTools(opts.Tools, opts.ToolChoice, opts.ToolChoice.Type != "", m.modelID)
	if err != nil {
		return nil, nil, err
	}

	requestedThinking := modelOpts.Thinking
	requestedReasoningEffort := modelOpts.ReasoningEffort
	preserveReasoning := modelOpts.ReasoningHistory == "preserved"

	if requestedThinking != nil && requestedThinking.HasBudgetTokens {
		message := "Moonshot Chat Completions does not support budget_tokens. Remove budgetTokens; the option has been omitted."
		warnings = append(warnings, types.Warning{
			Type:    "deprecated",
			Setting: "providerOptions.moonshotai.thinking.budgetTokens",
			Message: message,
			Details: message,
		})
	}

	var thinkingBody map[string]interface{}
	var reasoningEffort string
	reasoningNone := opts.Reasoning != nil && *opts.Reasoning == types.ReasoningNone

	warnUnsupportedReasoningEffort := func() {
		if requestedReasoningEffort != "" {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "reasoningEffort",
				Details: fmt.Sprintf("reasoningEffort is only supported by Kimi K3 and has been omitted for model \"%s\".", m.modelID),
			})
		}
	}

	preservedUnsupportedWarning := func() {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: fmt.Sprintf("reasoningHistory 'preserved' is not supported by model \"%s\"", m.modelID),
		})
	}

	switch modelRow.reasoning {
	case reasoningControlEffort:
		if requestedThinking != nil {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "thinking",
				Details: "Kimi K3 always reasons and does not accept the thinking field. The option has been omitted.",
			})
		}
		// Kimi K3 reasoning cannot be disabled, so reasoning "none" maps to
		// the lowest effort (TS 61a315e333); a provider effort is sent as is.
		var providerEffort *string
		if requestedReasoningEffort != "" {
			providerEffort = &requestedReasoningEffort
		}
		reasoningEffort, _ = providerutils.MapReasoningToProviderEffort(opts.Reasoning, moonshotEffortMap, providerEffort, &warnings)

	case reasoningControlThinkingAlwaysOn:
		warnUnsupportedReasoningEffort()
		switch {
		case requestedThinking != nil && requestedThinking.Type == "disabled":
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: `thinking.type "disabled"`,
				Details: "Kimi K2.7 thinking cannot be disabled.",
			})
		case requestedThinking == nil && reasoningNone:
			// TS 61a315e333: a compatibility warning, thinking stays on.
			warnings = append(warnings, types.Warning{
				Type:    "compatibility",
				Feature: "reasoning",
				Details: `reasoning "none" is not supported by Kimi K2.7; thinking cannot be disabled. Using thinking enabled instead.`,
			})
		case requestedThinking != nil && requestedThinking.Type == "enabled":
			thinkingBody = map[string]interface{}{"type": "enabled"}
		}

	case reasoningControlThinkingWithHistory:
		warnUnsupportedReasoningEffort()
		thinkingType := moonshotThinkingTypeFromReasoning(requestedThinking, opts.Reasoning)
		if thinkingType != "" || preserveReasoning {
			t := thinkingType
			if t == "" {
				t = "enabled"
			}
			body := map[string]interface{}{"type": t}
			if preserveReasoning {
				body["keep"] = "all"
			}
			thinkingBody = body
		}

	case reasoningControlThinking:
		warnUnsupportedReasoningEffort()
		thinkingType := moonshotThinkingTypeFromReasoning(requestedThinking, opts.Reasoning)
		if thinkingType != "" {
			thinkingBody = map[string]interface{}{"type": thinkingType}
		}
		if preserveReasoning {
			preservedUnsupportedWarning()
		}

	case reasoningControlNone:
		warnUnsupportedReasoningEffort()
		if requestedThinking != nil {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "thinking",
				Details: fmt.Sprintf("thinking is not supported by model \"%s\" and has been omitted.", m.modelID),
			})
		}
		if isCustomReasoning(opts.Reasoning) && !reasoningNone {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "reasoning",
				Details: fmt.Sprintf("reasoning is not supported by model \"%s\".", m.modelID),
			})
		}
		if preserveReasoning {
			preservedUnsupportedWarning()
		}

	case reasoningControlUnknown:
		// The capabilities of unknown models are not known, so reasoning
		// "none" is sent as disabled thinking and the API decides (TS
		// 61a315e333).
		if requestedReasoningEffort != "" {
			reasoningEffort = requestedReasoningEffort
		} else if isCustomReasoning(opts.Reasoning) && !reasoningNone {
			reasoningEffort, _ = providerutils.MapReasoningToProviderEffort(opts.Reasoning, moonshotEffortMap, nil, &warnings)
		}
		if requestedThinking != nil && requestedThinking.Type != "" {
			thinkingBody = map[string]interface{}{"type": requestedThinking.Type}
		} else if reasoningNone {
			thinkingBody = map[string]interface{}{"type": "disabled"}
		}
		if preserveReasoning {
			preservedUnsupportedWarning()
		}
	}

	var responseFormat map[string]interface{}
	var responseFormatType string
	if providerutils.IsJSONResponseFormat(opts.ResponseFormat) {
		schemaVal := providerutils.ResponseFormatJSONSchemaOrdered(opts.ResponseFormat.Schema)
		if opts.ResponseFormat.Type == "json_object" {
			schemaVal = nil
		}
		ordered, isOrdered := mfjsOrderedSource(schemaVal)
		schemaMap, _ := schemaVal.(map[string]interface{})
		if SupportsStructuredOutputs(m.modelID) && (isOrdered || schemaMap != nil) {
			// TS const { $schema, ...schemaWithoutDollarSchema } = schema.
			var cleaned interface{}
			if isOrdered {
				c := jsonorder.New()
				for _, k := range ordered.Keys() {
					if k != "$schema" {
						v, _ := ordered.Get(k)
						c.Set(k, v)
					}
				}
				cleaned = c
			} else {
				c := make(map[string]interface{}, len(schemaMap))
				for k, v := range schemaMap {
					if k != "$schema" {
						c[k] = v
					}
				}
				cleaned = c
			}
			normalized, err := NormalizeJSONSchemaForMFJS(cleaned)
			if err != nil {
				return nil, nil, err
			}
			strict := true
			if modelOpts.HasStrictJSONSchema {
				strict = modelOpts.StrictJSONSchema
			}
			name := opts.ResponseFormat.Name
			if name == "" {
				name = "response"
			}
			responseFormat = map[string]interface{}{
				"type": "json_schema",
				"json_schema": map[string]interface{}{
					"name":   name,
					"strict": strict,
					"schema": normalized,
				},
			}
			responseFormatType = "json_schema"
		} else {
			responseFormat = map[string]interface{}{"type": "json_object"}
			responseFormatType = "json_object"
		}
	}

	var promptMessages []types.Message
	if opts.Prompt.System != "" {
		promptMessages = append(promptMessages, types.Message{
			Role:    types.RoleSystem,
			Content: []types.ContentPart{types.TextContent{Text: opts.Prompt.System}},
		})
	}
	if opts.Prompt.IsMessages() {
		promptMessages = append(promptMessages, opts.Prompt.Messages...)
	} else if opts.Prompt.IsSimple() {
		promptMessages = append(promptMessages, prompt.SimpleTextToMessages(opts.Prompt.Text)...)
	}

	wireMessages, msgWarnings, err := convertToMoonshotChatMessagesNamed(m.modelID, promptMessages, responseFormatType, m.optionsName())
	if err != nil {
		return nil, nil, err
	}
	warnings = append(warnings, msgWarnings...)
	if wireMessages == nil {
		wireMessages = []interface{}{}
	}

	body := map[string]interface{}{
		"model":    m.modelID,
		"messages": wireMessages,
	}

	if (modelOpts.HasLogprobs && modelOpts.Logprobs) || modelOpts.HasTopLogprobs {
		body["logprobs"] = true
	}
	if modelOpts.HasTopLogprobs {
		body["top_logprobs"] = modelOpts.TopLogprobs
	}
	if opts.MaxTokens != nil {
		body["max_completion_tokens"] = *opts.MaxTokens
	}
	if supportsSampling {
		if opts.Temperature != nil {
			body["temperature"] = *opts.Temperature
		}
		if opts.TopP != nil {
			body["top_p"] = *opts.TopP
		}
		if opts.FrequencyPenalty != nil {
			body["frequency_penalty"] = *opts.FrequencyPenalty
		}
		if opts.PresencePenalty != nil {
			body["presence_penalty"] = *opts.PresencePenalty
		}
	}
	if responseFormat != nil {
		body["response_format"] = responseFormat
	}
	if opts.StopSequences != nil { // TS != null: an empty array counts
		body["stop"] = opts.StopSequences
	}
	if moonshotTools != nil {
		body["tools"] = moonshotTools
	}
	if moonshotToolChoice != nil {
		body["tool_choice"] = moonshotToolChoice
	}
	if modelOpts.HasPrediction {
		body["prediction"] = modelOpts.Prediction
	}
	if thinkingBody != nil {
		body["thinking"] = thinkingBody
	}
	if reasoningEffort != "" {
		body["reasoning_effort"] = reasoningEffort
	}
	if modelOpts.HasPromptCacheKey {
		body["prompt_cache_key"] = modelOpts.PromptCacheKey
	}
	if modelOpts.PromptCacheOptions != nil {
		cacheOptions := map[string]interface{}{"mode": modelOpts.PromptCacheOptions.Mode}
		if modelOpts.PromptCacheOptions.TTL != "" {
			cacheOptions["ttl"] = modelOpts.PromptCacheOptions.TTL
		}
		body["prompt_cache_options"] = cacheOptions
	}
	if modelOpts.HasSafetyIdentifier {
		body["safety_identifier"] = modelOpts.SafetyIdentifier
	}

	if stream {
		body["stream"] = true
		body["stream_options"] = map[string]interface{}{"include_usage": true}
	}

	return body, append(warnings, toolWarnings...), nil
}

func moonshotFixedSamplingWarning(feature, modelID string) types.Warning {
	return types.Warning{
		Type:    "unsupported",
		Feature: feature,
		Details: fmt.Sprintf("%s is fixed by model \"%s\" and has been omitted.", feature, modelID),
	}
}

// isCustomReasoning mirrors TS isCustomReasoning: a caller explicitly chose a
// reasoning level other than the provider-default sentinel.
func isCustomReasoning(r *types.ReasoningLevel) bool {
	return r != nil && *r != types.ReasoningDefault
}

// moonshotEffortMap is TS moonshotReasoningEffortMap, the efforts the
// Moonshot AI API supports; other levels round to the closest one (TS
// 61a315e333: medium -> low, xhigh -> high, minimal and none -> low).
var moonshotEffortMap = map[types.ReasoningLevel]string{
	types.ReasoningLow: "low", types.ReasoningHigh: "high", types.ReasoningMax: "max",
}

// moonshotThinkingTypeFromReasoning resolves the thinking.type used by Kimi
// K2.5/K2.6: an explicit thinking.type option wins; otherwise a custom
// reasoning level maps to "disabled" for reasoning:"none" or "enabled"
// otherwise.
func moonshotThinkingTypeFromReasoning(requestedThinking *moonshotThinkingOption, reasoning *types.ReasoningLevel) string {
	if requestedThinking != nil && requestedThinking.Type != "" {
		return requestedThinking.Type
	}
	if isCustomReasoning(reasoning) {
		if *reasoning == types.ReasoningNone {
			return "disabled"
		}
		return "enabled"
	}
	return ""
}

// convertResponse converts Moonshot API response to SDK format
func (m *LanguageModel) convertResponse(resp moonshotResponse) (*types.GenerateResult, error) {
	if len(resp.Choices) == 0 {
		// TS doGenerate reads responseBody.choices[0].message without a
		// guard: an empty choices array is a TypeError.
		return nil, errors.New("Cannot read properties of undefined (reading 'message')") //nolint:staticcheck // ST1005: TypeError text from TS
	}

	choice := resp.Choices[0]

	usage, err := ConvertMoonshotUsageRaw(resp.Usage)
	if err != nil {
		return nil, err
	}

	result := &types.GenerateResult{
		FinishReason:    providerutils.MapOpenAIFinishReason(choice.FinishReason),
		RawFinishReason: choice.FinishReason,
		Usage:           usage,
		RawResponse:     resp,
	}

	if choice.Message.ReasoningContent != "" {
		result.Content = append(result.Content, types.ReasoningContent{Text: choice.Message.ReasoningContent})
	}

	if len(choice.Message.ToolCalls) > 0 {
		result.ToolCalls = make([]types.ToolCall, len(choice.Message.ToolCalls))
		for i, tc := range choice.Message.ToolCalls {
			// The wire value is a JSON string holding the arguments' JSON text.
			rawArgs := providerutils.ToolArgumentsString(tc.Function.Arguments)
			var args map[string]interface{}
			malformed := false
			if providerutils.JSTrim(rawArgs) != "" {
				// Text that is not a JSON object stays in RawArguments only (an
				// empty map would run the tool with {}; core rejects the raw text).
				if err := jsonexact.Unmarshal([]byte(rawArgs), &args); err != nil {
					args, malformed = nil, true
				}
			}
			if args == nil && !malformed {
				args = map[string]interface{}{}
			}
			id := tc.ID
			if id == "" {
				id = streaming.GenerateID()
			}
			result.ToolCalls[i] = types.ToolCall{
				ID:           id,
				ToolName:     tc.Function.Name,
				Arguments:    args,
				RawArguments: rawArgs,
			}
			// TS pushes the tool calls before the text
			// (moonshotai-chat-language-model.ts:509-525).
			result.Content = append(result.Content, types.ToolCallContent{
				ToolCallID: id,
				ToolName:   tc.Function.Name,
				Input:      rawArgs,
				Arguments:  args,
			})
		}
	}

	if choice.Message.Content != "" {
		result.Text = choice.Message.Content
		result.Content = append(result.Content, types.TextContent{Text: choice.Message.Content})
	}

	meta := map[string]json.RawMessage{}
	if len(choice.Logprobs) > 0 && string(choice.Logprobs) != "null" {
		meta["logprobs"] = moonshotLogprobsObject(choice.Logprobs)
	}
	if resp.Object != "" {
		if b, err := jsonstr.Marshal(resp.Object); err == nil {
			meta["responseObject"] = b
		}
	}
	if choice.Index != nil {
		if b, err := jsonstr.Marshal(*choice.Index); err == nil {
			meta["choiceIndex"] = b
		}
	}
	if choice.Message.Role != "" {
		if b, err := jsonstr.Marshal(choice.Message.Role); err == nil {
			meta["messageRole"] = b
		}
	}
	// TS: `choice.message.tool_calls != null` keeps toolCallTypes, even empty.
	if choice.Message.ToolCalls != nil {
		toolCallTypes := make([]string, 0, len(choice.Message.ToolCalls))
		for _, tc := range choice.Message.ToolCalls {
			if tc.Type != "" {
				toolCallTypes = append(toolCallTypes, tc.Type)
			}
		}
		if b, err := jsonstr.Marshal(toolCallTypes); err == nil {
			meta["toolCallTypes"] = b
		}
	}
	result.ProviderMetadata = map[string]interface{}{m.optionsName(): meta}

	return result, nil
}

// handleError converts errors to SDK error types, preserving the Moonshot
// {error:{message,type,code}} envelope's code when present.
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
	if providerutils.IsInvalidJSONResponse(err) {
		return err // TS createJsonResponseHandler failure
	}
	if parsed := parseMoonshotProviderError(err); parsed != err {
		return parsed
	}
	// TS createJsonErrorResponseHandler: a body that does not match the
	// error schema is the status text with no data (PB-21); a failure with
	// no HTTP response (abort, deadline, the "Cannot connect to API" error)
	// is returned unchanged like TS handleFetchError (PB-22).
	var statusErr *internalhttp.HTTPStatusError
	if !errwalk.AsTarget(err, &statusErr) {
		return err
	}
	pe := providererrors.NewProviderErrorFromResponse("moonshot", 0, "", statusErr.Text(), statusErr)
	pe.Message = statusErr.Text()
	pe.Data = nil
	// TS APICallError.responseHeaders (lower-case keys): retries honor
	// retry-after(-ms).
	_, headers, _ := statusErr.HTTPStatusDetails()
	pe.ResponseHeaders = headers
	return pe
}

// moonshotResponse represents the response from Moonshot chat API
type moonshotResponse struct {
	ID      string           `json:"id"`
	Object  string           `json:"object"`
	Created *float64         `json:"created"`
	Model   string           `json:"model"`
	Choices []moonshotChoice `json:"choices"`
	Usage   json.RawMessage  `json:"usage"`
}

// moonshotChoice represents a choice in the chat response
type moonshotChoice struct {
	Index        *int            `json:"index"`
	Message      moonshotMessage `json:"message"`
	Logprobs     json.RawMessage `json:"logprobs"`
	FinishReason string          `json:"finish_reason"`
}

// moonshotMessage represents a message in the chat
type moonshotMessage struct {
	Role             string             `json:"role"`
	Content          string             `json:"content"`
	ReasoningContent string             `json:"reasoning_content"`
	ToolCalls        []moonshotToolCall `json:"tool_calls,omitempty"`
}

// moonshotToolCall represents a tool call in the response
type moonshotToolCall struct {
	ID       string                   `json:"id"`
	Type     string                   `json:"type"`
	Function moonshotToolCallFunction `json:"function"`
}

// moonshotToolCallFunction represents a tool call function
type moonshotToolCallFunction struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ========================================================================
// Streaming Implementation
// ========================================================================

// moonshotStreamChunk is the discriminated union of a successful Chat
// Completions SSE chunk or a Moonshot error envelope, mirroring TS
// moonshotAIChatChunkSchema.
type moonshotStreamChunk struct {
	ID      string                 `json:"id"`
	Object  string                 `json:"object"`
	Created *float64               `json:"created"`
	Model   string                 `json:"model"`
	Choices []moonshotStreamChoice `json:"choices"`
	Usage   json.RawMessage        `json:"usage"`
	Error   *moonshotErrorPayload  `json:"error"`
}

type moonshotStreamChoice struct {
	Index        *int                `json:"index"`
	Delta        moonshotStreamDelta `json:"delta"`
	Logprobs     json.RawMessage     `json:"logprobs"`
	FinishReason *string             `json:"finish_reason"`
	Usage        json.RawMessage     `json:"usage"`
}

type moonshotStreamDelta struct {
	Role             string                        `json:"role"`
	Content          string                        `json:"content"`
	ReasoningContent string                        `json:"reasoning_content"`
	ToolCalls        []moonshotStreamToolCallDelta `json:"tool_calls"`
}

type moonshotStreamToolCallDelta struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      streaming.WireName `json:"name"`
		Arguments *string            `json:"arguments"`
	} `json:"function"`
}

type moonshotLogprobsContent struct {
	Content []json.RawMessage `json:"content"`
}

// moonshotLogprobEntry is one logprob as TS moonshotAIChatLogprobSchema
// outputs it: token, logprob, bytes and top_logprobs ({token, logprob,
// bytes}), other wire keys dropped like the zod object.
func moonshotLogprobEntry(raw json.RawMessage) json.RawMessage {
	type top struct {
		Token   json.RawMessage `json:"token"`
		Logprob json.RawMessage `json:"logprob"`
		Bytes   json.RawMessage `json:"bytes"`
	}
	var entry struct {
		Token       json.RawMessage `json:"token"`
		Logprob     json.RawMessage `json:"logprob"`
		Bytes       json.RawMessage `json:"bytes"`
		TopLogprobs []top           `json:"top_logprobs"`
	}
	if jsonexact.Unmarshal(raw, &entry) != nil || len(entry.Token) == 0 || len(entry.Logprob) == 0 || len(entry.Bytes) == 0 || entry.TopLogprobs == nil {
		return raw // the response schema check rejects this shape first
	}
	for _, t := range entry.TopLogprobs {
		if len(t.Token) == 0 || len(t.Logprob) == 0 || len(t.Bytes) == 0 {
			return raw
		}
	}
	out, err := jsonstr.Marshal(entry)
	if err != nil {
		return raw
	}
	return out
}

// moonshotLogprobsObject is TS moonshotAIChatLogprobsSchema's output for a
// response's choice.logprobs: {content?: [...] | null}, other keys dropped.
func moonshotLogprobsObject(raw json.RawMessage) json.RawMessage {
	var lp map[string]json.RawMessage
	if json.Unmarshal(raw, &lp) != nil {
		return raw
	}
	content, ok := lp["content"]
	if !ok {
		return json.RawMessage(`{}`)
	}
	if string(content) != "null" {
		var items []json.RawMessage
		if json.Unmarshal(content, &items) != nil {
			return raw
		}
		for i := range items {
			items[i] = moonshotLogprobEntry(items[i])
		}
		b, err := jsonstr.Marshal(items)
		if err != nil {
			return raw
		}
		content = b
	}
	out, err := jsonstr.Marshal(map[string]json.RawMessage{"content": content})
	if err != nil {
		return raw
	}
	return out
}

// moonshotStream implements provider.TextStream for Moonshot streaming
// responses. Tool calls are accumulated across deltas and flushed only at
// the end of the stream, mirroring TS's transform/flush split.
type moonshotStream struct {
	reader           io.ReadCloser
	parser           *streaming.SSEParser
	err              error
	done             bool
	toolCallTracker  *streaming.StreamingToolCallTracker
	flushQueue       []*provider.StreamChunk
	includeRawChunks bool
	// metaKey is the providerMetadata key (TS providerOptionsName).
	metaKey string

	isFirstChunk      bool
	isActiveReasoning bool
	isActiveText      bool

	responseObject  string
	choiceIndex     *int
	messageRole     string
	toolCallTypes   map[int]string
	contentLogprobs []json.RawMessage

	topLevelUsage   json.RawMessage
	choiceUsage     json.RawMessage
	finishReason    types.FinishReason
	rawFinishReason string

	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}

	// responseHeaders carry the msh-usage-cache-write-tokens-* split.
	responseHeaders http.Header
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *moonshotStream) RequestBody() interface{} { return s.requestBody }

// newMoonshotStream creates a new Moonshot stream
func newMoonshotStream(reader io.ReadCloser, includeRawChunks bool) *moonshotStream {
	return &moonshotStream{
		reader:           reader,
		parser:           streaming.NewSSEParser(reader),
		toolCallTracker:  streaming.NewStreamingToolCallTracker(),
		includeRawChunks: includeRawChunks,
		metaKey:          "moonshotai",
		isFirstChunk:     true,
	}
}

// Close implements io.Closer
func (s *moonshotStream) Close() error {
	return s.reader.Close()
}

// Next returns the next chunk in the stream
func (s *moonshotStream) Next() (*provider.StreamChunk, error) {
	for {
		if len(s.flushQueue) > 0 {
			chunk := s.flushQueue[0]
			s.flushQueue = s.flushQueue[1:]
			return chunk, nil
		}
		if s.err != nil {
			return nil, s.err
		}
		if s.done {
			return nil, io.EOF
		}

		event, err := s.parser.Next()
		if err != nil {
			if err == io.EOF {
				// TS flush() runs at the end of the stream whether or not a
				// [DONE] marker arrived: close open blocks, finalize tool
				// calls and enqueue the finish chunk.
				s.done = true
				s.flushQueue = s.buildFlushChunks()
				continue
			}
			s.err = err
			return nil, err
		}

		// TS parseJsonEventStream drops the [DONE] frame and keeps reading;
		// flush() runs at the end of the body (the io.EOF branch above).
		if streaming.IsStreamDone(event) {
			continue
		}

		if s.includeRawChunks {
			raw := streaming.RawChunkValue(event.Data)
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: raw})
		}

		var chunk moonshotStreamChunk
		// TS moonshotAIChatChunkSchema: invalid JSON or a schema mismatch is an
		// error part carrying a typed error (finish reason error); the error
		// envelope is routed below.
		msg, perr := providerutils.CheckChatChunk(event.Data, providerutils.ChatChunkShape{Kind: providerutils.ChunkKindMoonshot})
		if perr == nil {
			if derr := providerutils.UnmarshalChunk([]byte(event.Data), &chunk); derr != nil {
				msg, perr = providerutils.ChunkParseFailure(event.Data, derr)
			}
		}
		if perr != nil {
			s.finishReason = types.FinishReasonError
			s.rawFinishReason = "" // TS: finishReason = { unified: 'error', raw: undefined }
			errChunk := &provider.StreamChunk{Type: provider.ChunkTypeError, Text: msg, Err: perr}
			if len(s.flushQueue) > 0 {
				s.flushQueue = append(s.flushQueue, errChunk)
				continue
			}
			return errChunk, nil
		}

		// TS moonshotAIChatChunkSchema's data member is a z.object, which
		// strips an `error` key: a frame matching it is a data chunk.
		if chunk.Error != nil && moonshotChunkMatchesDataMember(event.Data) {
			chunk.Error = nil
		}
		if chunk.Error != nil {
			// TS: an error chunk sets the finish reason to error and enqueues
			// the error part; the stream keeps going and flush() finishes it.
			s.finishReason = types.FinishReasonError
			s.rawFinishReason = "" // TS: finishReason = { unified: 'error', raw: undefined }
			// P1-1c part 2: attach the structured StreamProviderError (TS
			// createMoonshotAIStreamError) so streamRetries/IsRetryable see the
			// real type/code/statusCode/isRetryable instead of generic inference.
			errChunk := &provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: chunk.Error.Message,
				Err:  newMoonshotStreamProviderErrorChunk(*chunk.Error, json.RawMessage(event.Data)),
			}
			if len(s.flushQueue) > 0 {
				s.flushQueue = append(s.flushQueue, errChunk)
				continue
			}
			return errChunk, nil
		}

		if s.isFirstChunk {
			s.isFirstChunk = false
			meta := &provider.ResponseMetadata{ID: chunk.ID, ModelID: chunk.Model}
			if chunk.Created != nil { // TS created != null: 0 is the epoch
				meta.Timestamp = moonshotCreatedTimestamp(*chunk.Created)
			}
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: meta})
		}

		if len(chunk.Usage) > 0 && string(chunk.Usage) != "null" {
			s.topLevelUsage = chunk.Usage
		}
		if chunk.Object != "" {
			s.responseObject = chunk.Object
		}

		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]

		if len(choice.Usage) > 0 && string(choice.Usage) != "null" {
			s.choiceUsage = choice.Usage
		}
		if choice.Index != nil {
			s.choiceIndex = choice.Index
		}
		if choice.FinishReason != nil { // TS != null: "" maps to other
			s.finishReason = providerutils.MapOpenAIFinishReason(*choice.FinishReason)
			s.rawFinishReason = *choice.FinishReason
		}
		if len(choice.Logprobs) > 0 && string(choice.Logprobs) != "null" {
			var lp moonshotLogprobsContent
			if err := jsonexact.Unmarshal(choice.Logprobs, &lp); err == nil {
				for _, item := range lp.Content {
					s.contentLogprobs = append(s.contentLogprobs, moonshotLogprobEntry(item))
				}
			}
		}

		delta := choice.Delta
		if delta.Role != "" {
			s.messageRole = delta.Role
		}

		if delta.ReasoningContent != "" {
			if !s.isActiveReasoning {
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-0"})
				s.isActiveReasoning = true
			}
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: "reasoning-0", Reasoning: delta.ReasoningContent})
		}

		if delta.Content != "" {
			if !s.isActiveText {
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "txt-0"})
				s.isActiveText = true
			}
			if s.isActiveReasoning {
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
				s.isActiveReasoning = false
			}
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeText, ID: "txt-0", Text: delta.Content})
		}

		if len(delta.ToolCalls) > 0 {
			if s.isActiveReasoning {
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
				s.isActiveReasoning = false
			}
			for i, tc := range delta.ToolCalls {
				// d53589a (TS moonshotai-chat-language-model.ts: `const
				// toolCallIndex = toolCallDelta.index ?? index`): when a delta
				// omits "index", TS derives it from the tool call's position
				// within THAT delta's tool_calls array -- it does not rely on
				// StreamingToolCallTracker's id/latest-call fallback for
				// Moonshot. This position is stable because Moonshot always
				// repeats every in-flight tool call at its original array
				// position on each continuation delta (see the
				// moonshotai-stream-indexless-tool-calls fixture: two calls
				// started together at positions 0/1 are continued together at
				// positions 0/1). Used for both toolCallTypes bookkeeping and
				// the tracker correlation key below.
				idx := i
				if tc.Index != nil {
					idx = *tc.Index
				}
				if tc.Type != "" {
					if s.toolCallTypes == nil {
						s.toolCallTypes = map[int]string{}
					}
					s.toolCallTypes[idx] = tc.Type
				}
				for _, tcc := range s.toolCallTracker.TrackWirePtr(&idx, tc.ID, tc.Function.Name, tc.Function.Arguments) {
					c := tcc
					s.flushQueue = append(s.flushQueue, &c)
				}
				if s.toolCallTracker.Failed() {
					// TS processDelta threw: the stream ends with the error
					// (no later part, tool call or finish).
					s.err = io.EOF
					break
				}
			}
		}

		if len(s.flushQueue) > 0 {
			continue
		}
		continue

	}
}

// moonshotChunkMatchesDataMember reports whether a stream frame with an
// `error` key also passes the data member of the chunk union. TS tries the
// data member first and its z.object strips the key, so `'error' in value`
// is false. The frame is checked without the key: the error member requires
// it, so the union then passes only through the data member.
func moonshotChunkMatchesDataMember(data string) bool {
	var fields map[string]json.RawMessage
	if jsonexact.Unmarshal([]byte(data), &fields) != nil {
		return false
	}
	if _, ok := fields["error"]; !ok {
		return false
	}
	delete(fields, "error")
	stripped, err := json.Marshal(fields)
	if err != nil {
		return false
	}
	return providerutils.ValidateChatChunk(stripped, providerutils.ChatChunkShape{Kind: providerutils.ChunkKindMoonshot}) == nil
}

// buildFlushChunks closes any open text/reasoning blocks, flushes accumulated
// tool calls, and builds the terminal finish chunk. Mirrors TS doStream's
// TransformStream flush() callback.
func (s *moonshotStream) buildFlushChunks() []*provider.StreamChunk {
	var chunks []*provider.StreamChunk

	if s.isActiveReasoning {
		chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
	}
	if s.isActiveText {
		chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "txt-0"})
	}
	for _, tcc := range s.toolCallTracker.Flush() {
		c := tcc
		chunks = append(chunks, &c)
	}

	finishReason := s.finishReason
	if finishReason == "" {
		// A clean end without the provider's completion signal is
		// interrupted (TS #23814).
		finishReason = types.FinishReasonInterrupted
	}

	usageRaw := s.topLevelUsage
	if len(usageRaw) == 0 {
		usageRaw = s.choiceUsage
	}
	usage, usageErr := ConvertMoonshotUsageRaw(usageRaw)
	if usageErr != nil {
		usage = types.Usage{}
	}

	finishChunk := &provider.StreamChunk{
		Type:             provider.ChunkTypeFinish,
		FinishReason:     finishReason,
		RawFinishReason:  s.rawFinishReason,
		Usage:            &usage,
		ProviderMetadata: s.buildProviderMetadata(),
	}
	chunks = append(chunks, finishChunk)
	return chunks
}

// buildProviderMetadata assembles the finish chunk's providerMetadata.moonshotai
// object. Always returns a non-nil `{"moonshotai": {...}}` payload, even when
// empty, matching TS's unconditional providerMetadata assignment.
func (s *moonshotStream) buildProviderMetadata() json.RawMessage {
	meta := map[string]json.RawMessage{}
	if len(s.contentLogprobs) > 0 {
		if b, err := jsonstr.Marshal(map[string]interface{}{"content": s.contentLogprobs}); err == nil {
			meta["logprobs"] = b
		}
	}
	if s.responseObject != "" {
		if b, err := jsonstr.Marshal(s.responseObject); err == nil {
			meta["responseObject"] = b
		}
	}
	if s.choiceIndex != nil {
		if b, err := jsonstr.Marshal(*s.choiceIndex); err == nil {
			meta["choiceIndex"] = b
		}
	}
	if s.messageRole != "" {
		if b, err := jsonstr.Marshal(s.messageRole); err == nil {
			meta["messageRole"] = b
		}
	}
	if len(s.toolCallTypes) > 0 {
		keys := make([]int, 0, len(s.toolCallTypes))
		for k := range s.toolCallTypes {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		types_ := make([]string, 0, len(keys))
		for _, k := range keys {
			types_ = append(types_, s.toolCallTypes[k])
		}
		if b, err := jsonstr.Marshal(types_); err == nil {
			meta["toolCallTypes"] = b
		}
	}
	if raw, ok := cacheWriteTokensByTTL(s.responseHeaders); ok {
		meta["cacheWriteTokens"] = raw
	}
	raw, _ := jsonstr.Marshal(map[string]interface{}{s.metaKey: meta})
	return raw
}

// cacheWriteTokensByTTL mirrors TS extractCacheWriteTokensByTtl: the cache
// write tokens split by TTL from Moonshot's usage response headers, as
// {"ttl5m": n, "ttl1h": n}. A missing or malformed header counts as 0 when the
// other is present; neither present yields no metadata.
func cacheWriteTokensByTTL(headers http.Header) (json.RawMessage, bool) {
	ttl5m, ok5m := tokenCountHeader(providerutils.FetchHeaderText(headers, "msh-usage-cache-write-tokens-5m"))
	ttl1h, ok1h := tokenCountHeader(providerutils.FetchHeaderText(headers, "msh-usage-cache-write-tokens-1h"))
	if !ok5m && !ok1h {
		return nil, false
	}
	if !ok5m {
		ttl5m = int64(0)
	}
	if !ok1h {
		ttl1h = int64(0)
	}
	raw, err := jsonstr.Marshal(map[string]interface{}{"ttl5m": ttl5m, "ttl1h": ttl1h})
	if err != nil {
		return nil, false
	}
	return raw, true
}

// tokenCountHeader is TS parseTokenCountHeader: only a (JS-trimmed) run of
// ASCII digits is a count, read as Number(value.trim()) (an int64 when it
// fits, else the float64 JS reads, such as 1e20).
func tokenCountHeader(value string) (interface{}, bool) {
	value = providerutils.JSTrim(value)
	if value == "" {
		return nil, false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return nil, false
		}
	}
	if n, err := strconv.ParseInt(value, 10, 64); err == nil {
		return n, true
	}
	f, _ := strconv.ParseFloat(value, 64) // a digit run beyond the double range is +Inf (JSON null)
	return f, true
}

// parseTokenCountHeader is tokenCountHeader for a count that fits an int64.
func parseTokenCountHeader(value string) (int64, bool) {
	v, ok := tokenCountHeader(value)
	n, isInt := v.(int64)
	return n, ok && isInt
}

// Err returns any error that occurred during streaming
func (s *moonshotStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

// moonshotCreatedTimestamp converts a response's `created` (unix seconds, TS z.number()) as
// TS createLanguageModelResponseMetadata does: new Date(created * 1000), so a
// fractional value keeps its milliseconds (truncated) and 0 is the epoch. A
// value outside the JS Date range is an Invalid Date in TS: no timestamp.
func moonshotCreatedTimestamp(created float64) time.Time {
	ms := created * 1000
	if math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > 8.64e15 {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms))
}
