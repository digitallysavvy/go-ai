package cohere

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// LanguageModel implements the provider.LanguageModel interface for Cohere
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// NewLanguageModel creates a new Cohere language model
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
	return "cohere.chat"
}

// ModelID returns the model ID
func (m *LanguageModel) ModelID() string {
	return m.modelID
}

// SupportsTools returns whether the model supports tool calling
func (m *LanguageModel) SupportsTools() bool {
	return true
}

// SupportsStructuredOutput returns whether the model supports structured output
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return true
}

// SupportsImageInput returns whether the model accepts image inputs
func (m *LanguageModel) SupportsImageInput() bool {
	return true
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
	// Typed-option ruling: read Go-typed option literals in their JSON form.
	if opts != nil && opts.ProviderOptions != nil {
		normalized := *opts
		optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(opts.ProviderOptions)
		if optsErr1 != nil {
			return nil, optsErr1
		}
		normalized.ProviderOptions = optsChecked1
		opts = &normalized
	}
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := prompt.RejectProviderReferenceFiles(opts.Prompt.Messages); err != nil {
		return nil, err
	}
	// TS cohere prepareTools throws for an unknown tool choice type.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	reqBody, warnings, err := m.buildRequestBodyWithWarnings(opts)
	if err != nil {
		return nil, m.handleError(err)
	}
	var response cohereV2Response
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/chat",
		Body:    reqBody,
		Headers: opts.Headers,
		// TS createJsonResponseHandler(cohereChatResponseSchema).
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), providerutils.ResponseKindCohere),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}
	result, err := m.convertV2Response(response)
	if err != nil {
		return nil, err
	}
	result.RawRequest = reqBody
	result.Warnings = append(warnings, result.Warnings...)
	// TS 73400b299d: response { id: id ?? generation_id, headers } (no
	// timestamp/model id); v2 returns `id`, generation_id is the v1 field.
	result.ResponseHeaders = providerutils.ExtractHeaders(httpResp.Headers)
	// TS response.body is the raw parsed JSON, not the schema-filtered value.
	if len(httpResp.Body) > 0 {
		result.RawResponse = providerutils.RawJSONBody(httpResp.Body)
	}
	responseID := response.GenerationID
	if response.ID != nil {
		responseID = *response.ID
	}
	result.ResponseMetadata = &types.ResponseMetadata{ID: responseID, Headers: result.ResponseHeaders}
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
	// Typed-option ruling: read Go-typed option literals in their JSON form.
	if opts != nil && opts.ProviderOptions != nil {
		normalized := *opts
		optsChecked2, optsErr2 := providerutils.NormalizeOptionsJSONChecked(opts.ProviderOptions)
		if optsErr2 != nil {
			return nil, optsErr2
		}
		normalized.ProviderOptions = optsChecked2
		opts = &normalized
	}
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := prompt.RejectProviderReferenceFiles(opts.Prompt.Messages); err != nil {
		return nil, err
	}
	// TS cohere prepareTools throws for an unknown tool choice type.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	reqBody, warnings, err := m.buildRequestBodyWithWarnings(opts)
	if err != nil {
		return nil, m.handleError(err)
	}
	reqBody["stream"] = true
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/chat",
		Body:    reqBody,
		Headers: opts.Headers,
	})
	if err != nil {
		return nil, m.handleError(err)
	}
	inner := newCohereV2Stream(httpResp.Body)
	inner.generateID = m.provider.config.GenerateID
	inner.requestBody = reqBody
	inner.includeRawChunks = opts.IncludeRawChunks
	return providerutils.WithResponseMetadata(streaming.NewWarningsStream(inner, warnings), httpResp.Header, m.ModelID()), nil
}

// buildRequestBody builds the Cohere v2 chat request body without warnings.
// Kept for callers (and tests) that don't need the warning slice.
func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions) (map[string]interface{}, error) {
	body, _, err := m.buildRequestBodyWithWarnings(opts)
	return body, err
}

// buildRequestBodyWithWarnings builds the Cohere v2 chat request body,
// mirroring TS CohereChatLanguageModel.getArgs: standardized settings
// (frequency_penalty, presence_penalty, p, k, seed, stop_sequences),
// response_format (json mode), tools/tool_choice, and thinking.
func (m *LanguageModel) buildRequestBodyWithWarnings(opts *provider.GenerateOptions) (map[string]interface{}, []types.Warning, error) {
	// TS parseProviderOptions: an invalid provider option fails the call.
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, nil, err
	}
	body := map[string]interface{}{"model": m.modelID}
	var messages []map[string]interface{}
	var documents []map[string]interface{}
	var messageWarnings []types.Warning
	if opts.Prompt.System != "" {
		messages = append(messages, map[string]interface{}{
			"role":    "system",
			"content": opts.Prompt.System,
		})
	}
	if opts.Prompt.IsSimple() {
		messages = append(messages, map[string]interface{}{
			"role":    "user",
			"content": opts.Prompt.Text,
		})
	} else if opts.Prompt.IsMessages() {
		cohereMsgs, cohereDocs, convWarnings, err := m.toCohereMessages(opts.Prompt.Messages)
		if err != nil {
			return nil, nil, err
		}
		messageWarnings = convWarnings
		messages = append(messages, cohereMsgs...)
		documents = append(documents, cohereDocs...)
	}
	body["messages"] = messages
	if len(documents) > 0 {
		body["documents"] = documents
	}

	// standardized settings:
	if opts.FrequencyPenalty != nil {
		body["frequency_penalty"] = *opts.FrequencyPenalty
	}
	if opts.PresencePenalty != nil {
		body["presence_penalty"] = *opts.PresencePenalty
	}
	if opts.MaxTokens != nil {
		body["max_tokens"] = *opts.MaxTokens
	}
	if opts.Temperature != nil {
		body["temperature"] = *opts.Temperature
	}
	if opts.TopP != nil {
		body["p"] = *opts.TopP
	}
	if opts.TopK != nil {
		body["k"] = *opts.TopK
	}
	if opts.Seed != nil {
		body["seed"] = *opts.Seed
	}
	// TS stop_sequences: stopSequences -- an empty array is sent as is.
	if opts.StopSequences != nil {
		body["stop_sequences"] = opts.StopSequences
	}

	// response format:
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type == "json" {
		responseFormat := map[string]interface{}{"type": "json_object"}
		if opts.ResponseFormat.Schema != nil {
			responseFormat["json_schema"] = opts.ResponseFormat.Schema
		}
		body["response_format"] = responseFormat
	}

	// tools:
	cohereTools, cohereToolChoice, toolWarnings := prepareCohereTools(opts.Tools, opts.ToolChoice, opts.ToolChoice.Type != "")
	warnings := append([]types.Warning(nil), messageWarnings...)
	warnings = append(warnings, toolWarnings...)
	if cohereTools != nil {
		body["tools"] = cohereTools
	}
	if cohereToolChoice != nil {
		body["tool_choice"] = cohereToolChoice
	}

	// reasoning:
	if thinking := m.resolveThinking(opts); thinking != nil {
		body["thinking"] = thinking
	}

	return body, warnings, nil
}

func (m *LanguageModel) toCohereMessages(src []types.Message) ([]map[string]interface{}, []map[string]interface{}, []types.Warning, error) {
	if err := providerutils.CheckToolPartsEncodable(src); err != nil {
		return nil, nil, nil, err
	}
	var warnings []types.Warning
	out := make([]map[string]interface{}, 0, len(src))
	documents := []map[string]interface{}{}
	for _, msg := range src {
		if msg.Role != types.RoleUser {
			// AssistantToolCallContentMode: Omit -- Cohere's own TS converter
			// (convert-to-cohere-chat-prompt.ts) sets
			// `content: toolCalls.length > 0 ? undefined : text`, leaving the
			// "content" key out entirely whenever any tool call is present.
			converted, convWarnings, convErr := prompt.ToOpenAIMessagesWithWarnings([]types.Message{msg}, prompt.ToOpenAIMessagesOptions{
				AssistantToolCallContentMode: prompt.AssistantToolCallContentOmit,
			})
			if convErr != nil {
				return nil, nil, nil, convErr
			}
			warnings = append(warnings, convWarnings...)
			out = append(out, converted...)
			continue
		}
		content := make([]map[string]interface{}, 0, len(msg.Content))
		hasImage := false
		for _, part := range msg.Content {
			switch p := part.(type) {
			case types.TextContent:
				if p.Text != "" {
					content = append(content, map[string]interface{}{"type": "text", "text": p.Text})
				}
			case types.ImageContent:
				normalized, err := prompt.NormalizeImageContent(p)
				if err != nil {
					return nil, nil, nil, err
				}
				url, err := fileDataToImageURL(normalized)
				if err != nil {
					return nil, nil, nil, err
				}
				img := map[string]interface{}{"url": url}
				detail, err := cohereImageDetail(normalized.ProviderOptions)
				if err != nil {
					return nil, nil, nil, err
				}
				if detail != "" {
					img["detail"] = detail
				}
				content = append(content, map[string]interface{}{"type": "image_url", "image_url": img})
				hasImage = true
			case types.FileContent:
				normalized, err := prompt.NormalizeFileContent(p)
				if err != nil {
					return nil, nil, nil, err
				}
				// TS getTopLevelMediaType(mediaType) === 'image': the text
				// before the first slash, not a prefix match.
				if cohereTopLevelMediaType(normalized.FileData.MediaType) == "image" {
					url, err := fileDataToImageURL(normalized)
					if err != nil {
						return nil, nil, nil, err
					}
					img := map[string]interface{}{"url": url}
					detail, err := cohereImageDetail(normalized.ProviderOptions)
					if err != nil {
						return nil, nil, nil, err
					}
					if detail != "" {
						img["detail"] = detail
					}
					content = append(content, map[string]interface{}{"type": "image_url", "image_url": img})
					hasImage = true
				} else {
					text, err := cohereDocumentText(normalized)
					if err != nil {
						return nil, nil, nil, err
					}
					document := map[string]interface{}{
						"data": map[string]interface{}{"text": text},
					}
					if normalized.Filename != "" {
						document["data"].(map[string]interface{})["title"] = normalized.Filename
					}
					documents = append(documents, document)
				}
			}
		}
		if hasImage {
			out = append(out, map[string]interface{}{"role": "user", "content": content})
			continue
		}
		var b strings.Builder
		for _, c := range content {
			if c["type"] == "text" {
				if text, ok := c["text"].(string); ok {
					b.WriteString(text)
				}
			}
		}
		out = append(out, map[string]interface{}{"role": "user", "content": b.String()})
	}
	return out, documents, warnings, nil
}

// cohereTopLevelMediaType mirrors TS getTopLevelMediaType: the media type up
// to its first slash (the whole value when there is none).
func cohereTopLevelMediaType(mediaType string) string {
	if idx := strings.Index(mediaType, "/"); idx >= 0 {
		return mediaType[:idx]
	}
	return mediaType
}

func fileDataToImageURL(file types.FileContent) (string, error) {
	switch file.FileData.Type {
	case types.FileDataTypeURL:
		return file.FileData.URL, nil
	case types.FileDataTypeData:
		media := file.FileData.MediaType
		if media == "" {
			media = "image/jpeg"
		}
		// TS buildImageUrl: resolveFullMediaType sniffs a bare or wildcard
		// type (image, image/*) from the inline bytes.
		// TS convertToBase64(part.data.data): a base64 string payload
		// (DataString) is embedded as is; detection decodes only its sniffed
		// prefix.
		payload, sniff, sniffString := base64.StdEncoding.EncodeToString(file.FileData.Data), file.FileData.Data, ""
		if len(file.FileData.Data) == 0 && file.FileData.DataString != "" {
			payload = file.FileData.DataString
			sniffString = file.FileData.DataString
		}
		media, err := cohereResolveFullMediaType(media, sniff, sniffString)
		if err != nil {
			return "", err
		}
		return "data:" + media + ";base64," + payload, nil
	case types.FileDataTypeReference:
		return "", &providererrors.UnsupportedFunctionalityError{Functionality: "image file parts with provider references"}
	default:
		return "", &providererrors.UnsupportedFunctionalityError{Functionality: "image file parts with text data"}
	}
}

// cohereImagePartOptionsSchema mirrors cohereImagePartProviderOptions.
var cohereImagePartOptionsSchema = providerutils.OptionSchema{"detail": providerutils.OptEnum("auto", "low", "high")}

func cohereDocumentText(file types.FileContent) (string, error) {
	switch file.FileData.Type {
	case types.FileDataTypeText:
		return file.FileData.Text, nil
	case types.FileDataTypeData:
		// TS 7a93864932: a string payload is base64 (convertBase64ToUint8Array,
		// which throws on invalid input), then TextDecoder-decoded like bytes.
		if file.FileData.DataString != "" {
			data, err := fileutil.ConvertBase64ToBytes(file.FileData.DataString)
			if err != nil {
				return "", err
			}
			return prompt.DecodeUTF8Text(data), nil
		}
		return prompt.DecodeUTF8Text(file.FileData.Data), nil
	case types.FileDataTypeURL:
		return "", &providererrors.UnsupportedFunctionalityError{
			Functionality: "File URL data",
			Message:       "URLs should be downloaded by the AI SDK and not reach this point. This indicates a configuration issue.",
		}
	case types.FileDataTypeReference:
		return "", &providererrors.UnsupportedFunctionalityError{Functionality: "file parts with provider references"}
	default:
		return "", providererrors.NewValidationError("messages[].content[].file", "unsupported file data type for cohere", nil)
	}
}

// cohereImageDetail parses providerOptions.cohere on an image part (TS
// parseProviderOptions with cohereImagePartProviderOptions): an invalid
// detail is an InvalidArgumentError.
func cohereImageDetail(providerOptions map[string]interface{}) (string, error) {
	parsed, err := providerutils.ParseProviderOptions("cohere", providerOptions, cohereImagePartOptionsSchema)
	if err != nil {
		return "", err
	}
	detail, _ := parsed["detail"].(string)
	return detail, nil
}

func (m *LanguageModel) resolveThinking(opts *provider.GenerateOptions) map[string]interface{} {
	// providerOptions.cohere.thinking takes precedence over top-level
	// Reasoning (TS resolveCohereThinking: `if (cohereOptions.thinking) { ... }`).
	if cohereOpts, ok := opts.ProviderOptions["cohere"].(map[string]interface{}); ok {
		if thinkingRaw, present := cohereOpts["thinking"]; present && thinkingRaw != nil {
			if thinkingMap, ok := thinkingRaw.(map[string]interface{}); ok {
				thinkingType := "enabled"
				if t, ok := thinkingMap["type"].(string); ok && t != "" {
					thinkingType = t
				}
				result := map[string]interface{}{"type": thinkingType}
				if tb, ok := thinkingMap["tokenBudget"]; ok && tb != nil {
					result["token_budget"] = tb
				}
				return result
			}
		}
	}

	if opts.Reasoning == nil {
		return nil
	}
	switch *opts.Reasoning {
	case types.ReasoningNone:
		return map[string]interface{}{"type": "disabled"}
	case types.ReasoningMinimal:
		return map[string]interface{}{"type": "enabled", "token_budget": 1024}
	case types.ReasoningLow:
		return map[string]interface{}{"type": "enabled", "token_budget": 3277}
	case types.ReasoningMedium:
		return map[string]interface{}{"type": "enabled", "token_budget": 9830}
	case types.ReasoningHigh:
		return map[string]interface{}{"type": "enabled", "token_budget": 19661}
	case types.ReasoningXHigh:
		return map[string]interface{}{"type": "enabled", "token_budget": 29491}
	case types.ReasoningMax:
		return map[string]interface{}{"type": "enabled", "token_budget": 31130}
	default:
		return nil
	}
}

// convertCohereUsage decodes a raw Cohere v2 usage object into SDK usage
// format, matching TS convertCohereUsage (cohere/src/convert-cohere-usage.ts,
// 3aad18a417): only `tokens` gives token counts (billed_units is kept in Raw
// only); input and output stay unset when tokens or its fields are missing
// or null; noCache subtracts cached_tokens only when both are present. Raw
// preserves the complete usage object.
func convertCohereUsage(raw json.RawMessage) types.Usage {
	if len(raw) == 0 || string(raw) == "null" {
		return types.Usage{}
	}

	var usage struct {
		// TS z.number().nullish(): a fractional count parses (Go keeps the
		// integer part).
		Tokens *struct {
			InputTokens  *float64 `json:"input_tokens"`
			OutputTokens *float64 `json:"output_tokens"`
		} `json:"tokens"`
		CachedTokens *float64 `json:"cached_tokens"`
	}
	if err := jsonexact.Unmarshal(raw, &usage); err != nil {
		return types.Usage{}
	}

	var rawMap map[string]interface{}
	_ = jsonexact.Unmarshal(raw, &rawMap)

	var inputTokens, outputTokens, totalTokens, cacheRead, noCache *int64
	if usage.Tokens != nil {
		if usage.Tokens.InputTokens != nil {
			v := int64(*usage.Tokens.InputTokens)
			inputTokens = &v
		}
		if usage.Tokens.OutputTokens != nil {
			v := int64(*usage.Tokens.OutputTokens)
			outputTokens = &v
		}
	}
	if usage.CachedTokens != nil {
		v := int64(*usage.CachedTokens)
		cacheRead = &v
	}
	noCache = inputTokens
	if inputTokens != nil && cacheRead != nil {
		v := *inputTokens - *cacheRead
		noCache = &v
	}
	// TS core addTokenCounts: unset only when both sides are unset.
	if inputTokens != nil || outputTokens != nil {
		var v int64
		if inputTokens != nil {
			v += *inputTokens
		}
		if outputTokens != nil {
			v += *outputTokens
		}
		totalTokens = &v
	}
	return types.Usage{
		InputTokens:   inputTokens,
		OutputTokens:  outputTokens,
		TotalTokens:   totalTokens,
		InputDetails:  &types.InputTokenDetails{NoCacheTokens: noCache, CacheReadTokens: cacheRead},
		OutputDetails: &types.OutputTokenDetails{TextTokens: outputTokens},
		Raw:           rawMap,
	}
}

func (m *LanguageModel) convertV2Response(resp cohereV2Response) (*types.GenerateResult, error) {
	result := &types.GenerateResult{
		FinishReason:    mapCohereV2FinishReason(resp.FinishReason),
		RawFinishReason: resp.FinishReason,
		RawResponse:     resp,
	}
	result.Usage = convertCohereUsage(resp.Usage)
	// TS pushes each non-empty text and thinking item as its own part, in
	// wire order; the text parts go into Content too so core keeps that
	// order (Text stays the concatenation).
	for _, item := range resp.Message.Content {
		switch item.Type {
		case "text":
			if item.Text != "" {
				result.Text += item.Text
				result.Content = append(result.Content, types.TextContent{Text: item.Text})
			}
		case "thinking":
			if item.Thinking != "" {
				result.Content = append(result.Content, types.ReasoningContent{Text: item.Thinking})
			}
		}
	}

	// citations -> source content parts (TS doGenerate citation loop,
	// mapCohereCitationToSource): tool-only citations have no document and
	// are skipped.
	for _, citation := range resp.Message.Citations {
		if source := mapCohereCitationToSourceID(citation, m.provider.config.GenerateID); source != nil {
			result.Content = append(result.Content, *source)
		}
	}

	for _, tc := range resp.Message.ToolCalls {
		// TS: `input: toolCall.function.arguments.replace(/^null$/, '{}')` --
		// the text is not parsed here (core parses it, and treats malformed
		// input as an invalid tool call), and its formatting is kept.
		rawInput := tc.Function.Arguments
		if rawInput == "null" {
			rawInput = "{}"
		}
		var args map[string]interface{}
		malformed := false
		if strings.TrimSpace(rawInput) != "" {
			// malformed input stays in RawArguments only: an empty map would run
			// the tool with {} (core parses RawArguments first and rejects it)
			if err := jsonexact.Unmarshal([]byte(rawInput), &args); err != nil {
				args, malformed = nil, true
			}
		}
		if args == nil && !malformed {
			args = map[string]interface{}{}
		}
		result.ToolCalls = append(result.ToolCalls, types.ToolCall{
			ID:           tc.ID,
			ToolName:     tc.Function.Name,
			Arguments:    args,
			RawArguments: rawInput,
		})
	}
	return result, nil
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
	return providererrors.NewSchemaProviderError("cohere", err, cohereErrorSchema)
}

// cohereErrorSchema is TS cohereFailedResponseHandler (cohere-error.ts):
// z.object({message: z.string()}), errorToMessage data.message.
func cohereErrorSchema(body interface{}) (string, interface{}, bool) {
	obj, ok := body.(map[string]interface{})
	if !ok {
		return "", nil, false
	}
	msg, ok := obj["message"].(string)
	if !ok {
		return "", nil, false
	}
	return msg, map[string]interface{}{"message": msg}, true
}

func mapCohereV2FinishReason(reason string) types.FinishReason {
	switch reason {
	case "COMPLETE", "STOP_SEQUENCE":
		return types.FinishReasonStop
	case "MAX_TOKENS":
		return types.FinishReasonLength
	case "TOOL_CALL":
		return types.FinishReasonToolCalls
	case "ERROR":
		return types.FinishReasonError
	default:
		return types.FinishReasonOther
	}
}

type cohereV2Response struct {
	ID           *string `json:"id"`
	GenerationID string  `json:"generation_id"`
	Message      struct {
		Role    string `json:"role"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text,omitempty"`
			Thinking string `json:"thinking,omitempty"`
		} `json:"content"`
		ToolCalls []struct {
			ID       string `json:"id"`
			Type     string `json:"type"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
		// Kept raw: the loose document keys and tool_output survive into
		// the source metadata (TS cohereCitationSchema).
		Citations []json.RawMessage `json:"citations"`
	} `json:"message"`
	FinishReason string          `json:"finish_reason"`
	Usage        json.RawMessage `json:"usage"`
}

type cohereV2Stream struct {
	reader            io.ReadCloser
	parser            *streaming.SSEParser
	err               error
	flushQueue        []*provider.StreamChunk
	pendingTool       *cohereV2PendingTool
	isActiveReasoning bool

	// includeRawChunks emits a raw chunk before each event is processed
	// (TS: options.includeRawChunks); pendingEvent is the event whose raw
	// chunk was just returned.
	includeRawChunks bool
	pendingEvent     *streaming.SSEEvent

	// The finish part is emitted when the stream ends (TS flush(): reason
	// "other" until a message-end supplies one).
	finishRaw     string
	finishSeen    bool
	finishUsage   json.RawMessage
	finishQueued  bool
	finishErrored bool

	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}

	// generateID is Config.GenerateID (TS config.generateId) for citation
	// source ids.
	generateID func() string
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *cohereV2Stream) RequestBody() interface{} { return s.requestBody }

// queueFinishAtEnd queues the terminal finish part once.
func (s *cohereV2Stream) queueFinishAtEnd() bool {
	if s.finishQueued {
		return false
	}
	s.finishQueued = true
	finish := &provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonInterrupted}
	if s.finishSeen {
		finish.FinishReason = mapCohereV2FinishReason(s.finishRaw)
		finish.RawFinishReason = s.finishRaw
	} else if s.finishErrored {
		finish.FinishReason = types.FinishReasonError
	}
	if s.finishUsage != nil {
		u := convertCohereUsage(s.finishUsage)
		finish.Usage = &u
	}
	s.flushQueue = append(s.flushQueue, finish)
	return true
}

type cohereV2PendingTool struct {
	id        string
	name      string
	arguments string
	finished  bool
}

func newCohereV2Stream(reader io.ReadCloser) *cohereV2Stream {
	return &cohereV2Stream{
		reader: reader,
		parser: streaming.NewSSEParser(reader),
	}
}

func (s *cohereV2Stream) Close() error { return s.reader.Close() }
func (s *cohereV2Stream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

func (s *cohereV2Stream) Next() (*provider.StreamChunk, error) {
	for {
		if len(s.flushQueue) > 0 {
			chunk := s.flushQueue[0]
			s.flushQueue = s.flushQueue[1:]
			return chunk, nil
		}
		if s.err != nil {
			return nil, s.err
		}
		var event *streaming.SSEEvent
		if s.pendingEvent != nil {
			event, s.pendingEvent = s.pendingEvent, nil
		} else {
			var err error
			event, err = s.parser.Next()
			if err != nil {
				if err == io.EOF && s.queueFinishAtEnd() {
					continue
				}
				s.err = err
				return nil, err
			}
			if streaming.IsStreamDone(event) {
				// TS parseJsonEventStream drops the [DONE] frame and keeps
				// reading; the end-of-body branch above does the end work.
				continue
			}
			if s.includeRawChunks {
				s.pendingEvent = event
				raw := streaming.RawChunkValue(event.Data)
				return &provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: raw}, nil
			}
		}

		// Cohere v2 SSE: each event has a type field plus a delta field.
		// TS index is z.number() and the part ids are String(value.index),
		// so a fractional index parses and keeps its JS text. The schema is
		// checked first: only the content members declare index, so an
		// index of another type on any other member is stripped, not an
		// error.
		if err := validateCohereChunk([]byte(event.Data)); err != nil {
			// TS: a chunk that fails parsing becomes an error part, and
			// finishReason is last-writer-wins: a bad chunk after
			// message-end replaces the finish reason with "error".
			s.finishSeen = false
			s.finishErrored = true
			msg, perr := providerutils.ChunkParseFailure(event.Data, err)
			return &provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: msg,
				Err:  perr,
			}, nil
		}
		var ev struct {
			Type  string          `json:"type"`
			Delta json.RawMessage `json:"delta"`
		}
		_ = jsonexact.Unmarshal([]byte(event.Data), &ev) //nolint:errcheck // validated above
		var indexed struct {
			Index float64 `json:"index"`
		}
		// A number on every member that reads it (validated above).
		_ = jsonexact.Unmarshal([]byte(event.Data), &indexed) //nolint:errcheck // see above
		index := indexed.Index

		switch ev.Type {
		case "message-start":
			var start struct {
				ID *string `json:"id"`
			}
			// TS: response-metadata { id: value.id ?? undefined } on every
			// message-start, with or without an id.
			meta := &provider.ResponseMetadata{}
			if jsonexact.Unmarshal([]byte(event.Data), &start) == nil && start.ID != nil {
				meta.ID = *start.ID
			}
			return &provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: meta}, nil

		case "content-start":
			var delta struct {
				Message struct {
					Content struct {
						Type string `json:"type"`
					} `json:"content"`
				} `json:"message"`
			}
			if err := jsonexact.Unmarshal(ev.Delta, &delta); err != nil {
				continue
			}
			// TS: ids are String(value.index) for text and reasoning blocks.
			if delta.Message.Content.Type == "thinking" {
				s.isActiveReasoning = true
				return &provider.StreamChunk{
					Type: provider.ChunkTypeReasoningStart,
					ID:   providerutils.JSNumberString(index),
				}, nil
			}
			return &provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: providerutils.JSNumberString(index)}, nil

		case "content-delta":
			// TS decides by key (`'thinking' in content`), not by the type the
			// block was opened with.
			var delta struct {
				Message struct {
					Content map[string]json.RawMessage `json:"content"`
				} `json:"message"`
			}
			if err := jsonexact.Unmarshal(ev.Delta, &delta); err != nil {
				continue
			}
			// The content is z.union([{text}, {thinking}]): the first member
			// that parses wins and strips the other key, so a string text
			// makes a text-delta even next to a thinking key. TS emits the
			// text-delta even when the delta is empty.
			var text string
			if raw, ok := delta.Message.Content["text"]; ok && json.Unmarshal(raw, &text) == nil && string(raw) != "null" {
				return &provider.StreamChunk{Type: provider.ChunkTypeText, ID: providerutils.JSNumberString(index), Text: text}, nil
			}
			var thinking string
			if raw, ok := delta.Message.Content["thinking"]; ok && json.Unmarshal(raw, &thinking) == nil && string(raw) != "null" {
				return &provider.StreamChunk{
					Type:      provider.ChunkTypeReasoning,
					Reasoning: thinking,
					ID:        providerutils.JSNumberString(index),
				}, nil
			}
			continue

		case "content-end":
			// TS closes the reasoning block when one is active (flag), not
			// by looking the index up.
			if s.isActiveReasoning {
				s.isActiveReasoning = false
				return &provider.StreamChunk{
					Type: provider.ChunkTypeReasoningEnd,
					ID:   providerutils.JSNumberString(index),
				}, nil
			}
			return &provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: providerutils.JSNumberString(index)}, nil

		case "tool-call-start":
			var delta struct {
				Message struct {
					ToolCalls struct {
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"message"`
			}
			if err := jsonexact.Unmarshal(ev.Delta, &delta); err == nil {
				id := delta.Message.ToolCalls.ID
				s.pendingTool = &cohereV2PendingTool{
					id:        id,
					name:      delta.Message.ToolCalls.Function.Name,
					arguments: delta.Message.ToolCalls.Function.Arguments,
				}
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type:     provider.ChunkTypeToolInputStart,
					ToolCall: &types.ToolCall{ID: id, ToolName: delta.Message.ToolCalls.Function.Name},
				})
				if initial := delta.Message.ToolCalls.Function.Arguments; initial != "" {
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: id, Text: initial})
				}
			}
			continue

		case "tool-call-delta":
			var delta struct {
				Message struct {
					ToolCalls struct {
						Function struct {
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"message"`
			}
			if err := jsonexact.Unmarshal(ev.Delta, &delta); err == nil {
				// TS keeps a single pendingToolCall (the latest start).
				if tc := s.pendingTool; tc != nil && !tc.finished {
					tc.arguments += delta.Message.ToolCalls.Function.Arguments
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
						Type: provider.ChunkTypeToolInputDelta, ID: tc.id, Text: delta.Message.ToolCalls.Function.Arguments,
					})
				}
			}
			continue

		case "tool-call-end":
			if tc := s.pendingTool; tc != nil && !tc.finished {
				tc.finished = true
				s.pendingTool = nil
				text := providerutils.JSTrim(tc.arguments) // TS arguments?.trim()
				if text == "" {
					text = "{}"
				}
				// TS: JSON.stringify(await parseJSON({text})) -- tool-input-end
				// is emitted first, then an unparsable input errors the stream.
				s.flushQueue = append(s.flushQueue,
					&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: tc.id, ToolCall: &types.ToolCall{ID: tc.id, ToolName: tc.name}})
				var parsed interface{}
				if err := securejson.Unmarshal([]byte(text), &parsed); err != nil { // TS parseJSON (secureJsonParse)
					// One JSONParseError whose cause is the SyntaxError (securejson
					// already returns a JSONParseError for a prototype key).
					var parseErr *providererrors.JSONParseError
					if errwalk.AsTarget(err, &parseErr) {
						err = parseErr.Cause
					}
					s.err = providererrors.NewJSONParseError(text, err)
				} else {
					args, _ := parsed.(map[string]interface{})
					if args == nil {
						args = map[string]interface{}{}
					}
					s.flushQueue = append(s.flushQueue,
						&provider.StreamChunk{
							Type: provider.ChunkTypeToolCall,
							ToolCall: &types.ToolCall{
								ID:           tc.id,
								ToolName:     tc.name,
								Arguments:    args,
								RawArguments: cohereToolInputText(tc.arguments, args),
							},
						})
				}
			}
			continue

		case "message-end":
			var delta struct {
				FinishReason string          `json:"finish_reason"`
				Usage        json.RawMessage `json:"usage"`
			}
			if err := jsonexact.Unmarshal(ev.Delta, &delta); err == nil {
				s.finishSeen = true
				s.finishRaw = delta.FinishReason
				s.finishUsage = delta.Usage
			}
			continue

		case "citation-start":
			// TS 033a980fee: delta.message.citations is one citation or an
			// array (validated above); each citation with a document becomes
			// a source part, tool-only citations are skipped.
			var delta struct {
				Message *struct {
					Citations json.RawMessage `json:"citations"`
				} `json:"message"`
			}
			if jsonexact.Unmarshal(ev.Delta, &delta) != nil || delta.Message == nil {
				continue
			}
			raw := delta.Message.Citations
			if len(raw) == 0 || string(raw) == "null" {
				continue
			}
			var list []json.RawMessage
			if json.Unmarshal(raw, &list) != nil {
				list = []json.RawMessage{raw}
			}
			for _, c := range list {
				if source := mapCohereCitationToSourceID(c, s.generateID); source != nil {
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
						Type:          provider.ChunkTypeSource,
						SourceContent: source,
					})
				}
			}
			continue

		default:
			// citation-end, tool-plan-delta, etc. — ignore
			continue
		}

	}
}

// cohereToolInputText is TS JSON.stringify((await parseJSON(arguments?.trim()
// || '{}')) ?? {}): the arguments text compacted with its wire key order; args (sorted)
// stands in when the text is not valid JSON.
func cohereToolInputText(raw string, args map[string]interface{}) string {
	text := providerutils.JSTrim(raw)
	if text == "" {
		text = "{}"
	}
	if json.Valid([]byte(text)) {
		// TS 27c44878c2: JSON.stringify(parsed ?? {}): a `null` argument
		// text becomes "{}" (other values keep their text).
		if compact := providerutils.CompactJSON(json.RawMessage(text)); compact != "null" {
			return compact
		}
		return "{}"
	}
	b, _ := jsonstr.Marshal(args)
	return string(b)
}

// cohereResolveFullMediaType is prompt.ResolveFullMediaType for a part's inline payload: bytes, or
// a base64 string of which TS detectMediaType decodes only the sniffed prefix
// (decodePrefix), so a bad tail is still detected and a bad prefix is the
// decode error (atob throws).
func cohereResolveFullMediaType(mediaType string, data []byte, dataString string) (string, error) {
	if dataString == "" {
		return prompt.ResolveFullMediaType(mediaType, data, true)
	}
	if full, err := prompt.ResolveFullMediaType(mediaType, nil, true); err == nil {
		return full, nil
	}
	top, _, _ := strings.Cut(mediaType, "/")
	detected, ok, err := fileutil.DetectMediaTypeSignatureBase64(dataString, top)
	if err != nil {
		return "", err
	}
	if ok && detected != "" {
		return detected, nil
	}
	return prompt.ResolveFullMediaType(mediaType, nil, true)
}
