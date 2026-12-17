package xai

import (
	"context"
	"io"
	"net/http"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
)

// LanguageModel implements provider.LanguageModel for Grok models served
// through Google Vertex AI's MaaS OpenAI-compatible Chat Completions
// endpoint. Mirrors the language/chat model TS builds via
// `@ai-sdk/openai-compatible`'s createOpenAICompatible in
// google-vertex-xai-provider.ts (supportsStructuredOutputs: true,
// includeUsage: true, transformRequestBody stripping reasoning_effort,
// convertUsage splitting cache/reasoning tokens, supportedUrls for image/*).
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// SpecificationVersion returns the specification version.
func (m *LanguageModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider ID: TS createOpenAICompatible({name:
// 'googleVertex.xai'}) chat models report `${name}.chat`.
func (m *LanguageModel) Provider() string { return "googleVertex.xai.chat" }

// ModelID returns the model ID.
func (m *LanguageModel) ModelID() string { return m.modelID }

// SupportsTools reports tool-calling support (standard Chat Completions tools).
func (m *LanguageModel) SupportsTools() bool { return true }

// SupportsStructuredOutput reports json_schema structured-output support.
// Matches TS's `supportsStructuredOutputs: true` passed to
// createOpenAICompatible (unconditional, unlike e.g. Together AI's
// per-model allowlist).
func (m *LanguageModel) SupportsStructuredOutput() bool { return true }

// SupportsImageInput reports image input support. Matches TS's
// `supportedUrls: () => ({'image/*': [...]})`, which implies the endpoint
// accepts image content (message conversion always supports image_url parts;
// SupportedURLs below governs whether a raw URL can be sent directly instead
// of being downloaded).
func (m *LanguageModel) SupportsImageInput() bool { return true }

// SupportedURLs reports the URL patterns this model can receive directly
// without downloading, mirroring TS's `supportedUrls: () =>
// ({'image/*': [/^https?:\/\/.*$/]})` exactly.
func (m *LanguageModel) SupportedURLs() map[string][]string {
	return map[string][]string{
		"image/*": {`^https?://.*$`},
	}
}

// vertexXaiProviderKey is the provider key used to resolve file references
// (TS createOpenAICompatible name 'googleVertex.xai' -> 'googleVertex').
const vertexXaiProviderKey = "googleVertex"

// DoGenerate performs non-streaming text generation.
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchemaWithBigIntAndCycles(opts); err != nil {
		return nil, err
	}
	// No test can observe this guard today: the helper this path reaches already tests schema.IsNoneValue, so the body is the same with or without the guard (kept as defence).
	opts = providerutils.WithoutTypedNilSchemas(opts)
	// TS openai-compatible getArgs parses the openai-compatible,
	// openaiCompatible and googleVertex options before converting the
	// prompt (openai-compatible-chat-language-model.ts:229).
	if err := providerutils.ValidateOpenAICompatibleChatOptions(opts.ProviderOptions, "googleVertex"); err != nil {
		return nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsOpenAICompatible, vertexXaiProviderKey); err != nil {
		return nil, err
	}
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	warnings := m.checkUnsupportedOptions(opts)
	reqBody, bodyWarnings := m.buildRequestBodyWithWarnings(opts, false)
	warnings = append(bodyWarnings, warnings...)
	var response vertexXaiResponse
	resp, err := m.provider.mustClient().DoJSONResponse(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/chat/completions",
		Body:    reqBody,
		Headers: opts.Headers,
		// TS createJsonResponseHandler(openai-compatible chat response schema).
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), providerutils.ResponseKindOpenAICompatible),
	}, &streaming.OpenAICompatChatDecoder{Target: &response})
	if err != nil {
		return nil, m.handleError(err)
	}
	result := m.convertResponse(response)
	// TS openai-compatible doGenerate: content parts, reasoning, tool calls
	// (generated ids, raw arguments), metadata under "googleVertex".
	if err := streaming.ApplyOpenAICompatibleChatResponse(result, resp.Body, providerutils.ExtractHeaders(resp.Headers), vertexXaiProviderKey); err != nil {
		return nil, err
	}
	providerutils.ApplyWireUsageRaw(result, resp.Body)
	result.Warnings = append(warnings, result.Warnings...)
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Headers)
	result.RawRequest = reqBody
	if len(resp.Body) > 0 {
		result.RawResponse = providerutils.RawJSONBody(resp.Body)
	}
	return result, nil
}

// DoStream performs streaming text generation.
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchemaWithBigIntAndCycles(opts); err != nil {
		return nil, err
	}
	// No test can observe this guard today: the helper this path reaches already tests schema.IsNoneValue, so the body is the same with or without the guard (kept as defence).
	opts = providerutils.WithoutTypedNilSchemas(opts)
	// TS openai-compatible getArgs parses the openai-compatible,
	// openaiCompatible and googleVertex options before converting the
	// prompt (openai-compatible-chat-language-model.ts:229).
	if err := providerutils.ValidateOpenAICompatibleChatOptions(opts.ProviderOptions, "googleVertex"); err != nil {
		return nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsOpenAICompatible, vertexXaiProviderKey); err != nil {
		return nil, err
	}
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	warnings := m.checkUnsupportedOptions(opts)
	reqBody, bodyWarnings := m.buildRequestBodyWithWarnings(opts, true)
	warnings = append(bodyWarnings, warnings...)
	httpResp, err := m.provider.mustClient().DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/chat/completions",
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.handleError(err)
	}
	inner := newVertexXaiStream(httpResp.Body)
	inner.SetRequestBody(reqBody)
	inner.IncludeRawChunks = opts.IncludeRawChunks
	inner.HTTPResponseHeaders = providerutils.ExtractHeaders(httpResp.Header)
	return streaming.NewWarningsStream(inner, warnings), nil
}

// checkUnsupportedOptions returns warnings for options the Chat Completions
// API does not support. Mirrors the generic openai-compatible chat model's
// unconditional topK warning (e.g. pkg/providers/mistral's
// checkReasoningWarnings).
func (m *LanguageModel) checkUnsupportedOptions(opts *provider.GenerateOptions) []types.Warning {
	var warnings []types.Warning
	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}
	// TS openai-compatible prepareTools: provider-defined tools are dropped
	// with an unsupported warning.
	_, dropped := tool.DropProviderDefinedTools(opts.Tools, nil)
	return append(warnings, dropped...)
}

func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) map[string]interface{} {
	body, _ := m.buildRequestBodyWithWarnings(opts, stream)
	return body
}

func (m *LanguageModel) buildRequestBodyWithWarnings(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning) {
	body := map[string]interface{}{
		"model": m.modelID,
	}
	if stream {
		body["stream"] = true
		// includeUsage: true (TS createOpenAICompatible option) -- request
		// usage in the final streaming chunk.
		body["stream_options"] = map[string]interface{}{"include_usage": true}
	}
	var messageWarnings []types.Warning
	if opts.Prompt.IsMessages() {
		// A conversion error was already returned by ValidateOpenAIFileParts.
		body["messages"], messageWarnings, _ = prompt.ToOpenAIMessagesWithWarnings(opts.Prompt.Messages, prompt.ToOpenAIMessagesOptions{Provider: vertexXaiProviderKey, ReasoningKey: "reasoning_content", SpreadCompatMetadata: true, FileParts: prompt.FilePartsOpenAICompatible, StringifyBigIntAndCycles: true})
	} else if opts.Prompt.IsSimple() {
		body["messages"], messageWarnings, _ = prompt.ToOpenAIMessagesWithWarnings(prompt.SimpleTextToMessages(opts.Prompt.Text), prompt.ToOpenAIMessagesOptions{Provider: vertexXaiProviderKey, ReasoningKey: "reasoning_content", SpreadCompatMetadata: true, FileParts: prompt.FilePartsOpenAICompatible, StringifyBigIntAndCycles: true})
	}
	if opts.Prompt.System != "" {
		messages, _ := body["messages"].([]map[string]interface{})
		systemMsg := map[string]interface{}{
			"role":    "system",
			"content": opts.Prompt.System,
		}
		body["messages"] = append([]map[string]interface{}{systemMsg}, messages...)
	}
	if opts.MaxTokens != nil {
		body["max_tokens"] = *opts.MaxTokens
	}
	if opts.Temperature != nil {
		body["temperature"] = *opts.Temperature
	}
	if opts.TopP != nil {
		body["top_p"] = *opts.TopP
	}
	// TS sends stopSequences as given: an empty list is kept.
	if opts.StopSequences != nil {
		body["stop"] = opts.StopSequences
	}
	if len(opts.Tools) > 0 {
		functionTools, _ := tool.DropProviderDefinedTools(opts.Tools, nil)
		body["tools"] = tool.ToOpenAIFormat(functionTools)
		if opts.ToolChoice.Type != "" {
			body["tool_choice"] = tool.ConvertToolChoiceToOpenAI(opts.ToolChoice)
		}
	}
	// providerOptions.googleVertex: the chat option fields (user,
	// reasoningEffort, textVerbosity, strictJsonSchema) plus, as in TS
	// getArgs, every other key spread straight into the request body.
	compatibleOptions, warnings := providerutils.ResolveOpenAICompatibleProviderOptions("googleVertex", opts.ProviderOptions)
	warnings = append(warnings, applyDeprecatedXaiOptions(compatibleOptions, opts.ProviderOptions)...)
	// topK is warned about in checkUnsupportedOptions.
	_ = providerutils.ApplyOpenAICompatibleCallSettings(body, opts.FrequencyPenalty, opts.PresencePenalty, opts.Seed, nil, "googleVertex", opts.ProviderOptions)
	responseFormat, _ := providerutils.ChatResponseFormat(opts.ResponseFormat, providerutils.ChatResponseFormatOptions{
		StructuredOutputs:         true,
		StrictJSONSchema:          providerutils.BoolOption(compatibleOptions, "strictJsonSchema", true),
		WarnWhenSchemaUnsupported: true,
	})
	if responseFormat != nil {
		body["response_format"] = responseFormat
	}

	// reasoning_effort is applied here and then stripped below, mirroring TS
	// transformGoogleVertexXaiRequestBody exactly: Vertex's Grok MaaS
	// endpoint rejects the field even though xAI's own API and the generic
	// openai-compatible mapping both support it.
	providerutils.ApplyOpenAICompatibleCommonRequestOptions(body, compatibleOptions)
	if effort := reasoningEffortFromTopLevel(opts.Reasoning); effort != "" {
		if _, alreadySet := body["reasoning_effort"]; !alreadySet {
			body["reasoning_effort"] = effort
		}
	}

	return stripReasoningEffort(body), append(messageWarnings, warnings...)
}

// deprecatedXaiOptionKeys are the chat option fields that v0.5.2 read from
// providerOptions["xai"].
// The v0.5 spellings reasoning_effort, reasoning-effort, text_verbosity and
// text-verbosity are not read (TS strips them from the chat options).
var deprecatedXaiOptionKeys = []string{"user", "reasoningEffort", "textVerbosity"}

// applyDeprecatedXaiOptions keeps the Go-only providerOptions["xai"] key
// working for v0.5.2 callers. TS reads only googleVertex (and openaiCompatible),
// so the key is deprecated: its chat option fields fill in what those keys
// leave unset, other keys are not spread into the body, and a deprecated
// warning is returned.
func applyDeprecatedXaiOptions(compatibleOptions map[string]interface{}, providerOptions map[string]interface{}) []types.Warning {
	// Typed-option ruling: the deprecated namespace is read in its JSON form.
	xaiOptions, ok := providerutils.NormalizeOptionsJSON(providerOptions)["xai"].(map[string]interface{})
	if !ok {
		return nil
	}
	for _, key := range deprecatedXaiOptionKeys {
		if v, present := xaiOptions[key]; present {
			if _, set := compatibleOptions[key]; !set {
				compatibleOptions[key] = v
			}
		}
	}
	return []types.Warning{{
		Type:    "deprecated",
		Setting: "providerOptions key 'xai'",
		Feature: "providerOptions key 'xai'",
		Details: "Use 'googleVertex' instead.",
		Message: "Use 'googleVertex' instead.",
	}}
}

// reasoningEffortFromTopLevel maps the shared opts.Reasoning level to the
// Grok Chat API's "low"/"high" values (there is no "medium"; minimal/low/
// medium collapse to "low", high/xhigh collapse to "high", none omits the
// field), matching the reasoning-effort mapping the pre-removal
// pkg/providers/xai Chat Completions model used. The result is stripped by
// stripReasoningEffort regardless -- see buildRequestBody -- since Vertex
// rejects it either way; this mapping only matters if that Vertex-side
// restriction is ever lifted.
func reasoningEffortFromTopLevel(level *types.ReasoningLevel) string {
	if level == nil {
		return ""
	}
	switch *level {
	case types.ReasoningMinimal, types.ReasoningLow, types.ReasoningMedium:
		return "low"
	case types.ReasoningHigh, types.ReasoningXHigh, types.ReasoningMax:
		return "high"
	}
	return ""
}

// stripReasoningEffort removes the "reasoning_effort" field from the
// request body. Mirrors TS transformGoogleVertexXaiRequestBody.
func stripReasoningEffort(body map[string]interface{}) map[string]interface{} {
	delete(body, "reasoning_effort")
	return body
}

func (m *LanguageModel) convertResponse(response vertexXaiResponse) *types.GenerateResult {
	if len(response.Choices) == 0 {
		return &types.GenerateResult{
			Text:         "",
			FinishReason: types.FinishReasonOther,
			Usage:        convertVertexXaiUsage(response.Usage),
			RawResponse:  response,
		}
	}
	choice := response.Choices[0]
	result := &types.GenerateResult{
		Text:         choice.Message.Content,
		FinishReason: providerutils.MapOpenAIFinishReason(choice.FinishReason),
		Usage:        convertVertexXaiUsage(response.Usage),
		RawResponse:  response,
	}
	if len(choice.Message.ToolCalls) > 0 {
		result.ToolCalls = make([]types.ToolCall, len(choice.Message.ToolCalls))
		for i, tc := range choice.Message.ToolCalls {
			var args map[string]interface{}
			if tc.Function.Arguments != "" {
				_ = jsonexact.Unmarshal([]byte(tc.Function.Arguments), &args) //nolint:errcheck
			}
			result.ToolCalls[i] = types.ToolCall{
				ID:        tc.ID,
				ToolName:  tc.Function.Name,
				Arguments: args,
			}
		}
	}
	return result
}

func (m *LanguageModel) handleError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	if providerutils.IsInvalidJSONResponse(err) {
		return err // TS createJsonResponseHandler failure
	}
	return providererrors.NewProviderError(m.Provider(), 0, "", err.Error(), err)
}

// convertVertexXaiUsage mirrors TS convertGoogleVertexXaiUsage exactly:
// cache-read tokens are additional detail *within* prompt_tokens (noCache =
// promptTokens - cacheReadTokens, unconditionally -- no inclusive/exclusive
// branching), and reasoning tokens are *additional to* completion_tokens
// (outputTokens.total = completionTokens + reasoningTokens).
func convertVertexXaiUsage(u *vertexXaiUsage) types.Usage {
	if u == nil {
		// TS: usage == null leaves every count undefined.
		return types.Usage{}
	}
	usage := *u
	promptTokens := usage.PromptTokens
	completionTokens := usage.CompletionTokens
	var cacheReadTokens int64
	if usage.PromptTokensDetails != nil && usage.PromptTokensDetails.CachedTokens != nil {
		cacheReadTokens = *usage.PromptTokensDetails.CachedTokens
	}
	var reasoningTokens int64
	if usage.CompletionTokensDetails != nil && usage.CompletionTokensDetails.ReasoningTokens != nil {
		reasoningTokens = *usage.CompletionTokensDetails.ReasoningTokens
	}

	noCache := promptTokens - cacheReadTokens
	outputTotal := completionTokens + reasoningTokens
	totalTokens := promptTokens + outputTotal

	raw := map[string]interface{}{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
	}
	if usage.PromptTokensDetails != nil {
		raw["prompt_tokens_details"] = usage.PromptTokensDetails
	}
	if usage.CompletionTokensDetails != nil {
		raw["completion_tokens_details"] = usage.CompletionTokensDetails
	}

	return types.Usage{
		InputTokens: &promptTokens,
		InputDetails: &types.InputTokenDetails{
			NoCacheTokens:   &noCache,
			CacheReadTokens: &cacheReadTokens,
		},
		OutputTokens: &outputTotal,
		OutputDetails: &types.OutputTokenDetails{
			TextTokens:      &completionTokens,
			ReasoningTokens: &reasoningTokens,
		},
		TotalTokens: &totalTokens,
		Raw:         raw,
	}
}

// vertexXaiResponse is the Vertex MaaS Chat Completions response shape
// (standard OpenAI-compatible Chat Completions).
type vertexXaiResponse struct {
	ID      string  `json:"id"`
	Object  string  `json:"object"`
	Created float64 `json:"created"` // TS z.number()
	Model   string  `json:"model"`
	Choices []struct {
		Index        int    `json:"index"`
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role      string `json:"role"`
			Content   string `json:"content"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage *vertexXaiUsage `json:"usage"`
}

// vertexXaiUsage mirrors TS GoogleVertexXaiUsage.
type vertexXaiUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	PromptTokensDetails *struct {
		CachedTokens *int64 `json:"cached_tokens,omitempty"`
	} `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens *int64 `json:"reasoning_tokens,omitempty"`
	} `json:"completion_tokens_details,omitempty"`
}

// vertexXaiStream embeds the shared OpenAI-compatible SSE stream parser,
// adding a response-metadata peek at the first chunk (id/model/created),
// matching other embedders of streaming.OpenAICompatStream (e.g.
// pkg/providers/together).
type vertexXaiStream struct {
	*streaming.OpenAICompatStream
}

func newVertexXaiStream(reader io.ReadCloser) *vertexXaiStream {
	s := &vertexXaiStream{
		OpenAICompatStream: streaming.NewOpenAICompatStream(reader, providerutils.MapOpenAIFinishReason),
	}
	s.MetadataKey = vertexXaiProviderKey
	s.ConvertUsage = func(wire map[string]interface{}) *types.Usage {
		b, err := jsonstr.Marshal(wire)
		if err != nil {
			return nil
		}
		var u vertexXaiUsage
		// The wire keeps a fractional count exactly (TS usage.raw); the
		// z.number() counts truncate into the int fields.
		if providerutils.UnmarshalChunk(b, &u) != nil {
			return nil
		}
		converted := convertVertexXaiUsage(&u)
		// TS keeps the usage payload verbatim in usage.raw.
		converted.Raw = wire
		return &converted
	}
	return s
}
