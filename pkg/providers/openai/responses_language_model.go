package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// ResponsesLanguageModel implements provider.LanguageModel using OpenAI's
// Responses API (/v1/responses). It supports both chat-style and agentic
// workflows, compaction, tool search, and structured reasoning output.
type ResponsesLanguageModel struct {
	provider *Provider
	modelID  string
	// requestModelID, when set, is sent as `model` instead of modelID (TS
	// config.requestModelId; Azure reports the model ID but routes by deployment).
	requestModelID string
}

// NewResponsesLanguageModel returns a ResponsesLanguageModel for the given model ID.
func NewResponsesLanguageModel(p *Provider, modelID string) *ResponsesLanguageModel {
	return &ResponsesLanguageModel{provider: p, modelID: modelID}
}

// SpecificationVersion returns the provider spec version.
func (m *ResponsesLanguageModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider identifier. Uses the ".responses" suffix so
// callers can distinguish Responses API models from Chat Completions models.
func (m *ResponsesLanguageModel) Provider() string { return m.provider.responsesProviderName() }

// ModelID returns the model ID.
func (m *ResponsesLanguageModel) ModelID() string { return m.modelID }

// WithRequestModelID sets the model ID sent to the API, keeping ModelID() (and
// capability detection) on the reported model ID. It returns m for chaining.
func (m *ResponsesLanguageModel) WithRequestModelID(id string) *ResponsesLanguageModel {
	m.requestModelID = id
	return m
}

func (m *ResponsesLanguageModel) requestModel() string {
	if m.requestModelID != "" {
		return m.requestModelID
	}
	return m.modelID
}

// SupportsTools reports whether the model supports tool calling.
func (m *ResponsesLanguageModel) SupportsTools() bool { return true }

// SupportsStructuredOutput reports whether the model supports JSON schema output.
func (m *ResponsesLanguageModel) SupportsStructuredOutput() bool { return true }

// SupportsImageInput reports whether the model accepts image inputs.
func (m *ResponsesLanguageModel) SupportsImageInput() bool { return true }

// DoGenerate performs non-streaming generation via POST /v1/responses.
func (m *ResponsesLanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	opts = normalizedGenerateOptions(opts)
	body, store, warnings, err := m.buildRequest(opts, false)
	if err != nil {
		return nil, err
	}
	webSearchToolName := responsesWebSearchToolName(opts.Tools)

	var wire responsesResponseWire
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/responses",
		Query:   m.provider.responsesQuery(),
		Body:    body,
		Headers: opts.Headers,
		// TS createJsonResponseHandler(openaiResponsesResponseSchema).
		ValidateResponse: providerutils.ResponsesResponseValidator(m.Provider()),
	}, &wire)
	if err != nil {
		return nil, m.wrapErr(err)
	}
	resp := wire.response()

	// Row 75f86f4: a 200 response with an embedded error object maps to a
	// 400 ProviderError.
	if resp.Error != nil {
		embedded := providererrors.NewProviderError(m.Provider(), 400, resp.Error.Code, resp.Error.Message, nil)
		notRetryable := false
		embedded.Retryable = &notRetryable
		embedded.ResponseHeaders, embedded.ResponseBody = responsesErrorResponse(httpResp)
		return nil, embedded
	}
	// Row 75f86f4: a 200 response with no `output` field means the API
	// returned nothing to work with; raise a descriptive error instead of
	// silently producing an empty result.
	if resp.Output == nil {
		message := "Responses API returned no output"
		if resp.IncompleteDetails != nil && resp.IncompleteDetails.Reason != "" {
			message = fmt.Sprintf("Responses API returned no output (%s)", resp.IncompleteDetails.Reason)
		}
		// TS APICallError({statusCode: 500, isRetryable: false}): retrying
		// cannot produce output for this request.
		noOutput := providererrors.NewProviderError(m.Provider(), 500, "", message, nil)
		notRetryable := false
		noOutput.Retryable = &notRetryable
		noOutput.ResponseHeaders, noOutput.ResponseBody = responsesErrorResponse(httpResp)
		return nil, noOutput
	}

	approvalFromPrompt := extractApprovalRequestIDToToolCallIDFromPrompt(opts.Prompt)
	result, err := m.convertResponse(resp, store, webSearchToolName, opts.Tools, approvalFromPrompt, m.provider.responsesProviderOptionsName())
	if err != nil {
		return nil, err
	}
	result.Warnings = append(warnings, result.Warnings...)
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type == "json" {
		result.StructuredOutputText = responsesStructuredOutputText(resp.Output)
	}
	if responsesLogprobsRequested(opts.ProviderOptions, m.provider.responsesProviderOptionsName()) {
		if logprobs := responsesOutputLogprobs(resp.Output); len(logprobs) > 0 {
			if pm, ok := result.ProviderMetadata[m.provider.responsesProviderOptionsName()].(map[string]interface{}); ok {
				pm["logprobs"] = logprobs
			}
		}
	}
	result.RawRequest = body
	var rawResponse interface{}
	if jsonexact.Unmarshal(httpResp.Body, &rawResponse) == nil {
		result.RawResponse = rawResponse
	}
	result.ResponseHeaders = providerutils.ExtractHeaders(httpResp.Headers)
	result.ResponseMetadata = providerutils.BuildResponseMetadata(resp.ID, resp.Model, resp.CreatedAt)
	if ts, ok := responsesCreatedAt(httpResp.Body, false); ok {
		result.ResponseMetadata.Timestamp = ts // TS new Date(created_at * 1000), also for 0
	}
	result.ResponseMetadata.Headers = result.ResponseHeaders
	applyResponsesBodyEchoes(result, httpResp.Body, m.provider.responsesProviderOptionsName())
	return result, nil
}

// applyResponsesBodyEchoes adds the body's serviceTier and reasoningContext
// to result.ProviderMetadata[key]: TS reports serviceTier when `typeof
// service_tier === 'string'` and reasoningContext when `reasoning.context !=
// null`, so a present empty string counts (generate and batch results).
func applyResponsesBodyEchoes(result *types.GenerateResult, body []byte, key string) {
	pm, ok := result.ProviderMetadata[key].(map[string]interface{})
	if !ok {
		return
	}
	serviceTier, reasoningContext := responsesEchoes(body, false)
	if serviceTier != nil {
		pm["serviceTier"] = *serviceTier
	}
	if reasoningContext != nil {
		pm["reasoningContext"] = *reasoningContext
	}
}

// responsesEchoes reads service_tier and reasoning.context (of the body, or
// of its response member for a stream event): a present string, "" included,
// is returned (TS typeof === 'string' / != null); an absent or null one is nil.
func responsesEchoes(data []byte, event bool) (serviceTier, reasoningContext *string) {
	type echoes struct {
		ServiceTier *string `json:"service_tier"`
		Reasoning   *struct {
			Context *string `json:"context"`
		} `json:"reasoning"`
	}
	var v struct {
		echoes
		Response echoes `json:"response"`
	}
	if jsonexact.Unmarshal(data, &v) != nil {
		return nil, nil
	}
	e := v.echoes
	if event {
		e = v.Response
	}
	if e.Reasoning != nil {
		reasoningContext = e.Reasoning.Context
	}
	return e.ServiceTier, reasoningContext
}

// responsesResponseWire decodes a Responses body as TS's schema does:
// created_at is z.number(), so a fractional value is accepted (the exported
// int64 ResponsesAPIResponse.CreatedAt gets whole seconds; the timestamp is
// read from the body with milliseconds). A wrapper, not an UnmarshalJSON on
// the exported type, so structs that embed ResponsesAPIResponse keep
// decoding their own fields.
type responsesResponseWire struct {
	responses.ResponsesAPIResponse
	CreatedAt *float64 `json:"created_at"`
}

func (w *responsesResponseWire) response() responses.ResponsesAPIResponse {
	r := w.ResponsesAPIResponse
	r.CreatedAt = responsesWholeSeconds(w.CreatedAt)
	return r
}

// responsesCreatedEventWire is responses.ResponseCreatedEvent with a z.number()
// created_at (see responsesResponseWire).
type responsesCreatedEventWire struct {
	Type     string `json:"type"`
	Response struct {
		ID        string   `json:"id"`
		CreatedAt *float64 `json:"created_at"`
		Model     string   `json:"model"`
	} `json:"response"`
}

// responsesWholeSeconds truncates a wire unix-seconds number toward zero; nil,
// NaN, ±Inf or out of the int64 range is 0.
func responsesWholeSeconds(v *float64) int64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || math.Abs(*v) > 9e18 {
		return 0
	}
	return int64(*v)
}

// responsesCreatedAt reads created_at (of the body, or of its response
// member for a stream event) as TS's new Date(created_at * 1000): a present
// value, 0 included, is a timestamp; an absent or null one is none.
func responsesCreatedAt(data []byte, event bool) (time.Time, bool) {
	var v struct {
		CreatedAt *float64 `json:"created_at"`
		Response  struct {
			CreatedAt *float64 `json:"created_at"`
		} `json:"response"`
	}
	if jsonexact.Unmarshal(data, &v) != nil {
		return time.Time{}, false
	}
	c := v.CreatedAt
	if event {
		c = v.Response.CreatedAt
	}
	// TS TimeClip: |t| > 8.64e15 ms is an Invalid Date.
	if c == nil || math.IsNaN(*c) || math.IsInf(*c, 0) || math.Abs(*c*1000) > 8.64e15 {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(*c * 1000)), true
}

// DoStream performs streaming generation via POST /v1/responses with stream=true.
func (m *ResponsesLanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	opts = normalizedGenerateOptions(opts)
	body, _, warnings, err := m.buildRequest(opts, true)
	if err != nil {
		return nil, err
	}
	webSearchToolName := responsesWebSearchToolName(opts.Tools)

	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/responses",
		Query:   m.provider.responsesQuery(),
		Body:    body,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.wrapErr(err)
	}

	stream := newResponsesStreamWithMetadata(httpResp.Body, opts.IncludeRawChunks, webSearchToolName, m.provider.responsesProviderOptionsName(), httpResp.Header)
	stream.requestBody = body
	stream.tools = opts.Tools
	stream.logprobsEnabled = responsesLogprobsRequested(opts.ProviderOptions, m.provider.responsesProviderOptionsName())
	stream.store = responsesExplicitStore(body)
	stream.approvalFromPrompt = extractApprovalRequestIDToToolCallIDFromPrompt(opts.Prompt)
	if name := toolSearchToolName(opts.Tools); name != "" {
		stream.toolSearchToolName = name
	}
	return streaming.NewWarningsStream(stream, warnings), nil
}

// ─────────────────────────────────────────────────────────────────────────────
// Request body construction
// ─────────────────────────────────────────────────────────────────────────────

// buildRequestBody constructs the Responses API request body.
// Returns the body map, the effective store flag, and any error.
func (m *ResponsesLanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, bool, error) {
	body, store, _, err := m.buildRequest(opts, stream)
	return body, store, err
}

// responsesExplicitStore reports whether the caller explicitly set
// providerOptions.openai.store to a boolean, by inspecting the request body
// buildRequest already assembled. This is TS's raw `openaiOptions?.store`
// (openai-responses-language-model.ts line 511: `boolean | undefined`,
// truthy-checked as `if (store)`) -- distinct from buildRequest's own
// `store` return value, which defaults to true (matching TS's separate
// `openaiOptions?.store ?? true` at line 399/386, used for the request
// body's "store" field and for prompt-conversion item_reference decisions).
// buildRequest only ever writes a bool into body["store"] when the option
// was explicitly set (storeExplicit); it is otherwise left unset (or set to
// nil for an explicit `store: null`), so a failed type assertion here
// correctly yields false for every case TS's `if (store)` also treats as
// falsy: unset, or explicit null.
func responsesExplicitStore(body map[string]interface{}) bool {
	v, _ := body["store"].(bool)
	return v
}

func (m *ResponsesLanguageModel) buildRequest(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, bool, []types.Warning, error) {
	opts = normalizedGenerateOptions(opts)
	// Extract provider options early (store needed before input conversion).
	store := true
	storeExplicit := false
	conversation := ""
	previousResponseID := ""
	promptCacheRetention := ""
	var promptCacheOptions interface{}
	var requestTextFormat *jsonorder.Object
	promptCacheKey := ""
	reasoningEffort := ""
	reasoningEffortUpdate := ""
	reasoningMode := ""
	reasoningContext := ""
	reasoningSummary := ""
	reasoningSummarySet := false
	strictJSONSchema := true
	textVerbosity := ""
	serviceTier := ""
	user := ""
	instructions := ""
	safetyIdentifier := ""
	passThroughUnsupportedFiles := false
	forceReasoning := (*bool)(nil)
	var maxToolCalls interface{} // a JS number: int when integral, else float64
	parallelToolCalls := (*bool)(nil)
	truncation := ""
	includeFields := []string(nil)
	includeExplicit := false
	includeCleared := false
	var metadata interface{}
	var topLogprobs interface{}
	var contextManagement []map[string]interface{}
	contextManagementExplicit := false
	var allowedToolNames []string
	allowedToolsPresent := false
	var allowedToolsMode string
	providerOptionsName := m.provider.responsesProviderOptionsName()
	var openaiOpts map[string]interface{}
	// TS sends these string options as given (`openaiOptions?.x`), so a
	// present "" is sent and counts as set (`!= null`).
	var conversationSet, previousResponseIDSet, promptCacheKeySet, userSet, instructionsSet, safetyIdentifierSet bool
	// reasoningEffortSet / reasoningSummaryString: reasoningEffort and
	// reasoningSummary are z.string() options, so a present "" is sent
	// (TS `!= null`).
	var reasoningEffortSet, reasoningSummaryString bool

	if opts.ProviderOptions != nil {
		var ok bool
		openaiOpts, ok = providerutils.NormalizeProviderOptionsObject(opts.ProviderOptions[providerOptionsName])
		if !ok && providerOptionsName != "openai" {
			openaiOpts, ok = providerutils.NormalizeProviderOptionsObject(opts.ProviderOptions["openai"])
		}
		if ok {
			if v, ok := openaiOpts["store"].(bool); ok {
				store = v
				storeExplicit = true
			}
			if v, ok := openaiOpts["conversation"].(string); ok {
				conversation, conversationSet = v, true
			}
			if v, ok := openaiOpts["previousResponseId"].(string); ok {
				previousResponseID, previousResponseIDSet = v, true
			}
			if v, ok := openaiOpts["promptCacheRetention"].(string); ok {
				promptCacheRetention = v
			}
			if v, ok := openaiOpts["promptCacheOptions"]; ok {
				if err := validateResponsesPromptCacheOptions(v, providerOptionsName); err != nil {
					return nil, store, nil, err
				}
				// TS 5a645e92d2 sends {mode, ttl, prewarm,
				// comparison_response_id} from the parsed options (unknown
				// keys dropped, undefined members left out).
				if m, isMap := v.(map[string]interface{}); isMap {
					known := make(map[string]interface{}, len(m))
					for _, k := range [][2]string{{"mode", "mode"}, {"ttl", "ttl"}, {"prewarm", "prewarm"}, {"comparisonResponseId", "comparison_response_id"}} {
						if val, has := m[k[0]]; has {
							known[k[1]] = val
						}
					}
					v = known
				}
				promptCacheOptions = v
			}
			if v, ok := openaiOpts["textFormat"]; ok {
				// TS textFormat: openaiResponsesTextFormatSchema().optional().
				parsed, err := responses.ParseTextFormat("providerOptions."+providerOptionsName+".textFormat", v)
				if err != nil {
					return nil, store, nil, err
				}
				requestTextFormat = parsed
			}
			if v, ok := openaiOpts["promptCacheKey"].(string); ok {
				promptCacheKey, promptCacheKeySet = v, true
			}
			if v, ok := openaiOpts["reasoningEffort"].(string); ok {
				reasoningEffort, reasoningEffortSet = v, true
			}
			if v, ok := openaiOpts["reasoningEffortUpdate"].(string); ok {
				// TS validates reasoningEffortUpdate against a fixed schema
				// enum (z.enum(['none','low','medium','high','xhigh','max']),
				// row 94d5d6d3e6) independently of, and prior to, the
				// per-model SupportedReasoningEfforts check below -- an
				// out-of-enum value like "minimal" is rejected the same way
				// on every model, including ones (like gpt-6-luna) that
				// support "none". Go has no schema layer, so validate
				// manually here, before any model-specific handling.
				if !slices.Contains(responses.ValidReasoningEffortUpdateValues, v) {
					return nil, store, nil, &providererrors.InvalidArgumentError{
						Field:   "providerOptions." + providerOptionsName + ".reasoningEffortUpdate",
						Message: fmt.Sprintf("must be one of %s", strings.Join(responses.ValidReasoningEffortUpdateValues, ", ")),
					}
				}
				reasoningEffortUpdate = v
			}
			if v, ok := openaiOpts["reasoningMode"].(string); ok {
				reasoningMode = v
			}
			if v, ok := openaiOpts["reasoningContext"].(string); ok {
				reasoningContext = v
			}
			if v, ok := openaiOpts["reasoningSummary"]; ok {
				reasoningSummarySet = true
				if summary, ok := v.(string); ok {
					reasoningSummary, reasoningSummaryString = summary, true
				}
			}
			if v, ok := openaiOpts["strictJsonSchema"].(bool); ok {
				strictJSONSchema = v
			}
			if v, ok := openaiOpts["textVerbosity"].(string); ok {
				textVerbosity = v
			}
			if v, ok := openaiOpts["serviceTier"].(string); ok {
				serviceTier = v
			}
			if v, ok := openaiOpts["user"].(string); ok {
				user, userSet = v, true
			}
			if v, ok := openaiOpts["instructions"].(string); ok {
				instructions, instructionsSet = v, true
			}
			if v, ok := openaiOpts["safetyIdentifier"].(string); ok {
				safetyIdentifier, safetyIdentifierSet = v, true
			}
			if v, ok := openaiOpts["passThroughUnsupportedFiles"].(bool); ok {
				passThroughUnsupportedFiles = v
			}
			if v, ok := responsesJSNumber(openaiOpts["maxToolCalls"]); ok {
				maxToolCalls = v
			}
			if v, ok := openaiOpts["parallelToolCalls"].(bool); ok {
				parallelToolCalls = &v
			}
			if v, ok := openaiOpts["forceReasoning"].(bool); ok {
				forceReasoning = &v
			}
			if v, ok := openaiOpts["truncation"].(string); ok {
				truncation = v
			}
			if _, ok := openaiOpts["include"]; ok {
				includeExplicit = true
			}
			if v := stringSliceFromInterface(openaiOpts["include"]); includeExplicit {
				includeFields = v
			}
			metadata = openaiOpts["metadata"]
			topLogprobs, _ = responsesTopLogprobs(openaiOpts["logprobs"])
			if _, ok := openaiOpts["contextManagement"]; ok && openaiOpts["contextManagement"] != nil {
				contextManagementExplicit = true
			}
			if contextManagementExplicit {
				contextManagement = responsesContextManagement(openaiOpts["contextManagement"])
			}
			if raw, ok := openaiOpts["allowedTools"].(map[string]interface{}); ok {
				allowedToolsPresent = true
				allowedToolNames = stringSliceFromInterface(raw["toolNames"])
				allowedToolsMode, _ = raw["mode"].(string)
			}
		}
	}

	// TS parseProviderOptions validates the whole options object (the
	// members read above report their own TS errors first).
	if err := validateResponsesProviderOptions(opts.ProviderOptions, providerOptionsName); err != nil {
		return nil, store, nil, err
	}

	var warnings []types.Warning
	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}
	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "seed"})
	}
	if opts.PresencePenalty != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "presencePenalty"})
	}
	if opts.FrequencyPenalty != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "frequencyPenalty"})
	}
	if opts.StopSequences != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "stopSequences"})
	}

	modelCapabilities := GetLanguageModelCapabilities(m.modelID)

	// configurationUpdateUnsupportedReason mirrors TS
	// getConfigurationUpdateUnsupportedReason: the reason (if any)
	// reasoningEffortUpdate configuration_update items -- whether positioned
	// mid-conversation via a message-level providerOptions.openai.
	// reasoningEffortUpdate, or prepended via the request-level option below
	// -- cannot be emitted for this request. Computed once and applied
	// uniformly to both.
	configurationUpdateUnsupportedReason := ""
	if !modelCapabilities.SupportsConfigurationUpdate {
		configurationUpdateUnsupportedReason = "Configuration updates are only supported by GPT-6 and later models"
	} else if reasoningMode == "pro" || contextManagementExplicit || truncation == "auto" {
		configurationUpdateUnsupportedReason = "Configuration updates require standard reasoning mode without automatic compaction or automatic truncation"
	}

	// getUpdateEffortUnsupportedReason mirrors TS: the schema accepts update
	// efforts supported by any supported model, so check whether this
	// specific model supports the requested effort.
	getUpdateEffortUnsupportedReason := func(effort string) string {
		if effort != "" && modelCapabilities.SupportedReasoningEfforts != nil &&
			!slices.Contains(modelCapabilities.SupportedReasoningEfforts, effort) {
			return fmt.Sprintf("%s only supports the following reasoning efforts: %s", m.modelID, strings.Join(modelCapabilities.SupportedReasoningEfforts, ", "))
		}
		return ""
	}

	isReasoning := isReasoningModel(m.modelID)
	if forceReasoning != nil {
		isReasoning = *forceReasoning
	}

	// TS resolveOpenAIReasoningEffort (61a315e333 / d07b475bc8): an explicit
	// providerOptions.openai.reasoningEffort is sent unchanged; otherwise the
	// top-level `reasoning` is rounded to an effort the model supports, with
	// a "compatibility" warning when the effort sent differs.
	reasoningEffortOption := reasoningEffort
	var providerReasoningEffort *string
	if reasoningEffortSet {
		providerReasoningEffort = &reasoningEffortOption
	}
	reasoningEffort = resolveOpenAIReasoningEffort(providerReasoningEffort, opts.Reasoning, modelCapabilities.SupportedReasoningEfforts, &warnings)
	// TS resolvedReasoningEffort != null: a provider option ("" included)
	// or a mapped top-level reasoning value.
	effortResolved := reasoningEffortSet || reasoningEffort != ""
	// TS reports this after the reasoningEffort check above.
	if conversation != "" && previousResponseID != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "conversation",
			Details: "conversation and previousResponseId cannot be used together",
		})
	}

	// Determine system message mode based on model type.
	// TS: systemMessageMode ?? (isReasoningModel ? 'developer' :
	// modelCapabilities.systemMessageMode) -- so forceReasoning:false on a
	// recognized reasoning model still resolves to "developer".
	systemMsgMode := modelCapabilities.SystemMessageMode
	if isReasoning {
		systemMsgMode = "developer"
	}
	if v, ok := openaiOpts["systemMessageMode"].(string); ok && v != "" {
		systemMsgMode = v
	}

	// Whether to include "web_search_call.action.sources" when a web_search
	// tool is present. Ports TS openai-responses-language-model.ts:500-503:
	// `config.supportsWebSearchSourcesInclude !== false &&
	// openaiOptions?.includeWebSearchSources !== false` — an AND of two
	// "not explicitly false" checks, so EITHER one being explicitly false
	// disables the include and cannot be overridden back on by the other.
	// In particular a backend that sets Config.SupportsWebSearchSourcesInclude
	// = false (e.g. Amazon Bedrock Mantle, which rejects this include value)
	// cannot have it re-enabled by a per-call providerOptions.openai.
	// includeWebSearchSources = true.
	includeWebSearchSources := m.provider.config.SupportsWebSearchSourcesInclude == nil || *m.provider.config.SupportsWebSearchSourcesInclude
	if v, ok := openaiOpts["includeWebSearchSources"].(bool); ok && !v {
		includeWebSearchSources = false
	}

	// Prompts can contain client-supplied conversation history. Only the tools
	// registered for this request may be loaded from such history through
	// additionalTools; each entry resolves to the definition derived from its
	// registered tool. The resolutions are cached because replayed history can
	// repeat an entry (TS findAdditionalToolForRequest).
	type additionalToolResolution struct {
		resolution *responses.AdditionalToolResolution
		err        error
	}
	additionalToolResolutions := map[string]additionalToolResolution{}
	var additionalAllowedToolNames map[string]bool
	if allowedToolsPresent {
		providerToolNames := openAIProviderToolNames(opts.Tools)
		additionalAllowedToolNames = map[string]bool{}
		for _, name := range allowedToolNames {
			if mapped, ok := providerToolNames[name]; ok {
				name = mapped
			}
			additionalAllowedToolNames[name] = true
		}
	}
	findAdditionalToolForRequest := func(ref responses.AdditionalToolRef) (*responses.AdditionalToolResolution, error) {
		key := ref.Type + ":" + ref.Name
		if cached, ok := additionalToolResolutions[key]; ok {
			return cached.resolution, cached.err
		}
		resolution, err := responses.FindAdditionalToolDefinition(responses.FindAdditionalToolOptions{
			Tools:               opts.Tools,
			ProviderOptionsName: providerOptionsName,
			Ref:                 ref,
			AllowedToolNames:    additionalAllowedToolNames,
			NormalizeSchema:     NormalizeOpenAISchemaValue,
		})
		additionalToolResolutions[key] = additionalToolResolution{resolution, err}
		return resolution, err
	}

	// Convert prompt to Responses API input format.
	input, inputWarnings, err := responses.ConvertPromptToInputWithOptions(opts.Prompt, systemMsgMode, responses.ConvertOptions{
		PassThroughUnsupportedFiles:          passThroughUnsupportedFiles,
		HasPreviousResponseID:                previousResponseIDSet,
		HasConversation:                      conversationSet,
		Store:                                store,
		CustomToolNames:                      customToolNames(opts.Tools),
		HasLocalShellTool:                    hasTool(opts.Tools, "openai.local_shell"),
		HasShellTool:                         hasTool(opts.Tools, "openai.shell"),
		HasApplyPatchTool:                    hasTool(opts.Tools, "openai.apply_patch"),
		HasComputerTool:                      hasTool(opts.Tools, "openai.computer"),
		FileIDPrefixes:                       m.provider.responsesFileIDPrefixes(),
		ProviderOptionsName:                  providerOptionsName,
		ToolSearchToolName:                   toolSearchToolName(opts.Tools),
		ProviderToolNames:                    openAIProviderToolNames(opts.Tools),
		OutputSchemaToolNames:                outputSchemaToolNames(responses.ScopeFunctionToolOptions(opts.Tools, providerOptionsName)),
		ExplicitMessageItemType:              m.provider.explicitMessageItemType(),
		IncludePromptCacheBreakpoint:         true,
		ConfigurationUpdateUnsupportedReason: configurationUpdateUnsupportedReason,
		NormalizeTextFormatSchema:            NormalizeOpenAISchemaValue,
		IsReasoningModel:                     isReasoning,
		WebSearchToolName:                    responsesWebSearchToolName(opts.Tools),
		FindAdditionalToolDefinition:         findAdditionalToolForRequest,
	})
	if err != nil {
		return nil, store, warnings, err
	}
	warnings = append(warnings, inputWarnings...)

	// Reject configuration updates (positioned by message-level
	// reasoningEffortUpdate above) whose effort value is unsupported by the
	// selected model.
	for _, item := range input {
		m0, ok := item.(map[string]interface{})
		if !ok || m0["type"] != "configuration_update" {
			continue
		}
		reasoning, _ := m0["reasoning"].(map[string]interface{})
		effort, _ := reasoning["effort"].(string)
		if unsupportedReason := getUpdateEffortUnsupportedReason(effort); unsupportedReason != "" {
			return nil, store, warnings, &providererrors.UnsupportedFunctionalityError{
				Functionality: "Message-level reasoningEffortUpdate",
				Message:       unsupportedReason,
			}
		}
	}

	// reasoningEffortUpdate (GPT-6+): prepend a configuration_update item so
	// the model's reasoning effort can change mid-conversation without a new
	// response chain. Requires standard reasoning mode (no auto-compaction,
	// no auto-truncation) and a model that supports the requested effort;
	// either failing is a warning (not an error) for the request-level
	// option, unlike the message-level one above.
	if reasoningEffortUpdate != "" {
		requestUpdateUnsupportedReason := configurationUpdateUnsupportedReason
		if requestUpdateUnsupportedReason == "" {
			requestUpdateUnsupportedReason = getUpdateEffortUnsupportedReason(reasoningEffortUpdate)
		}
		if requestUpdateUnsupportedReason != "" {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "reasoningEffortUpdate",
				Details: requestUpdateUnsupportedReason,
			})
		} else {
			// If the first item already sets this effort (e.g. a
			// message-level update positioned at the start of history),
			// prepending another update would create an adjacent pair that
			// OpenAI rejects -- skip the duplicate instead.
			firstIsSameUpdate := false
			if len(input) > 0 {
				if first, ok := input[0].(map[string]interface{}); ok && first["type"] == "configuration_update" {
					if reasoning, ok := first["reasoning"].(map[string]interface{}); ok {
						if effort, _ := reasoning["effort"].(string); effort == reasoningEffortUpdate {
							firstIsSameUpdate = true
						}
					}
				}
			}
			if !firstIsSameUpdate {
				input = append([]interface{}{map[string]interface{}{
					"type":      "configuration_update",
					"reasoning": map[string]interface{}{"effort": reasoningEffortUpdate},
				}}, input...)
			}
		}
	}

	// Conversion and prepending can make updates adjacent, so check
	// afterward to catch combinations that OpenAI would reject.
	for i := 1; i < len(input); i++ {
		prev, ok1 := input[i-1].(map[string]interface{})
		curr, ok2 := input[i].(map[string]interface{})
		if ok1 && ok2 && prev["type"] == "configuration_update" && curr["type"] == "configuration_update" {
			return nil, store, warnings, &providererrors.UnsupportedFunctionalityError{
				Functionality: "Adjacent configuration updates",
				Message:       "Configuration updates cannot be consecutive. Set reasoningEffortUpdate and textFormatUpdate in the same empty system message, and omit request-level reasoningEffortUpdate when using message-level updates.",
			}
		}
	}

	// A compaction trigger is a request control, not conversation history.
	// OpenAI requires it to be the final input item, so append it only
	// after the complete prompt (and any configuration updates) has been
	// assembled.
	if v, ok := openaiOpts["compactionTrigger"].(bool); ok && v {
		input = append(input, map[string]interface{}{"type": "compaction_trigger"})
	}

	// TS normalizes the response format schema right after the compaction
	// trigger, so its warnings (and any error) precede the reasoning-model
	// warnings below.
	var normalizedResponseSchema interface{}
	hasJSONFormat := opts.ResponseFormat != nil && opts.ResponseFormat.Type == "json"
	// TS 5a645e92d2: a request-level textFormat replaces the response
	// format on the wire, so the response schema is not normalized.
	if hasJSONFormat && opts.ResponseFormat.Schema != nil && requestTextFormat == nil {
		// Normalize the response schema for OpenAI structured outputs
		// (d5e3024, 411b3f2: drop propertyNames / lookaround patterns),
		// matching the chat model's handling.
		normalizedResponseSchema = opts.ResponseFormat.Schema
		if rawSchema := providerutils.ResponseFormatJSONSchemaOrdered(opts.ResponseFormat.Schema); rawSchema != nil {
			normalizedSchema, schemaWarnings, normErr := NormalizeOpenAISchemaValue(rawSchema)
			if normErr != nil {
				return nil, false, warnings, normErr
			}
			warnings = append(warnings, schemaWarnings...)
			normalizedResponseSchema = normalizedSchema
		}
	}
	if requestTextFormat != nil {
		normalized, err := responses.NormalizeTextFormat(requestTextFormat, NormalizeOpenAISchemaValue, &warnings)
		if err != nil {
			return nil, false, warnings, err
		}
		requestTextFormat = normalized
	}

	// TS reports the GPT-6 promptCacheRetention removal before the
	// reasoning-model warnings.
	if promptCacheRetention != "" && !modelCapabilities.SupportsPromptCacheRetention {
		// GPT-6+ models do not support promptCacheRetention; use
		// promptCacheOptions instead.
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "promptCacheRetention",
			Details: "promptCacheRetention is not supported by GPT-6 and later models; use promptCacheOptions instead",
		})
	}

	body := map[string]interface{}{
		"model": m.requestModel(),
		"input": input,
	}
	if stream {
		body["stream"] = true
	}

	effort := reasoningEffort
	// TS resolvedReasoningSummary: the option when present (null included),
	// else "detailed" for a resolved effort other than none.
	resolvedReasoningSummary := reasoningSummary
	summaryResolved := reasoningSummaryString
	if !reasoningSummarySet && effortResolved && effort != "none" {
		resolvedReasoningSummary, summaryResolved = "detailed", true
	}
	if isReasoning && (effortResolved || summaryResolved || reasoningMode != "" || reasoningContext != "") {
		reasoning := map[string]interface{}{}
		if effortResolved {
			reasoning["effort"] = effort
		}
		if summaryResolved {
			reasoning["summary"] = resolvedReasoningSummary
		}
		// Row b2b1bb9 (Responses half): GPT-5.6 reasoningMode ("standard"/
		// "pro") and reasoningContext ("auto"/"current_turn"/"all_turns").
		if reasoningMode != "" {
			reasoning["mode"] = reasoningMode
		}
		if reasoningContext != "" {
			reasoning["context"] = reasoningContext
		}
		body["reasoning"] = reasoning
	}

	// Build the include list in TS order (user include, logprobs, web search
	// sources, code interpreter outputs, then reasoning.encrypted_content when
	// store=false on a reasoning model so multi-turn works without server-side
	// persistence).
	if responsesTopLogprobsIncluded(topLogprobs) {
		includeFields = appendUnique(includeFields, "message.output_text.logprobs")
	}
	if includeWebSearchSources && (hasTool(opts.Tools, "openai.web_search") || hasTool(opts.Tools, "openai.web_search_preview")) {
		includeFields = appendUnique(includeFields, "web_search_call.action.sources")
	}
	if hasTool(opts.Tools, "openai.code_interpreter") {
		includeFields = appendUnique(includeFields, "code_interpreter_call.outputs")
	}
	if !store && isReasoning {
		includeFields = appendUnique(includeFields, "reasoning.encrypted_content")
	}

	// Temperature and top_p: forbidden for reasoning models except GPT-5.1 and
	// later families when reasoning effort is disabled.
	// Input configuration updates change the effort used to validate sampling
	// parameters (TS #22304).
	effectiveEffort := effort
	for _, item := range input {
		if m0, ok := item.(map[string]interface{}); ok && m0["type"] == "configuration_update" {
			if r, ok := m0["reasoning"].(map[string]interface{}); ok {
				if e, ok := r["effort"].(string); ok {
					effectiveEffort = e
				}
			}
		}
	}
	if !isReasoning {
		if reasoningEffortSet {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "reasoningEffort",
				Details: "reasoningEffort is not supported for non-reasoning models",
			})
		}
		if reasoningSummaryString {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "reasoningSummary",
				Details: "reasoningSummary is not supported for non-reasoning models",
			})
		}
		if reasoningMode != "" {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "reasoningMode",
				Details: "reasoningMode is not supported for non-reasoning models",
			})
		}
		if reasoningContext != "" {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "reasoningContext",
				Details: "reasoningContext is not supported for non-reasoning models",
			})
		}
	}
	supportsNonReasoningParams := !isReasoning || (effectiveEffort == "none" && supportsNonReasoningParameters(m.modelID))
	if supportsNonReasoningParams {
		if opts.Temperature != nil {
			body["temperature"] = *opts.Temperature
		}
		if opts.TopP != nil {
			body["top_p"] = *opts.TopP
		}
	} else {
		if opts.Temperature != nil {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "temperature",
				Details: "temperature is not supported for reasoning models",
			})
		}
		if opts.TopP != nil {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "topP",
				Details: "topP is not supported for reasoning models",
			})
		}
		// Some models do not support logprobs while reasoning is active
		// (TS endpoints.responses.logprobsRequireNonReasoning).
		if modelCapabilities.ResponsesLogprobsRequireNonReasoning && (topLogprobs != nil || sliceHas(includeFields, "message.output_text.logprobs")) {
			topLogprobs = nil
			filtered := includeFields[:0:0]
			for _, v := range includeFields {
				if v != "message.output_text.logprobs" {
					filtered = append(filtered, v)
				}
			}
			includeFields = filtered
			if len(filtered) == 0 {
				// TS: an emptied include list becomes undefined (omitted,
				// even when the option was an explicit null).
				includeExplicit = false
				includeCleared = true
			}
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "logprobs",
				Details: "logprobs is not supported for reasoning models",
			})
		}
	}

	if opts.MaxTokens != nil {
		body["max_output_tokens"] = *opts.MaxTokens
	}

	// Response format and/or text verbosity → "text" object.
	// TS only creates text.format for responseFormat.type === "json".
	if hasJSONFormat || requestTextFormat != nil || textVerbosity != "" {
		textObj := map[string]interface{}{}
		if requestTextFormat != nil {
			textObj["format"] = requestTextFormat
		} else if hasJSONFormat {
			if opts.ResponseFormat.Schema != nil {
				responseSchema := normalizedResponseSchema
				format := map[string]interface{}{
					"type":   "json_schema",
					"strict": strictJSONSchema,
					"name":   opts.ResponseFormat.Name,
					"schema": responseSchema,
				}
				if format["name"] == "" {
					format["name"] = "response"
				}
				if opts.ResponseFormat.Description != "" {
					format["description"] = opts.ResponseFormat.Description
				}
				textObj["format"] = format
			} else {
				textObj["format"] = map[string]interface{}{"type": "json_object"}
			}
		}
		if textVerbosity != "" {
			textObj["verbosity"] = textVerbosity
		}
		body["text"] = textObj
	}

	// Tools. TS appends every tool warning after all other warnings.
	var toolWarnings []types.Warning
	if len(opts.Tools) > 0 {
		if err := providerutils.ValidateUniqueToolNames(opts.Tools); err != nil {
			return nil, false, warnings, err
		}
		preparedTools, err := responses.PrepareToolsWithOptionsName(opts.Tools, providerOptionsName)
		if err != nil {
			return nil, false, nil, err
		}
		toolSchemaWarnings, err := normalizeResponsesToolSchemas(preparedTools, modelCapabilities.SupportsAsyncToolCalling)
		if err != nil {
			return nil, false, nil, err
		}
		toolWarnings = append(toolWarnings, toolSchemaWarnings...)
		body["tools"] = preparedTools
		if len(allowedToolNames) > 0 {
			allowedTools, allowedToolWarnings, err := responses.ResolveAllowedToolsWithOptionsName(opts.Tools, allowedToolNames, allowedToolsMode, providerOptionsName)
			toolWarnings = append(toolWarnings, allowedToolWarnings...)
			if err != nil {
				return nil, false, append(warnings, toolWarnings...), err
			}
			if allowedTools != nil {
				body["tool_choice"] = *allowedTools
			}
		} else if opts.ToolChoice.Type != "" {
			// TS prepareResponsesTools throws for an unknown tool choice type.
			if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
				return nil, false, append(warnings, toolWarnings...), err
			}
			if err := responses.CheckOmittedToolChoice(opts.Tools, opts.ToolChoice); err != nil {
				return nil, false, warnings, err
			}
			body["tool_choice"] = convertResponsesToolChoice(opts.ToolChoice, opts.Tools)
		}
	}

	if len(includeFields) > 0 {
		body["include"] = includeFields
	} else if hasNilProviderOption(openaiOpts, "include") && !includeCleared {
		body["include"] = nil
	} else if includeExplicit {
		body["include"] = []string{}
	}
	if topLogprobs != nil {
		body["top_logprobs"] = topLogprobs
	}

	// Provider options fields.
	if conversationSet {
		body["conversation"] = conversation
	} else if hasNilProviderOption(openaiOpts, "conversation") {
		body["conversation"] = nil
	}
	if metadata != nil || hasNilProviderOption(openaiOpts, "metadata") {
		body["metadata"] = metadata
	}
	if storeExplicit {
		body["store"] = store
	} else if hasNilProviderOption(openaiOpts, "store") {
		body["store"] = nil
	}
	if previousResponseIDSet {
		body["previous_response_id"] = previousResponseID
	} else if hasNilProviderOption(openaiOpts, "previousResponseId") {
		body["previous_response_id"] = nil
	}
	if promptCacheRetention != "" {
		// GPT-6+ drops it (warned about above).
		if modelCapabilities.SupportsPromptCacheRetention {
			body["prompt_cache_retention"] = promptCacheRetention
		}
	} else if hasNilProviderOption(openaiOpts, "promptCacheRetention") {
		body["prompt_cache_retention"] = nil
	}
	if promptCacheKeySet {
		body["prompt_cache_key"] = promptCacheKey
	} else if hasNilProviderOption(openaiOpts, "promptCacheKey") {
		body["prompt_cache_key"] = nil
	}
	if promptCacheOptions != nil {
		body["prompt_cache_options"] = promptCacheOptions
	}
	if serviceTier != "" {
		switch serviceTier {
		case "flex":
			if supportsFlexProcessing(m.modelID) {
				body["service_tier"] = serviceTier
			} else {
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: "serviceTier",
					Details: "flex processing is only available for o3, o4-mini, and gpt-5 models",
				})
			}
		case "priority", "fast":
			// "fast" is an alias for priority processing (row 4cd4548) and
			// is gated the same way.
			if supportsPriorityProcessing(m.modelID) {
				body["service_tier"] = serviceTier
			} else {
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: "serviceTier",
					Details: "priority processing is only available for supported models (gpt-4, gpt-5, gpt-5-mini, o3, o4-mini) and requires Enterprise access. gpt-5-nano is not supported",
				})
			}
		default:
			body["service_tier"] = serviceTier
		}
	} else if hasNilProviderOption(openaiOpts, "serviceTier") {
		body["service_tier"] = nil
	}
	if userSet {
		body["user"] = user
	} else if hasNilProviderOption(openaiOpts, "user") {
		body["user"] = nil
	}
	if instructionsSet {
		body["instructions"] = instructions
	} else if hasNilProviderOption(openaiOpts, "instructions") {
		body["instructions"] = nil
	}
	if safetyIdentifierSet {
		body["safety_identifier"] = safetyIdentifier
	} else if hasNilProviderOption(openaiOpts, "safetyIdentifier") {
		body["safety_identifier"] = nil
	}
	if maxToolCalls != nil {
		body["max_tool_calls"] = maxToolCalls
	} else if hasNilProviderOption(openaiOpts, "maxToolCalls") {
		body["max_tool_calls"] = nil
	}
	if parallelToolCalls != nil {
		body["parallel_tool_calls"] = *parallelToolCalls
	} else if hasNilProviderOption(openaiOpts, "parallelToolCalls") {
		body["parallel_tool_calls"] = nil
	}
	if truncation != "" {
		body["truncation"] = truncation
	} else if hasNilProviderOption(openaiOpts, "truncation") {
		body["truncation"] = nil
	}
	if len(contextManagement) > 0 || contextManagementExplicit {
		body["context_management"] = contextManagement
	}

	return body, store, append(warnings, toolWarnings...), nil
}

func stringSliceFromInterface(value interface{}) []string {
	switch v := value.(type) {
	case []string:
		return v
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func intFromInterface(value interface{}) (int, bool) {
	if v, ok := value.(json.Number); ok {
		if i, err := v.Int64(); err == nil {
			return int(i), true
		}
		return 0, false
	}
	// Every Go integer and float kind (int32, uint16, float32, ...).
	return providerutils.OpenAICompatibleIntOption(map[string]interface{}{"v": value}, "v")
}

// responsesTopLogprobs mirrors TS: a number is sent verbatim as top_logprobs
// (including 0), true maps to TOP_LOGPROBS_MAX (20). Only a non-zero value
// also adds the message.output_text.logprobs include (see
// responsesTopLogprobsIncluded).
func responsesTopLogprobs(value interface{}) (interface{}, bool) {
	if v, ok := value.(bool); ok {
		if v {
			return 20, true
		}
		return nil, false
	}
	return responsesJSNumber(value)
}

// responsesJSNumber reads a numeric option as the JS number TS sends: an int
// when integral, else the float64 (z.number() keeps a fraction).
func responsesJSNumber(value interface{}) (interface{}, bool) {
	switch v := value.(type) {
	case float64:
		// An int only when it fits the platform int (32-bit included); a
		// larger integral double stays float64, which encodes the same.
		if v == math.Trunc(v) && math.Abs(v) <= 1<<53 && v >= math.MinInt && v <= math.MaxInt {
			return int(v), true
		}
		return v, true
	case float32:
		return responsesJSNumber(float64(v))
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return responsesJSNumber(f)
		}
		return nil, false
	}
	if i, ok := intFromInterface(value); ok {
		return i, true
	}
	return nil, false
}

// responsesTopLogprobsIncluded is TS's `if (topLogprobs)` truthiness check.
func responsesTopLogprobsIncluded(v interface{}) bool {
	switch n := v.(type) {
	case int:
		return n != 0
	case float64:
		return n != 0
	}
	return false
}

func responsesContextManagement(value interface{}) []map[string]interface{} {
	var entries []map[string]interface{}
	switch v := value.(type) {
	case []map[string]interface{}:
		entries = v
	case []interface{}:
		entries = make([]map[string]interface{}, 0, len(v))
		for _, entry := range v {
			if m, ok := entry.(map[string]interface{}); ok {
				entries = append(entries, m)
			}
		}
	default:
		return nil
	}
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
	return out
}

func hasNilProviderOption(options map[string]interface{}, key string) bool {
	if options == nil {
		return false
	}
	value, ok := options[key]
	return ok && value == nil
}

// supportsFlexProcessing delegates to GetLanguageModelCapabilities (34c53c0),
// which ports TypeScript's regex-based GPT/o-series version parsing instead
// of the previous ad-hoc prefix list.
func supportsFlexProcessing(modelID string) bool {
	return GetLanguageModelCapabilities(modelID).SupportsFlexProcessing
}

// supportsPriorityProcessing delegates to GetLanguageModelCapabilities
// (34c53c0).
func supportsPriorityProcessing(modelID string) bool {
	return GetLanguageModelCapabilities(modelID).SupportsPriorityProcessing
}

// convertResponsesToolChoice maps a types.ToolChoice to the Responses API format.
func convertResponsesToolChoice(tc types.ToolChoice, tools []types.Tool) interface{} {
	switch tc.Type {
	case types.ToolChoiceNone:
		return "none"
	case types.ToolChoiceRequired:
		return "required"
	case types.ToolChoiceTool:
		name, tool := resolveResponsesToolChoiceName(tc.ToolName, tools)
		switch name {
		case "code_interpreter", "file_search", "image_generation", "web_search_preview", "web_search", "mcp", "apply_patch", "computer", "programmatic_tool_calling":
			return map[string]interface{}{"type": name}
		}
		if tool != nil {
			if isOpenAICustomSDKTool(*tool) {
				return map[string]interface{}{"type": "custom", "name": name}
			}
		}
		return map[string]interface{}{
			"type": "function",
			"name": name,
		}
	default:
		return "auto"
	}
}

// normalizeResponsesToolSchemas normalizes the "parameters" JSON Schema of
// every function tool (including tools grouped under a namespace) for
// OpenAI structured outputs (d5e3024, 411b3f2: drop propertyNames /
// lookaround patterns), mirroring the chat model's
// normalizeOpenAIChatToolSchemas. It mutates tools in place.
func normalizeResponsesToolSchemas(tools []interface{}, supportsAsync bool) ([]types.Warning, error) {
	var warnings []types.Warning
	for i, t := range tools {
		switch v := t.(type) {
		case responses.FunctionToolDef:
			normalized, toolWarnings, err := normalizeResponsesFunctionToolDef(v, supportsAsync)
			if err != nil {
				return nil, err
			}
			warnings = append(warnings, toolWarnings...)
			tools[i] = normalized
		case responses.CustomToolDef:
			toolWarnings := gateResponsesToolAsync(&v.Async, v.Name, supportsAsync)
			warnings = append(warnings, toolWarnings...)
			tools[i] = v
		case *responses.NamespaceToolDef:
			// PrepareToolsWithError always stores namespaces as pointers, so
			// mutating v.Tools mutates the shared underlying struct.
			for j, fn := range v.Tools {
				normalized, toolWarnings, err := normalizeResponsesFunctionToolDef(fn, supportsAsync)
				if err != nil {
					return nil, err
				}
				warnings = append(warnings, toolWarnings...)
				v.Tools[j] = normalized
			}
		}
	}
	return warnings, nil
}

func normalizeResponsesFunctionToolDef(fn responses.FunctionToolDef, supportsAsync bool) (responses.FunctionToolDef, []types.Warning, error) {
	// TS order: the async warning (resolveAsyncToolOption runs as an
	// argument of prepareFunctionTool), then the input schema's, then the
	// output schema's normalization warnings.
	warnings := gateResponsesToolAsync(&fn.Async, fn.Name, supportsAsync)
	if fn.Parameters != nil {
		normalized, schemaWarnings, err := NormalizeOpenAISchemaValue(fn.Parameters)
		if err != nil {
			return fn, nil, err
		}
		fn.Parameters = normalized
		warnings = append(warnings, schemaWarnings...)
	}
	// TS prepareFunctionTool normalizes options.outputSchema the same way.
	if fn.OutputSchema != nil {
		normalized, schemaWarnings, err := NormalizeOpenAISchemaValue(fn.OutputSchema)
		if err != nil {
			return fn, nil, err
		}
		fn.OutputSchema = normalized
		warnings = append(warnings, schemaWarnings...)
	}
	return fn, warnings, nil
}

// gateResponsesToolAsync implements row 4a09793's model gating: async tool
// calling is only supported by GPT-6 and later models. If async=true was
// requested on an unsupported model, drop it and warn, mirroring TS
// resolveAsyncToolOption.
func gateResponsesToolAsync(async **bool, toolName string, supportsAsync bool) []types.Warning {
	if *async == nil || !**async || supportsAsync {
		return nil
	}
	*async = nil
	return []types.Warning{{
		Type:    "unsupported",
		Feature: fmt.Sprintf("async tool calling for \"%s\"", toolName),
		Details: "Async tool calling is only supported by GPT-6 and later models.",
	}}
}

func resolveResponsesToolChoiceName(name string, tools []types.Tool) (string, *types.Tool) {
	providerNames := map[string]string{
		"openai.code_interpreter":          "code_interpreter",
		"openai.file_search":               "file_search",
		"openai.image_generation":          "image_generation",
		"openai.web_search_preview":        "web_search_preview",
		"openai.web_search":                "web_search",
		"openai.mcp":                       "mcp",
		"openai.apply_patch":               "apply_patch",
		"openai.computer":                  "computer",
		"openai.programmatic_tool_calling": "programmatic_tool_calling",
		"code_interpreter":                 "code_interpreter",
		"file_search":                      "file_search",
		"image_generation":                 "image_generation",
		"web_search_preview":               "web_search_preview",
		"web_search":                       "web_search",
		"mcp":                              "mcp",
		"apply_patch":                      "apply_patch",
		"computer":                         "computer",
		"programmatic_tool_calling":        "programmatic_tool_calling",
	}
	if mapped, ok := providerNames[name]; ok {
		for i := range tools {
			if tools[i].Name == name || providerutils.ProviderToolID(tools[i]) == "openai."+mapped {
				if name != mapped && !providerutils.IsProviderToolType(tools[i]) {
					// the prefixed id spelling of a hosted tool, naming a function
					// tool: the function is chosen, as given
					return name, &tools[i]
				}
				return mapped, &tools[i]
			}
		}
		return mapped, nil
	}
	for i := range tools {
		tool := &tools[i]
		id := providerutils.ProviderToolID(*tool) // "" unless Type is provider
		if tool.Name == name || (id != "" && id == name) {
			if mapped, ok := providerNames[id]; ok {
				return mapped, tool
			}
			return tool.Name, tool
		}
	}
	return name, nil
}

// appendUnique appends s to slice if not already present.
func appendUnique(slice []string, s string) []string {
	for _, v := range slice {
		if v == s {
			return slice
		}
	}
	return append(slice, s)
}

func customToolNames(tools []types.Tool) map[string]bool {
	if len(tools) == 0 {
		return nil
	}
	names := map[string]bool{}
	for _, tool := range tools {
		if isOpenAICustomSDKTool(tool) {
			names[tool.Name] = true
		}
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

// responsesLogprobsRequested mirrors TS's truthiness check of
// providerOptions[providerOptionsName].logprobs (true or a non-zero number).
func responsesLogprobsRequested(providerOptions map[string]interface{}, providerName string) bool {
	opts, _ := providerutils.NormalizeProviderOptionsObject(providerOptions[providerName])
	switch v := opts["logprobs"].(type) {
	case bool:
		return v
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	}
	return false
}

// openAIProviderToolNames maps each declared OpenAI provider tool's SDK name
// to its bare provider tool name (TS createToolNameMapping providerToolNames).
func openAIProviderToolNames(tools []types.Tool) map[string]string {
	var m map[string]string
	for _, tool := range tools {
		// openai.custom is not in TS providerToolNames: a custom tool keeps
		// its own name.
		id := providerutils.ProviderToolID(tool)
		if tool.Name == "" || !strings.HasPrefix(id, "openai.") || id == "openai.custom" {
			continue
		}
		if m == nil {
			m = map[string]string{}
		}
		m[tool.Name] = strings.TrimPrefix(id, "openai.")
	}
	return m
}

func hasTool(tools []types.Tool, name string) bool {
	for _, tool := range tools {
		if providerutils.ProviderToolID(tool) == name {
			return true
		}
	}
	return false
}

// toolSearchToolName returns the SDK tool name of the tool whose ProviderID
// is "openai.tool_search", if any is present in this request. Matches TS
// `getOpenAIToolName('openai.tool_search')`. Returns "" when absent -- some
// callers need that "not present" signal, so this does not itself apply the
// bare-name fallback (see openAIProviderToolDisplayName for that).
func toolSearchToolName(tools []types.Tool) string {
	for _, tool := range tools {
		if providerutils.ProviderToolID(tool) == "openai.tool_search" {
			return tool.Name
		}
	}
	return ""
}

// openAIProviderToolDisplayName resolves the tool name to surface on
// tool-call/tool-result content for a hosted provider tool, mirroring TS's
// `toolNameMapping.toCustomToolName(bareName)`: a "provider" tool with the
// given ProviderID present in the request lends its custom SDK Name (e.g.
// registering openai.image_generation as name "generateImage" surfaces
// "generateImage"); otherwise the bare, unprefixed provider tool identity
// (e.g. "image_generation", not "openai.image_generation") is used, matching
// TS's untouched fallback -- TS's providerToolNames table maps every one of
// these ids to its bare identity string, and toCustomToolName returns that
// input unchanged when no custom mapping exists.
// openAIDeclaredToolName resolves the SDK-facing name of the declared OpenAI
// provider tool with the given id: a tool identified by ProviderID, or by a
// Name equal to the id (the openai.* constructors), reports its own Name (TS
// toolNameMapping.toCustomToolName); an undeclared tool reports the bare
// provider name.
func openAIDeclaredToolName(tools []types.Tool, providerID, bareName string) string {
	for _, tool := range tools {
		if providerutils.ProviderToolID(tool) == providerID {
			return tool.Name
		}
	}
	return bareName
}

func openAIProviderToolDisplayName(tools []types.Tool, providerID, bareName string) string {
	for _, tool := range tools {
		// TS toolNameMapping.toCustomToolName(bareName) is the tool's own name
		// (its record key), whatever it is: a typed tool keeps its own Name even
		// when that is its id, so a hosted call can never be reported under the
		// name of a caller's function tool.
		if providerutils.ProviderToolID(tool) == providerID {
			return tool.Name
		}
	}
	return bareName
}

// openAIResponsesCustomToolName is TS toolNameMapping.toCustomToolName of a
// custom_tool_call's name: a name equal to a mapped provider tool's wire name
// (createToolNameMapping providerToolNames) reports that declared provider
// tool's name; any other name is returned as is.
func openAIResponsesCustomToolName(tools []types.Tool, name string) string {
	switch name {
	case "code_interpreter", "computer", "file_search", "image_generation",
		"local_shell", "shell", "web_search", "web_search_preview", "mcp",
		"apply_patch", "tool_search", "programmatic_tool_calling":
		return openAIProviderToolDisplayName(tools, "openai."+name, name)
	}
	return name
}

// openAIToolSearchDisplayName is the tool name of tool_search calls and
// outputs: the declared tool_search tool's Name (TS
// toolNameMapping.toCustomToolName), else "tool_search". Stream and generate
// use the same name, and a client-mode call names a tool the SDK can run.
func openAIToolSearchDisplayName(tools []types.Tool) string {
	if name := toolSearchToolName(tools); name != "" {
		return name
	}
	return "tool_search"
}

// isOpenAICustomSDKTool reports whether tool is an OpenAI custom tool: an
// openaitool.CustomTool (CustomTool.ToTool) or a TS-shaped "openai.custom"
// provider tool.
func isOpenAICustomSDKTool(tool types.Tool) bool {
	if !providerutils.IsProviderToolType(tool) {
		return false
	}
	if _, ok := tool.ProviderOptions.(openaitool.CustomTool); ok {
		return true
	}
	return providerutils.ProviderToolID(tool) == "openai.custom"
}

// outputSchemaToolNames returns the set of function tool names that declared
// providerOptions.openai.outputSchema, so the input converter can JSON-encode
// their text-like results.
func outputSchemaToolNames(tools []types.Tool) map[string]bool {
	if len(tools) == 0 {
		return nil
	}
	names := map[string]bool{}
	for _, tool := range tools {
		options, ok := optionsObject(tool.ProviderOptions)
		if !ok {
			continue
		}
		openaiOptions, ok := optionsObject(options["openai"])
		if !ok {
			continue
		}
		if openaiOptions["outputSchema"] != nil {
			names[tool.Name] = true
		}
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

// extractApprovalRequestIDToToolCallIDFromPrompt extracts a mapping from MCP
// approval request IDs to their corresponding tool call IDs from the prompt.
// When an MCP tool requires approval, the SDK generates a dummy tool call ID
// to track the pending approval. When the caller responds to the approval
// (and the conversation continues in a later turn), this maps the approval
// request ID back to that dummy tool call ID so a later mcp_call for the
// same approval references the correct tool call. Mirrors TS's
// extractApprovalRequestIdToToolCallIdMapping.
func extractApprovalRequestIDToToolCallIDFromPrompt(prompt types.Prompt) map[string]string {
	mapping := map[string]string{}
	for _, message := range prompt.Messages {
		if message.Role != types.RoleAssistant {
			continue
		}
		for _, part := range message.Content {
			toolCall, ok := part.(types.ToolCallContent)
			if !ok {
				continue
			}
			openaiOpts, ok := optionsObject(toolCall.ProviderOptions["openai"])
			if !ok {
				continue
			}
			// TS approvalRequestId != null: a present "" is a key too.
			approvalRequestID, ok := openaiOpts["approvalRequestId"].(string)
			if !ok {
				continue
			}
			mapping[approvalRequestID] = toolCall.ToolCallID
		}
	}
	return mapping
}

func responsesWebSearchToolName(tools []types.Tool) string {
	for _, tool := range tools {
		id := providerutils.ProviderToolID(tool)
		switch id {
		case "openai.web_search_preview", "openai.web_search":
			if tool.Name != "" {
				return tool.Name
			}
			return strings.TrimPrefix(id, "openai.")
		}
	}
	return "web_search"
}

// ─────────────────────────────────────────────────────────────────────────────
// Non-streaming response conversion
// ─────────────────────────────────────────────────────────────────────────────

// responsesStructuredOutputText returns the text of the last "final_answer"
// message in output (all of its content parts joined), or nil when there is
// none. A Responses API response can hold several assistant messages with
// JSON; concatenating them breaks structured-output parsing, so JSON output
// is parsed from the last final answer only while every message stays in
// the generated content (TS structuredOutputText, #23895).
func responsesStructuredOutputText(output []json.RawMessage) *string {
	var selected *string
	for _, rawItem := range output {
		var peek struct {
			Type string `json:"type"`
		}
		if jsonexact.Unmarshal(rawItem, &peek) != nil || peek.Type != "message" {
			continue
		}
		var item responses.AssistantMessageItem
		if jsonexact.Unmarshal(rawItem, &item) != nil || item.Phase == nil || *item.Phase != "final_answer" {
			continue
		}
		var text strings.Builder
		for _, part := range item.Content {
			if part.Type == "refusal" {
				text.WriteString(part.Refusal) // TS 6b97088662
				continue
			}
			text.WriteString(part.Text)
		}
		joined := text.String()
		selected = &joined
	}
	return selected
}

func (m *ResponsesLanguageModel) convertResponse(resp responses.ResponsesAPIResponse, store bool, webSearchToolName string, tools []types.Tool, approvalFromPrompt map[string]string, providerOptionsName ...string) (*types.GenerateResult, error) {
	providerName := "openai"
	if len(providerOptionsName) > 0 && providerOptionsName[0] != "" {
		providerName = providerOptionsName[0]
	}
	result := &types.GenerateResult{
		Usage:       convertResponsesUsage(resp.Usage),
		RawResponse: resp,
	}

	var toolCalls []types.ToolCall
	// hostedToolSearchCallIds pairs a server-executed tool_search_call with
	// its following tool_search_output in FIFO order (row e6a2992 area;
	// mirrors TS `hostedToolSearchCallIds`), since hosted tool_search_output
	// items report call_id: null.
	var hostedToolSearchCallIds []string
	// hasFunctionCall tracks client-side tool calls for the finish reason
	// (TS hasFunctionCall); provider-executed tools don't count.
	hasFunctionCall := false
	// hasRefusal: a refusal content part (TS 6b97088662); with no
	// incomplete reason and no client tool call the finish is content-filter.
	hasRefusal := false
	hasWebSearchActionSources, hasFileSearchResults := openAIResponseRetrievalFlags(resp.Output)
	retrievedFileIDs := map[string]bool{}
	// pushCall records a client tool call and puts its tool-call part in the
	// content at the output item's position: TS doGenerate pushes every part
	// in output order, so a function call that precedes a message stays ahead
	// of its text (and of the next step's message items).
	pushCall := func(tc types.ToolCall) {
		toolCalls = append(toolCalls, tc)
		result.Content = append(result.Content, responsesToolCallContent(tc))
	}

	for _, rawItem := range resp.Output {
		// Peek at type field.
		var peek struct {
			Type string `json:"type"`
		}
		if err := jsonexact.Unmarshal(rawItem, &peek); err != nil {
			continue
		}
		if responsesItemIsFunctionCall(peek.Type, rawItem, false) {
			hasFunctionCall = true
		}

		switch peek.Type {
		case "message":
			var item responses.AssistantMessageItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			for _, part := range item.Content {
				if part.Type == "refusal" {
					// TS 6b97088662: the refusal is a text part with
					// {itemId, phase} metadata only (no annotations, no
					// logprobs).
					hasRefusal = true
					result.Text += part.Refusal
					text := types.TextContent{Text: part.Refusal}
					if meta := openAIResponsesMessageProviderOptions(providerName, item.ID, item.Phase, nil); meta != nil {
						text.ProviderOptions = meta
						text.ProviderMetadata, _ = jsonstr.Marshal(meta)
					}
					result.Content = append(result.Content, text)
					continue
				}
				result.Text += part.Text
				msgMeta := openAIResponsesMessageProviderOptions(providerName, item.ID, item.Phase, part.Annotations)
				text := types.TextContent{
					Text:            part.Text,
					Citations:       openAIAnnotationCitations(providerName, part.Annotations),
					ProviderOptions: msgMeta,
				}
				// TS exposes the same data as the part's providerMetadata.
				if msgMeta != nil {
					text.ProviderMetadata, _ = jsonstr.Marshal(msgMeta)
				}
				result.Content = append(result.Content, text)
				for _, ann := range part.Annotations {
					// Use citation-derived sources only when retrieval data
					// is unavailable.
					if openAIAnnotationHasRetrievedSource(ann, hasWebSearchActionSources, hasFileSearchResults) {
						continue
					}
					if src, ok := openAIAnnotationToSource(providerName, ann, streaming.GenerateID()); ok {
						result.Content = append(result.Content, src)
					}
				}
			}

		case "function_call":
			var item responses.FunctionCallItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			// Row 6be0f51: expand an internal "parallel" wrapper call into
			// one tool call per nested recipient, when every recipient names
			// a declared function tool.
			if expanded, ok := responses.ExpandParallelToolCall(item.CallID, item.Name, item.Arguments, item.ID, tools, providerName); ok {
				for _, tc := range expanded {
					pushCall(tc)
				}
				continue
			}
			var args map[string]interface{}
			jsonexact.Unmarshal([]byte(item.Arguments), &args) //nolint:errcheck
			tc := types.ToolCall{
				ID:               item.CallID,
				ToolName:         item.Name,
				Arguments:        args,
				RawArguments:     item.Arguments,
				ProviderMetadata: openAIResponsesToolCallMetadata(providerName, item.ID, responsesRawItemString(rawItem, "namespace"), item.Async, item.Caller),
			}
			pushCall(tc)

		case "apply_patch_call":
			// Row 45f2b6a: decode into a tool call ({callId, operation}) and
			// drive a tool-calls finish reason like any other tool call.
			var item responses.ApplyPatchCall
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			rawArgs := marshalNoEscape(map[string]interface{}{
				"callId":    item.CallID,
				"operation": item.Operation,
			})
			var args map[string]interface{}
			jsonexact.Unmarshal(rawArgs, &args) //nolint:errcheck
			itemID := ""
			if item.ID != nil {
				itemID = *item.ID
			}
			pushCall(types.ToolCall{
				ID:               item.CallID,
				ToolName:         openAIDeclaredToolName(tools, "openai.apply_patch", "apply_patch"),
				Arguments:        args,
				RawArguments:     string(rawArgs),
				ProviderMetadata: openAIResponsesToolCallMetadata(providerName, itemID, nil, nil, nil),
			})

		case "computer_call":
			// Row 0063c2d: decode a batch of UI actions into a tool call.
			var item responses.ComputerCall
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			computerItemID := ""
			if item.ID != nil {
				computerItemID = *item.ID
			}
			if item.CallID == nil {
				// A null call_id means this call is fully server-executed
				// with no client round-trip: emit the immediate
				// "computer_use" tool-call/tool-result pair TS produces,
				// instead of a client-executable "computer" tool call.
				tc := types.ToolCall{
					ID:               computerItemID,
					ToolName:         "computer_use",
					Arguments:        map[string]interface{}{},
					ProviderExecuted: true,
				}
				toolCalls = append(toolCalls, tc)
				result.Content = append(result.Content,
					types.ToolCallContent{
						ToolCallID:       computerItemID,
						ToolName:         "computer_use",
						Input:            "",
						Arguments:        map[string]interface{}{},
						ProviderExecuted: true,
					},
					types.ToolResultContent{
						ToolCallID: computerItemID,
						ToolName:   "computer_use",
						Result:     map[string]interface{}{"type": "computer_use_tool_result", "status": item.Status},
						// TS never sets providerExecuted on this tool-result,
						// only on the tool-call.
					},
				)
				continue
			}
			args, rawArgs := computerCallArguments(item, rawItem)
			pushCall(types.ToolCall{
				ID:               *item.CallID,
				ToolName:         openAIDeclaredToolName(tools, "openai.computer", "computer"),
				Arguments:        args,
				RawArguments:     rawArgs,
				ProviderMetadata: openAIResponsesToolCallMetadata(providerName, computerItemID, nil, nil, nil),
			})

		case "reasoning":
			// Parse encrypted_content and summary text.
			var item struct {
				Type             string  `json:"type"`
				ID               string  `json:"id,omitempty"`
				EncryptedContent *string `json:"encrypted_content,omitempty"` // TS ?? null: "" is kept
				Summary          []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"summary,omitempty"`
			}
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			// TS pushes one `reasoning` content entry per summary array
			// element (openai-responses-language-model.ts: "when there are
			// no summary parts, we need to add an empty reasoning part"),
			// not one entry with every part's text concatenated -- push an
			// empty summary_text part when there are none, matching TS's
			// fallback exactly.
			summaries := item.Summary
			if len(summaries) == 0 {
				summaries = []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}{{Type: "summary_text", Text: ""}}
			}
			encrypted := ""
			if item.EncryptedContent != nil {
				encrypted = *item.EncryptedContent
			}
			for _, s := range summaries {
				result.Content = append(result.Content, types.ReasoningContent{
					Text:             s.Text,
					EncryptedContent: encrypted,
					ProviderMetadata: openAIResponsesReasoningMetadataWithEncrypted(providerName, item.ID, item.EncryptedContent),
				})
			}

		case "custom_tool_call":
			var item responses.CustomToolCallItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			// TS: input: JSON.stringify(part.input) -- the JSON string literal
			// of the raw custom tool text.
			customRaw, _ := jsonstr.Marshal(item.Input)
			pushCall(types.ToolCall{
				ID:               item.CallID,
				ToolName:         openAIResponsesCustomToolName(tools, item.Name),
				Arguments:        map[string]interface{}{"input": item.Input},
				RawArguments:     string(customRaw),
				ProviderMetadata: openAIResponsesToolCallMetadata(providerName, item.ID, nil, item.Async, nil),
			})

		case "program":
			// Row 1f6dd3a: the hosted programmatic-tool-calling sandbox
			// generated and is executing this JavaScript program; the result
			// arrives as a separate "program_output" item below.
			var item responses.ProgramItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			args, rawArgs := programCallArguments(item)
			tc := types.ToolCall{
				ID:               item.CallID,
				ToolName:         openAIDeclaredToolName(tools, "openai.programmatic_tool_calling", "programmatic_tool_calling"),
				Arguments:        args,
				RawArguments:     rawArgs,
				ProviderExecuted: true,
				ProviderMetadata: openAIResponsesToolCallMetadata(providerName, item.ID, nil, nil, nil),
			}
			toolCalls = append(toolCalls, tc)
			result.Content = append(result.Content, types.ToolCallContent{
				ToolCallID:       item.CallID,
				ToolName:         openAIDeclaredToolName(tools, "openai.programmatic_tool_calling", "programmatic_tool_calling"),
				Input:            rawArgs,
				Arguments:        args,
				ProviderExecuted: true,
				// TS: providerMetadata {[providerOptionsName]: {itemId}}.
				ProviderMetadata: marshalOrNil(tc.ProviderMetadata),
			})

		case "program_output":
			// Row 1f6dd3a: the result of a "program" item's hosted execution.
			var item responses.ProgramOutputItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			result.Content = append(result.Content, types.ToolResultContent{
				ToolCallID: item.CallID,
				ToolName:   openAIDeclaredToolName(tools, "openai.programmatic_tool_calling", "programmatic_tool_calling"),
				Result:     map[string]interface{}{"result": item.Result, "status": item.Status},
				// TS never sets providerExecuted on this tool-result, only
				// on the tool-call; it carries the output item's id.
				ProviderMetadata: toRawMetadata(openAIResponsesToolCallMetadata(providerName, item.ID, nil, nil, nil)),
			})

		case "web_search_call":
			var item WebSearchCallItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			toolName := webSearchToolName
			if toolName == "" {
				toolName = "web_search"
			}
			tc := types.ToolCall{
				ID:               item.ID,
				ToolName:         toolName,
				Arguments:        map[string]interface{}{},
				ProviderExecuted: true,
			}
			toolCalls = append(toolCalls, tc)
			webSearchResult := types.ToolResultContent{
				ToolCallID: item.ID,
				ToolName:   toolName,
				Result:     mapWebSearchOutput(item.Action),
				// TS never sets providerExecuted on this tool-result,
				// only on the tool-call.
			}
			if isFailedWebSearchStatus(item.Status) {
				// TS mapWebSearchResult: an unfinished search is a tool error.
				webSearchResult.Result = map[string]interface{}{"status": item.Status}
				webSearchResult.Error = item.Status
			}
			result.Content = append(result.Content,
				types.ToolCallContent{
					ToolCallID:       item.ID,
					ToolName:         toolName,
					Input:            "{}",
					Arguments:        map[string]interface{}{},
					ProviderExecuted: true,
				},
				webSearchResult,
			)
			for _, src := range openAIWebSearchActionSources(item.Action, streaming.GenerateID) {
				result.Content = append(result.Content, src)
			}

		case "local_shell_call":
			if tc, ok := openAILocalShellToolCall(providerName, tools, rawItem, false); ok {
				pushCall(tc)
			}

		case "shell_call":
			if tc, ok := openAIShellToolCall(providerName, tools, rawItem); ok {
				if !tc.ProviderExecuted {
					pushCall(tc)
				} else {
					toolCalls = append(toolCalls, tc)
					// Hosted-container shell calls are provider-executed:
					// TS reports the call in content next to its output.
					result.Content = append(result.Content, types.ToolCallContent{
						ToolCallID:       tc.ID,
						ToolName:         tc.ToolName,
						Input:            tc.RawArguments,
						Arguments:        tc.Arguments,
						ProviderExecuted: true,
						ProviderMetadata: marshalOrNil(tc.ProviderMetadata),
					})
				}
			}

		case "shell_call_output":
			if tr, ok := openAIShellToolResult(tools, rawItem); ok {
				result.Content = append(result.Content, tr)
			}

		case "compaction":
			var item responses.CompactionEvent
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			chunk := responses.CompactionEventToChunkForProvider(item, providerName)
			if chunk.CustomContent != nil {
				result.Content = append(result.Content, *chunk.CustomContent)
			}

		case "image_generation_call":
			var item responses.ImageGenerationCallItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			imageGenToolName := openAIProviderToolDisplayName(tools, "openai.image_generation", "image_generation")
			toolCalls = append(toolCalls, types.ToolCall{
				ID:               item.ID,
				ToolName:         imageGenToolName,
				Arguments:        map[string]interface{}{},
				ProviderExecuted: true,
			})
			result.Content = append(result.Content,
				types.ToolCallContent{
					ToolCallID:       item.ID,
					ToolName:         imageGenToolName,
					Input:            "{}",
					Arguments:        map[string]interface{}{},
					ProviderExecuted: true,
				},
				types.ToolResultContent{
					ToolCallID: item.ID,
					ToolName:   imageGenToolName,
					Result:     map[string]interface{}{"result": item.Result},
					// TS never sets providerExecuted on this tool-result,
					// only on the tool-call.
				},
			)

		case "tool_search_call":
			var item responses.ToolSearchCallItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			toolName := openAIToolSearchDisplayName(tools)
			isHosted := item.Execution == "server"
			toolCallID := item.ID
			if item.CallID != nil {
				toolCallID = *item.CallID
			}
			if isHosted {
				hostedToolSearchCallIds = append(hostedToolSearchCallIds, toolCallID)
			}
			inputRaw := marshalNoEscape(map[string]interface{}{
				"arguments": item.Arguments,
				"call_id":   item.CallID,
			})
			tc := types.ToolCall{
				ID:               toolCallID,
				ToolName:         toolName,
				RawArguments:     string(inputRaw),
				ProviderMetadata: openAIResponsesToolCallMetadata(providerName, item.ID, nil, nil, nil),
			}
			jsonexact.Unmarshal(inputRaw, &tc.Arguments) //nolint:errcheck
			if isHosted {
				tc.ProviderExecuted = true
			}
			pushCall(tc)

		case "tool_search_output":
			var item responses.ToolSearchOutputItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			toolCallID := item.ID
			if item.CallID != nil {
				toolCallID = *item.CallID
			} else if len(hostedToolSearchCallIds) > 0 {
				toolCallID = hostedToolSearchCallIds[0]
				hostedToolSearchCallIds = hostedToolSearchCallIds[1:]
			}
			matchedTools := make([]interface{}, 0, len(item.Tools))
			for _, t := range item.Tools {
				var v interface{}
				jsonexact.Unmarshal(t, &v) //nolint:errcheck
				matchedTools = append(matchedTools, v)
			}
			result.Content = append(result.Content, types.ToolResultContent{
				ToolCallID:       toolCallID,
				ToolName:         openAIToolSearchDisplayName(tools),
				Result:           map[string]interface{}{"tools": matchedTools},
				ProviderMetadata: toRawMetadata(openAIResponsesToolCallMetadata(providerName, item.ID, nil, nil, nil)),
			})

		case "file_search_call":
			var item responses.FileSearchCallItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			fileSearchToolName := openAIProviderToolDisplayName(tools, "openai.file_search", "file_search")
			toolCalls = append(toolCalls, types.ToolCall{
				ID:               item.ID,
				ToolName:         fileSearchToolName,
				Arguments:        map[string]interface{}{},
				ProviderExecuted: true,
			})
			var results interface{}
			if item.Results != nil {
				mapped := make([]map[string]interface{}, 0, len(item.Results))
				for _, r := range item.Results {
					mapped = append(mapped, map[string]interface{}{
						"attributes": r.Attributes,
						"fileId":     r.FileID,
						"filename":   r.Filename,
						"score":      r.Score,
						"text":       r.Text,
					})
				}
				results = mapped
			}
			result.Content = append(result.Content,
				types.ToolCallContent{
					ToolCallID:       item.ID,
					ToolName:         fileSearchToolName,
					Input:            "{}",
					Arguments:        map[string]interface{}{},
					ProviderExecuted: true,
				},
				types.ToolResultContent{
					ToolCallID: item.ID,
					ToolName:   fileSearchToolName,
					Result:     map[string]interface{}{"queries": item.Queries, "results": results},
					// TS never sets providerExecuted on this tool-result,
					// only on the tool-call.
				},
			)
			for _, r := range item.Results {
				if src, ok := openAIFileSearchResultSource(providerName, r, retrievedFileIDs, streaming.GenerateID()); ok {
					result.Content = append(result.Content, src)
				}
			}

		case "code_interpreter_call":
			var item responses.CodeInterpreterCallItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			// TS's schema is `code: z.string().nullable()`, always present
			// (null when absent) since JSON.stringify still includes a
			// null-valued key -- include "code" explicitly here too, not
			// only when non-nil.
			var codeValue interface{}
			if item.Code != nil {
				codeValue = *item.Code
			}
			codeArgs := map[string]interface{}{"containerId": item.ContainerID, "code": codeValue}
			rawCodeArgs := marshalNoEscape(codeArgs)
			codeInterpreterToolName := openAIProviderToolDisplayName(tools, "openai.code_interpreter", "code_interpreter")
			toolCalls = append(toolCalls, types.ToolCall{
				ID:               item.ID,
				ToolName:         codeInterpreterToolName,
				Arguments:        codeArgs,
				RawArguments:     string(rawCodeArgs),
				ProviderExecuted: true,
			})
			outputs := make([]map[string]interface{}, 0, len(item.Outputs))
			for _, o := range item.Outputs {
				switch o.Type {
				case "logs":
					outputs = append(outputs, map[string]interface{}{"type": "logs", "logs": o.Logs})
				case "image":
					outputs = append(outputs, map[string]interface{}{"type": "image", "url": o.URL})
				}
			}
			var outputsValue interface{}
			if item.Outputs != nil {
				outputsValue = outputs
			}
			result.Content = append(result.Content,
				types.ToolCallContent{
					ToolCallID:       item.ID,
					ToolName:         codeInterpreterToolName,
					Input:            string(rawCodeArgs),
					Arguments:        codeArgs,
					ProviderExecuted: true,
				},
				types.ToolResultContent{
					ToolCallID: item.ID,
					ToolName:   codeInterpreterToolName,
					Result:     map[string]interface{}{"outputs": outputsValue},
					// TS never sets providerExecuted on this tool-result,
					// only on the tool-call.
				},
			)

		case "mcp_call":
			var item responses.McpCallItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			toolCallID := item.ID
			if item.ApprovalRequestID != nil {
				// Matches TS: `approvalRequestIdToDummyToolCallIdFromPrompt[part.approval_request_id] ?? part.id`.
				// When this mcp_call was already approved in a previous turn
				// (an mcp_approval_request whose dummy tool-call id was
				// carried in the prompt via providerOptions.openai.approvalRequestId),
				// reuse that same tool-call id so the approval and its
				// resulting call/result share one id across turns.
				if alias, ok := approvalFromPrompt[*item.ApprovalRequestID]; ok {
					toolCallID = alias
				}
			}
			toolName := "mcp." + item.Name
			var args map[string]interface{}
			jsonexact.Unmarshal([]byte(item.Arguments), &args) //nolint:errcheck
			mcpResult := map[string]interface{}{
				"type":        "call",
				"serverLabel": item.ServerLabel,
				"name":        item.Name,
				"arguments":   item.Arguments,
			}
			if item.Output != nil {
				mcpResult["output"] = *item.Output
			}
			if item.Error != nil {
				mcpResult["error"] = item.Error.AsJSONValue()
			}
			toolCalls = append(toolCalls, types.ToolCall{
				ID:               toolCallID,
				ToolName:         toolName,
				Arguments:        args,
				RawArguments:     item.Arguments,
				ProviderExecuted: true,
				Dynamic:          true,
			})
			result.Content = append(result.Content,
				types.ToolCallContent{
					ToolCallID:       toolCallID,
					ToolName:         toolName,
					Input:            item.Arguments,
					Arguments:        args,
					ProviderExecuted: true,
					Dynamic:          true,
				},
				types.ToolResultContent{
					ToolCallID: toolCallID,
					ToolName:   toolName,
					Result:     mcpResult,
					// TS never sets providerExecuted/dynamic on this
					// tool-result, only on the tool-call (matches the
					// streaming path's output_item.done handler below).
					ProviderMetadata: toRawMetadata(openAIResponsesToolCallMetadata(providerName, item.ID, nil, nil, nil)),
				},
			)

		case "mcp_list_tools":
			// TS: skipped entirely -- not exposed to the caller or replayed.
			continue

		case "mcp_approval_request":
			var item responses.McpApprovalRequestItem
			if err := jsonexact.Unmarshal(rawItem, &item); err != nil {
				continue
			}
			approvalRequestID := item.ID
			if item.ApprovalRequestID != nil {
				approvalRequestID = *item.ApprovalRequestID
			}
			dummyToolCallID := streaming.GenerateID()
			toolName := "mcp." + item.Name
			var args map[string]interface{}
			jsonexact.Unmarshal([]byte(item.Arguments), &args) //nolint:errcheck
			toolCalls = append(toolCalls, types.ToolCall{
				ID:               dummyToolCallID,
				ToolName:         toolName,
				Arguments:        args,
				RawArguments:     item.Arguments,
				ProviderExecuted: true,
				Dynamic:          true,
			})
			result.Content = append(result.Content,
				types.ToolCallContent{
					ToolCallID:       dummyToolCallID,
					ToolName:         toolName,
					Input:            item.Arguments,
					Arguments:        args,
					ProviderExecuted: true,
					Dynamic:          true,
				},
				types.ToolApprovalRequestContent{
					ApprovalID: approvalRequestID,
					ToolCallID: dummyToolCallID,
				},
			)
		}
	}

	if len(toolCalls) > 0 {
		result.ToolCalls = toolCalls
	}
	result.FinishReason = mapResponsesFinishReason(resp.IncompleteDetails, hasFunctionCall, hasRefusal)
	if resp.IncompleteDetails != nil {
		result.RawFinishReason = resp.IncompleteDetails.Reason
	}

	// Row b2b1bb9 (Responses half): surface the response id, echoed
	// service tier, and effective reasoning context (GPT-5.6
	// reasoningContext) in provider metadata, mirroring TS's
	// doGenerate providerMetadata assembly.
	meta := map[string]interface{}{"responseId": resp.ID}
	if resp.ServiceTier != "" {
		meta["serviceTier"] = resp.ServiceTier
	}
	if resp.Reasoning != nil && resp.Reasoning.Context != "" {
		meta["reasoningContext"] = resp.Reasoning.Context
	}
	// TS 5a645e92d2: prompt_cache_diagnostics != null (generate and batch).
	if d := responsesPromptCacheDiagnostics(resp.PromptCacheDiagnostics); d != nil {
		meta["promptCacheDiagnostics"] = d
	}
	// TS 1a7440bcde: input_transformations != null (generate and batch).
	if t := responsesInputTransformations(resp.InputTransformations); t != nil {
		meta["inputTransformations"] = t
	}
	result.ProviderMetadata = map[string]interface{}{providerName: meta}

	return result, nil
}

// responsesToolCallContent is the tool-call content part of a decoded call.
func responsesToolCallContent(tc types.ToolCall) types.ToolCallContent {
	return types.ToolCallContent{
		ToolCallID:       tc.ID,
		ToolName:         tc.ToolName,
		Input:            tc.RawArguments,
		Arguments:        tc.Arguments,
		ProviderExecuted: tc.ProviderExecuted,
		ProviderMetadata: marshalOrNil(tc.ProviderMetadata),
		Dynamic:          tc.Dynamic,
	}
}

// normalizeResponsesLogprobs keeps only the fields the TS logprobs schema
// declares (token, logprob, top_logprobs[].token/logprob); zod strips the
// wire's bytes arrays from providerMetadata.
func normalizeResponsesLogprobs(raw json.RawMessage) json.RawMessage {
	var items []struct {
		Token       string  `json:"token"`
		Logprob     float64 `json:"logprob"`
		TopLogprobs []struct {
			Token   string  `json:"token"`
			Logprob float64 `json:"logprob"`
		} `json:"top_logprobs"`
	}
	if err := jsonexact.Unmarshal(raw, &items); err != nil {
		return raw
	}
	out, err := jsonstr.Marshal(items)
	if err != nil {
		return raw
	}
	return out
}

// responsesOutputLogprobs collects the per-content-part logprobs of every
// message output item (TS: logprobs.push(contentPart.logprobs)).
func responsesOutputLogprobs(output []json.RawMessage) []json.RawMessage {
	var out []json.RawMessage
	for _, raw := range output {
		var item responses.AssistantMessageItem
		if jsonexact.Unmarshal(raw, &item) != nil || item.Type != "message" {
			continue
		}
		for _, part := range item.Content {
			if part.Type == "refusal" {
				continue // TS: refusal parts carry no logprobs
			}
			if len(part.Logprobs) > 0 && string(part.Logprobs) != "null" {
				out = append(out, normalizeResponsesLogprobs(part.Logprobs))
			}
		}
	}
	return out
}

// programCallArguments builds the SDK-facing {code, fingerprint} arguments
// for a decoded "program" item, mirroring TS's
// programmaticToolCallingInputSchema (row 1f6dd3a).
func programCallArguments(item responses.ProgramItem) (map[string]interface{}, string) {
	args := map[string]interface{}{
		"code":        item.Code,
		"fingerprint": item.Fingerprint,
	}
	raw := marshalNoEscape(args)
	return args, string(raw)
}

// computerCallArguments builds the SDK-facing {actions, pendingSafetyChecks,
// status} arguments for a decoded computer_call item, mirroring TS
// mapComputerCallInput (row 0063c2d): actions are translated from wire
// (scroll_x/scroll_y) to SDK (scrollX/scrollY) field names.
//
// raw is the item's JSON: a safety check's code / message is kept when it is
// present and not null, "" included (TS `!= null`), which the plain string
// fields of responses.ComputerSafetyCheck cannot tell apart from absent.
func computerCallArguments(item responses.ComputerCall, raw []byte) (map[string]interface{}, string) {
	// TS: `actions ?? (action != null ? [action] : [])` -- fall back to the
	// singular `action` field only when `actions` is absent or null (a
	// present empty list stays empty).
	rawActions := item.Actions
	if rawActions == nil && item.Action != nil {
		rawActions = []map[string]interface{}{item.Action}
	}
	actions := make([]interface{}, 0, len(rawActions))
	for _, action := range rawActions {
		actions = append(actions, computerActionToSDK(action))
	}
	var present struct {
		PendingSafetyChecks []struct {
			Code    *string `json:"code"`
			Message *string `json:"message"`
		} `json:"pending_safety_checks"`
	}
	_ = jsonexact.Unmarshal(raw, &present) // raw already decoded into item
	checks := make([]interface{}, 0, len(item.PendingSafetyChecks))
	for i, c := range item.PendingSafetyChecks {
		hasCode, hasMessage := c.Code != "", c.Message != ""
		if i < len(present.PendingSafetyChecks) {
			hasCode = present.PendingSafetyChecks[i].Code != nil
			hasMessage = present.PendingSafetyChecks[i].Message != nil
		}
		check := jsonorder.New()
		check.Set("id", c.ID)
		if hasCode {
			check.Set("code", c.Code)
		}
		if hasMessage {
			check.Set("message", c.Message)
		}
		checks = append(checks, check)
	}
	status := item.Status
	if status == "" {
		status = "completed"
	}
	input := jsonorder.New()
	input.Set("actions", actions)
	input.Set("pendingSafetyChecks", checks)
	input.Set("status", status)
	// Arguments keep their v0.5 Go types ([]map[string]interface{}).
	args := map[string]interface{}{
		"actions":             plainMaps(actions),
		"pendingSafetyChecks": plainMaps(checks),
		"status":              status,
	}
	return args, input.String()
}

func plainMaps(list []interface{}) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(list))
	for _, v := range list {
		if m, ok := jsonorder.Plain(v).(map[string]interface{}); ok {
			out = append(out, m)
		} else if m, ok := v.(map[string]interface{}); ok {
			out = append(out, m)
		}
	}
	return out
}

// computerActionFields are the keys TS mapComputerAction writes for each
// action type, in its order, as {sdk key, wire key}; the zod schema strips
// any other key.
var computerActionFields = map[string][][2]string{
	"click":        {{"button", "button"}, {"x", "x"}, {"y", "y"}},
	"double_click": {{"x", "x"}, {"y", "y"}},
	"drag":         {{"path", "path"}},
	"keypress":     {{"keys", "keys"}},
	"move":         {{"x", "x"}, {"y", "y"}},
	"screenshot":   {},
	"scroll":       {{"x", "x"}, {"y", "y"}, {"scrollX", "scroll_x"}, {"scrollY", "scroll_y"}},
	"type":         {{"text", "text"}},
	"wait":         {},
}

// computerActionToSDK is TS mapComputerAction over the parsed action: the
// declared keys in TS order, `keys` only when it is not null (except on
// keypress, where it is required), scroll_x/scroll_y as scrollX/scrollY. An
// action type TS does not know is passed through (TS fails the response).
func computerActionToSDK(action map[string]interface{}) interface{} {
	typ, _ := action["type"].(string)
	fields, known := computerActionFields[typ]
	if !known {
		return responses.MapComputerActionToSDK(action)
	}
	o := jsonorder.New()
	o.Set("type", typ)
	for _, f := range fields {
		if v, ok := action[f[1]]; ok {
			o.Set(f[0], v)
		}
	}
	switch typ {
	case "click", "double_click", "drag", "move", "scroll":
		if v := action["keys"]; v != nil {
			o.Set("keys", v)
		}
	}
	return o
}

func openAIResponsesToolCallMetadata(providerName, itemID string, namespace *string, async *bool, caller *responses.ToolCaller) map[string]interface{} {
	// TS `itemId: part.id`: every item's id is a required string in the
	// response schema, so a present "" is kept.
	openai := map[string]interface{}{"itemId": itemID}
	if namespace != nil { // TS namespace != null: a present "" is kept
		openai["namespace"] = *namespace
	}
	// Row 4a09793: forward async on tool-call replay/decode metadata.
	if async != nil {
		openai["async"] = *async
	}
	// Row 1f6dd3a: forward the caller (direct vs. a programmatic-tool-calling
	// "program") on tool-call replay/decode metadata, mirroring TS's
	// caller.type === 'program' ? {type:'program', callerId} : caller.
	if caller != nil {
		if caller.Type == "program" {
			openai["caller"] = map[string]interface{}{"type": "program", "callerId": caller.CallerID}
		} else {
			openai["caller"] = map[string]interface{}{"type": caller.Type}
		}
	}
	return map[string]interface{}{providerName: openai}
}

// openAIResponsesReasoningMetadataWithEncrypted mirrors the TS reasoning
// providerMetadata {itemId, reasoningEncryptedContent: encrypted_content ?? null}.
func openAIResponsesReasoningMetadataWithEncrypted(providerName, itemID string, encrypted *string) json.RawMessage {
	// TS always builds {itemId: part.id, reasoningEncryptedContent:
	// part.encrypted_content ?? null}, so an item with an empty id and no
	// encrypted_content still carries both keys, and a present "" is kept.
	var enc interface{}
	if encrypted != nil {
		enc = *encrypted
	}
	raw, _ := jsonstr.Marshal(map[string]interface{}{
		providerName: map[string]interface{}{"itemId": itemID, "reasoningEncryptedContent": enc},
	})
	return raw
}

func openAIResponsesMessageProviderOptions(providerName, itemID string, phase *string, annotations []responses.TextAnnotation) map[string]interface{} {
	// TS `itemId: part.id` (a required string; a present "" is kept).
	openai := map[string]interface{}{"itemId": itemID}
	if phase != nil && *phase != "" {
		openai["phase"] = *phase
	}
	if len(annotations) > 0 {
		openai["annotations"] = annotations
	}
	return map[string]interface{}{providerName: openai}
}

// openAIAnnotationToSource converts a single Responses API text annotation
// into a SourceContent part, mirroring TS's per-annotation switch in the
// "message" case of convertResponse. Not every annotation type produces a
// source ("compaction" etc. never reach this function). The id is generated
// the same way in both the non-streaming and streaming paths -- TS uses
// `this.config.generateId?.() ?? generateId()` for each source there;
// streaming.GenerateID() is this file's existing stand-in for that (also
// used for the mcp_approval_request dummy tool-call id below).
func openAIAnnotationToSource(providerName string, ann responses.TextAnnotation, id string) (types.SourceContent, bool) {
	switch ann.Type {
	case "url_citation":
		return types.SourceContent{
			SourceType: "url",
			ID:         id,
			URL:        ann.URL,
			Title:      ann.Title,
		}, true
	case "file_citation":
		meta, _ := jsonstr.Marshal(map[string]interface{}{
			providerName: map[string]interface{}{
				"type":   ann.Type,
				"fileId": ann.FileID,
				"index":  ann.Index,
			},
		})
		return types.SourceContent{
			SourceType:       "document",
			ID:               id,
			MediaType:        "text/plain",
			Title:            ann.Filename,
			Filename:         ann.Filename,
			ProviderMetadata: meta,
		}, true
	case "container_file_citation":
		meta, _ := jsonstr.Marshal(map[string]interface{}{
			providerName: map[string]interface{}{
				"type":        ann.Type,
				"fileId":      ann.FileID,
				"containerId": ann.ContainerID,
			},
		})
		return types.SourceContent{
			SourceType:       "document",
			ID:               id,
			MediaType:        "text/plain",
			Title:            ann.Filename,
			Filename:         ann.Filename,
			ProviderMetadata: meta,
		}, true
	case "file_path":
		meta, _ := jsonstr.Marshal(map[string]interface{}{
			providerName: map[string]interface{}{
				"type":   ann.Type,
				"fileId": ann.FileID,
				"index":  ann.Index,
			},
		})
		return types.SourceContent{
			SourceType:       "document",
			ID:               id,
			MediaType:        "application/octet-stream",
			Title:            ann.FileID,
			Filename:         ann.FileID,
			ProviderMetadata: meta,
		}, true
	}
	return types.SourceContent{}, false
}

// openAIAnnotationCitations maps text annotations to normalized citations,
// mirroring TS mapOpenAIResponsesCitations: file_path annotations are not
// citations, a url source's id is its URL and a file source's id is its file
// ID, and url_citation / container_file_citation carry output offsets. Returns
// nil when there is nothing to cite.
func openAIAnnotationCitations(providerName string, annotations []responses.TextAnnotation) []types.Citation {
	var citations []types.Citation
	for _, ann := range annotations {
		if ann.Type == "file_path" {
			continue
		}
		id := ann.FileID
		if ann.Type == "url_citation" {
			id = ann.URL
		}
		src, ok := openAIAnnotationToSource(providerName, ann, id)
		if !ok {
			continue
		}
		c := types.Citation{Source: src}
		if ann.Type == "url_citation" || ann.Type == "container_file_citation" {
			start, end := ann.StartIndex, ann.EndIndex
			c.StartIndex, c.EndIndex = &start, &end
		}
		citations = append(citations, c)
	}
	return citations
}

// openAIAnnotationHasRetrievedSource reports whether a citation-derived source
// should be skipped because the response already carries retrieval data for
// it (web-search action sources or file-search results).
func openAIAnnotationHasRetrievedSource(ann responses.TextAnnotation, hasWebSearchActionSources, hasFileSearchResults bool) bool {
	return (ann.Type == "url_citation" && hasWebSearchActionSources) ||
		(ann.Type == "file_citation" && hasFileSearchResults)
}

// openAIResponseRetrievalFlags scans response output items for web-search
// action URL sources and file-search results.
func openAIResponseRetrievalFlags(output []json.RawMessage) (webSearchSources, fileSearchResults bool) {
	for _, raw := range output {
		var peek struct {
			Type    string            `json:"type"`
			Action  *WebSearchAction  `json:"action"`
			Results []json.RawMessage `json:"results"`
		}
		if jsonexact.Unmarshal(raw, &peek) != nil {
			continue
		}
		switch peek.Type {
		case "web_search_call":
			if peek.Action != nil && peek.Action.Type == "search" {
				for _, s := range peek.Action.Sources {
					if s.Type == "url" {
						webSearchSources = true
					}
				}
			}
		case "file_search_call":
			if len(peek.Results) > 0 {
				fileSearchResults = true
			}
		}
	}
	return webSearchSources, fileSearchResults
}

// openAIWebSearchActionSources returns the URL sources retrieved by a
// web_search_call "search" action (TS: one source per `url` entry).
func openAIWebSearchActionSources(action *WebSearchAction, newID func() string) []types.SourceContent {
	if action == nil || action.Type != "search" {
		return nil
	}
	var out []types.SourceContent
	for _, s := range action.Sources {
		if s.Type == "url" {
			out = append(out, types.SourceContent{SourceType: "url", ID: newID(), URL: s.URL})
		}
	}
	return out
}

// openAIFileSearchResultSource returns the document source for a retrieved
// file-search result, deduplicated by file ID (seen is updated).
func openAIFileSearchResultSource(providerName string, r responses.FileSearchResult, seen map[string]bool, id string) (types.SourceContent, bool) {
	if seen[r.FileID] {
		return types.SourceContent{}, false
	}
	seen[r.FileID] = true
	meta, _ := jsonstr.Marshal(map[string]interface{}{
		providerName: map[string]interface{}{"type": "file_search", "fileId": r.FileID},
	})
	return types.SourceContent{
		SourceType:       "document",
		ID:               id,
		MediaType:        "text/plain",
		Title:            r.Filename,
		Filename:         r.Filename,
		ProviderMetadata: meta,
	}, true
}

// toRawMetadata marshals a provider metadata map into json.RawMessage, for
// the types.ToolResultContent.ProviderMetadata field (unlike
// types.ToolCall/types.ToolResult, which take the map directly).
func toRawMetadata(m map[string]interface{}) json.RawMessage {
	if len(m) == 0 {
		return nil
	}
	raw, _ := jsonstr.Marshal(m)
	return raw
}

// customToolRaw is TS JSON.stringify of a custom tool call's raw text input.
func customToolRaw(input string) string {
	raw, _ := jsonstr.Marshal(input)
	return string(raw)
}

// responsesItemEncryptedContent is TS `encrypted_content ?? null` of a
// reasoning item (of the event's item member when event is set): nil for an
// absent or null value, else the string ("" included).
func responsesItemEncryptedContent(data []byte, event bool) interface{} {
	type item struct {
		EncryptedContent *string `json:"encrypted_content"`
	}
	var v struct {
		item
		Item item `json:"item"`
	}
	if jsonexact.Unmarshal(data, &v) != nil {
		return nil
	}
	enc := v.EncryptedContent
	if event {
		enc = v.Item.EncryptedContent
	}
	if enc == nil {
		return nil
	}
	return *enc
}

// responsesEventItemString returns an event's item[key] when it is a present,
// non-null JSON string (TS `!= null` / `??` presence).
func responsesEventItemString(data []byte, key string) (string, bool) {
	var v struct {
		Item map[string]json.RawMessage `json:"item"`
	}
	if jsonexact.Unmarshal(data, &v) != nil {
		return "", false
	}
	var str *string
	if raw, ok := v.Item[key]; !ok || json.Unmarshal(raw, &str) != nil || str == nil {
		return "", false
	}
	return *str, true
}

// responsesRawItemString returns an item's key when it is a present,
// non-null JSON string (TS `!= null`), else nil.
func responsesRawItemString(item json.RawMessage, key string) *string {
	var fields map[string]json.RawMessage
	if jsonexact.Unmarshal(item, &fields) != nil {
		return nil
	}
	var str *string
	if raw, ok := fields[key]; !ok || json.Unmarshal(raw, &str) != nil {
		return nil
	}
	return str
}

// escapeJSONDelta returns delta's JSON string-escaped form without the
// surrounding quotes, for splicing into a hand-built JSON string during
// progressive tool-input-delta streaming. Mirrors TS's escapeJSONDelta
// (`JSON.stringify(delta).slice(1, -1)`).
func escapeJSONDelta(delta string) string {
	// jsonstr keeps <, > and & literal like JSON.stringify.
	raw, err := jsonstr.Marshal(delta)
	if err != nil || len(raw) < 2 {
		return delta
	}
	return string(raw[1 : len(raw)-1])
}

func mapWebSearchOutput(action *WebSearchAction) map[string]interface{} {
	if action == nil {
		return map[string]interface{}{}
	}
	result := map[string]interface{}{}
	switch action.Type {
	case "search":
		mapped := map[string]interface{}{"type": "search"}
		if action.Query != nil {
			mapped["query"] = *action.Query
		}
		if action.Queries != nil {
			mapped["queries"] = action.Queries
		}
		result["action"] = mapped
		// TS only ever includes `sources` on the "search" action
		// (mapWebSearchOutput's `case 'search'` branch); open_page/
		// find_in_page never carry a sources key even if the API returned
		// one.
		if action.Sources != nil {
			sources := make([]map[string]interface{}, 0, len(action.Sources))
			for _, source := range action.Sources {
				// TS passes the parsed sources through: {type: 'url', url}
				// or {type: 'api', name}, the string required ("" kept).
				mapped := map[string]interface{}{"type": source.Type}
				switch source.Type {
				case "url":
					mapped["url"] = source.URL
				case "api":
					mapped["name"] = source.Name
				default:
					if source.URL != "" {
						mapped["url"] = source.URL
					}
					if source.Name != "" {
						mapped["name"] = source.Name
					}
				}
				sources = append(sources, mapped)
			}
			result["sources"] = sources
		}
	case "open_page":
		// TS {type, url: action.url}: an absent url is undefined (left
		// out), a null one null.
		mapped := map[string]interface{}{"type": "openPage"}
		webSearchActionField(mapped, "url", action.URL, action.urlPresent)
		result["action"] = mapped
	case "find_in_page":
		mapped := map[string]interface{}{"type": "findInPage"}
		webSearchActionField(mapped, "url", action.URL, action.urlPresent)
		webSearchActionField(mapped, "pattern", action.Pattern, action.patternPresent)
		result["action"] = mapped
	}
	return result
}

// webSearchActionField sets key to the action's value: the string when set,
// null when the wire key was present but null, else nothing (TS undefined).
func webSearchActionField(mapped map[string]interface{}, key string, value *string, present bool) {
	switch {
	case value != nil:
		mapped[key] = *value
	case present:
		mapped[key] = nil
	}
}

// responsesItemIsFunctionCall reports whether a Responses output item is a
// client-side tool call, which TS counts as hasFunctionCall. A computer_call
// without a call_id is executed server-side and does not count; doGenerate
// counts every apply_patch_call, while the stream counts one in its
// output_item.done handler (completed and announced by output_item.added).
func responsesItemIsFunctionCall(itemType string, raw json.RawMessage, streaming bool) bool {
	switch itemType {
	case "function_call", "custom_tool_call":
		return true
	case "computer_call":
		var item struct {
			CallID *string `json:"call_id"`
		}
		return jsonexact.Unmarshal(raw, &item) == nil && item.CallID != nil
	case "apply_patch_call":
		// Streaming: decided by the output_item.done handler, which counts
		// only a completed call announced by output_item.added (TS sets
		// hasFunctionCall next to the tool-call it emits).
		return !streaming
	}
	return false
}

// mapResponsesFinishReason maps Responses API incomplete_details to a
// FinishReason. Mirrors TS mapOpenAIResponseFinishReason: a length or
// content-filter stop wins over tool calls, and an unknown reason is
// "tool-calls" when the model called a client-side tool, else "other". With
// no reason, a client tool call wins over a refusal (TS 6b97088662), and a
// refusal is content-filter.
//
// The reason is present whenever incomplete_details is an object (its
// reason is a required string), so a present "" is an unknown reason, not
// a missing one.
func mapResponsesFinishReason(details *responses.IncompleteDetails, hasFunctionCall bool, hasRefusal ...bool) types.FinishReason {
	if details == nil {
		if hasFunctionCall {
			return types.FinishReasonToolCalls
		}
		if len(hasRefusal) > 0 && hasRefusal[0] {
			return types.FinishReasonContentFilter
		}
		return types.FinishReasonStop
	}
	switch details.Reason {
	case "max_output_tokens":
		return types.FinishReasonLength
	case "content_filter":
		return types.FinishReasonContentFilter
	default:
		if hasFunctionCall {
			return types.FinishReasonToolCalls
		}
		return types.FinishReasonOther
	}
}

// convertResponsesUsage converts Responses API usage to types.Usage. Row
// f6fac50: a nil usage (JSON null/absent) yields an all-nil-fields
// types.Usage rather than a zero-token usage that looks like a real
// (empty) response.
func convertResponsesUsage(u *responses.ResponsesAPIUsage) types.Usage {
	if u == nil {
		return types.Usage{}
	}
	inputTokens := int64(u.InputTokens)
	outputTokens := int64(u.OutputTokens)
	total := inputTokens + outputTokens

	result := types.Usage{
		InputTokens:  &inputTokens,
		OutputTokens: &outputTokens,
		TotalTokens:  &total,
	}

	// TS convertOpenAIResponsesUsage always reports the breakdown (cached and
	// reasoning default to 0; cacheWrite stays undefined unless sent).
	var cached int64
	var cacheWritePtr *int64
	if u.InputTokensDetails != nil {
		cached = int64(u.InputTokensDetails.CachedTokens)
		if u.InputTokensDetails.CacheWriteTokens != nil {
			cw := int64(*u.InputTokensDetails.CacheWriteTokens)
			cacheWritePtr = &cw
		}
	}
	noCached := inputTokens - cached
	if cacheWritePtr != nil {
		noCached -= *cacheWritePtr
	}
	result.InputDetails = &types.InputTokenDetails{
		CacheReadTokens:  &cached,
		CacheWriteTokens: cacheWritePtr,
		NoCacheTokens:    &noCached,
	}

	var reasoning int64
	if u.OutputTokensDetails != nil {
		reasoning = int64(u.OutputTokensDetails.ReasoningTokens)
	}
	textOut := outputTokens - reasoning
	result.OutputDetails = &types.OutputTokenDetails{
		ReasoningTokens: &reasoning,
		TextTokens:      &textOut,
	}

	// Row 7243530/2c4767d: keep the complete raw usage object (captured by
	// ResponsesAPIUsage's UnmarshalJSON), so fields not modeled above --
	// e.g. orchestration_input_tokens/orchestration_input_cached_tokens/
	// orchestration_output_tokens -- are still available to callers.
	if u.Raw != nil {
		result.Raw = u.Raw
	}

	return result
}

func (m *ResponsesLanguageModel) wrapErr(err error) error {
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
	if pe, ok := providerutils.OpenAICompatibleAPIError(m.Provider(), err); ok {
		return pe // TS openaiFailedResponseHandler / defaultOpenAICompatibleErrorStructure
	}
	return providererrors.NewProviderError(m.Provider(), 0, "", err.Error(), err)
}

// ─────────────────────────────────────────────────────────────────────────────
// Streaming implementation
// ─────────────────────────────────────────────────────────────────────────────

// responsesToolAccum accumulates streaming tool call fragments for one output item.
type responsesToolAccum struct {
	id        string // call_id
	itemID    string
	name      string
	namespace string
	// namespaceSet: the done item carried a namespace (TS
	// item.namespace != null; a present "" is kept).
	namespaceSet bool
	arguments    string
	async        *bool
	// suppressInputStreaming is set for an undeclared "parallel" wrapper call:
	// its input deltas are buffered and replayed (TS isUndeclaredParallelToolCall).
	suppressInputStreaming bool
	bufferedInputDeltas    []string
}

// responsesReasoningAccum tracks the lifecycle of a streaming reasoning
// item's summary parts (row a0d2e8c/6fe187f/3b9f025 area), mirroring TS's
// `activeReasoning[itemId]`. Each summary index can be one of "active"
// (still streaming or never explicitly closed), "can-conclude" (its
// response.reasoning_summary_part.done arrived but store=false, so the
// final encrypted_content on output_item.done must still be attached
// before closing), or "concluded" (a reasoning-end chunk was already
// emitted for it).
type responsesReasoningAccum struct {
	// encryptedContent is TS encrypted_content ?? null: nil or the string
	// ("" included).
	encryptedContent interface{}
	summaryParts     map[int]string
}

// responsesStream implements provider.TextStream for the Responses API SSE stream.
type responsesStream struct {
	// curEventData is the SSE data of the frame being processed (for typed
	// validation errors).
	curEventData string
	reader       io.ReadCloser
	parser       *streaming.SSEParser
	err          error

	// hasFunctionCall is set once a client-side tool call item finishes; it
	// makes the finish reason "tool-calls" (TS hasFunctionCall).
	hasFunctionCall bool
	// hasRefusal is set by response.refusal.delta / .done (TS hasRefusal,
	// 6b97088662).
	hasRefusal bool

	// Accumulated tool calls keyed by output_index.
	toolAccum map[int]*responsesToolAccum
	// Accumulated reasoning summary-part state keyed by item id (not
	// output_index: response.reasoning_summary_part.added/.done carry a
	// nullable output_index in the API schema, so item id is the only
	// reliable correlation key -- mirrors TS's `activeReasoning[itemId]`).
	reasoningAccum map[string]*responsesReasoningAccum
	// Item type by output_index, set on output_item.added.
	itemTypes map[int]string
	// firstItemIDByOutputIndex records the id of the message or reasoning
	// item added at an output_index (row 73d48d0, TS activeOutputItemIds):
	// OpenAI can rotate/reuse item ids across events sharing the same
	// output_index mid-stream, so the id observed at output_item.added --
	// not whatever the later delta or done events report -- is used
	// consistently for text/reasoning ids and itemId metadata.
	firstItemIDByOutputIndex map[int]string
	// Chunks ready to emit without reading more SSE events.
	flushQueue        []*provider.StreamChunk
	includeRawChunks  bool
	webSearchToolName string
	providerName      string
	responseID        string
	responseIDSet     bool
	logprobsEnabled   bool              // providerOptions.<name>.logprobs is truthy
	logprobs          []json.RawMessage // per-delta logprobs collected for finish metadata
	outputStarted     bool
	// held keeps, in arrival order, the chunks produced before the first output
	// event (the raw chunks and response-metadata of response.created and
	// response.in_progress, unmodeled events). TS hands the stream out only
	// after its early-error peek, so an error frame in that window fails the
	// call with nothing delivered; markOutputStarted releases the chunks.
	held            []*provider.StreamChunk
	responseHeaders http.Header
	// accepted is set by response.in_progress (TS isAcceptedChunk): from
	// then on a read that blocks longer than responsesAcceptedGrace hands
	// the stream out (TS acceptedGraceMs), so a later error frame is an
	// error part, not a failed call.
	accepted bool

	// hadDecodeError is set when a known event type (one with a dedicated
	// case below) fails schema decode (row eee6200). The stream keeps
	// running (a single malformed event doesn't necessarily invalidate the
	// whole response), but the eventual finish reason is forced to "error"
	// instead of whatever response.completed/incomplete would otherwise
	// report, so callers don't see a false "stop"/"length" outcome.
	hadDecodeError bool

	// The finish part is enqueued when the stream ends (TS flush()), from
	// the state the events leave: finishReason (zero = interrupted, TS's
	// initial value for a stream without a completion signal) and
	// rawFinishReason follow TS's finishReason variable, finishUsage the
	// last response.completed/incomplete/failed usage, serviceTier and
	// reasoningContext the last reported values. A response.completed does
	// not end the stream: TS keeps transforming the events after it.
	finishReason     types.FinishReason
	rawFinishReason  string
	finishUsage      *responses.ResponsesAPIUsage
	serviceTier      *string
	reasoningContext *string
	// promptCacheDiagnostics is the last response.completed / incomplete /
	// failed prompt_cache_diagnostics (TS `?? undefined`: a frame without
	// it clears it).
	promptCacheDiagnostics interface{}
	// inputTransformations is the last completed / incomplete / failed
	// input_transformations (TS 1a7440bcde; same `?? undefined` handling).
	inputTransformations interface{}

	// tools holds the request's declared tools, used to expand an internal
	// "parallel" tool call wrapper into its nested recipients (row 6be0f51).
	// Left nil in most tests; only DoStream and tests exercising parallel
	// expansion set it.
	tools []types.Tool

	// ongoingToolCalls tracks per-output-index state for tool calls whose
	// input streams progressively across multiple SSE events (apply_patch,
	// custom_tool_call, code_interpreter, tool_search), mirroring TS's
	// `ongoingToolCalls` array.
	ongoingToolCalls map[int]*responsesOngoingToolCall

	// toolSearchToolName is the SDK tool name registered for
	// "openai.tool_search", or the bare "tool_search" if none is registered
	// under a custom name -- matches TS's toolNameMapping.toCustomToolName
	// fallback (the unprefixed provider tool identity, not the internal
	// "openai.tool_search" id).
	toolSearchToolName string

	// hostedToolSearchIDs pairs a hosted (server-executed) tool_search_call
	// with its following tool_search_output in FIFO order, since hosted
	// tool_search_output items report call_id: null.
	hostedToolSearchIDs []string

	// store mirrors TS's raw `openaiOptions?.store` (boolean | undefined,
	// truthy-checked as `if (store)`) used by doStream's reasoning-summary
	// state machine -- NOT the request-body-default-true `store` value used
	// elsewhere (the field actually sent to the API, and the value used for
	// prompt-conversion item_reference decisions). It controls whether a
	// reasoning summary part can be concluded immediately on
	// response.reasoning_summary_part.done, or must wait for
	// output_item.done to carry the final encrypted_content: unset/false
	// defers to output_item.done (matching TS's undefined-is-falsy
	// default); only an explicit `store: true` concludes immediately. See
	// responsesExplicitStore.
	store bool

	// mcpApprovalAlias maps an mcp_approval_request's approval_request_id
	// (seen earlier in this same stream) to the dummy tool-call id emitted
	// for it, so a later mcp_call sharing that approval_request_id reuses
	// the same tool-call id the approval was requested/answered under.
	// Mirrors TS's approvalRequestIdToDummyToolCallIdFromStream.
	mcpApprovalAlias map[string]string

	// approvalFromPrompt maps an MCP approval_request_id to the dummy
	// tool-call id it was assigned in a PREVIOUS turn, extracted from the
	// prompt's assistant tool-call parts (providerOptions.openai.approvalRequestId).
	// Used as a fallback when mcpApprovalAlias has no entry for the current
	// stream (the approval request happened in an earlier turn, not this
	// one). Mirrors TS's approvalRequestIdToDummyToolCallIdFromPrompt.
	approvalFromPrompt map[string]string

	// ongoingAnnotations accumulates response.output_text.annotation.added
	// annotations for the currently-open "message" item, reset when a new
	// message item starts (output_item.added) and attached to that item's
	// text-end providerMetadata.openai.annotations (TS `ongoingAnnotations`).
	ongoingAnnotations []responses.TextAnnotation

	// Retrieval-vs-citation source tracking (TS #21797): url_citation and
	// file_citation annotations only become fallback sources at the end of
	// the stream, and only when no web-search action sources / file-search
	// results were retrieved.
	hasWebSearchActionSources bool
	hasFileSearchResults      bool
	retrievedFileIDs          map[string]bool
	fallbackAnnotations       []responses.TextAnnotation

	// activeMessagePhase captures the "message" item's phase at
	// output_item.added, used as a fallback for text-end's providerMetadata
	// when the output_item.done event's own item omits phase (TS
	// `activeMessagePhase`: `phase = value.item.phase ?? activeMessagePhase`).
	activeMessagePhase *string

	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *responsesStream) RequestBody() interface{} { return s.requestBody }

// responsesOngoingToolCall tracks per-output-index state for a tool call
// whose input streams progressively across multiple SSE events. Mirrors
// TS's `ongoingToolCalls[output_index]` entry shape.
type responsesOngoingToolCall struct {
	toolName   string
	toolCallID string

	applyPatch      *applyPatchStreamState
	codeInterpreter *codeInterpreterStreamState
	// toolSearchExecution is "server" or "client" for a tool_search_call.
	toolSearchExecution string
	// async is the output_item.added item's async flag (custom_tool_call),
	// the fallback when output_item.done omits it (TS ongoingToolCall.async).
	async *bool
}

// setOngoingToolCall records the tool call for an output_index. TS keeps one
// ongoingToolCalls entry per output_index, so it replaces a function_call
// recorded there too.
func (s *responsesStream) setOngoingToolCall(outputIndex int, call *responsesOngoingToolCall) {
	delete(s.toolAccum, outputIndex)
	s.ongoingToolCalls[outputIndex] = call
}

// ongoingToolCallID is the tool call id of TS ongoingToolCalls[output_index]
// whatever its type: a function_call (toolAccum) or another tool call.
func (s *responsesStream) ongoingToolCallID(outputIndex int) (string, bool) {
	if accum, ok := s.toolAccum[outputIndex]; ok {
		return accum.id, true
	}
	if call, ok := s.ongoingToolCalls[outputIndex]; ok {
		return call.toolCallID, true
	}
	return "", false
}

// takeOngoingToolCall removes and returns TS ongoingToolCalls[output_index]
// whatever its type; a function_call is returned as its name, id and async.
func (s *responsesStream) takeOngoingToolCall(outputIndex int) *responsesOngoingToolCall {
	call := s.ongoingToolCalls[outputIndex]
	if accum, ok := s.toolAccum[outputIndex]; ok && call == nil {
		call = &responsesOngoingToolCall{toolName: accum.name, toolCallID: accum.id, async: accum.async}
	}
	delete(s.toolAccum, outputIndex)
	delete(s.ongoingToolCalls, outputIndex)
	return call
}

// applyPatchStreamState tracks whether an apply_patch_call's diff has
// started streaming and whether its tool-input-end has already been sent.
type applyPatchStreamState struct {
	hasDiff    bool
	endEmitted bool
}

// codeInterpreterStreamState carries the container id needed to close out
// the code_interpreter_call's synthetic input JSON.
type codeInterpreterStreamState struct {
	containerID string
}

// resolveOutputItemID mirrors TS's `resolveOutputItemId`: an event carrying
// both an output_index and an item id resolves to the id first seen for
// that output_index at output_item.added (s.firstItemIDByOutputIndex),
// falling back to the event's own id if none was recorded yet. This handles
// OpenAI rotating/reusing item ids across events sharing the same
// output_index mid-stream, and must be applied at every reasoning-summary
// event carrying item_id -- response.reasoning_summary_part.added,
// response.reasoning_summary_text.delta, and
// response.reasoning_summary_part.done -- not just output_item.done.
// resolveEventItemID is resolveOutputItemID for the events whose TS schema
// makes output_index nullish (text delta, reasoning summary part added/done,
// summary text delta): TS keeps the event's own item id when output_index is
// null or absent, instead of mapping it through index 0.
func (s *responsesStream) resolveEventItemID(outputIndex int, itemID string) string {
	var peek struct {
		OutputIndex *int `json:"output_index"`
	}
	if jsonexact.Unmarshal([]byte(s.curEventData), &peek) != nil || peek.OutputIndex == nil {
		return itemID
	}
	return s.resolveOutputItemID(outputIndex, itemID)
}

func (s *responsesStream) resolveOutputItemID(outputIndex int, itemID string) string {
	if first, ok := s.firstItemIDByOutputIndex[outputIndex]; ok {
		return first
	}
	return itemID
}

// emitDecodeError reports a decode failure for a known Responses API SSE
// event type: emits a ChunkTypeError chunk (instead of silently skipping the
// event) and marks the eventual finish reason to be forced to "error".
//
// Returns (chunk, true) when the caller should return chunk immediately, or
// (nil, false) when the caller should continue its Next() loop instead (see
// emitParsedChunk below for why this no longer recurses into Next()).
func (s *responsesStream) emitDecodeError(eventType string, err error) (*provider.StreamChunk, bool) {
	s.markStreamError("")
	// The frame is valid JSON with a string `type` but a member that does not
	// fit that event's typed decode: TS's chunk schema rejects it as a
	// TypeValidationError.
	msg, perr := providerutils.ChunkParseFailure(s.curEventData, fmt.Errorf("%s event: %w", eventType, err))
	return s.emitParsedChunk(&provider.StreamChunk{
		Type: provider.ChunkTypeError,
		Text: msg,
		Err:  perr,
	})
}

// chatCompletionsMismatchMessage adapts TS
// createOpenAIResponsesChatCompletionsMismatchError's message (row 1ead90c)
// to this SDK's Go API surface.
const chatCompletionsMismatchMessage = "Received a Chat Completions stream while using the OpenAI Responses API. " +
	"The default OpenAI provider model uses the Responses API. If your custom baseURL targets a Chat Completions-compatible endpoint, use Provider.ChatModel(\"model-id\") instead of Provider.ResponsesModel/LanguageModel. " +
	"You can also use one of this SDK's OpenAI-compatible providers."

func newResponsesStream(r io.ReadCloser, includeRawChunks bool, args ...string) *responsesStream {
	return newResponsesStreamWithMetadata(r, includeRawChunks, argOrDefault(args, 0, "web_search"), argOrDefault(args, 1, "openai"), nil)
}

func newResponsesStreamWithMetadata(r io.ReadCloser, includeRawChunks bool, toolName, providerName string, headers http.Header) *responsesStream {
	if toolName == "" {
		toolName = "web_search"
	}
	if providerName == "" {
		providerName = "openai"
	}
	return &responsesStream{
		reader:                   r,
		parser:                   streaming.NewSSEParserWithOptions(r, streaming.WithMaxEventSize(streaming.LargeEventMaxSize)),
		toolAccum:                make(map[int]*responsesToolAccum),
		reasoningAccum:           make(map[string]*responsesReasoningAccum),
		itemTypes:                make(map[int]string),
		firstItemIDByOutputIndex: make(map[int]string),
		includeRawChunks:         includeRawChunks,
		webSearchToolName:        toolName,
		providerName:             providerName,
		responseHeaders:          headers,
		ongoingToolCalls:         make(map[int]*responsesOngoingToolCall),
		toolSearchToolName:       "tool_search",
	}
}

func argOrDefault(args []string, index int, fallback string) string {
	if len(args) > index && args[index] != "" {
		return args[index]
	}
	return fallback
}

// Close implements provider.TextStream.
func (s *responsesStream) Close() error { return s.reader.Close() }

// Err implements provider.TextStream.
func (s *responsesStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

// queueEOFFinish is TS flush(), run when the SSE stream ends: the source
// fallbacks and suppressed tool inputs, then the one `finish` part with the
// state the events left (finish reason and raw value of the last
// response.completed/incomplete/failed, or interrupted when none arrived, or
// error after a parse failure or error event; the last usage, serviceTier and
// reasoningContext; responseId and logprobs metadata), and the end of the
// stream.
func (s *responsesStream) queueEOFFinish() {
	// TS hands the stream out when its early-error peek reaches the end.
	s.markOutputStarted()
	s.queueFallbackSources()
	finishReason := s.finishReason
	if finishReason == "" {
		finishReason = types.FinishReasonInterrupted
	}
	// TS: { responseId (null until response.created arrives), logprobs?,
	// serviceTier?, reasoningContext? }.
	var responseID interface{} // TS responseId: null until response.created
	if s.responseIDSet {
		responseID = s.responseID
	}
	fields := map[string]interface{}{"responseId": responseID}
	if len(s.logprobs) > 0 {
		fields["logprobs"] = s.logprobs
	}
	if s.serviceTier != nil {
		fields["serviceTier"] = *s.serviceTier
	}
	if s.reasoningContext != nil {
		fields["reasoningContext"] = *s.reasoningContext
	}
	if s.promptCacheDiagnostics != nil {
		fields["promptCacheDiagnostics"] = s.promptCacheDiagnostics
	}
	if s.inputTransformations != nil {
		fields["inputTransformations"] = s.inputTransformations
	}
	meta, _ := jsonstr.Marshal(map[string]interface{}{s.providerName: fields})
	usage := convertResponsesUsage(s.finishUsage)
	s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
		Type:             provider.ChunkTypeFinish,
		FinishReason:     finishReason,
		RawFinishReason:  s.rawFinishReason,
		Usage:            &usage,
		ProviderMetadata: meta,
	})
	s.err = io.EOF
}

// markStreamError is TS's handling of a chunk that fails to parse (raw "")
// or an error event (raw "error"): encounteredStreamError is set, so a later
// response.completed keeps the error finish reason.
func (s *responsesStream) markStreamError(raw string) {
	s.hadDecodeError = true
	s.finishReason = types.FinishReasonError
	s.rawFinishReason = raw
}

// queueFallbackSources enqueues citation-derived sources for url_citation /
// file_citation annotations once the stream's complete source set is known,
// skipping those superseded by retrieval data, then the buffered input of
// suppressed tool calls (TS flush()).
func (s *responsesStream) queueFallbackSources() {
	for _, ann := range s.fallbackAnnotations {
		if openAIAnnotationHasRetrievedSource(ann, s.hasWebSearchActionSources, s.hasFileSearchResults) {
			continue
		}
		if src, ok := openAIAnnotationToSource(s.providerName, ann, streaming.GenerateID()); ok {
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeSource, SourceContent: &src})
		}
	}
	s.fallbackAnnotations = nil

	// TS flush(): a suppressed (undeclared "parallel") tool call that never
	// reached output_item.done still surfaces its buffered input.
	indices := make([]int, 0, len(s.toolAccum))
	for idx, accum := range s.toolAccum {
		if accum.suppressInputStreaming {
			indices = append(indices, idx)
		}
	}
	sort.Ints(indices)
	for _, idx := range indices {
		accum := s.toolAccum[idx]
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
			Type:     provider.ChunkTypeToolInputStart,
			ToolCall: &types.ToolCall{ID: accum.id, ToolName: accum.name},
		})
		for _, d := range accum.bufferedInputDeltas {
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: accum.id, Text: d})
		}
		delete(s.toolAccum, idx)
	}
}

// emitParsedChunk decides how a freshly built chunk should be delivered: if
// nothing is queued ahead of it, it is returned immediately (chunk, true);
// otherwise it is appended behind the pending flushQueue and the caller
// should continue its Next() loop to drain the queue (nil, false). A nil
// chunk likewise means "nothing to deliver, continue the loop".
//
// This used to recurse by calling s.Next() directly in both of those cases.
// Go does not eliminate that tail call, and Next()'s own loop can call this
// method on almost every SSE event, so a long run of skip-worthy events
// could grow the goroutine stack without bound. Returning a "continue"
// signal instead lets Next()'s single top-level loop (and
// handleOutputItemDone's, which shares this same signal shape) do the
// looping without adding stack frames.
func (s *responsesStream) emitParsedChunk(chunk *provider.StreamChunk) (*provider.StreamChunk, bool) {
	if chunk == nil {
		return nil, false
	}
	if len(s.flushQueue) == 0 {
		return chunk, true
	}
	s.flushQueue = append(s.flushQueue, chunk)
	return nil, false
}

// Next implements provider.TextStream. It reads SSE events and converts them to
// StreamChunks following the Responses API event schema.
//
// Event handling:
//   - response.created              → no chunk (captures responseId metadata)
//   - response.output_item.added    → initialize accumulator entries
//   - response.output_text.delta    → ChunkTypeText immediately
//   - response.function_call_arguments.delta → accumulate tool input
//   - response.reasoning_summary_text.delta  → ChunkTypeReasoning immediately
//   - response.output_item.done     → flush tool-call chunks from accumulator
//   - response.completed            → ChunkTypeFinish with usage
//   - error                         → ChunkTypeError
func (s *responsesStream) Next() (*provider.StreamChunk, error) {
	for {
		// Drain any queued chunks first.
		if len(s.flushQueue) > 0 {
			chunk := s.flushQueue[0]
			s.flushQueue = s.flushQueue[1:]
			return chunk, nil
		}

		if s.err != nil {
			return nil, s.err
		}

		readStart := time.Now()
		event, err := s.parser.Next()
		if s.accepted && !s.outputStarted && time.Since(readStart) > responsesAcceptedGrace {
			// TS raceWithTimeout(reader.read(), acceptedGraceMs) timed out:
			// the stream was already handed out (openai-stream-error.ts:83).
			s.markOutputStarted()
		}
		if err != nil {
			if err == io.EOF {
				// End of stream without a terminal event: TS flush() still
				// decides the citation-derived source fallbacks and enqueues
				// `finish` (other, no usage).
				s.queueEOFFinish()
				continue
			}
			s.err = err
			if len(s.flushQueue) > 0 {
				// The grace hand-out above released the held chunks: they
				// reach the consumer first, then the source error (the loop
				// head drains the queue before it returns s.err).
				continue
			}
			return nil, err
		}

		// Standard [DONE] terminator (some OpenAI SSE streams still send it):
		// TS parseJsonEventStream skips it, and flush() runs at the end of
		// the stream, after any later events.
		if streaming.IsStreamDone(event) {
			continue
		}
		// Parse the "type" discriminator.
		s.curEventData = event.Data
		var peek responses.ResponsesStreamEvent
		if err := jsonexact.Unmarshal([]byte(event.Data), &peek); err != nil {
			s.markOutputStarted() // TS hands the stream out on a chunk that fails to parse
			s.queueRawChunk(event.Data)
			s.markStreamError("")
			msg, perr := providerutils.ChunkParseFailure(event.Data, err)
			chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: msg,
				Err:  perr,
			})
			if ok {
				return chunk, nil
			}
			continue
		}
		// Row 1ead90c: a Chat Completions-shaped chunk (top-level "choices"
		// array, no "type" discriminator) means the configured baseURL points
		// at a Chat Completions-compatible endpoint instead of the Responses
		// API. Surface a helpful error instead of silently skipping it.
		if peek.Type == "" && len(peek.Choices) > 0 {
			var isArray bool
			trimmed := bytes.TrimSpace(peek.Choices)
			isArray = len(trimmed) > 0 && trimmed[0] == '['
			if isArray {
				// TS delivers this as an error part (an APICallError carrying
				// the offending chunk as responseBody) and finishes the stream
				// with finish reason "error".
				notRetryable := false
				mismatch := providererrors.NewProviderError(s.providerName, 0, "", chatCompletionsMismatchMessage, nil)
				mismatch.ResponseBody = event.Data
				mismatch.Retryable = &notRetryable
				s.markOutputStarted()
				s.queueRawChunk(event.Data)
				s.markStreamError("")
				chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
					Type: provider.ChunkTypeError,
					Text: chatCompletionsMismatchMessage,
					Err:  mismatch,
				})
				if ok {
					return chunk, nil
				}
				continue
			}
		}
		// TS openaiResponsesChunkSchema: a modeled event whose members fail its
		// schema, or a frame without a string `type`, is a parse failure (error
		// part + finish reason "error"); unmodeled event types pass as
		// unknown chunks.
		if msg, perr := providerutils.CheckResponsesChunk(event.Data); perr != nil {
			s.markOutputStarted()
			s.queueRawChunk(event.Data)
			s.markStreamError("")
			chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: msg,
				Err:  perr,
			})
			if ok {
				return chunk, nil
			}
			continue
		}
		// Every raw chunk is queued exactly once, ahead of the chunks its event
		// produces. Before the first output event they wait in held (an early
		// error frame drops them, as TS never exposes them); response.failed is
		// decided by its handler, which may find no error and carry on.
		var eventRawChunk *provider.StreamChunk
		if s.includeRawChunks {
			rawChunk := openAIResponsesRawChunk(event.Data)
			switch {
			case s.outputStarted:
				s.flushQueue = append(s.flushQueue, rawChunk)
			case peek.Type == "error":
				// TS checks early errors before exposing raw chunks.
			case peek.Type == "response.failed":
				eventRawChunk = rawChunk
			default:
				s.held = append(s.held, rawChunk)
			}
		}

		if peek.Type == "response.in_progress" {
			s.accepted = true // TS isAcceptedChunk: isResponseInProgressChunk
		}

		switch peek.Type {

		case "response.created":
			var e responsesCreatedEventWire
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			// TS responseId = value.response.id (a required string: "" kept).
			s.responseID, s.responseIDSet = e.Response.ID, true
			metadata := &provider.ResponseMetadata{
				ID:      e.Response.ID,
				ModelID: e.Response.Model,
				Headers: providerutils.ExtractHeaders(s.responseHeaders),
			}
			if ts, ok := responsesCreatedAt([]byte(event.Data), true); ok {
				metadata.Timestamp = ts
			}
			metadataChunk := &provider.StreamChunk{
				Type:             provider.ChunkTypeResponseMetadata,
				ResponseMetadata: metadata,
			}
			if s.outputStarted {
				s.flushQueue = append(s.flushQueue, metadataChunk)
			} else {
				s.held = append(s.held, metadataChunk)
			}
			continue

		case "response.output_item.added":
			var e responses.OutputItemAddedEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.itemTypes[e.OutputIndex] = e.Item.Type
			// TS activeOutputItemIds: a message or reasoning item's id is the
			// id for its output_index until that item is done (a later item,
			// such as the next response in the same stream, replaces it);
			// other item types are not recorded.
			// The id is a required string, so a present "" is recorded too
			// (TS `activeOutputItemIds[i] ?? itemId` keeps it).
			if e.Item.Type == "message" || e.Item.Type == "reasoning" {
				s.firstItemIDByOutputIndex[e.OutputIndex] = e.Item.ID
			}
			// TS isResponseOutputChunk: an item type the chunk schema does not
			// model is an unknown_chunk, which does not end the early-error peek.
			if providerutils.IsModeledResponsesItemType(e.Item.Type) {
				s.markOutputStarted()
			}
			switch e.Item.Type {
			case "function_call":
				suppress := responses.IsUndeclaredParallelToolCall(e.Item.Name, s.tools)
				delete(s.ongoingToolCalls, e.OutputIndex) // TS: one entry per output_index
				s.toolAccum[e.OutputIndex] = &responsesToolAccum{
					id:                     e.Item.CallID,
					itemID:                 e.Item.ID,
					name:                   e.Item.Name,
					namespace:              e.Item.Namespace,
					async:                  e.Item.Async,
					suppressInputStreaming: suppress,
				}
				if !suppress {
					// TS streams the tool input: tool-input-start here, a
					// tool-input-delta per arguments delta, tool-input-end at
					// output_item.done.
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
						Type:     provider.ChunkTypeToolInputStart,
						ToolCall: &types.ToolCall{ID: e.Item.CallID, ToolName: e.Item.Name},
					})
				}
			case "web_search_call":
				s.setOngoingToolCall(e.OutputIndex, &responsesOngoingToolCall{toolName: s.webSearchToolName, toolCallID: e.Item.ID})
				s.flushQueue = append(s.flushQueue,
					&provider.StreamChunk{
						Type: provider.ChunkTypeToolInputStart,
						ToolCall: &types.ToolCall{
							ID:               e.Item.ID,
							ToolName:         s.webSearchToolName,
							ProviderExecuted: true,
						},
					},
					&provider.StreamChunk{
						Type: provider.ChunkTypeToolInputEnd,
						ToolCall: &types.ToolCall{
							ID:               e.Item.ID,
							ToolName:         s.webSearchToolName,
							ProviderExecuted: true,
						},
					},
					&provider.StreamChunk{
						Type: provider.ChunkTypeToolCall,
						ToolCall: &types.ToolCall{
							ID:               e.Item.ID,
							ToolName:         s.webSearchToolName,
							Arguments:        map[string]interface{}{},
							ProviderExecuted: true,
						},
					},
				)
				continue
			case "message":
				// TS: `ongoingAnnotations.splice(0)` then emit text-start with
				// providerMetadata {itemId, phase?} (no annotations yet).
				s.ongoingAnnotations = nil
				s.activeMessagePhase = e.Item.Phase
				var meta json.RawMessage
				if m := openAIResponsesMessageProviderOptions(s.providerName, e.Item.ID, e.Item.Phase, nil); m != nil {
					meta, _ = jsonstr.Marshal(m)
				}
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type:             provider.ChunkTypeTextStart,
					ID:               e.Item.ID,
					ProviderMetadata: meta,
				})
				continue

			case "reasoning":
				encMeta := responsesItemEncryptedContent([]byte(event.Data), true)
				accum := &responsesReasoningAccum{
					encryptedContent: encMeta,
					summaryParts:     map[int]string{0: "active"},
				}
				s.reasoningAccum[e.Item.ID] = accum
				meta, _ := jsonstr.Marshal(map[string]interface{}{
					s.providerName: map[string]interface{}{
						"itemId":                    e.Item.ID,
						"reasoningEncryptedContent": encMeta,
					},
				})
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type:             provider.ChunkTypeReasoningStart,
					ID:               e.Item.ID + ":0",
					ProviderMetadata: meta,
				})
				continue
			case "computer_call":
				// TS: tool-input-start under call_id ?? id; the input and
				// tool-input-end follow at output_item.done.
				computerCallID := e.Item.ID
				if callID, ok := responsesEventItemString([]byte(event.Data), "call_id"); ok {
					computerCallID = callID // TS call_id ?? id: a present "" is kept
				}
				s.setOngoingToolCall(e.OutputIndex, &responsesOngoingToolCall{
					toolName:   openAIDeclaredToolName(s.tools, "openai.computer", "computer"),
					toolCallID: computerCallID,
				})
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type: provider.ChunkTypeToolInputStart,
					ToolCall: &types.ToolCall{
						ID:       computerCallID,
						ToolName: openAIDeclaredToolName(s.tools, "openai.computer", "computer"),
					},
				})
				continue
			case "file_search_call":
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type: provider.ChunkTypeToolCall,
					ToolCall: &types.ToolCall{
						ID:               e.Item.ID,
						ToolName:         openAIProviderToolDisplayName(s.tools, "openai.file_search", "file_search"),
						Arguments:        map[string]interface{}{},
						ProviderExecuted: true,
					},
				})
				continue
			case "image_generation_call":
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type: provider.ChunkTypeToolCall,
					ToolCall: &types.ToolCall{
						ID:               e.Item.ID,
						ToolName:         openAIProviderToolDisplayName(s.tools, "openai.image_generation", "image_generation"),
						Arguments:        map[string]interface{}{},
						ProviderExecuted: true,
					},
				})
				continue
			case "code_interpreter_call":
				codeInterpreterName := openAIProviderToolDisplayName(s.tools, "openai.code_interpreter", "code_interpreter")
				s.setOngoingToolCall(e.OutputIndex, &responsesOngoingToolCall{
					toolName:        codeInterpreterName,
					toolCallID:      e.Item.ID,
					codeInterpreter: &codeInterpreterStreamState{containerID: e.Item.ContainerID},
				})
				s.flushQueue = append(s.flushQueue,
					&provider.StreamChunk{
						Type: provider.ChunkTypeToolInputStart,
						ToolCall: &types.ToolCall{
							ID:               e.Item.ID,
							ToolName:         codeInterpreterName,
							ProviderExecuted: true,
						},
					},
					&provider.StreamChunk{
						Type: provider.ChunkTypeToolInputDelta,
						ID:   e.Item.ID,
						Text: `{"containerId":"` + e.Item.ContainerID + `","code":"`,
					},
				)
				continue
			case "tool_search_call":
				execution := e.Item.Execution
				if execution == "" {
					execution = "server"
				}
				s.setOngoingToolCall(e.OutputIndex, &responsesOngoingToolCall{
					toolName:            s.toolSearchToolName,
					toolCallID:          e.Item.ID,
					toolSearchExecution: execution,
				})
				if execution == "server" {
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
						Type: provider.ChunkTypeToolInputStart,
						ToolCall: &types.ToolCall{
							ID:               e.Item.ID,
							ToolName:         s.toolSearchToolName,
							ProviderExecuted: true,
						},
					})
				}
				continue
			case "custom_tool_call":
				customName := openAIResponsesCustomToolName(s.tools, e.Item.Name)
				s.setOngoingToolCall(e.OutputIndex, &responsesOngoingToolCall{
					toolName:   customName,
					toolCallID: e.Item.CallID,
					async:      e.Item.Async,
				})
				s.flushQueue = append(s.flushQueue,
					&provider.StreamChunk{
						Type: provider.ChunkTypeToolInputStart,
						ToolCall: &types.ToolCall{
							ID:       e.Item.CallID,
							ToolName: customName,
							// Custom tool deltas are raw text; the final tool
							// call input stays JSON-encoded (TS #23407).
							InputEncoding: "text",
						},
					},
				)
				continue
			case "shell_call":
				s.setOngoingToolCall(e.OutputIndex, &responsesOngoingToolCall{
					toolName:   openAIDeclaredToolName(s.tools, "openai.shell", "shell"),
					toolCallID: e.Item.CallID,
				})
				continue
			case "apply_patch_call":
				// Row 45f2b6a / item 9: progressive tool-input streaming, mirroring
				// TS's ongoingToolCalls[output_index].applyPatch tracking.
				callID := e.Item.CallID
				opType, opPath := "", ""
				if e.Item.Operation != nil {
					opType = e.Item.Operation.Type
					opPath = e.Item.Operation.Path
				}
				isDelete := opType == "delete_file"
				s.setOngoingToolCall(e.OutputIndex, &responsesOngoingToolCall{
					toolName:   openAIDeclaredToolName(s.tools, "openai.apply_patch", "apply_patch"),
					toolCallID: callID,
					applyPatch: &applyPatchStreamState{hasDiff: isDelete, endEmitted: isDelete},
				})
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type: provider.ChunkTypeToolInputStart,
					ToolCall: &types.ToolCall{
						ID:       callID,
						ToolName: openAIDeclaredToolName(s.tools, "openai.apply_patch", "apply_patch"),
					},
				})
				if isDelete {
					inputStr := marshalNoEscape(struct {
						CallID    string `json:"callId"`
						Operation struct {
							Type string `json:"type"`
							Path string `json:"path"`
						} `json:"operation"`
					}{CallID: callID, Operation: struct {
						Type string `json:"type"`
						Path string `json:"path"`
					}{opType, opPath}})
					s.flushQueue = append(s.flushQueue,
						&provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: callID, Text: string(inputStr)},
						&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: callID},
					)
				} else {
					// Marshal the whole object with an empty diff (fields in
					// streaming order, diff last), then drop the closing `"}}`
					// so the prefix ends inside the open diff string.
					type applyPatchOp struct {
						Type string `json:"type"`
						Path string `json:"path"`
						Diff string `json:"diff"`
					}
					prefixJSON := marshalNoEscape(struct {
						CallID    string       `json:"callId"`
						Operation applyPatchOp `json:"operation"`
					}{CallID: callID, Operation: applyPatchOp{Type: opType, Path: opPath}})
					prefix := strings.TrimSuffix(string(prefixJSON), `"}}`)
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: callID, Text: prefix})
				}
			}
			continue

		case "response.output_text.delta":
			var e responses.OutputTextDeltaEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			if s.logprobsEnabled && len(e.Logprobs) > 0 && string(e.Logprobs) != "null" {
				s.logprobs = append(s.logprobs, normalizeResponsesLogprobs(e.Logprobs))
			}
			// TS enqueues text-delta unconditionally (even for ""), keyed by
			// resolveOutputItemId(item_id, output_index).
			s.markOutputStarted()
			chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
				Type: provider.ChunkTypeText,
				ID:   s.resolveEventItemID(e.OutputIndex, e.ItemID),
				Text: e.Delta,
			})
			if ok {
				return chunk, nil
			}
			continue

		case "response.refusal.delta":
			// TS 6b97088662: a refusal delta is a text delta of the output
			// item's text block.
			var e struct {
				ItemID      string `json:"item_id"`
				OutputIndex int    `json:"output_index"`
				Delta       string `json:"delta"`
			}
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.hasRefusal = true
			s.markOutputStarted()
			chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
				Type: provider.ChunkTypeText,
				ID:   s.resolveEventItemID(e.OutputIndex, e.ItemID),
				Text: e.Delta,
			})
			if ok {
				return chunk, nil
			}
			continue

		case "response.refusal.done":
			s.hasRefusal = true
			s.markOutputStarted()
			continue

		case "response.function_call_arguments.delta":
			var e responses.FunctionCallArgumentsDeltaEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			if accum, ok := s.toolAccum[e.OutputIndex]; ok {
				accum.arguments += e.Delta
				if accum.suppressInputStreaming {
					accum.bufferedInputDeltas = append(accum.bufferedInputDeltas, e.Delta)
				} else {
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
						Type: provider.ChunkTypeToolInputDelta,
						ID:   accum.id,
						Text: e.Delta,
					})
				}
			} else if call, ok := s.ongoingToolCalls[e.OutputIndex]; ok {
				// TS streams the delta for whatever tool call holds the index.
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type: provider.ChunkTypeToolInputDelta,
					ID:   call.toolCallID,
					Text: e.Delta,
				})
			}
			continue

		case "response.reasoning_summary_text.delta":
			var e responses.ReasoningSummaryTextDeltaEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			// TS unconditionally enqueues reasoning-delta here, even for an
			// empty-string delta -- no guard.
			itemID := s.resolveEventItemID(e.OutputIndex, e.ItemID)
			meta, _ := jsonstr.Marshal(map[string]interface{}{s.providerName: map[string]interface{}{"itemId": itemID}})
			chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
				Type:             provider.ChunkTypeReasoning,
				ID:               fmt.Sprintf("%s:%d", itemID, e.SummaryIndex),
				Reasoning:        e.Delta,
				ProviderMetadata: meta,
			})
			if ok {
				return chunk, nil
			}
			continue

		case "response.reasoning_summary_part.added":
			var e responses.ReasoningSummaryPartAddedEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			// The first summary part's reasoning-start was already emitted from
			// output_item.added; only summary_index > 0 needs boundary handling
			// here (row a0d2e8c/6fe187f area).
			if e.SummaryIndex > 0 {
				itemID := s.resolveEventItemID(e.OutputIndex, e.ItemID)
				if accum := s.reasoningAccum[itemID]; accum != nil {
					accum.summaryParts[e.SummaryIndex] = "active"
					// A new active summary part means every "can-conclude" part
					// (its own .done arrived under store=false, waiting for the
					// final encrypted_content) can now be concluded. Close them
					// in ascending index order, matching TS's Object.keys
					// (ascending for numeric-string keys).
					var canConclude []int
					for idx, status := range accum.summaryParts {
						if status == "can-conclude" {
							canConclude = append(canConclude, idx)
						}
					}
					sort.Ints(canConclude)
					for _, idx := range canConclude {
						endMeta, _ := jsonstr.Marshal(map[string]interface{}{s.providerName: map[string]interface{}{"itemId": itemID}})
						s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
							Type:             provider.ChunkTypeReasoningEnd,
							ID:               fmt.Sprintf("%s:%d", itemID, idx),
							ProviderMetadata: endMeta,
						})
						accum.summaryParts[idx] = "concluded"
					}
					startMeta, _ := jsonstr.Marshal(map[string]interface{}{
						s.providerName: map[string]interface{}{
							"itemId":                    itemID,
							"reasoningEncryptedContent": accum.encryptedContent,
						},
					})
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
						Type:             provider.ChunkTypeReasoningStart,
						ID:               fmt.Sprintf("%s:%d", itemID, e.SummaryIndex),
						ProviderMetadata: startMeta,
					})
				}
			}
			continue

		case "response.reasoning_summary_part.done":
			var e responses.ReasoningSummaryPartDoneEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			itemID := s.resolveEventItemID(e.OutputIndex, e.ItemID)
			if accum := s.reasoningAccum[itemID]; accum != nil {
				if s.store {
					// The response is stored server-side, so no encrypted_content
					// needs to be attached: the reasoning block can close now.
					meta, _ := jsonstr.Marshal(map[string]interface{}{s.providerName: map[string]interface{}{"itemId": itemID}})
					accum.summaryParts[e.SummaryIndex] = "concluded"
					chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
						Type:             provider.ChunkTypeReasoningEnd,
						ID:               fmt.Sprintf("%s:%d", itemID, e.SummaryIndex),
						ProviderMetadata: meta,
					})
					if ok {
						return chunk, nil
					}
					continue
				}
				// store=false: keep the block open until output_item.done, which
				// carries the final encrypted_content.
				accum.summaryParts[e.SummaryIndex] = "can-conclude"
			}
			continue

		case "response.output_text.annotation.added":
			var e responses.OutputTextAnnotationAddedEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			// TS: `ongoingAnnotations.push(value.annotation)` -- surfaced on the
			// owning message item's text-end providerMetadata.openai.annotations.
			s.ongoingAnnotations = append(s.ongoingAnnotations, e.Annotation)
			if e.Annotation.Type == "url_citation" || e.Annotation.Type == "file_citation" {
				// Retrieval events may arrive after the annotation. Decide the
				// compatibility fallback once the complete source set is known.
				s.fallbackAnnotations = append(s.fallbackAnnotations, e.Annotation)
				continue
			}
			if src, ok := openAIAnnotationToSource(s.providerName, e.Annotation, streaming.GenerateID()); ok {
				chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
					Type:          provider.ChunkTypeSource,
					SourceContent: &src,
				})
				if ok {
					return chunk, nil
				}
				continue
			}
			continue

		case "response.custom_tool_call_input.delta":
			var e responses.CustomToolCallInputDeltaEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			if toolCallID, ok := s.ongoingToolCallID(e.OutputIndex); ok {
				chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
					Type: provider.ChunkTypeToolInputDelta,
					ID:   toolCallID,
					Text: e.Delta,
				})
				if ok {
					return chunk, nil
				}
				continue
			}
			continue

		case "response.apply_patch_call_operation_diff.delta":
			var e responses.ApplyPatchCallOperationDiffDeltaEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			if toolCall, ok := s.ongoingToolCalls[e.OutputIndex]; ok && toolCall.applyPatch != nil {
				toolCall.applyPatch.hasDiff = true
				chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
					Type: provider.ChunkTypeToolInputDelta,
					ID:   toolCall.toolCallID,
					Text: escapeJSONDelta(e.Delta),
				})
				if ok {
					return chunk, nil
				}
				continue
			}
			continue

		case "response.apply_patch_call_operation_diff.done":
			var e responses.ApplyPatchCallOperationDiffDoneEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			if toolCall, ok := s.ongoingToolCalls[e.OutputIndex]; ok && toolCall.applyPatch != nil && !toolCall.applyPatch.endEmitted {
				if !toolCall.applyPatch.hasDiff {
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
						Type: provider.ChunkTypeToolInputDelta,
						ID:   toolCall.toolCallID,
						Text: escapeJSONDelta(e.Diff),
					})
					toolCall.applyPatch.hasDiff = true
				}
				toolCall.applyPatch.endEmitted = true
				s.flushQueue = append(s.flushQueue,
					&provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: toolCall.toolCallID, Text: `"}}`},
					&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: toolCall.toolCallID},
				)
			}
			continue

		case "response.image_generation_call.partial_image":
			var e responses.ImageGenerationPartialImageEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
				Type: provider.ChunkTypeToolResult,
				ToolResult: &types.ToolResult{
					ToolCallID:  e.ItemID,
					ToolName:    openAIProviderToolDisplayName(s.tools, "openai.image_generation", "image_generation"),
					Result:      map[string]interface{}{"result": e.PartialImageB64},
					Preliminary: true,
				},
			})
			if ok {
				return chunk, nil
			}
			continue

		case "response.code_interpreter_call_code.delta":
			var e responses.CodeInterpreterCallCodeDeltaEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			if toolCallID, ok := s.ongoingToolCallID(e.OutputIndex); ok {
				chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
					Type: provider.ChunkTypeToolInputDelta,
					ID:   toolCallID,
					Text: escapeJSONDelta(e.Delta),
				})
				if ok {
					return chunk, nil
				}
				continue
			}
			continue

		case "response.code_interpreter_call_code.done":
			var e responses.CodeInterpreterCallCodeDoneEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			s.markOutputStarted()
			// TS keeps the ongoing entry (a repeated code.done emits again) and
			// reads toolCall.codeInterpreter!.containerId after enqueuing the
			// input end: an entry of another tool type throws a TypeError.
			if toolCallID, ok := s.ongoingToolCallID(e.OutputIndex); ok {
				s.flushQueue = append(s.flushQueue,
					&provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: toolCallID, Text: `"}`},
					&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: toolCallID},
				)
				toolCall := s.ongoingToolCalls[e.OutputIndex]
				if toolCall == nil || toolCall.codeInterpreter == nil {
					s.err = errors.New("Cannot read properties of undefined (reading 'containerId')") //nolint:staticcheck // ST1005: TypeError text from TS
					continue
				}
				inputStr := marshalNoEscape(map[string]interface{}{"code": e.Code, "containerId": toolCall.codeInterpreter.containerID})
				s.flushQueue = append(s.flushQueue,
					&provider.StreamChunk{
						Type: provider.ChunkTypeToolCall,
						ToolCall: &types.ToolCall{
							ID:               toolCallID,
							ToolName:         openAIProviderToolDisplayName(s.tools, "openai.code_interpreter", "code_interpreter"),
							RawArguments:     string(inputStr),
							ProviderExecuted: true,
						},
					},
				)
			}
			continue

		case "response.output_item.done":
			var e responses.OutputItemDoneEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			// An unmodeled item type is TS unknown_chunk: not output.
			var doneItem struct {
				Type string `json:"type"`
			}
			_ = jsonexact.Unmarshal(e.Item, &doneItem) //nolint:errcheck // schema-checked above
			if providerutils.IsModeledResponsesItemType(doneItem.Type) {
				s.markOutputStarted()
			}
			chunk, ok := s.handleOutputItemDone(e)
			if ok {
				return chunk, nil
			}
			continue

		case "response.completed", "response.incomplete":
			var e responses.ResponseCompletedEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			// TS records the finish state and keeps transforming: the
			// finish part is enqueued when the stream ends (flush()). An
			// earlier parse failure or error event keeps the error finish
			// reason (encounteredStreamError); the usage is still updated.
			if !s.hadDecodeError {
				s.finishReason = mapResponsesFinishReason(e.Response.IncompleteDetails, s.hasFunctionCall, s.hasRefusal)
				s.rawFinishReason = ""
				if e.Response.IncompleteDetails != nil {
					s.rawFinishReason = e.Response.IncompleteDetails.Reason
				}
			}
			s.finishUsage = e.Response.Usage
			s.promptCacheDiagnostics = responsesPromptCacheDiagnostics(e.Response.PromptCacheDiagnostics)
			s.inputTransformations = responsesInputTransformations(e.Response.InputTransformations)
			// TS typeof service_tier === 'string' / reasoning.context != null:
			// a present "" is reported; an absent one keeps the last value.
			tier, ctx := responsesEchoes([]byte(event.Data), true)
			if tier != nil {
				s.serviceTier = tier
			}
			if ctx != nil {
				s.reasoningContext = ctx
			}
			s.markOutputStarted()
			continue

		case "response.failed":
			var e responses.ResponseFailedEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				// TS: a chunk that fails its schema is an error part, and
				// flush() still enqueues the finish part.
				chunk, ok := s.emitDecodeError(peek.Type, err)
				if ok {
					return chunk, nil
				}
				continue
			}
			if !s.outputStarted && e.Response.Error != nil {
				s.flushQueue = nil
				s.held = nil
				s.err = newOpenAIStreamProviderError(s.providerName, json.RawMessage(event.Data), s.responseHeaders)
				return nil, s.err
			}
			s.promptCacheDiagnostics = responsesPromptCacheDiagnostics(e.Response.PromptCacheDiagnostics)
			s.inputTransformations = responsesInputTransformations(e.Response.InputTransformations)
			// No error object: TS keeps peeking past this chunk, so the stream is
			// handed out with everything held and the raw chunk first.
			s.markOutputStarted()
			if eventRawChunk != nil {
				s.flushQueue = append(s.flushQueue, eventRawChunk)
			}
			// TS: incompleteReason ? map(...) : 'error', raw incompleteReason ??
			// 'error' (a present "" reason is kept raw).
			s.finishReason = types.FinishReasonError
			s.rawFinishReason = "error"
			if e.Response.IncompleteDetails != nil {
				s.rawFinishReason = e.Response.IncompleteDetails.Reason
				if e.Response.IncompleteDetails.Reason != "" {
					s.finishReason = mapResponsesFinishReason(e.Response.IncompleteDetails, s.hasFunctionCall, s.hasRefusal)
				}
			}
			s.finishUsage = e.Response.Usage
			if _, ctx := responsesEchoes([]byte(event.Data), true); ctx != nil {
				s.reasoningContext = ctx // TS reasoning.context != null
			}

			// Output already started (TS encounteredStreamError branch): a
			// response.failed with a response.error surfaces as an error part
			// (createOpenAIProviderStreamError of the synthetic
			// {type:'response.failed', response:{error,...}} frame TS builds).
			// The finish part follows when the stream ends.
			if e.Response.Error != nil && !s.hadDecodeError {
				s.hadDecodeError = true
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type: provider.ChunkTypeError,
					Text: e.Response.Error.Message,
					Err:  newOpenAIStreamProviderErrorChunk(s.providerName, responsesFailedErrorFrame(event.Data)),
				})
			}
			continue

		case "error":
			var e responses.ResponsesStreamErrorEvent
			if err := jsonexact.Unmarshal([]byte(event.Data), &e); err != nil {
				continue
			}
			if !s.outputStarted {
				s.flushQueue = nil
				s.held = nil
				s.err = newOpenAIStreamProviderError(s.providerName, json.RawMessage(event.Data), s.responseHeaders)
				return nil, s.err
			}
			// TS encounteredStreamError: a later response.completed must not
			// replace the error finish reason.
			s.markStreamError("error")
			chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: e.Message,
				// P1-1c part 2: attach the structured StreamProviderError (TS
				// createOpenAIProviderStreamError(value)) instead of only Text.
				Err: newOpenAIStreamProviderErrorChunk(s.providerName, json.RawMessage(event.Data)),
			})
			if ok {
				return chunk, nil
			}
			continue

		case "response.function_call_arguments.done":
			// Modeled by the TS chunk schema (so an output chunk that ends the
			// early-error peek) but handled through output_item.done.
			s.markOutputStarted()
			continue

		default:
			// Unknown event types (web_search_call, code_interpreter_call, etc.) —
			// skip silently; they are provider-internal and require no client action.
			continue
		}

	}
}

// responsesAcceptedGrace is TS acceptedGraceMs (openai-stream-error.ts:44).
const responsesAcceptedGrace = 50 * time.Millisecond

func (s *responsesStream) markOutputStarted() {
	if s.outputStarted {
		return
	}
	s.outputStarted = true
	s.flushQueue = append(s.flushQueue, s.held...)
	s.held = nil
}

func (s *responsesStream) queueRawChunk(data string) {
	if s.includeRawChunks {
		s.flushQueue = append(s.flushQueue, openAIResponsesRawChunk(data))
	}
}

func openAIResponsesRawChunk(data string) *provider.StreamChunk {
	raw := streaming.RawChunkValue(data)
	return &provider.StreamChunk{
		Type: provider.ChunkTypeRaw,
		Raw:  raw,
	}
}

// handleOutputItemDone flushes the completed item at e.OutputIndex.
// For function_call items it emits a ChunkTypeToolCall.
// For compaction items it emits a ChunkTypeCustom.
// All other item types were emitted incrementally and need no action here.
func (s *responsesStream) handleOutputItemDone(e responses.OutputItemDoneEvent) (*provider.StreamChunk, bool) {
	// TS dispatches output_item.done on the done item's own type, not the
	// type recorded at output_item.added; the recorded type is only a
	// fallback for a done item that omits its type.
	itemType := s.itemTypes[e.OutputIndex]
	var doneType struct {
		Type string `json:"type"`
	}
	if jsonexact.Unmarshal(e.Item, &doneType) == nil && doneType.Type != "" {
		itemType = doneType.Type
	}
	if responsesItemIsFunctionCall(itemType, e.Item, true) {
		s.hasFunctionCall = true
	}
	// TS sets ongoingToolCalls[output_index] = undefined for these item
	// types, whichever tool call held the index. The function_call and
	// tool-call cases below read their entry before it is cleared.
	clearOngoing := func() {
		delete(s.toolAccum, e.OutputIndex)
		delete(s.ongoingToolCalls, e.OutputIndex)
	}
	switch itemType {
	case "web_search_call", "computer_call", "file_search_call", "code_interpreter_call",
		"mcp_call", "mcp_list_tools", "mcp_approval_request", "local_shell_call", "shell_call":
		defer clearOngoing()
	}

	switch itemType {
	case "function_call":
		accum, ok := s.toolAccum[e.OutputIndex]
		if !ok {
			// No function_call was recorded at output_item.added (the
			// added item had another type, or none arrived): TS still emits
			// the call from the done item alone.
			var seed responses.FunctionCallItem
			if err := jsonexact.Unmarshal(e.Item, &seed); err != nil {
				return nil, false
			}
			accum = &responsesToolAccum{
				id:                     seed.CallID,
				itemID:                 seed.ID,
				name:                   seed.Name,
				namespace:              seed.Namespace,
				async:                  seed.Async,
				suppressInputStreaming: responses.IsUndeclaredParallelToolCall(seed.Name, s.tools),
			}
			if call := s.ongoingToolCalls[e.OutputIndex]; call != nil {
				// TS ongoingToolCall?.async of another tool call at the index.
				accum.async = call.async
			}
		}
		delete(s.toolAccum, e.OutputIndex)
		delete(s.ongoingToolCalls, e.OutputIndex)
		delete(s.itemTypes, e.OutputIndex)

		// TS builds the tool-input-end / tool-call parts from the done item
		// (call_id, name, arguments), not from the accumulated deltas.
		callID, name, rawArguments := accum.id, accum.name, accum.arguments
		var item responses.FunctionCallItem
		if err := jsonexact.Unmarshal(e.Item, &item); err == nil {
			// TS reads item.id / call_id / name / arguments of the done item
			// verbatim (required strings in the chunk schema, so a present ""
			// is kept), and the namespace from the done item only.
			accum.itemID = item.ID
			ns := responsesRawItemString(e.Item, "namespace")
			accum.namespace, accum.namespaceSet = "", ns != nil
			if ns != nil {
				accum.namespace = *ns
			}
			callID, name, rawArguments = item.CallID, item.Name, item.Arguments
		}
		async := item.Async
		if async == nil {
			async = accum.async
		}
		newToolCall := func(id, toolName, input string, metadata map[string]interface{}) *provider.StreamChunk {
			var args map[string]interface{}
			if input != "" {
				jsonexact.Unmarshal([]byte(input), &args) //nolint:errcheck
			}
			return &provider.StreamChunk{
				Type: provider.ChunkTypeToolCall,
				ToolCall: &types.ToolCall{
					ID:               id,
					ToolName:         toolName,
					Arguments:        args,
					RawArguments:     input,
					ProviderMetadata: metadata,
				},
			}
		}
		emitUnexpanded := func() {
			if accum.suppressInputStreaming {
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type:     provider.ChunkTypeToolInputStart,
					ToolCall: &types.ToolCall{ID: callID, ToolName: name},
				})
				if len(accum.bufferedInputDeltas) > 0 {
					for _, d := range accum.bufferedInputDeltas {
						s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: callID, Text: d})
					}
				} else if len(rawArguments) > 0 {
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: callID, Text: rawArguments})
				}
			}
			end := &provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: callID, ToolCall: &types.ToolCall{ID: callID, ToolName: name}}
			var namespace *string
			if accum.namespaceSet || accum.namespace != "" {
				namespace = &accum.namespace
				end.ProviderMetadata, _ = jsonstr.Marshal(map[string]interface{}{s.providerName: map[string]interface{}{"namespace": accum.namespace}})
			}
			s.flushQueue = append(s.flushQueue, end,
				newToolCall(callID, name, rawArguments, openAIResponsesToolCallMetadata(s.providerName, accum.itemID, namespace, async, item.Caller)))
		}
		if !accum.suppressInputStreaming {
			emitUnexpanded()
			return nil, false
		}
		// Row 6be0f51: expand an internal "parallel" wrapper call into one
		// tool-call chunk per nested recipient, when every recipient names a
		// declared function tool.
		if expanded, ok := responses.ExpandParallelToolCall(callID, name, rawArguments, accum.itemID, s.tools, s.providerName); ok {
			for _, tc := range expanded {
				tc := tc
				s.flushQueue = append(s.flushQueue,
					&provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: tc.ID, ToolName: tc.ToolName}},
					&provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: tc.ID, Text: tc.RawArguments},
					&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: tc.ID, ToolCall: &types.ToolCall{ID: tc.ID, ToolName: tc.ToolName}},
					&provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &tc},
				)
			}
			return nil, false
		}
		emitUnexpanded()
		return nil, false

	case "local_shell_call":
		delete(s.itemTypes, e.OutputIndex)
		if tc, ok := openAILocalShellToolCall(s.providerName, s.tools, e.Item, true); ok {
			return s.emitParsedChunk(&provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &tc})
		}
		return nil, false

	case "shell_call":
		delete(s.itemTypes, e.OutputIndex)
		if tc, ok := openAIShellToolCall(s.providerName, s.tools, e.Item); ok {
			return s.emitParsedChunk(&provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &tc})
		}
		return nil, false

	case "shell_call_output":
		delete(s.itemTypes, e.OutputIndex)
		if tr, ok := openAIShellToolResult(s.tools, e.Item); ok {
			return s.emitParsedChunk(&provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{
				ToolCallID: tr.ToolCallID,
				ToolName:   tr.ToolName,
				Result:     tr.Result,
			}})
		}
		return nil, false

	case "compaction":
		var item responses.CompactionEvent
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		chunk := responses.CompactionEventToChunkForProvider(item, s.providerName)
		return s.emitParsedChunk(chunk)

	case "message":
		// text-end carries the accumulated annotations from every
		// response.output_text.annotation.added event seen for this item
		// (TS output_item.done "message" case: ongoingAnnotations).
		delete(s.itemTypes, e.OutputIndex)
		var item struct {
			ID    string  `json:"id,omitempty"`
			Phase *string `json:"phase,omitempty"`
		}
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		itemID, recorded := s.firstItemIDByOutputIndex[e.OutputIndex]
		if !recorded {
			itemID = item.ID
		}
		delete(s.firstItemIDByOutputIndex, e.OutputIndex)
		annotations := s.ongoingAnnotations
		s.ongoingAnnotations = nil
		// TS: `phase = value.item.phase ?? activeMessagePhase` -- the done
		// event's own item can omit phase even when output_item.added carried
		// one, so fall back to the phase captured at text-start.
		phase := item.Phase
		if phase == nil {
			phase = s.activeMessagePhase
		}
		s.activeMessagePhase = nil
		var meta json.RawMessage
		if m := openAIResponsesMessageProviderOptions(s.providerName, itemID, phase, annotations); m != nil {
			meta, _ = jsonstr.Marshal(m)
		}
		return s.emitParsedChunk(&provider.StreamChunk{
			Type:             provider.ChunkTypeTextEnd,
			ID:               itemID,
			Citations:        openAIAnnotationCitations(s.providerName, annotations),
			ProviderMetadata: meta,
		})

	case "reasoning":
		// Reasoning text was already emitted as ChunkTypeReasoning deltas.
		// Forward encrypted_content so callers can round-trip it for multi-turn
		// reasoning when store=false.
		// Row 73d48d0: use the id first seen for this output_index (at
		// output_item.added) rather than this done event's own id, in case
		// OpenAI rotated the item id mid-stream.
		firstID, recorded := s.firstItemIDByOutputIndex[e.OutputIndex]
		delete(s.itemTypes, e.OutputIndex)
		delete(s.firstItemIDByOutputIndex, e.OutputIndex)
		var item struct {
			ID               string `json:"id,omitempty"`
			EncryptedContent string `json:"encrypted_content,omitempty"`
		}
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		// TS resolves the id from the output_index first, so a done item that
		// carries neither an id nor encrypted_content still closes the
		// reasoning parts opened at output_item.added.
		id := firstID
		if !recorded {
			id = item.ID
		}
		accum := s.reasoningAccum[id]
		delete(s.reasoningAccum, id)

		// TS always sets reasoningEncryptedContent (falling back to `null`),
		// not only when non-empty -- matches the key name/shape used at the
		// other two reasoning-end sites in this file (output_item.added and
		// reasoning_summary_part.added).
		meta := map[string]interface{}{"itemId": id, "reasoningEncryptedContent": responsesItemEncryptedContent(e.Item, false)}
		providerMeta, _ := jsonstr.Marshal(map[string]interface{}{s.providerName: meta})

		// Row 3b9f025/6fe187f: close every summary part that is still open
		// (active, i.e. never got its own response.reasoning_summary_part.done,
		// or can-conclude, i.e. store=false and was waiting on this event's
		// encrypted_content) with the same final metadata.
		var indices []int
		if accum != nil {
			for idx, status := range accum.summaryParts {
				if status == "active" || status == "can-conclude" {
					indices = append(indices, idx)
				}
			}
		}
		sort.Ints(indices)
		if len(indices) == 0 {
			return nil, false
		}
		for _, idx := range indices[:len(indices)-1] {
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
				Type:             provider.ChunkTypeReasoningEnd,
				ID:               fmt.Sprintf("%s:%d", id, idx),
				ProviderMetadata: providerMeta,
			})
		}
		return s.emitParsedChunk(&provider.StreamChunk{
			Type:             provider.ChunkTypeReasoningEnd,
			ID:               fmt.Sprintf("%s:%d", id, indices[len(indices)-1]),
			ProviderMetadata: providerMeta,
		})

	case "apply_patch_call":
		// Row 45f2b6a / item 9: close out progressive input streaming (as a
		// safety net, in case the dedicated diff.delta/.done events didn't
		// already do so) before emitting the final tool-call.
		delete(s.itemTypes, e.OutputIndex)
		var item responses.ApplyPatchCall
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return s.emitDecodeError("apply_patch_call", err)
		}
		toolCall := s.takeOngoingToolCall(e.OutputIndex)
		if toolCall != nil && toolCall.applyPatch != nil && !toolCall.applyPatch.endEmitted && item.Operation.Type != "delete_file" {
			if !toolCall.applyPatch.hasDiff {
				diff := ""
				if item.Operation.Diff != nil {
					diff = *item.Operation.Diff
				}
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type: provider.ChunkTypeToolInputDelta, ID: toolCall.toolCallID, Text: escapeJSONDelta(diff),
				})
			}
			s.flushQueue = append(s.flushQueue,
				&provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: toolCall.toolCallID, Text: `"}}`},
				&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: toolCall.toolCallID},
			)
		}
		// TS emits the final tool-call only for an item that was announced by
		// output_item.added and whose status is "completed".
		if toolCall == nil || item.Status != "completed" {
			return nil, false
		}
		s.hasFunctionCall = true
		rawArgs := marshalNoEscape(map[string]interface{}{
			"callId":    item.CallID,
			"operation": item.Operation,
		})
		var args map[string]interface{}
		jsonexact.Unmarshal(rawArgs, &args) //nolint:errcheck
		itemID := ""
		if item.ID != nil {
			itemID = *item.ID
		}
		// TS toolCallId: the call id recorded at output_item.added (the done
		// item's call_id only goes into the input).
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolCall,
			ToolCall: &types.ToolCall{
				ID:               toolCall.toolCallID,
				ToolName:         openAIDeclaredToolName(s.tools, "openai.apply_patch", "apply_patch"),
				Arguments:        args,
				RawArguments:     string(rawArgs),
				ProviderMetadata: openAIResponsesToolCallMetadata(s.providerName, itemID, nil, nil, nil),
			},
		})

	case "computer_call":
		// Row 0063c2d.
		delete(s.itemTypes, e.OutputIndex)
		var item responses.ComputerCall
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return s.emitDecodeError("computer_call", err)
		}
		computerItemID := ""
		if item.ID != nil {
			computerItemID = *item.ID
		}
		if item.CallID == nil {
			// A null call_id means this call is fully server-executed with
			// no client round-trip: emit the immediate "computer_use"
			// tool-input-end/tool-call/tool-result sequence TS produces,
			// instead of a client-executable "computer" tool call.
			s.flushQueue = append(s.flushQueue,
				&provider.StreamChunk{
					Type: provider.ChunkTypeToolInputEnd,
					ToolCall: &types.ToolCall{
						ID:               computerItemID,
						ToolName:         "computer_use",
						ProviderExecuted: true,
					},
				},
				&provider.StreamChunk{
					Type: provider.ChunkTypeToolCall,
					ToolCall: &types.ToolCall{
						ID:               computerItemID,
						ToolName:         "computer_use",
						Arguments:        map[string]interface{}{},
						ProviderExecuted: true,
					},
				},
			)
			return s.emitParsedChunk(&provider.StreamChunk{
				Type: provider.ChunkTypeToolResult,
				ToolResult: &types.ToolResult{
					ToolCallID: computerItemID,
					ToolName:   "computer_use",
					Result:     map[string]interface{}{"type": "computer_use_tool_result", "status": item.Status},
				},
			})
		}
		computerArgs, computerRawArgs := computerCallArguments(item, e.Item)
		s.flushQueue = append(s.flushQueue,
			&provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: *item.CallID, Text: computerRawArgs},
			&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: *item.CallID, ToolCall: &types.ToolCall{
				ID:       *item.CallID,
				ToolName: openAIDeclaredToolName(s.tools, "openai.computer", "computer"),
			}},
		)
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolCall,
			ToolCall: &types.ToolCall{
				ID:               *item.CallID,
				ToolName:         openAIDeclaredToolName(s.tools, "openai.computer", "computer"),
				Arguments:        computerArgs,
				RawArguments:     computerRawArgs,
				ProviderMetadata: openAIResponsesToolCallMetadata(s.providerName, computerItemID, nil, nil, nil),
			},
		})

	case "custom_tool_call":
		delete(s.itemTypes, e.OutputIndex)
		ongoingCustom := s.takeOngoingToolCall(e.OutputIndex)
		var item responses.CustomToolCallItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		if item.Async == nil && ongoingCustom != nil {
			item.Async = ongoingCustom.async
		}
		s.flushQueue = append(s.flushQueue,
			&provider.StreamChunk{
				Type:     provider.ChunkTypeToolInputEnd,
				ToolCall: &types.ToolCall{ID: item.CallID},
			},
		)
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolCall,
			ToolCall: &types.ToolCall{
				ID:               item.CallID,
				ToolName:         openAIResponsesCustomToolName(s.tools, item.Name),
				Arguments:        map[string]interface{}{"input": item.Input},
				RawArguments:     customToolRaw(item.Input),
				ProviderMetadata: openAIResponsesToolCallMetadata(s.providerName, item.ID, nil, item.Async, nil),
			},
		})

	case "web_search_call":
		delete(s.itemTypes, e.OutputIndex)
		var item WebSearchCallItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		webSearchResult := &types.ToolResult{
			ToolCallID: item.ID,
			ToolName:   s.webSearchToolName,
			Result:     mapWebSearchOutput(item.Action),
		}
		if isFailedWebSearchStatus(item.Status) {
			// TS mapWebSearchResult: an unfinished search is a tool error.
			webSearchResult.Result = map[string]interface{}{"status": item.Status}
			webSearchResult.Error = errors.New(item.Status)
		}
		chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
			Type:       provider.ChunkTypeToolResult,
			ToolResult: webSearchResult,
		})
		// Retrieved URL sources follow the tool result (TS order).
		for _, src := range openAIWebSearchActionSources(item.Action, streaming.GenerateID) {
			s.hasWebSearchActionSources = true
			src := src
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeSource, SourceContent: &src})
		}
		return chunk, ok

	case "program":
		// Row 1f6dd3a: the hosted programmatic-tool-calling sandbox generated
		// and is executing this JavaScript program; the result arrives as a
		// separate "program_output" item's own output_item.done event.
		delete(s.itemTypes, e.OutputIndex)
		var item responses.ProgramItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		args, rawArgs := programCallArguments(item)
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolCall,
			ToolCall: &types.ToolCall{
				ID:               item.CallID,
				ToolName:         openAIDeclaredToolName(s.tools, "openai.programmatic_tool_calling", "programmatic_tool_calling"),
				Arguments:        args,
				RawArguments:     rawArgs,
				ProviderExecuted: true,
				ProviderMetadata: openAIResponsesToolCallMetadata(s.providerName, item.ID, nil, nil, nil),
			},
		})

	case "program_output":
		// Row 1f6dd3a: the result of a "program" item's hosted execution.
		delete(s.itemTypes, e.OutputIndex)
		var item responses.ProgramOutputItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolResult,
			ToolResult: &types.ToolResult{
				ToolCallID:       item.CallID,
				ToolName:         openAIDeclaredToolName(s.tools, "openai.programmatic_tool_calling", "programmatic_tool_calling"),
				Result:           map[string]interface{}{"result": item.Result, "status": item.Status},
				ProviderMetadata: openAIResponsesToolCallMetadata(s.providerName, item.ID, nil, nil, nil),
			},
		})

	case "image_generation_call":
		delete(s.itemTypes, e.OutputIndex)
		var item responses.ImageGenerationCallItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolResult,
			ToolResult: &types.ToolResult{
				ToolCallID: item.ID,
				ToolName:   openAIProviderToolDisplayName(s.tools, "openai.image_generation", "image_generation"),
				Result:     map[string]interface{}{"result": item.Result},
			},
		})

	case "file_search_call":
		delete(s.itemTypes, e.OutputIndex)
		var item responses.FileSearchCallItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		var results interface{}
		if item.Results != nil {
			mapped := make([]map[string]interface{}, 0, len(item.Results))
			for _, r := range item.Results {
				mapped = append(mapped, map[string]interface{}{
					"attributes": r.Attributes,
					"fileId":     r.FileID,
					"filename":   r.Filename,
					"score":      r.Score,
					"text":       r.Text,
				})
			}
			results = mapped
		}
		chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolResult,
			ToolResult: &types.ToolResult{
				ToolCallID: item.ID,
				ToolName:   openAIProviderToolDisplayName(s.tools, "openai.file_search", "file_search"),
				Result:     map[string]interface{}{"queries": item.Queries, "results": results},
			},
		})
		// Retrieved documents follow the tool result, deduplicated by file.
		if s.retrievedFileIDs == nil {
			s.retrievedFileIDs = map[string]bool{}
		}
		for _, r := range item.Results {
			s.hasFileSearchResults = true
			if src, ok := openAIFileSearchResultSource(s.providerName, r, s.retrievedFileIDs, streaming.GenerateID()); ok {
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeSource, SourceContent: &src})
			}
		}
		return chunk, ok

	case "code_interpreter_call":
		// The tool-call itself was already emitted by the
		// response.code_interpreter_call_code.done handler; this only
		// carries the final outputs.
		delete(s.itemTypes, e.OutputIndex)
		codeInterpreterName := openAIProviderToolDisplayName(s.tools, "openai.code_interpreter", "code_interpreter")
		var item responses.CodeInterpreterCallItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		outputs := make([]map[string]interface{}, 0, len(item.Outputs))
		for _, o := range item.Outputs {
			switch o.Type {
			case "logs":
				outputs = append(outputs, map[string]interface{}{"type": "logs", "logs": o.Logs})
			case "image":
				outputs = append(outputs, map[string]interface{}{"type": "image", "url": o.URL})
			}
		}
		var outputsValue interface{}
		if item.Outputs != nil {
			outputsValue = outputs
		}
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolResult,
			ToolResult: &types.ToolResult{
				ToolCallID: item.ID,
				ToolName:   codeInterpreterName,
				Result:     map[string]interface{}{"outputs": outputsValue},
			},
		})

	case "tool_search_call":
		delete(s.itemTypes, e.OutputIndex)
		toolCall := s.takeOngoingToolCall(e.OutputIndex)
		var item responses.ToolSearchCallItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		if toolCall == nil {
			return nil, false
		}
		isHosted := item.Execution == "server"
		toolCallID := toolCall.toolCallID
		if isHosted {
			s.hostedToolSearchIDs = append(s.hostedToolSearchIDs, toolCallID)
		} else if item.CallID != nil {
			toolCallID = *item.CallID
		} else {
			toolCallID = item.ID
		}
		if !isHosted {
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
				Type:     provider.ChunkTypeToolInputStart,
				ToolCall: &types.ToolCall{ID: toolCallID, ToolName: toolCall.toolName},
			})
		}
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
			Type:     provider.ChunkTypeToolInputEnd,
			ToolCall: &types.ToolCall{ID: toolCallID},
		})
		var callIDForInput interface{}
		if isHosted {
			callIDForInput = nil
		} else {
			callIDForInput = toolCallID
		}
		inputRaw := marshalNoEscape(map[string]interface{}{"arguments": item.Arguments, "call_id": callIDForInput})
		tc := types.ToolCall{
			ID:               toolCallID,
			ToolName:         toolCall.toolName,
			RawArguments:     string(inputRaw),
			ProviderExecuted: isHosted,
			ProviderMetadata: openAIResponsesToolCallMetadata(s.providerName, item.ID, nil, nil, nil),
		}
		jsonexact.Unmarshal(inputRaw, &tc.Arguments) //nolint:errcheck
		return s.emitParsedChunk(&provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &tc})

	case "tool_search_output":
		delete(s.itemTypes, e.OutputIndex)
		var item responses.ToolSearchOutputItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		toolCallID := item.ID
		if item.CallID != nil {
			toolCallID = *item.CallID
		} else if len(s.hostedToolSearchIDs) > 0 {
			toolCallID = s.hostedToolSearchIDs[0]
			s.hostedToolSearchIDs = s.hostedToolSearchIDs[1:]
		}
		matchedTools := make([]interface{}, 0, len(item.Tools))
		for _, t := range item.Tools {
			var v interface{}
			jsonexact.Unmarshal(t, &v) //nolint:errcheck
			matchedTools = append(matchedTools, v)
		}
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolResult,
			ToolResult: &types.ToolResult{
				ToolCallID:       toolCallID,
				ToolName:         s.toolSearchToolName,
				Result:           map[string]interface{}{"tools": matchedTools},
				ProviderMetadata: openAIResponsesToolCallMetadata(s.providerName, item.ID, nil, nil, nil),
			},
		})

	case "mcp_call":
		delete(s.itemTypes, e.OutputIndex)
		var item responses.McpCallItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		toolCallID := item.ID
		if item.ApprovalRequestID != nil {
			// Matches TS precedence: check this stream's own alias map
			// first (an mcp_approval_request seen earlier in the same
			// stream), then the prompt-derived map (approved in a
			// previous turn), then fall back to the item's own id.
			if alias, ok := s.mcpApprovalAlias[*item.ApprovalRequestID]; ok {
				toolCallID = alias
			} else if alias, ok := s.approvalFromPrompt[*item.ApprovalRequestID]; ok {
				toolCallID = alias
			}
		}
		toolName := "mcp." + item.Name
		var args map[string]interface{}
		jsonexact.Unmarshal([]byte(item.Arguments), &args) //nolint:errcheck
		mcpResult := map[string]interface{}{
			"type":        "call",
			"serverLabel": item.ServerLabel,
			"name":        item.Name,
			"arguments":   item.Arguments,
		}
		if item.Output != nil {
			mcpResult["output"] = *item.Output
		}
		if item.Error != nil {
			mcpResult["error"] = item.Error.AsJSONValue()
		}
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
			Type: provider.ChunkTypeToolCall,
			ToolCall: &types.ToolCall{
				ID:               toolCallID,
				ToolName:         toolName,
				Arguments:        args,
				RawArguments:     item.Arguments,
				ProviderExecuted: true,
				Dynamic:          true,
			},
		})
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolResult,
			ToolResult: &types.ToolResult{
				ToolCallID:       toolCallID,
				ToolName:         toolName,
				Result:           mcpResult,
				ProviderMetadata: openAIResponsesToolCallMetadata(s.providerName, item.ID, nil, nil, nil),
			},
		})

	case "mcp_list_tools":
		// TS: skipped entirely -- not exposed to the caller or replayed.
		delete(s.itemTypes, e.OutputIndex)
		return nil, false

	case "mcp_approval_request":
		delete(s.itemTypes, e.OutputIndex)
		var item responses.McpApprovalRequestItem
		if err := jsonexact.Unmarshal(e.Item, &item); err != nil {
			return nil, false
		}
		approvalRequestID := item.ID
		if item.ApprovalRequestID != nil {
			approvalRequestID = *item.ApprovalRequestID
		}
		dummyToolCallID := streaming.GenerateID()
		if s.mcpApprovalAlias == nil {
			s.mcpApprovalAlias = map[string]string{}
		}
		s.mcpApprovalAlias[approvalRequestID] = dummyToolCallID
		toolName := "mcp." + item.Name
		var args map[string]interface{}
		jsonexact.Unmarshal([]byte(item.Arguments), &args) //nolint:errcheck
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
			Type: provider.ChunkTypeToolCall,
			ToolCall: &types.ToolCall{
				ID:               dummyToolCallID,
				ToolName:         toolName,
				Arguments:        args,
				RawArguments:     item.Arguments,
				ProviderExecuted: true,
				Dynamic:          true,
			},
		})
		return s.emitParsedChunk(&provider.StreamChunk{
			Type: provider.ChunkTypeToolApprovalRequest,
			ToolApprovalRequest: &types.ToolApprovalRequestContent{
				ApprovalID: approvalRequestID,
				ToolCallID: dummyToolCallID,
			},
		})

	default:
		delete(s.itemTypes, e.OutputIndex)
		return nil, false
	}
}

// Ensure ResponsesLanguageModel satisfies the provider.LanguageModel interface
// at compile time.
var _ provider.LanguageModel = (*ResponsesLanguageModel)(nil)

func sliceHas(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// isFailedWebSearchStatus reports whether a web_search_call status marks the
// search as a tool error: every status other than "completed", including an
// unfinished "searching" or "in_progress" (TS 436374eb36 mapWebSearchResult).
func isFailedWebSearchStatus(status string) bool {
	return status != "completed"
}

// validateResponsesPromptCacheOptions mirrors the TS Responses option schema
// z.object({mode: z.enum(['implicit','explicit']).optional(),
// ttl: z.enum(['30m','12h']).optional(), prewarm: z.boolean().optional()}).
func validateResponsesPromptCacheOptions(value interface{}, providerOptionsName string) error {
	field := "providerOptions." + providerOptionsName + ".promptCacheOptions"
	invalid := func(sub, message string) error {
		if sub != "" {
			field += "." + sub
		}
		return &providererrors.InvalidArgumentError{Field: field, Message: message}
	}
	// The key is present: TS's schema is .optional(), so null is rejected
	// like any other non-object.
	m, ok := value.(map[string]interface{})
	if !ok {
		return invalid("", "must be an object")
	}
	if v, ok := m["mode"]; ok {
		if s, isString := v.(string); !isString || (s != "implicit" && s != "explicit") {
			return invalid("mode", `must be one of "implicit", "explicit"`)
		}
	}
	if v, ok := m["ttl"]; ok {
		if s, isString := v.(string); !isString || (s != "30m" && s != "12h") {
			return invalid("ttl", `must be one of "30m", "12h"`)
		}
	}
	if v, ok := m["prewarm"]; ok {
		if _, isBool := v.(bool); !isBool {
			return invalid("prewarm", "must be a boolean")
		}
	}
	// TS 5a645e92d2: comparisonResponseId: z.string().optional().
	if v, ok := m["comparisonResponseId"]; ok {
		if _, isString := v.(string); !isString {
			return invalid("comparisonResponseId", "must be a string")
		}
	}
	return nil
}

// responsesErrorResponse is the responseHeaders (lower-case keys, TS
// extractResponseHeaders) and responseBody of an APICallError TS throws for
// a successful HTTP response (openai-responses-language-model.ts 872-895).
func responsesErrorResponse(resp *internalhttp.Response) (map[string]string, string) {
	if resp == nil {
		return nil, ""
	}
	_, headers, _ := (&internalhttp.HTTPStatusError{Headers: resp.Headers}).HTTPStatusDetails()
	return headers, string(resp.Body)
}

// responsesFailedErrorFrame is the synthetic frame TS builds for a
// mid-stream response.failed error part (openai-responses-language-model.ts
// 2972-2980): {type, sequence_number, response: {error, incomplete_details,
// service_tier}}, absent members left out like JSON.stringify of undefined.
func responsesFailedErrorFrame(data string) json.RawMessage {
	var frame struct {
		SequenceNumber json.RawMessage `json:"sequence_number"`
		Response       struct {
			Error             json.RawMessage `json:"error"`
			IncompleteDetails json.RawMessage `json:"incomplete_details"`
			ServiceTier       json.RawMessage `json:"service_tier"`
		} `json:"response"`
	}
	if jsonexact.Unmarshal([]byte(data), &frame) != nil {
		return json.RawMessage(data)
	}
	out := jsonorder.New()
	out.Set("type", "response.failed")
	if frame.SequenceNumber != nil {
		out.Set("sequence_number", frame.SequenceNumber)
	}
	resp := jsonorder.New()
	for _, kv := range []struct {
		key string
		v   json.RawMessage
	}{{"error", frame.Response.Error}, {"incomplete_details", frame.Response.IncompleteDetails}, {"service_tier", frame.Response.ServiceTier}} {
		if kv.v != nil {
			resp.Set(kv.key, kv.v)
		}
	}
	out.Set("response", resp)
	b, err := jsonstr.Marshal(out)
	if err != nil {
		return json.RawMessage(data)
	}
	return b
}

// responsesPromptCacheDiagnostics is the zod output of TS
// openaiResponsesPromptCacheDiagnosticsSchema (5a645e92d2): {type, reason?,
// cache_missed_tokens?, comparison_reusable_tokens?}, nil when absent or
// null.
func responsesPromptCacheDiagnostics(raw json.RawMessage) interface{} {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var v interface{}
	if jsonexact.Unmarshal(raw, &v) != nil {
		return nil
	}
	if picked := providerutils.PickSchemaKeys(v, "type", "reason", "cache_missed_tokens", "comparison_reusable_tokens"); picked != nil {
		return picked
	}
	return nil
}

// responsesInputTransformations is the zod output of TS
// openaiResponsesInputTransformationSchema (1a7440bcde): an array of
// {id?, type, action, reason} objects (id nullish and kept as given, unknown
// keys stripped), nil when absent or null. An empty array stays an empty
// array.
func responsesInputTransformations(raw json.RawMessage) interface{} {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var v interface{}
	if jsonexact.Unmarshal(raw, &v) != nil {
		return nil
	}
	list, ok := v.([]interface{})
	if !ok {
		return nil
	}
	out := make([]interface{}, 0, len(list))
	for _, item := range list {
		if picked := providerutils.PickSchemaKeys(item, "id", "type", "action", "reason"); picked != nil {
			out = append(out, picked)
		}
	}
	return out
}
