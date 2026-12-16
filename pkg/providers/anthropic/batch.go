package anthropic

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	stdhttp "net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// Batch implements provider.BatchV4 for the Anthropic Message Batches API
// (`/v1/messages/batches`). Mirrors TypeScript's AnthropicBatch
// (packages/anthropic/src/anthropic-batch.ts).
type Batch struct {
	provider *Provider
}

// NewBatch creates a new Anthropic batch interface.
func NewBatch(p *Provider) *Batch { return &Batch{provider: p} }

// ExperimentalBatch implements provider.BatchProvider for Provider, exposing
// the Anthropic Message Batches API. Mirrors TypeScript's
// `provider.experimental_batch = createBatch`.
func (p *Provider) ExperimentalBatch() provider.BatchV4 { return NewBatch(p) }

// SpecificationVersion returns the batch interface specification version.
func (b *Batch) SpecificationVersion() string { return "v4" }

// Provider returns the batch interface's provider ID, e.g. "anthropic.batch".
func (b *Batch) Provider() string { return b.provider.baseName() + ".batch" }

// SupportedURLs returns the same URL patterns the underlying language model
// accepts directly, matching TS `supportedUrls: () => supportedUrls` shared
// between AnthropicLanguageModel and AnthropicBatch.
func (b *Batch) SupportedURLs() map[string][]string {
	lm := &LanguageModel{provider: b.provider}
	return lm.SupportedURLs()
}

var anthropicBatchRequestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// DoStartBatch starts a Message Batch (`POST /messages/batches`).
func (b *Batch) DoStartBatch(ctx context.Context, opts provider.BatchV4StartOptions) (*provider.BatchV4StartResult, error) {
	if err := validateAnthropicTextBatchRequests(opts.Requests); err != nil {
		return nil, err
	}
	if err := validateAnthropicBatchRequestIDs(opts.Requests); err != nil {
		return nil, err
	}

	providerName := b.provider.Name()
	// Go-typed option literals are read through their JSON form.
	optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(opts.ProviderOptions)
	if optsErr1 != nil {
		return nil, optsErr1
	}
	opts.ProviderOptions = optsChecked1
	if err := validateAnthropicBatchProviderOptions(providerName, opts.ProviderOptions); err != nil {
		return nil, err
	}
	explicitBatchBetas := anthropicBatchProviderBetas(providerName, opts.ProviderOptions)
	betas := betaSet{}
	betas.add(explicitBatchBetas...)

	var warnings []provider.BatchV4Warning
	if opts.WebhookURL != "" {
		warnings = append(warnings, provider.BatchV4Warning{
			Warning: types.Warning{
				Type:    "unsupported",
				Feature: "webhookUrl",
				Details: "The Anthropic Message Batches API does not support completion webhooks.",
			},
		})
	}

	preparedRequests := make([]map[string]interface{}, 0, len(opts.Requests))
	toolNames := newBatchToolNamesBuilder(len(opts.Requests))
	for _, req := range opts.Requests {
		textReq := req.Text
		// The caller's request is not modified.
		callOpts, err := normalizeCallOptions(&textReq.Options)
		if err != nil {
			return nil, err
		}

		if err := validateAnthropicBatchProviderOptions(providerName, callOpts.ProviderOptions); err != nil {
			return nil, err
		}
		requestBetas := anthropicBatchProviderBetas(providerName, callOpts.ProviderOptions)
		if len(requestBetas) > 0 {
			return nil, &providererrors.UnsupportedFunctionalityError{
				Functionality: "per-request providerOptions.anthropic.anthropicBeta",
				Message: fmt.Sprintf(
					"Anthropic Message Batches do not support per-request betas "+
						"(request \"%s\"). Set providerOptions.anthropic.anthropicBeta "+
						"on startBatch instead.", textReq.ID),
			}
		}

		lm := NewLanguageModel(b.provider, textReq.ModelID, nil)
		prepared, err := lm.prepareRequestWithBetas(callOpts, false, explicitBatchBetas)
		if err != nil {
			return nil, err
		}
		if prepared.thread {
			return nil, &providererrors.UnsupportedFunctionalityError{
				Functionality: "message threads in batches",
				Message:       fmt.Sprintf("Anthropic Message Batches do not support message threads (request \"%s\").", textReq.ID),
			}
		}
		if prepared.usesJSONResponseTool {
			return nil, &providererrors.UnsupportedFunctionalityError{
				Functionality: "batch responseFormat JSON-tool fallback",
				Message: fmt.Sprintf(
					"Anthropic Message Batches cannot decode the JSON-tool structured-output fallback "+
						"(request \"%s\") because batch results are retrieved independently of the start call. "+
						"Use a model that supports native output_format structured outputs.", textReq.ID),
			}
		}
		if aliased := findAliasedAnthropicProviderTool(callOpts.Tools, prepared.toolsetNames); aliased != "" {
			return nil, &providererrors.UnsupportedFunctionalityError{
				Functionality: "aliased provider tool names in batches",
				Message: fmt.Sprintf(
					"Anthropic Message Batches cannot restore the custom provider-tool name "+
						"\"%s\" when results are retrieved independently of the start call "+
						"(request \"%s\"). Use the provider's canonical tool name.", aliased, textReq.ID),
			}
		}

		toolNames.add(textReq.ID, batchCustomToolNames(callOpts.Tools))
		toolNames.addClash(textReq.ID, batchClientClash(callOpts.Tools))

		body := lm.transformRequestBody(prepared.body, prepared.betas, false)
		if err := validateAnthropicBatchBody(body, textReq.ID); err != nil {
			return nil, err
		}

		preparedRequests = append(preparedRequests, map[string]interface{}{
			"custom_id": textReq.ID,
			"params":    body,
		})
		betas.add(prepared.betas...)
		for _, w := range prepared.warnings {
			warnings = append(warnings, provider.BatchV4Warning{RequestID: textReq.ID, Warning: w})
		}
	}

	headers := b.startBatchHeaders(betas.list, opts.Headers)

	var response anthropicBatchResponseWire
	if err := b.startBatchClient(len(betas.list) > 0).DoJSON(ctx, internalhttp.Request{
		ValidateResponse: anthropicSchemaValidator(b.provider.Name(), zBatchResponse),
		Method:           stdhttp.MethodPost,
		Path:             "/messages/batches",
		Body:             map[string]interface{}{"requests": preparedRequests},
		Headers:          headers,
	}, &response); err != nil {
		return nil, b.handleError(err)
	}
	b.provider.batchToolNames.put(response.ID, toolNames.build())

	return &provider.BatchV4StartResult{
		BatchV4Status: response.toStatus(),
		BatchID:       response.ID,
		Warnings:      warnings,
	}, nil
}

// DoGetBatchStatus retrieves a batch's lifecycle status
// (`GET /messages/batches/{id}`).
func (b *Batch) DoGetBatchStatus(ctx context.Context, opts provider.BatchV4OperationOptions) (*provider.BatchV4Status, error) {
	batch, err := b.retrieveBatch(ctx, opts.BatchID, opts.Headers)
	if err != nil {
		return nil, err
	}
	status := batch.toStatus()
	return &status, nil
}

// DoCancelBatch requests cancellation of a batch
// (`POST /messages/batches/{id}/cancel`).
func (b *Batch) DoCancelBatch(ctx context.Context, opts provider.BatchV4OperationOptions) (*provider.BatchV4CancelResult, error) {
	var response anthropicBatchResponseWire
	if err := b.provider.client.DoJSON(ctx, internalhttp.Request{
		ValidateResponse: anthropicSchemaValidator(b.provider.Name(), zBatchResponse),
		Method:           stdhttp.MethodPost,
		Path:             "/messages/batches/" + providerutils.EncodePathSegment(opts.BatchID) + "/cancel",
		Body:             map[string]interface{}{},
		Headers:          opts.Headers,
	}, &response); err != nil {
		return nil, b.handleError(err)
	}
	return &provider.BatchV4CancelResult{}, nil
}

// DoListBatches lists batches (`GET /messages/batches`).
func (b *Batch) DoListBatches(ctx context.Context, opts provider.BatchV4ListOptions) (*provider.BatchV4ListResult, error) {
	// TS url.searchParams.set in this order: limit, then after_id.
	query := internalhttp.NewSearchParams()
	if opts.Limit != nil {
		query.Set("limit", strconv.Itoa(*opts.Limit))
	}
	if opts.Cursor != "" {
		query.Set("after_id", opts.Cursor)
	}

	var response anthropicBatchListResponseWire
	if err := b.provider.client.DoJSON(ctx, internalhttp.Request{
		ValidateResponse: anthropicSchemaValidator(b.provider.Name(), zBatchList),
		Method:           stdhttp.MethodGet,
		Path:             "/messages/batches",
		SearchParams:     query,
		Headers:          opts.Headers,
	}, &response); err != nil {
		return nil, b.handleError(err)
	}

	batches := make([]provider.BatchV4ListItem, 0, len(response.Data))
	for _, item := range response.Data {
		batches = append(batches, provider.BatchV4ListItem{BatchV4Status: item.toStatus(), BatchID: item.ID})
	}

	result := &provider.BatchV4ListResult{Batches: batches}
	if response.HasMore && response.LastID != nil {
		result.NextCursor = *response.LastID
	}
	return result, nil
}

// DoGetBatchResults streams the per-request results of a terminal batch by
// following its `results_url` (a JSONL file). Mirrors TypeScript's
// AnthropicBatch.doGetBatchResults.
func (b *Batch) DoGetBatchResults(ctx context.Context, opts provider.BatchV4OperationOptions) (provider.BatchV4ItemResultStream, error) {
	batch, err := b.retrieveBatch(ctx, opts.BatchID, opts.Headers)
	if err != nil {
		return nil, err
	}

	if batch.toStatus().Status == provider.BatchStatusPending {
		return nil, providererrors.NewArgumentError("batchId", fmt.Sprintf("Anthropic batch \"%s\" is not complete.", opts.BatchID), nil)
	}
	if batch.ArchivedAt != nil {
		return nil, providererrors.NewArgumentError("batchId", fmt.Sprintf("Anthropic batch \"%s\" results are no longer available.", opts.BatchID), nil)
	}
	// TS results_url == null: an empty URL goes on to getFromApi, whose URL
	// validation rejects it (DownloadError "Invalid URL: ").
	if batch.ResultsURL == nil {
		return nil, providererrors.NewInvalidResponseDataError(batch,
			fmt.Sprintf("Anthropic batch \"%s\" completed without batch output.", opts.BatchID))
	}

	resultsURL := *batch.ResultsURL

	// results_url is provider-response data, not developer-configured
	// config, and commonly points off the Anthropic API host (e.g. a signed
	// file-storage URL). Mirrors TS getFromApi({validateUrl: true,
	// credentialedOrigin: baseURL, trustedOrigin: baseURL}): only a hop that
	// stays on the configured base URL's origin is dialed through the plain
	// transport and receives the API key/version/custom headers; every other
	// host is validated against the SSRF blocklist, DNS-pinned, and never
	// sees credentials, matching TS's outgoingHeaders = {} for a
	// non-same-origin hop.
	// The origin is the resolved base URL (TS config.baseURL: Config.BaseURL,
	// else ANTHROPIC_BASE_URL, else the default API URL), never the raw
	// Config.BaseURL, which is empty for a default provider.
	baseURL := b.provider.clientConfig.BaseURL
	isTrusted := func(raw string) bool { return providerutils.IsSameOrigin(raw, baseURL) }
	// The credentialed hop goes through the provider's own HTTP client
	// (TS `fetch: this.options.config.fetch`): its Transport, and its Timeout,
	// Jar and CheckRedirect as for every other download of the provider's own
	// origin (fileutil.TrustedOriginDownloadOptions).
	downloadOpts := fileutil.TrustedOriginDownloadOptions(baseURL, b.provider.config.HTTPClient)
	if err := downloadOpts.URLValidator(resultsURL); err != nil {
		return nil, err
	}

	maxLineBytes, err := b.provider.config.BatchResultDownloads.ResolveMaxLineBytes()
	if err != nil {
		return nil, err
	}

	httpReq, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodGet, resultsURL, nil)
	if err != nil {
		return nil, err
	}
	var rawHeaders map[string]string
	if isTrusted(resultsURL) {
		rawHeaders, err = b.rawRequestHeaders(ctx, opts.Headers)
		if err != nil {
			return nil, err
		}
	}
	for k, v := range anthropicBatchResultsHeaders(rawHeaders) {
		httpReq.Header.Set(k, v)
	}

	client := fileutil.NewDownloadClient(resultsURL, downloadOpts)
	httpResp, err := internalhttp.WithFetchRedirects(client).Do(httpReq)
	if err != nil {
		// TS getFromApi → handleFetchError: a network failure is the
		// retryable "Cannot connect to API: ..." APICallError.
		return nil, b.handleError(internalhttp.TransportErrorCtx(httpReq.Context(), err))
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 { // TS !response.ok
		defer httpResp.Body.Close() //nolint:errcheck
		body, _ := fileutil.ReadResponseWithSizeLimit(httpResp, resultsURL, downloadOpts.MaxSize)
		return nil, b.handleError(internalhttp.StatusErrorFromRaw(httpResp, body))
	}

	stream := newAnthropicBatchResultsStream(httpResp.Body, b.provider, resultsURL, maxLineBytes)
	stream.toolNames = b.provider.batchToolNames.get(opts.BatchID)
	return stream, nil
}

// retrieveBatch fetches one batch's current representation
// (`GET /messages/batches/{id}`).
func (b *Batch) retrieveBatch(ctx context.Context, batchID string, headers map[string]string) (*anthropicBatchResponseWire, error) {
	var response anthropicBatchResponseWire
	if err := b.provider.client.DoJSON(ctx, internalhttp.Request{
		ValidateResponse: anthropicSchemaValidator(b.provider.Name(), zBatchResponse),
		Method:           stdhttp.MethodGet,
		Path:             "/messages/batches/" + providerutils.EncodePathSegment(batchID),
		Headers:          headers,
	}, &response); err != nil {
		return nil, b.handleError(err)
	}
	return &response, nil
}

func (b *Batch) handleError(err error) error {
	lm := &LanguageModel{provider: b.provider}
	return lm.handleError(err)
}

// startBatchHeaders builds the create-batch request headers, combining the
// combined beta set into a single anthropic-beta header (TS
// getStartBatchHeaders). The computed anthropic-beta value always wins over
// any anthropic-beta the caller passed in headers, mirroring TS
// combineHeaders(normalizeHeaders(await this.getBatchHeaders(headers)), {
// 'anthropic-beta': ... }) — later arguments win, and the computed value is
// the later argument.
func (b *Batch) startBatchHeaders(betas []string, headers map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range headers {
		// TS normalizeHeaders lower-cases the caller's keys and the computed
		// { 'anthropic-beta': undefined } entry then replaces any caller
		// value, so a caller anthropic-beta never reaches the wire, whatever
		// its casing and even when no betas are computed.
		if strings.EqualFold(k, "anthropic-beta") {
			continue
		}
		out[k] = v
	}
	if len(betas) > 0 {
		out["anthropic-beta"] = strings.Join(betas, ",")
	}
	return out
}

// startBatchClient is the client for the create-batch request. TS
// getStartBatchHeaders normalizes the provider headers and then sets
// 'anthropic-beta' to the computed set, or to undefined when the set is
// empty, so a provider-level Config.Headers anthropic-beta never reaches the
// wire (the batch beta set takes only providerOptions betas). With betas the
// computed request header replaces the default one; without, a sibling
// client built without the default anthropic-beta sends the request.
func (b *Batch) startBatchClient(hasBetas bool) *internalhttp.Client {
	if hasBetas || b.provider.clientConfig.Headers == nil {
		return b.provider.client
	}
	filtered := make(map[string]string, len(b.provider.clientConfig.Headers))
	dropped := false
	for k, v := range b.provider.clientConfig.Headers {
		if strings.EqualFold(k, "anthropic-beta") {
			dropped = true
			continue
		}
		filtered[k] = v
	}
	if !dropped {
		return b.provider.client
	}
	cfg := b.provider.clientConfig
	cfg.Headers = filtered
	return internalhttp.NewClient(cfg)
}

// rawRequestHeaders builds the provider headers used for a raw
// (non-client-relative) request, such as following a results_url returned by
// the batches API: the client's default headers (API version, configured
// headers, user-agent suffix) with the request-time API key and the call
// headers on top. *http.Client (returned by Client.HTTPClient()) does not
// carry them itself.
func (b *Batch) rawRequestHeaders(ctx context.Context, extra map[string]string) (map[string]string, error) {
	// The client's default headers carry the API version, configured headers
	// and the user-agent suffix (TS getBatchHeaders resolves the same
	// provider headers).
	// The request-time credential is resolved once, with the call's ctx; a
	// missing API key fails the request like TS getBatchHeaders/loadApiKey.
	headers, err := b.provider.client.RequestHeadersCtx(ctx)
	if err != nil {
		return nil, err
	}
	// TS combineHeaders(config headers, call headers), lower-cased in
	// insertion order by getFromApi: a call header wins whatever its case.
	return internalhttp.MergeHeaders(headers, extra), nil
}

// anthropicBatchResultsHeaders is TS getFromApi's request headers for the
// results download: the provider headers on a same-origin hop (nil
// otherwise, TS outgoingHeaders = {}), with getRuntimeEnvironmentUserAgent()
// appended either way (the raw HTTP client does not add it).
func anthropicBatchResultsHeaders(providerHeaders map[string]string) map[string]string {
	return providerutils.WithUserAgentSuffix(providerHeaders, providerutils.RuntimeEnvironmentUserAgent())
}

// anthropicBatchProviderBetas extracts providerOptions.anthropic.anthropicBeta
// (or the equivalent providerOptions.<custom-name>.anthropicBeta when the
// provider was constructed with a custom Name), mirroring TS
// getAnthropicBatchProviderBetas's canonical+custom option merge.
func anthropicBatchProviderBetas(providerName string, providerOptions map[string]interface{}) []string {
	// TS: provider.split('.')[0], the same name the language model reads its
	// options under ("foo.messages" -> "foo").
	if idx := strings.IndexByte(providerName, '.'); idx != -1 {
		providerName = providerName[:idx]
	}
	betas := anthropicBetaOptionList(providerOptions, "anthropic")
	if providerName != "anthropic" {
		if opts, ok := providerOptions[providerName].(map[string]interface{}); ok {
			if _, present := opts["anthropicBeta"]; present {
				betas = anthropicBetaOptionList(providerOptions, providerName)
			}
		}
	}
	return betas
}

func anthropicBetaOptionList(providerOptions map[string]interface{}, key string) []string {
	opts, ok := providerOptions[key].(map[string]interface{})
	if !ok {
		return nil
	}
	switch raw := opts["anthropicBeta"].(type) {
	case []string:
		return append([]string(nil), raw...)
	case []interface{}:
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// validateAnthropicBatchProviderOptions mirrors TS parseProviderOptions with
// anthropicLanguageModelOptions.pick({anthropicBeta}) for the canonical
// `anthropic` key and the provider's own key: a non-object entry or an
// anthropicBeta that is not an array of strings (null included) fails with an
// InvalidArgumentError instead of being ignored.
func validateAnthropicBatchProviderOptions(providerName string, providerOptions map[string]interface{}) error {
	if idx := strings.IndexByte(providerName, '.'); idx != -1 {
		providerName = providerName[:idx]
	}
	keys := []string{"anthropic"}
	if providerName != "anthropic" {
		keys = append(keys, providerName)
	}
	for _, key := range keys {
		value := providerOptions[key]
		if value == nil {
			continue
		}
		invalid := func(cause error) error {
			return providererrors.NewArgumentError("providerOptions", fmt.Sprintf("invalid %s provider options", key), cause)
		}
		opts, ok := value.(map[string]interface{})
		if !ok {
			return invalid(cycleguard.Errorf("expected object, received %T", value))
		}
		beta, present := opts["anthropicBeta"]
		if !present {
			continue
		}
		switch list := beta.(type) {
		case []string:
		case []interface{}:
			for i, v := range list {
				if _, isString := v.(string); !isString {
					return invalid(cycleguard.Errorf("anthropicBeta[%d]: expected string, received %T", i, v))
				}
			}
		default:
			return invalid(cycleguard.Errorf("anthropicBeta: expected array, received %T", beta))
		}
	}
	return nil
}

// validateAnthropicTextBatchRequests mirrors TS assertTextBatchRequests: every
// request in a batch must be a text request.
func validateAnthropicTextBatchRequests(requests []provider.BatchV4Request) error {
	for _, req := range requests {
		if req.Type != provider.BatchRequestTypeText || req.Text == nil {
			return &providererrors.UnsupportedFunctionalityError{
				Functionality: fmt.Sprintf("batch request type: %s", req.Type),
				Message:       fmt.Sprintf("The Anthropic Message Batches API does not support batch requests with type \"%s\".", req.Type),
			}
		}
	}
	return nil
}

// validateAnthropicBatchRequestIDs mirrors TS validateRequestIds.
func validateAnthropicBatchRequestIDs(requests []provider.BatchV4Request) error {
	seen := map[string]bool{}
	for _, req := range requests {
		id := req.Text.ID
		if !anthropicBatchRequestIDPattern.MatchString(id) {
			return providererrors.NewArgumentError("requests", fmt.Sprintf("Anthropic batch request ID \"%s\" must match ^[A-Za-z0-9_-]{1,64}$.", id), nil)
		}
		if seen[id] {
			return providererrors.NewArgumentError("requests", fmt.Sprintf("Anthropic batch request IDs must be unique; duplicate ID \"%s\".", id), nil)
		}
		seen[id] = true
	}
	return nil
}

// validateAnthropicBatchBody mirrors TS validateAnthropicBatchBody: batches
// don't support the speed option, at the top level or in any fallback.
func validateAnthropicBatchBody(body map[string]interface{}, requestID string) error {
	if body["speed"] != nil {
		return &providererrors.UnsupportedFunctionalityError{
			Functionality: "providerOptions.anthropic.speed",
			Message:       fmt.Sprintf("Anthropic Message Batches do not support speed (request \"%s\").", requestID),
		}
	}
	if fallbacks, ok := body["fallbacks"].([]FallbackConfig); ok {
		for _, fb := range fallbacks {
			if fb.Speed != "" {
				return &providererrors.UnsupportedFunctionalityError{
					Functionality: "providerOptions.anthropic.fallbacks[].speed",
					Message:       fmt.Sprintf("Anthropic Message Batches do not support fallback speed (request \"%s\").", requestID),
				}
			}
		}
	}
	return nil
}

// findAliasedAnthropicProviderTool returns the SDK-facing name of the first
// provider-defined tool whose Anthropic wire name (per toolsetNames) differs
// from its SDK name, or "" when none is aliased. Mirrors TS's check against
// prepared.toolNameMapping.toProviderToolName: batch results can't restore an
// aliased provider tool call's original SDK name because they're retrieved
// independently of the start call's tool list.
func findAliasedAnthropicProviderTool(tools []types.Tool, toolsetNames map[string]string) string {
	for _, t := range tools {
		if !providerutils.IsProviderToolType(t) {
			continue
		}
		if mapped, ok := toolsetNames[t.Name]; ok && mapped != t.Name {
			return t.Name
		}
		// A provider tool renamed from its id (TS: a tools record key that
		// differs from the wire name, e.g. "search" for web_search) cannot be
		// restored either. Tools keeping the constructor's id as their name
		// stay accepted: their batch results carry the wire name.
		if id := ProviderToolID(t); id != t.Name {
			if wire := prompt.AnthropicProviderToolName(id); wire != id && wire != t.Name {
				return t.Name
			}
		}
	}
	return ""
}

// batchCustomToolNames returns the wire name -> tool Name map of the
// provider tools in a batch request whose Name differs from their Anthropic
// wire name, or nil. findAliasedAnthropicProviderTool has rejected renamed
// tools, so these are Go tools that keep the constructor's id as their Name
// ("anthropic.bash_20250124" sent as "bash").
func batchCustomToolNames(tools []types.Tool) map[string]string {
	var out map[string]string
	for wire, name := range newAnthropicToolNames(tools).customNames() {
		if wire == name {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[wire] = name
	}
	return out
}

// batchToolNames is the custom tool names of one batch: when every request
// declares the same id-named provider tools (the common case) one shared
// map serves them all; otherwise each request that has such tools keeps its
// own map, and requests with identical tool sets share one map value.
type batchToolNames struct {
	all       map[string]string
	byRequest map[string]map[string]string
	// clash holds, per request, the wire names a function tool of that request
	// has as its exact name (client tool_use blocks keep them).
	clash map[string]map[string]bool
}

// clashForRequest returns the function-tool clash set of custom_id, or nil.
func (n *batchToolNames) clashForRequest(customID string) map[string]bool {
	if n == nil {
		return nil
	}
	return n.clash[customID]
}

// forRequest returns the wire name -> tool Name map for custom_id, or nil.
func (n *batchToolNames) forRequest(customID string) map[string]string {
	if n == nil {
		return nil
	}
	if n.all != nil {
		return n.all
	}
	return n.byRequest[customID]
}

// batchToolNamesBuilder collects the custom tool names of a batch's
// requests in DoStartBatch.
type batchToolNamesBuilder struct {
	clash     map[string]map[string]bool
	requests  int
	byRequest map[string]map[string]string
	interned  map[string]map[string]string
}

func newBatchToolNamesBuilder(requests int) *batchToolNamesBuilder {
	return &batchToolNamesBuilder{requests: requests}
}

func (b *batchToolNamesBuilder) addClash(customID string, clash map[string]bool) {
	if len(clash) == 0 {
		return
	}
	if b.clash == nil {
		b.clash = map[string]map[string]bool{}
	}
	b.clash[customID] = clash
}

func (b *batchToolNamesBuilder) add(customID string, names map[string]string) {
	if len(names) == 0 {
		return
	}
	pairs := make([]string, 0, len(names))
	for wire, name := range names {
		pairs = append(pairs, strconv.Quote(wire)+":"+strconv.Quote(name))
	}
	sort.Strings(pairs)
	key := strings.Join(pairs, ",")
	if b.interned == nil {
		b.interned = map[string]map[string]string{}
		b.byRequest = map[string]map[string]string{}
	}
	if shared, ok := b.interned[key]; ok {
		names = shared
	} else {
		b.interned[key] = names
	}
	b.byRequest[customID] = names
}

// build returns the batch's names, or nil when no request has id-named
// provider tools.
func (b *batchToolNamesBuilder) build() *batchToolNames {
	if len(b.byRequest) == 0 {
		return nil
	}
	if len(b.interned) == 1 && len(b.byRequest) == b.requests {
		for _, names := range b.interned {
			return &batchToolNames{all: names, clash: b.clash}
		}
	}
	return &batchToolNames{byRequest: b.byRequest, clash: b.clash}
}

// maxRememberedBatchToolNames bounds the number of batches in
// batchToolNameStore.
const maxRememberedBatchToolNames = 1024

// maxRememberedBatchToolNameRequests bounds the per-request entries
// (batchToolNames.byRequest) kept across all batches in batchToolNameStore,
// so many large mixed batches cannot pin unbounded memory. The newest batch
// is always kept.
const maxRememberedBatchToolNameRequests = 1 << 18

// batchToolNameStore remembers the custom tool names of batches started by a
// Provider (batch ID -> batchToolNames), so DoGetBatchResults on the same
// Provider returns calls of id-named provider tools under the tool's Name,
// as DoGenerate does. TS never needs this: its provider tools are named by
// the caller (normally the wire name), and it rejects names it cannot
// restore. Results read by another Provider or process carry the wire names.
// Only batches with such tools are stored, at most
// maxRememberedBatchToolNames of them and maxRememberedBatchToolNameRequests
// per-request entries in all (oldest batches dropped first). A nil store
// remembers nothing. Stored values are never mutated, so readers share them.
type batchToolNameStore struct {
	mu       sync.Mutex
	names    map[string]*batchToolNames
	order    []string
	requests int
}

// size is the number of per-request entries n holds (a shared map counts
// as one).
func (n *batchToolNames) size() int {
	if n.all != nil {
		return 1
	}
	return len(n.byRequest)
}

func (s *batchToolNameStore) put(batchID string, names *batchToolNames) {
	if s == nil || batchID == "" || names == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.names == nil {
		s.names = map[string]*batchToolNames{}
	}
	if old, ok := s.names[batchID]; ok {
		s.requests -= old.size()
	} else {
		s.order = append(s.order, batchID)
	}
	s.names[batchID] = names
	s.requests += names.size()
	for len(s.order) > 1 && (len(s.order) > maxRememberedBatchToolNames || s.requests > maxRememberedBatchToolNameRequests) {
		s.requests -= s.names[s.order[0]].size()
		delete(s.names, s.order[0])
		s.order[0] = ""
		s.order = s.order[1:]
	}
}

func (s *batchToolNameStore) get(batchID string) *batchToolNames {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.names[batchID]
}

// --- Wire types -------------------------------------------------------

type anthropicBatchRequestCountsWire struct {
	Processing int `json:"processing"`
	Succeeded  int `json:"succeeded"`
	Errored    int `json:"errored"`
	Canceled   int `json:"canceled"`
	Expired    int `json:"expired"`
}

type anthropicBatchResponseWire struct {
	ID                string                          `json:"id"`
	Type              string                          `json:"type"`
	ProcessingStatus  string                          `json:"processing_status"`
	RequestCounts     anthropicBatchRequestCountsWire `json:"request_counts"`
	CreatedAt         string                          `json:"created_at"`
	ExpiresAt         string                          `json:"expires_at"`
	ArchivedAt        *string                         `json:"archived_at"`
	CancelInitiatedAt *string                         `json:"cancel_initiated_at"`
	EndedAt           *string                         `json:"ended_at"`
	ResultsURL        *string                         `json:"results_url"`
}

func (r anthropicBatchResponseWire) toStatus() provider.BatchV4Status {
	counts := r.RequestCounts
	total := counts.Processing + counts.Succeeded + counts.Errored + counts.Canceled + counts.Expired
	pending := counts.Processing
	completed := counts.Succeeded
	failed := counts.Errored + counts.Canceled + counts.Expired
	return provider.BatchV4Status{
		Status:        mapAnthropicBatchStatus(r.ProcessingStatus),
		RawStatus:     r.ProcessingStatus,
		RequestCounts: providerutils.NormalizeBatchRequestCounts(&total, &pending, &completed, &failed),
		CreatedAt:     r.CreatedAt,
		ExpiresAt:     r.ExpiresAt,
		ProviderMetadata: map[string]interface{}{
			"anthropic": map[string]interface{}{
				"archivedAt":        r.ArchivedAt,
				"cancelInitiatedAt": r.CancelInitiatedAt,
				"endedAt":           r.EndedAt,
				"requestCounts":     counts,
				"resultsUrl":        r.ResultsURL,
			},
		},
	}
}

func mapAnthropicBatchStatus(rawStatus string) provider.BatchStatusValue {
	if rawStatus == "ended" {
		return provider.BatchStatusCompleted
	}
	// "in_progress", "canceling", and any unknown status are all pending,
	// matching TS mapAnthropicBatchStatus's default case.
	return provider.BatchStatusPending
}

type anthropicBatchListResponseWire struct {
	Data    []anthropicBatchResponseWire `json:"data"`
	HasMore bool                         `json:"has_more"`
	LastID  *string                      `json:"last_id"`
}

type anthropicBatchResultErrorWire struct {
	Type  string `json:"type"`
	Error struct {
		Type    *string `json:"type"`
		Message *string `json:"message"`
	} `json:"error"`
	RequestID *string `json:"request_id"`
}

type anthropicBatchResultWire struct {
	Type    string          `json:"type"` // succeeded | errored | canceled | expired
	Message json.RawMessage `json:"message,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

type anthropicBatchResultLineWire struct {
	CustomID string          `json:"custom_id"`
	Result   json.RawMessage `json:"result"`
}

// anthropicBatchResultsStream implements provider.BatchV4ItemResultStream
// over the JSONL body returned by a batch's results_url.
type anthropicBatchResultsStream struct {
	scanner      *bufio.Scanner
	body         io.ReadCloser
	provider     *Provider
	url          string
	maxLineBytes int
	err          error
	// toolNames holds the wire name -> tool Name maps of the id-named
	// provider tools of a batch this provider started (nil otherwise).
	toolNames *batchToolNames
}

func newAnthropicBatchResultsStream(body io.ReadCloser, p *Provider, url string, maxLineBytes int) *anthropicBatchResultsStream {
	scanner := providerutils.NewJSONLinesScanner(body, maxLineBytes)
	return &anthropicBatchResultsStream{scanner: scanner, body: body, provider: p, url: url, maxLineBytes: maxLineBytes}
}

func (s *anthropicBatchResultsStream) Next() (*provider.BatchV4ItemResult, error) {
	for {
		if !s.scanner.Scan() {
			if err := s.scanner.Err(); err != nil {
				err = providerutils.JSONLinesScanError(err, s.url, s.maxLineBytes)
				s.err = err
				_ = s.body.Close()
				return nil, err
			}
			return nil, io.EOF
		}
		// TS parseJsonLines skips a line only when line.trim() is empty and
		// parses the line as read, so JS whitespace around a JSON value
		// (U+00A0, U+0085 alone, ...) is a JSONParseError.
		line := s.scanner.Bytes()
		if providerutils.JSONLineIsBlank(line) {
			continue
		}
		// TS createJsonLinesResponseHandler(anthropicBatchResultLineSchema): a
		// line that is not JSON (JSONParseError) or lacks a string custom_id
		// (TypeValidationError) fails the stream.
		if err := anthropicBatchLineError(line); err != nil {
			s.err = err
			_ = s.body.Close()
			return nil, err
		}
		var wire anthropicBatchResultLineWire
		if err := jsonexact.Unmarshal(line, &wire); err != nil {
			s.err = err
			return nil, err
		}
		return s.convertResult(wire), nil
	}
}

// anthropicBatchLineError validates one results line against
// anthropicBatchResultLineSchema ({custom_id: string, result: unknown}).
func anthropicBatchLineError(line []byte) error {
	if syntax := jsonexact.Unmarshal(line, new(interface{})); syntax != nil {
		return jsonParseFailure(string(line), syntax)
	}
	message := zodlite.ValidationMessage(zBatchResultLine, string(line))
	if message == "" {
		return nil
	}
	return providererrors.NewValidationErrorWithContext(compactJSON(string(line)), validationIssueText(message), nil, &providererrors.ValidationContext{})
}

// jsonParseFailure is TS safeParseJSON's JSONParseError for text: a
// secureJsonParse rejection, which jsonexact already reports as a
// JSONParseError, keeps its SyntaxError as the cause instead of nesting a
// second JSONParseError.
func jsonParseFailure(text string, err error) *providererrors.JSONParseError {
	var parseErr *providererrors.JSONParseError
	if errwalk.AsTarget(err, &parseErr) {
		return providererrors.NewJSONParseError(text, parseErr.Cause)
	}
	return providererrors.NewJSONParseError(text, err)
}

func (s *anthropicBatchResultsStream) convertResult(wire anthropicBatchResultLineWire) *provider.BatchV4ItemResult {
	var result anthropicBatchResultWire
	if err := jsonexact.Unmarshal(wire.Result, &result); err != nil {
		return invalidAnthropicBatchResult(wire.CustomID)
	}

	switch result.Type {
	case "canceled":
		return &provider.BatchV4ItemResult{Type: provider.BatchRequestTypeText, ID: wire.CustomID, Status: provider.BatchItemCancelled}
	case "expired":
		return &provider.BatchV4ItemResult{Type: provider.BatchRequestTypeText, ID: wire.CustomID, Status: provider.BatchItemExpired}
	case "errored":
		var errWire anthropicBatchResultErrorWire
		if err := jsonexact.Unmarshal(result.Error, &errWire); err != nil {
			return invalidAnthropicBatchResult(wire.CustomID)
		}
		// Mirrors TS anthropicBatchResultSchema's discriminated-union member for
		// "errored", which requires error.type === "error" (z.literal('error'))
		// plus string error.error.type/message (empty is valid); any mismatch fails the whole
		// result line rather than surfacing a partially-populated error.
		if errWire.Type != "error" || errWire.Error.Type == nil || errWire.Error.Message == nil {
			return invalidAnthropicBatchResult(wire.CustomID)
		}
		item := &provider.BatchV4ItemResult{
			Type:   provider.BatchRequestTypeText,
			ID:     wire.CustomID,
			Status: provider.BatchItemFailed,
			Error:  &provider.BatchError{Message: *errWire.Error.Message, Type: *errWire.Error.Type},
		}
		if errWire.RequestID != nil {
			item.ProviderMetadata = map[string]interface{}{"anthropic": map[string]interface{}{"requestId": *errWire.RequestID}}
		}
		return item
	case "succeeded":
		validated, ok := validateAnthropicBatchMessage(result.Message)
		if !ok {
			return invalidAnthropicBatchResult(wire.CustomID)
		}
		var response anthropicResponse
		if err := jsonexact.Unmarshal(validated, &response); err != nil {
			return invalidAnthropicBatchResult(wire.CustomID)
		}
		lm := &LanguageModel{provider: s.provider}
		genResult := lm.convertResponseWithOptions(response, convertOptions{
			// Batch results are retrieved independently of the start call, so
			// there is no original tool list to map provider tool names
			// against, and implicitly provisioned code execution must stay
			// self-describing (dynamic), matching TS convertAnthropicBatchResponse.
			markCodeExecutionDynamic: true,
			// Batch results have no original prompt to derive citationDocuments
			// from, and preserve the full raw citations array (see
			// rawBatchCitations doc comment), matching TS
			// convertAnthropicBatchResponse.
			rawBatchCitations: true,
			batchResult:       true,
			// Id-named provider tools of a batch this provider started come
			// back under the tool's Name, as in DoGenerate.
			customToolNames: s.toolNames.forRequest(wire.CustomID),
			clientClash:     s.toolNames.clashForRequest(wire.CustomID),
		})
		return &provider.BatchV4ItemResult{
			Type:       provider.BatchRequestTypeText,
			ID:         wire.CustomID,
			Status:     provider.BatchItemSucceeded,
			TextResult: genResult,
		}
	default:
		return invalidAnthropicBatchResult(wire.CustomID)
	}
}

// anthropicKnownBatchContentTypes are the content-block types
// anthropicResponseSchema's discriminated union recognizes, mirroring TS
// knownAnthropicBatchContentTypes (anthropic-batch.ts). A block outside
// this set is a possible future/unrecognized type and is dropped silently,
// matching TS's parseAnthropicBatchResponse; a block inside this set that
// fails its structural check instead fails the whole item.
var anthropicKnownBatchContentTypes = map[string]bool{
	"advisor_tool_result":                    true,
	"bash_code_execution_tool_result":        true,
	"code_execution_tool_result":             true,
	"compaction":                             true,
	"container_upload":                       true,
	"fallback":                               true,
	"mcp_tool_result":                        true,
	"mcp_tool_use":                           true,
	"redacted_thinking":                      true,
	"server_tool_use":                        true,
	"text":                                   true,
	"text_editor_code_execution_tool_result": true,
	"thinking":                               true,
	"tool_search_tool_result":                true,
	"tool_use":                               true,
	"web_fetch_tool_result":                  true,
	"web_search_tool_result":                 true,
}

// validateAnthropicBatchMessage mirrors TS parseAnthropicBatchResponse: the
// message must match anthropicResponseSchema (zAnthropicResponse). When it
// does not, each content block is validated on its own: a block outside the
// known types is dropped (a possible future block type), while a known type
// that fails its schema, or a block that is not an object with a string type,
// makes the whole message invalid. The remaining blocks must then pass the
// schema together. It returns the (possibly content-filtered) message JSON,
// or nil/false when TS returns undefined.
func validateAnthropicBatchMessage(raw json.RawMessage) (json.RawMessage, bool) {
	if zodlite.ValidationMessage(zAnthropicResponse, string(raw)) == "" {
		return raw, true
	}
	var full map[string]json.RawMessage
	if err := jsonexact.Unmarshal(raw, &full); err != nil || full == nil {
		return nil, false
	}
	var parts []json.RawMessage
	if err := jsonexact.Unmarshal(full["content"], &parts); err != nil || parts == nil {
		return nil, false
	}
	withContent := func(content []json.RawMessage) (json.RawMessage, bool) {
		contentJSON, err := json.Marshal(content)
		if err != nil {
			return nil, false
		}
		clone := make(map[string]json.RawMessage, len(full))
		for k, v := range full {
			clone[k] = v
		}
		clone["content"] = contentJSON
		out, err := json.Marshal(clone)
		return out, err == nil
	}

	kept := make([]json.RawMessage, 0, len(parts))
	for _, part := range parts {
		single, ok := withContent([]json.RawMessage{part})
		if ok && zodlite.ValidationMessage(zAnthropicResponse, string(single)) == "" {
			kept = append(kept, part)
			continue
		}
		var fields map[string]interface{}
		if err := jsonexact.Unmarshal(part, &fields); err != nil || fields == nil {
			return nil, false
		}
		blockType, isString := fields["type"].(string)
		if !isString || anthropicKnownBatchContentTypes[blockType] {
			return nil, false
		}
	}
	recovered, ok := withContent(kept)
	if !ok || zodlite.ValidationMessage(zAnthropicResponse, string(recovered)) != "" {
		return nil, false
	}
	return recovered, true
}

func invalidAnthropicBatchResult(id string) *provider.BatchV4ItemResult {
	return &provider.BatchV4ItemResult{
		Type:   provider.BatchRequestTypeText,
		ID:     id,
		Status: provider.BatchItemFailed,
		Error:  &provider.BatchError{Message: "Anthropic returned an invalid Message batch result.", Code: "invalid_response"},
	}
}

func (s *anthropicBatchResultsStream) Err() error { return s.err }

func (s *anthropicBatchResultsStream) Close() error { return s.body.Close() }
