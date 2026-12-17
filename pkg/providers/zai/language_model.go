package zai

import (
	"context"
	"io"
	stdhttp "net/http"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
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

// LanguageModel implements the provider.LanguageModel interface for Z.AI
// chat completions. TS builds ZaiChatLanguageModel on
// @ai-sdk/openai-compatible (OpenAICompatibleChatLanguageModel) with a
// transformRequestBody hook and finish-reason remapping; this mirrors that
// with its own request/response handling plus the shared OpenAICompatStream
// base for streaming (accumulate + flush tool calls, no per-delta
// emission), matching the fireworks/together/gmicloud Go providers.
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// NewLanguageModel creates a new Z.AI language model.
func NewLanguageModel(provider *Provider, modelID string) *LanguageModel {
	return &LanguageModel{provider: provider, modelID: modelID}
}

// SpecificationVersion returns the specification version.
func (m *LanguageModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *LanguageModel) Provider() string { return "zai.chat" }

// ModelID returns the model ID.
func (m *LanguageModel) ModelID() string { return m.modelID }

// SupportsTools returns whether the model supports tool calling.
func (m *LanguageModel) SupportsTools() bool { return true }

// SupportsStructuredOutput returns whether the model supports json_schema
// structured outputs. Z.AI's OpenAICompatibleChatLanguageModel configuration
// does not set supportsStructuredOutputs, so it defaults to false (JSON mode
// always falls back to {"type":"json_object"}).
func (m *LanguageModel) SupportsStructuredOutput() bool { return false }

// SupportsImageInput returns whether the model accepts image inputs.
func (m *LanguageModel) SupportsImageInput() bool { return false }

// SupportedURLs returns the URL patterns this model accepts directly without
// downloading first. Mirrors TS ZaiChatLanguageModel's supportedUrls
// override (image/* and video/* over https).
func (m *LanguageModel) SupportedURLs() map[string][]string {
	return map[string][]string{
		"image/*": {`^https?://.*$`},
		"video/*": {`^https?://.*$`},
	}
}

// DoGenerate performs non-streaming text generation.
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchemaWithBigIntAndCycles(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsOpenAICompatible, "zai"); err != nil {
		return nil, err
	}
	reqBody, warnings, err := m.buildRequestBody(opts, false)
	if err != nil {
		return nil, err
	}
	var response zaiResponse
	resp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           stdhttp.MethodPost,
		Path:             "/chat/completions",
		Body:             reqBody,
		Headers:          opts.Headers,
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), providerutils.ResponseKindOpenAICompatible),
	}, &streaming.OpenAICompatChatDecoder{Target: &response})
	if err != nil {
		return nil, m.handleError(err)
	}
	result := m.convertResponse(response)
	if err := streaming.ApplyOpenAICompatibleChatResponse(result, resp.Body, providerutils.ExtractHeaders(resp.Headers), "zai"); err != nil {
		return nil, err
	}
	providerutils.ApplyWireUsageRaw(result, resp.Body)
	result.Warnings = append(warnings, result.Warnings...)
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Headers)
	// TS result.request.body: the request as sent.
	result.RawRequest = reqBody
	// TS response.body is the raw parsed JSON, not the schema-filtered value.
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
	opts = providerutils.WithoutTypedNilSchemas(opts)
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsOpenAICompatible, "zai"); err != nil {
		return nil, err
	}
	reqBody, warnings, err := m.buildRequestBody(opts, true)
	if err != nil {
		return nil, err
	}
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  stdhttp.MethodPost,
		Path:    "/chat/completions",
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.handleError(err)
	}
	inner := newZaiStream(httpResp.Body)
	inner.SetRequestBody(reqBody)
	inner.IncludeRawChunks = opts.IncludeRawChunks
	inner.HTTPResponseHeaders = providerutils.ExtractHeaders(httpResp.Header)
	return streaming.NewWarningsStream(inner, warnings), nil
}

func isCustomReasoning(r *types.ReasoningLevel) bool {
	return r != nil && *r != types.ReasoningDefault
}

// buildRequestBody constructs the Z.AI chat completions request body. It
// mirrors TS ZaiChatLanguageModel.prepareCallOptions (frequencyPenalty /
// presencePenalty / seed dropped with warnings, toolChoice restricted to
// "auto") plus transformZaiRequestBody (doSample -> do_sample, thinking ->
// {type, clear_thinking}, toolStream -> tool_stream, requestId ->
// request_id, userId -> user_id).
func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning, error) {
	body := map[string]interface{}{
		"model": m.modelID,
	}
	if stream {
		body["stream"] = true
	}
	// AllowVideo: true -- zai wraps @ai-sdk/openai-compatible's
	// OpenAICompatibleChatLanguageModel in TS, which supports video_url
	// content parts (7dd9ec320c).
	toOpenAIMessagesOpts := prompt.ToOpenAIMessagesOptions{AllowVideo: true, Provider: "zai", ThoughtSignatureKey: "zai", ReasoningKey: "reasoning_content", SpreadCompatMetadata: true, FileParts: prompt.FilePartsOpenAICompatible, StringifyBigIntAndCycles: true}
	var messageWarnings []types.Warning
	var convErr error
	if opts.Prompt.IsMessages() {
		body["messages"], messageWarnings, convErr = prompt.ToOpenAIMessagesWithWarnings(opts.Prompt.Messages, toOpenAIMessagesOpts)
	} else if opts.Prompt.IsSimple() {
		body["messages"], messageWarnings, convErr = prompt.ToOpenAIMessagesWithWarnings(prompt.SimpleTextToMessages(opts.Prompt.Text), toOpenAIMessagesOpts)
	}
	if convErr != nil {
		return nil, nil, convErr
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
	if opts.StopSequences != nil { // TS != null: an empty array counts
		body["stop"] = opts.StopSequences
	}

	// zaiWarnings are TS prepareCallOptions' warnings; TS appends them AFTER
	// the shared chat model's own warnings (`[...result.warnings, ...warnings]`).
	var zaiWarnings []types.Warning

	// frequencyPenalty/presencePenalty/seed are never supported by Z.AI (TS
	// prepareCallOptions always strips them and warns when set).
	if opts.FrequencyPenalty != nil {
		zaiWarnings = append(zaiWarnings, types.Warning{Type: "unsupported", Feature: "frequencyPenalty"})
	}
	if opts.PresencePenalty != nil {
		zaiWarnings = append(zaiWarnings, types.Warning{Type: "unsupported", Feature: "presencePenalty"})
	}
	if opts.Seed != nil {
		zaiWarnings = append(zaiWarnings, types.Warning{Type: "unsupported", Feature: "seed"})
	}

	// toolChoice: Z.AI only supports automatic tool selection.
	// type "none" additionally drops the tool list entirely.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, nil, err
	}
	tools := opts.Tools
	toolChoice := opts.ToolChoice
	switch {
	case toolChoice.Type == types.ToolChoiceNone:
		tools = nil
		toolChoice = types.ToolChoice{}
	case toolChoice.Type != "" && toolChoice.Type != types.ToolChoiceAuto:
		zaiWarnings = append(zaiWarnings, types.Warning{
			Type:    "unsupported",
			Feature: "toolChoice " + string(toolChoice.Type),
			Details: "Z.AI currently supports only automatic tool selection.",
		})
		toolChoice = types.ToolChoice{}
	}
	var toolWarnings []types.Warning
	if len(tools) > 0 {
		// TS prepareTools: a provider-defined tool is dropped with an
		// `unsupported` warning instead of being sent as a function tool.
		functionTools, dropped := tool.DropProviderDefinedTools(tools, nil)
		toolWarnings = dropped
		body["tools"] = tool.ToOpenAIFormat(functionTools)
		// TS openai-compatible prepareTools: without tools there is no
		// tool_choice (generateText always passes one, auto by default).
		if toolChoice.Type != "" {
			body["tool_choice"] = tool.ConvertToolChoiceToOpenAI(toolChoice)
		}
	}

	compatibleOptions, resolveWarnings := providerutils.ResolveOpenAICompatibleProviderOptions("zai", opts.ProviderOptions)
	// Shared chat model order: option warnings, topK, responseFormat, tool
	// warnings; then the Z.AI wrapper's own.
	warnings := append(append([]types.Warning(nil), messageWarnings...), resolveWarnings...)
	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}

	responseFormat, formatWarnings := providerutils.ChatResponseFormat(opts.ResponseFormat, providerutils.ChatResponseFormatOptions{
		StructuredOutputs:         false,
		StrictJSONSchema:          providerutils.BoolOption(compatibleOptions, "strictJsonSchema", true),
		WarnWhenSchemaUnsupported: true,
	})
	if responseFormat != nil {
		body["response_format"] = responseFormat
	}
	warnings = append(warnings, formatWarnings...)
	warnings = append(warnings, toolWarnings...)
	warnings = append(warnings, zaiWarnings...)

	// Map top-level Reasoning to reasoning_effort when the caller hasn't set
	// providerOptions.zai.reasoningEffort explicitly.
	if isCustomReasoning(opts.Reasoning) {
		body["reasoning_effort"] = string(*opts.Reasoning)
	}
	if reasoningEffort, ok := providerutils.OpenAICompatibleReasoningEffortOption(compatibleOptions); ok {
		body["reasoning_effort"] = reasoningEffort
	}
	// TS transformZaiRequestBody drops user and verbosity (providerOptions
	// user and textVerbosity), so neither is sent.

	// TS zaiOptions come from providerOptions.zai only (parseProviderOptions
	// with provider "zai"); the deprecated openai-compatible keys feed just
	// the shared reasoningEffort / user / textVerbosity options above.
	zaiOnly, _ := providerutils.NormalizeProviderOptionsObject(opts.ProviderOptions["zai"])
	zaiOpts, err := decodeZaiOptions(zaiOnly)
	if err != nil {
		return nil, nil, err
	}
	if zaiOpts.doSample != nil {
		body["do_sample"] = *zaiOpts.doSample
	}
	if zaiOpts.thinking != nil {
		thinkingBody := map[string]interface{}{}
		if zaiOpts.thinking.typ != "" {
			thinkingBody["type"] = zaiOpts.thinking.typ
		}
		if zaiOpts.thinking.clearThinking != nil {
			thinkingBody["clear_thinking"] = *zaiOpts.thinking.clearThinking
		}
		// TS `thinking !== undefined && { thinking: {...} }`: an empty
		// thinking object is forwarded as {}.
		body["thinking"] = thinkingBody
	}
	if zaiOpts.toolStream != nil {
		body["tool_stream"] = *zaiOpts.toolStream
	}
	if zaiOpts.requestID != "" {
		body["request_id"] = zaiOpts.requestID
	}
	if zaiOpts.userID != "" {
		body["user_id"] = zaiOpts.userID
	}

	return body, warnings, nil
}

// convertResponse maps the Z.AI finish reason and usage. Everything else
// (text and thinking parts, reasoning, tool calls, response metadata) comes
// from streaming.ApplyOpenAICompatibleChatResponse, the one source of truth
// for the shared TS openai-compatible doGenerate.
func (m *LanguageModel) convertResponse(response zaiResponse) *types.GenerateResult {
	if len(response.Choices) == 0 {
		return &types.GenerateResult{FinishReason: types.FinishReasonOther}
	}
	choice := response.Choices[0]
	return &types.GenerateResult{
		FinishReason:    mapZaiFinishReason(choice.FinishReason),
		RawFinishReason: choice.FinishReason,
		Usage:           convertZaiUsagePtr(response.Usage),
	}
}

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
	if parsed := parseZaiProviderError(err); parsed != nil {
		return parsed
	}
	message := err.Error()
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		// TS createJsonErrorResponseHandler: an empty body, or one that does
		// not parse (secureJsonParse) or match the error schema, gives the
		// response status text.
		// (the server reason phrase).
		if text, fromResponse := statusErr.HTTPStatusText(); fromResponse || text != "" {
			message = text
		}
	}
	// The status code, response headers, body and data come from the HTTP
	// cause (TS APICallError), so retries honor retry-after headers.
	pe := providererrors.NewProviderErrorFromResponse("zai", 0, "", message, err)
	pe.Data = nil // TS: no data for a body that does not match the error schema
	return pe
}

// mapZaiFinishReason remaps Z.AI-specific raw finish_reason strings that the
// shared providerutils.MapOpenAIFinishReason does not know about, falling
// back to it for everything else. Ported from TS mapZaiFinishReason in
// zai-chat-language-model.ts, which is applied only by ZaiChatLanguageModel
// on top of its OpenAICompatibleChatLanguageModel base — not shared with any
// other openai-compatible provider.
func mapZaiFinishReason(raw string) types.FinishReason {
	switch raw {
	case "sensitive":
		return types.FinishReasonContentFilter
	case "model_context_window_exceeded":
		return types.FinishReasonLength
	case "network_error":
		return types.FinishReasonError
	default:
		return providerutils.MapOpenAIFinishReason(raw)
	}
}

// convertZaiUsagePtr is TS convert usage of a possibly missing wire usage: an
// absent or null usage object yields the null usage (unknown token counts),
// not zero tokens.
func convertZaiUsagePtr(usage *zaiUsage) types.Usage {
	if usage == nil {
		return types.Usage{}
	}
	return convertZaiUsage(*usage)
}

func convertZaiUsage(usage zaiUsage) types.Usage {
	promptTokens := int64(usage.PromptTokens)
	completionTokens := int64(usage.CompletionTokens)
	totalTokens := promptTokens + completionTokens // TS core: input total + output total
	result := types.Usage{
		InputTokens:  &promptTokens,
		OutputTokens: &completionTokens,
		TotalTokens:  &totalTokens,
	}
	var read, write *int
	if usage.PromptTokensDetails != nil {
		read = usage.PromptTokensDetails.CachedTokens
		write = usage.PromptTokensDetails.CacheWriteTokens
	}

	result.InputDetails = providerutils.OpenAIChatInputTokenDetails(promptTokens, read, write)
	var reasoningTokens int64
	if usage.CompletionTokensDetails != nil && usage.CompletionTokensDetails.ReasoningTokens != nil {
		reasoningTokens = int64(*usage.CompletionTokensDetails.ReasoningTokens)
	}
	{
		textTokens := completionTokens - reasoningTokens
		if textTokens < 0 {
			textTokens = 0
		}
		result.OutputDetails = &types.OutputTokenDetails{
			TextTokens:      &textTokens,
			ReasoningTokens: &reasoningTokens,
		}
	}
	result.Raw = map[string]interface{}{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"total_tokens":      usage.TotalTokens,
	}
	return result
}

type zaiResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *zaiUsage `json:"usage"`
}

type zaiUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails *struct {
		CachedTokens     *int `json:"cached_tokens,omitempty"`
		CacheWriteTokens *int `json:"cache_write_tokens,omitempty"`
	} `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens *int `json:"reasoning_tokens,omitempty"`
	} `json:"completion_tokens_details,omitempty"`
}

type zaiStream struct {
	*streaming.OpenAICompatStream
}

// newZaiStream wraps the shared OpenAICompatStream, adding Z.AI's
// reasoning_content delta extraction and a one-shot response-metadata chunk
// derived from the first SSE event (id/model/created), matching the
// together/gmicloud Go providers. Finish-reason mapping goes through
// mapZaiFinishReason (Z.AI's "sensitive"/"model_context_window_exceeded"/
// "network_error" overrides layered on the shared
// providerutils.MapOpenAIFinishReason), which the stream base calls
// automatically at finish. This mirrors TS's ZaiChatLanguageModel, which
// applies mapZaiFinishReason as a post-processing step on top of
// OpenAICompatibleChatLanguageModel rather than baking it into the shared
// mapper, so other openai-compatible providers are unaffected.
func newZaiStream(reader io.ReadCloser) *zaiStream {
	s := &zaiStream{
		OpenAICompatStream: streaming.NewOpenAICompatStream(reader, mapZaiFinishReason),
	}
	s.MetadataKey = "zai"
	s.ChunkErrorKind = providerutils.ChunkErrorZai
	s.OnReasoningDelta = func(eventBytes []byte) (string, bool) {
		var chunk struct {
			Choices []struct {
				Delta struct {
					ReasoningContent string `json:"reasoning_content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := jsonexact.Unmarshal(eventBytes, &chunk); err != nil || len(chunk.Choices) == 0 {
			return "", false
		}
		rc := chunk.Choices[0].Delta.ReasoningContent
		return rc, rc != ""
	}
	return s
}
