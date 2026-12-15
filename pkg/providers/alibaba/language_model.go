package alibaba

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
)

// LanguageModel implements the provider.LanguageModel interface for Alibaba Qwen models
type LanguageModel struct {
	prov    *Provider
	modelID string
}

// NewLanguageModel creates a new Alibaba language model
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
	return "alibaba.chat"
}

// ModelID returns the model ID
func (m *LanguageModel) ModelID() string {
	return m.modelID
}

// SupportsTools returns whether the model supports tool calling
func (m *LanguageModel) SupportsTools() bool {
	return true // Qwen models support OpenAI-compatible tool calling
}

// SupportsStructuredOutput returns whether the model supports structured output
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return true // Qwen models support JSON mode
}

// SupportsImageInput returns whether the model accepts image inputs
func (m *LanguageModel) SupportsImageInput() bool {
	// Only qwen-vl-max supports image inputs
	return m.modelID == "qwen-vl-max"
}

// DoGenerate performs non-streaming text generation
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := prompt.RejectProviderReferenceFiles(opts.Prompt.Messages); err != nil {
		return nil, err
	}
	reqBody, warnings, err := m.buildRequestBodyChecked(opts, false)
	if err != nil {
		return nil, err
	}

	var response alibabaResponse
	resp, err := m.prov.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           http.MethodPost,
		Path:             "/chat/completions",
		Body:             reqBody,
		Headers:          opts.Headers,
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), providerutils.ResponseKindAlibaba),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}
	if len(response.Choices) == 0 {
		// TS doGenerate reads response.choices[0].message without a guard: an
		// empty choices array is a TypeError.
		return nil, errors.New("Cannot read properties of undefined (reading 'message')") //nolint:staticcheck // ST1005: TypeError text from TS
	}
	result := m.convertResponse(response)
	result.Warnings = append(warnings, result.Warnings...)
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Headers)
	// TS result.request.body: the request as sent.
	result.RawRequest = reqBody
	// TS response.body is the raw parsed JSON, not the schema-filtered value.
	if len(resp.Body) > 0 {
		result.RawResponse = providerutils.RawJSONBody(resp.Body)
	}
	// TS response: { ...getResponseMetadata(response), headers } with
	// createLanguageModelResponseMetadata (created != null: 0 is the epoch).
	result.ResponseMetadata = providerutils.BuildResponseMetadata(response.ID, response.Model, 0)
	if response.Created != nil {
		result.ResponseMetadata.Timestamp = alibabaCreatedTimestamp(*response.Created)
	}
	result.ResponseMetadata.Headers = result.ResponseHeaders
	return result, nil
}

// DoStream performs streaming text generation
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := prompt.RejectProviderReferenceFiles(opts.Prompt.Messages); err != nil {
		return nil, err
	}
	// Build request body with streaming enabled
	reqBody, warnings, err := m.buildRequestBodyChecked(opts, true)
	if err != nil {
		return nil, err
	}

	// Make streaming API request
	httpResp, err := m.prov.client.DoStream(ctx, internalhttp.Request{
		Method:  "POST",
		Path:    "/chat/completions",
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.handleError(err)
	}

	// Check for HTTP errors
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		// The error body is read with the shared 2 GiB limit (TS
		// readResponseWithSizeLimit in the failed-response handler).
		body, _ := fileutil.ReadResponseWithSizeLimit(httpResp, "", fileutil.DefaultMaxDownloadSize)
		httpResp.Body.Close() //nolint:errcheck
		return nil, chatStatusErrorFrom(internalhttp.StatusErrorFromRaw(httpResp, body))
	}

	// Create stream wrapper
	inner := newAlibabaStream(httpResp.Body, opts.IncludeRawChunks)
	inner.requestBody = reqBody
	inner.responseHeaders = providerutils.ExtractHeaders(httpResp.Header)
	return streaming.NewWarningsStream(inner, warnings), nil
}

// buildRequestBody builds the API request body
func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) map[string]interface{} {
	body, _ := m.buildRequestBodyWithWarnings(opts, stream)
	return body
}

func (m *LanguageModel) buildRequestBodyWithWarnings(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning) {
	body, warnings, _ := m.buildRequestBodyChecked(opts, stream)
	return body, warnings
}

// buildRequestBodyChecked builds the request body and returns the errors TS
// throws while converting the prompt (unsupported file parts).
func (m *LanguageModel) buildRequestBodyChecked(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning, error) {
	body := map[string]interface{}{
		"model": m.modelID,
	}
	if stream {
		body["stream"] = true
	}

	alibabaOpts, warnings := providerutils.ResolveOpenAICompatibleProviderOptions("alibaba", opts.ProviderOptions)
	warnings = append(warnings, providerutils.DeprecatedOpenAICompatibleOptionWarnings(alibabaOpts, map[string]string{
		"enable-thinking":     "enableThinking",
		"enable_thinking":     "enableThinking",
		"thinking-budget":     "thinkingBudget",
		"thinking_budget":     "thinkingBudget",
		"parallel-tool-calls": "parallelToolCalls",
		"parallel_tool_calls": "parallelToolCalls",
		"preserve-thinking":   "preserveThinking",
		"preserve_thinking":   "preserveThinking",
	})...)

	// Extract Alibaba-level cache control (applies to all message types).
	// When enabled, a CacheControlValidator enforces the 4-breakpoint limit and
	// accumulates warnings when the limit is exceeded.
	// Without it, markers come from each message's / part's own
	// providerOptions.alibaba.cacheControl, like TS.
	var validator *CacheControlValidator
	legacyCacheControl := false
	if cc, ok := alibabaOpts["cacheControl"]; ok && cc != nil {
		validator = NewCacheControlValidator()
		legacyCacheControl = true
	} else {
		validator = NewPartCacheControlValidator()
	}

	// Preserved thinking defaults to on for models that support it; an
	// explicit option always overrides. Unsupported models without an
	// explicit option omit the wire field entirely (TS: preserveThinking).
	var preserveThinkingValue *bool
	if v, ok := providerutils.OpenAICompatibleBoolOption(alibabaOpts, "preserveThinking", "preserve_thinking", "preserve-thinking"); ok {
		preserveThinkingValue = &v
	} else if supportsPreservedThinking(m.modelID) {
		v := true
		preserveThinkingValue = &v
	}
	preserveThinkingForConverter := preserveThinkingValue != nil && *preserveThinkingValue

	// JSON Schema output is only supported on a subset of models
	// (supportsJsonSchemaOutput). Elsewhere, JSON mode falls back to
	// json_object with the schema injected into the system message as a
	// plain-text instruction (TS: useJsonSchema/useJsonObject).
	useJsonSchema := false
	useJsonObject := false
	var responseSchema interface{}
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type == "json" {
		responseSchema = providerutils.ResponseFormatSchemaOrRaw(opts.ResponseFormat.Schema)
		useJsonSchema = responseSchema != nil && supportsJsonSchemaOutput(m.modelID)
		useJsonObject = !useJsonSchema
	}

	// Build the unified prompt (system message, if any, followed by the rest)
	// before conversion, matching TS's resolvedPrompt/convertToAlibabaChatMessages
	// split: JSON-mode injection happens on the LanguageModelV4Prompt, not on
	// the already-converted wire messages.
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
		// A text prompt is one user text message (the TS standardized
		// prompt); with a system prompt it used to be dropped.
		promptMessages = append(promptMessages, prompt.SimpleTextToMessages(opts.Prompt.Text)...)
	}

	if useJsonObject && responseSchema != nil {
		details := fmt.Sprintf(
			"Alibaba does not support JSON Schema output for model %s. "+
				"JSON Object mode is used instead. The schema was injected into the system message and will only be validated locally.",
			m.modelID,
		)
		warnings = append(warnings, types.Warning{
			Type:    "compatibility",
			Feature: "responseFormat JSON schema",
			Details: details,
			Message: details,
		})
	}
	if useJsonObject {
		// TS injects the instruction whenever JSON Object mode is used,
		// with or without a schema.
		promptMessages = providerutils.InjectJSONInstructionIntoMessagesSchema(promptMessages, responseSchema, providerutils.InjectJSONInstructionOptions{})
	}

	// Convert prompt to messages with optional cache control support
	var allMessages []map[string]interface{}

	if len(promptMessages) > 0 {
		if legacyCacheControl {
			// The legacy converter has no error result: a file part the model
			// cannot take was skipped and the request sent without it. The
			// converter that reports errors checks the same messages first
			// (round 116, class "dropped"); its output is not used here.
			if _, err := ConvertToAlibabaChatMessagesWithError(promptMessages, NewPartCacheControlValidator(), preserveThinkingForConverter); err != nil {
				return nil, nil, err
			}
			allMessages = append(allMessages,
				ConvertToAlibabaChatMessages(promptMessages, validator, preserveThinkingForConverter)...,
			)
		} else {
			converted, err := ConvertToAlibabaChatMessagesWithError(promptMessages, validator, preserveThinkingForConverter)
			if err != nil {
				return nil, nil, err
			}
			allMessages = append(allMessages, converted...)
		}
	}

	body["messages"] = allMessages

	// Add standard parameters
	if opts.MaxTokens != nil {
		body["max_tokens"] = *opts.MaxTokens
	}

	if opts.Temperature != nil {
		body["temperature"] = *opts.Temperature
	}

	if opts.TopP != nil {
		body["top_p"] = *opts.TopP
	}

	if opts.TopK != nil {
		body["top_k"] = *opts.TopK
	}

	// TS warns that frequencyPenalty is unsupported and does not send it.
	if opts.FrequencyPenalty != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "frequencyPenalty"})
	}

	if opts.PresencePenalty != nil {
		body["presence_penalty"] = *opts.PresencePenalty
	}

	if opts.StopSequences != nil { // TS != null: an empty array counts
		body["stop"] = opts.StopSequences
	}

	if opts.Seed != nil {
		body["seed"] = *opts.Seed
	}

	// Response format (structured output). useJsonSchema/useJsonObject were
	// resolved above (before message conversion) since useJsonObject also
	// controls whether the schema is injected into the system message.
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type == "json" {
		if useJsonSchema {
			name := opts.ResponseFormat.Name
			if name == "" {
				name = "response"
			}
			jsonSchema := map[string]interface{}{
				"schema": responseSchema,
				"name":   name,
			}
			if opts.ResponseFormat.Description != "" {
				jsonSchema["description"] = opts.ResponseFormat.Description
			}
			body["response_format"] = map[string]interface{}{
				"type":        "json_schema",
				"json_schema": jsonSchema,
			}
		} else {
			body["response_format"] = map[string]interface{}{
				"type": "json_object",
			}
		}
	}

	// Tools
	var toolWarnings []types.Warning
	if len(opts.Tools) > 0 {
		functionTools, dropped := tool.DropProviderDefinedTools(opts.Tools, nil)
		toolWarnings = dropped
		body["tools"] = tool.ToOpenAIFormat(functionTools)
		// TS prepareTools throws for an unknown tool choice type.
		if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
			return nil, nil, err
		}
		if opts.ToolChoice.Type != "" {
			body["tool_choice"] = tool.ConvertToolChoiceToOpenAI(opts.ToolChoice)
		}
	}

	// TS resolveAlibabaThinking: an explicit enableThinking / thinkingBudget
	// option decides on its own (the top-level reasoning is then ignored);
	// otherwise reasoning maps to enable_thinking / thinking_budget.
	// Budgets scale maxOutputTokens=16384 by 2/10/30/60/90/95%, clamped to
	// [1024, 16384]. provider-default omits both.
	enableThinking, hasEnableThinking := providerutils.OpenAICompatibleBoolOption(alibabaOpts, "enableThinking", "enable_thinking", "enable-thinking")
	thinkingBudget, hasThinkingBudget := providerutils.OpenAICompatibleIntOption(alibabaOpts, "thinkingBudget", "thinking_budget", "thinking-budget")
	if hasEnableThinking || hasThinkingBudget {
		if hasEnableThinking {
			body["enable_thinking"] = enableThinking
		}
		if hasThinkingBudget {
			body["thinking_budget"] = thinkingBudget
			// TS z.number().positive(): a fractional budget is sent as given.
			for _, key := range []string{"thinkingBudget", "thinking_budget", "thinking-budget"} {
				if f, ok := alibabaOpts[key].(float64); ok {
					if f != math.Trunc(f) {
						body["thinking_budget"] = f
					}
					break
				}
				if _, ok := alibabaOpts[key]; ok {
					break
				}
			}
		}
	} else if opts.Reasoning != nil {
		switch *opts.Reasoning {
		case types.ReasoningNone:
			body["enable_thinking"] = false
		case types.ReasoningMinimal:
			body["enable_thinking"] = true
			body["thinking_budget"] = 1024
		case types.ReasoningLow:
			body["enable_thinking"] = true
			body["thinking_budget"] = 1638
		case types.ReasoningMedium:
			body["enable_thinking"] = true
			body["thinking_budget"] = 4915
		case types.ReasoningHigh:
			body["enable_thinking"] = true
			body["thinking_budget"] = 9830
		case types.ReasoningXHigh:
			body["enable_thinking"] = true
			body["thinking_budget"] = 14746
		case types.ReasoningMax:
			body["enable_thinking"] = true
			body["thinking_budget"] = 15565
			// ReasoningDefault: omit
		}
	}

	providerutils.ApplyOpenAICompatibleCommonRequestOptions(body, alibabaOpts)

	// Parallel tool calls (TS sends it only when the request carries tools:
	// alibabaTools != null && parallelToolCalls !== undefined).
	if parallelToolCalls, ok := providerutils.OpenAICompatibleBoolOption(alibabaOpts, "parallelToolCalls", "parallel_tool_calls", "parallel-tool-calls"); ok && len(opts.Tools) > 0 {
		body["parallel_tool_calls"] = parallelToolCalls
	}

	// preserve_thinking is only sent when resolved to a concrete value (an
	// explicit option, or a supported model's default); unsupported models
	// without an explicit option omit the field so Alibaba applies its own
	// default (TS: preserveThinking != null ? {preserve_thinking} : {}).
	if preserveThinkingValue != nil {
		body["preserve_thinking"] = *preserveThinkingValue
	}

	// Streaming options (TS: includeUsage defaults to true)
	if stream && (m.prov.config.IncludeUsage == nil || *m.prov.config.IncludeUsage) {
		body["stream_options"] = map[string]interface{}{
			"include_usage": true,
		}
	}

	if validator != nil {
		warnings = append(warnings, validator.Warnings()...)
	}

	return body, append(warnings, toolWarnings...), nil
}

// convertResponse converts Alibaba API response to SDK format
func (m *LanguageModel) convertResponse(resp alibabaResponse) *types.GenerateResult {
	choice := resp.Choices[0]
	// TS convertAlibabaUsage: a missing or null usage object is the null
	// usage (unknown counts), not zero tokens.
	var usage types.Usage
	if resp.Usage != nil {
		usage = ConvertAlibabaUsage(*resp.Usage)
	}
	result := &types.GenerateResult{
		Text:            choice.Message.Content,
		FinishReason:    providerutils.MapOpenAIFinishReason(choice.FinishReason),
		RawFinishReason: choice.FinishReason,
		Usage:           usage,
		RawResponse:     resp,
	}
	if choice.Message.ReasoningContent != "" {
		result.Content = append(result.Content, types.ReasoningContent{Text: choice.Message.ReasoningContent})
	}

	// Add tool calls if present
	if len(choice.Message.ToolCalls) > 0 {
		result.ToolCalls = make([]types.ToolCall, len(choice.Message.ToolCalls))
		for i, tc := range choice.Message.ToolCalls {
			// The wire value is a JSON string holding the arguments' JSON text.
			rawArgs := providerutils.ToolArgumentsString(tc.Function.Arguments)
			var args map[string]interface{}
			malformed := false
			if providerutils.JSTrim(rawArgs) != "" {
				if err := jsonexact.Unmarshal([]byte(rawArgs), &args); err != nil {
					// Text that is not a JSON object stays in RawArguments only: an
					// empty map here would run the tool with {} (the streaming path
					// and the OpenAI provider leave Arguments nil, and core parses
					// RawArguments first and rejects it as an invalid tool call).
					args, malformed = nil, true
				}
			}
			if args == nil && !malformed {
				args = make(map[string]interface{})
			}
			id := tc.ID
			if id == "" {
				// Some Alibaba-compatible endpoints omit tool call IDs on
				// non-streaming responses; generate one rather than sending
				// an empty tool_call_id back on the next turn.
				id = streaming.GenerateID()
			}
			result.ToolCalls[i] = types.ToolCall{
				ID:           id,
				ToolName:     tc.Function.Name,
				Arguments:    args,
				RawArguments: rawArgs,
			}
		}
	}

	return result
}

// handleError converts errors to SDK error types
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
	if converted, ok := asChatStatusError(err); ok {
		return converted
	}
	// TS postJsonToApi / getFromApi let a transport failure (an abort, "Cannot
	// connect to API") propagate unchanged.
	return err
}

// alibabaResponse represents the response from Alibaba chat API
type alibabaResponse struct {
	ID                string          `json:"id"`
	Object            string          `json:"object"`
	Created           *float64        `json:"created"`
	Model             string          `json:"model"`
	SystemFingerprint string          `json:"system_fingerprint,omitempty"`
	Choices           []alibabaChoice `json:"choices"`
	Usage             *AlibabaUsage   `json:"usage"`
}

// alibabaChoice represents a choice in the chat response
type alibabaChoice struct {
	Index        int            `json:"index"`
	Message      alibabaMessage `json:"message"`
	FinishReason string         `json:"finish_reason"`
}

// alibabaMessage represents a message in the chat
type alibabaMessage struct {
	Role             string            `json:"role"`
	Content          string            `json:"content"`
	ReasoningContent string            `json:"reasoning_content,omitempty"`
	ToolCalls        []alibabaToolCall `json:"tool_calls,omitempty"`
}

// alibabaToolCall represents a tool call in the response
type alibabaToolCall struct {
	ID       string                  `json:"id"`
	Type     string                  `json:"type"`
	Function alibabaToolCallFunction `json:"function"`
}

// alibabaToolCallFunction represents a tool call function
type alibabaToolCallFunction struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// alibabaCreatedTimestamp converts a response's `created` (unix seconds, TS z.number()) as
// TS createLanguageModelResponseMetadata does: new Date(created * 1000), so a
// fractional value keeps its milliseconds (truncated) and 0 is the epoch. A
// value outside the JS Date range is an Invalid Date in TS: no timestamp.
func alibabaCreatedTimestamp(created float64) time.Time {
	ms := created * 1000
	if math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > 8.64e15 {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms))
}
