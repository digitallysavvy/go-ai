package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsdate"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Batch implements provider.BatchV4 for the AI Gateway's async batch routes
// (`/batch/start`, `/batch/status`, `/batch/results`, `/batch/cancel`).
//
// The returned batch ID is the Gateway job id — provider-native batch ids
// stay server-side, so status, results and cancellation always route back
// through the Gateway job. Mirrors TypeScript's GatewayBatch
// (packages/gateway/src/gateway-batch.ts).
type Batch struct {
	provider *Provider
}

// NewBatch creates a new Gateway batch interface.
func NewBatch(p *Provider) *Batch {
	return &Batch{provider: p}
}

// ExperimentalBatch implements provider.BatchProvider for Provider, exposing
// the Gateway's async batch API.
func (p *Provider) ExperimentalBatch() provider.BatchV4 {
	return NewBatch(p)
}

// SpecificationVersion returns the batch interface specification version.
func (b *Batch) SpecificationVersion() string { return "v4" }

// Provider returns the batch interface's provider ID.
func (b *Batch) Provider() string { return "gateway.batch" }

// SupportedURLs reports that Gateway can pass through direct file URLs.
func (b *Batch) SupportedURLs() map[string][]string {
	return map[string][]string{"*/*": {`.*`}}
}

// DoStartBatch starts a durable batch of text-generation requests through the
// Gateway's async batch surface (`POST {baseURL}/batch/start`).
func (b *Batch) DoStartBatch(ctx context.Context, opts provider.BatchV4StartOptions) (*provider.BatchV4StartResult, error) {
	modelID, err := validateGatewayTextBatchRequests(opts.Requests)
	if err != nil {
		return nil, err
	}

	if err := checkWireProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	// Typed-option ruling: a Go-typed gateway entry is read in its JSON form.
	idempotencyKey, forwardedProviderOptions := extractGatewayBatchIdempotencyKey(providerutils.NormalizeOptionsJSON(gatewayWireProviderOptions(opts.ProviderOptions)))

	// TS combineHeaders(config, options.headers, {ai-model-id}, o11y, idempotency-key)
	headers := gatewayRequestHeaders(ctx, opts.Headers, map[string]string{"ai-model-id": modelID})
	if idempotencyKey != "" {
		headers = internalhttp.MergeHeaders(headers, map[string]string{"idempotency-key": idempotencyKey})
	}

	wireRequests := make([]map[string]interface{}, 0, len(opts.Requests))
	for _, req := range opts.Requests {
		wireReq, buildErr := b.gatewayBatchWireRequest(req)
		if buildErr != nil {
			return nil, buildErr
		}
		wireRequests = append(wireRequests, wireReq)
	}

	body := map[string]interface{}{"requests": wireRequests}
	if opts.WebhookURL != "" {
		body["callbackUrl"] = opts.WebhookURL
	}
	// TS `...(forwardedProviderOptions != null && {providerOptions})`: a
	// caller's empty map is forwarded as `{}`; only an omitted map, or one
	// that held nothing but gateway.idempotencyKey, is left out.
	if forwardedProviderOptions != nil {
		body["providerOptions"] = forwardedProviderOptions
	}

	var response gatewayBatchStartResponse
	if err := b.provider.client.DoJSON(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator("gateway", providerutils.SchemaGatewayBatchStart),
		Method:           http.MethodPost,
		Path:             "/batch/start",
		Body:             body,
		Headers:          headers,
	}, &response); err != nil {
		return nil, b.handleError(ctx, err)
	}

	warnings := make([]provider.BatchV4Warning, 0, len(response.Warnings))
	for _, w := range response.Warnings {
		warnings = append(warnings, provider.BatchV4Warning{RequestID: w.RequestID, Warning: w.Warning})
	}

	return &provider.BatchV4StartResult{
		BatchV4Status: response.toStatus(),
		BatchID:       response.BatchID,
		Warnings:      warnings,
	}, nil
}

// DoGetBatchStatus retrieves the lifecycle status of a Gateway batch job
// (`POST {baseURL}/batch/status`).
func (b *Batch) DoGetBatchStatus(ctx context.Context, opts provider.BatchV4OperationOptions) (*provider.BatchV4Status, error) {
	headers := gatewayRequestHeaders(ctx, opts.Headers, nil)

	var response gatewayBatchStatusFields
	if err := b.provider.client.DoJSON(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator("gateway", providerutils.SchemaGatewayBatchState),
		Method:           http.MethodPost,
		Path:             "/batch/status",
		Body:             map[string]interface{}{"batchId": opts.BatchID},
		Headers:          headers,
	}, &response); err != nil {
		return nil, b.handleError(ctx, err)
	}

	status := response.toStatus()
	return &status, nil
}

// DoCancelBatch requests cancellation of a Gateway batch job (`POST
// {baseURL}/batch/cancel`). Status and partial results remain separate reads.
func (b *Batch) DoCancelBatch(ctx context.Context, opts provider.BatchV4OperationOptions) (*provider.BatchV4CancelResult, error) {
	headers := gatewayRequestHeaders(ctx, opts.Headers, nil)

	var response gatewayBatchStatusFields
	if err := b.provider.client.DoJSON(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator("gateway", providerutils.SchemaGatewayBatchState),
		Method:           http.MethodPost,
		Path:             "/batch/cancel",
		Body:             map[string]interface{}{"batchId": opts.BatchID},
		Headers:          headers,
	}, &response); err != nil {
		return nil, b.handleError(ctx, err)
	}

	return &provider.BatchV4CancelResult{ProviderMetadata: copyGatewayProviderMetadata(response.ProviderMetadata)}, nil
}

// DoGetBatchResults streams the per-request results of a terminal Gateway
// batch job (`POST {baseURL}/batch/results`, `application/x-ndjson`: one item
// result JSON object per line). The route responds with an error while the
// batch is non-terminal.
func (b *Batch) DoGetBatchResults(ctx context.Context, opts provider.BatchV4OperationOptions) (provider.BatchV4ItemResultStream, error) {
	headers := gatewayRequestHeaders(ctx, opts.Headers, nil)

	maxLineBytes, err := b.provider.config.BatchResultDownloads.ResolveMaxLineBytes()
	if err != nil {
		return nil, err
	}

	// TS createJsonLinesResponseHandler reads response.body itself: a read
	// error in the middle of the results is returned as is.
	httpResp, err := b.provider.client.DoStream(ctx, internalhttp.Request{
		Method:            http.MethodPost,
		Path:              "/batch/results",
		Body:              map[string]interface{}{"batchId": opts.BatchID},
		Headers:           headers,
		RawBodyReadErrors: true,
	})
	if err != nil {
		return nil, b.handleError(ctx, err)
	}

	return newGatewayBatchResultsStream(httpResp.Body, b.provider.baseURL+"/batch/results", maxLineBytes), nil
}

func (b *Batch) handleError(ctx context.Context, err error) error {
	// TS isAbortOrTimeoutError: an aborted or timed-out batch call keeps its
	// own error (a start may still have been accepted server-side) instead of
	// becoming a retryable Gateway 500 / client-timeout error.
	if errwalk.Is(err, context.Canceled) || errwalk.Is(err, context.DeadlineExceeded) {
		return err
	}
	lm := &LanguageModel{provider: b.provider}
	return lm.handleErrorWithContext(ctx, err)
}

// gatewayBatchWireRequest converts one normalized batch request into the
// Gateway's wire shape ({id, type, modelId, options}). Only text requests are
// supported; validateGatewayTextBatchRequests rejects anything else before
// this is reached.
func (b *Batch) gatewayBatchWireRequest(req provider.BatchV4Request) (map[string]interface{}, error) {
	if req.Type != provider.BatchRequestTypeText || req.Text == nil {
		return nil, unsupportedGatewayBatchRequestType(req.Type)
	}

	lm := &LanguageModel{provider: b.provider, modelID: req.Text.ModelID}
	optionsBody, err := lm.buildRequestBody(&req.Text.Options, false)
	if err != nil {
		return nil, err
	}

	return map[string]interface{}{
		"id":      req.Text.ID,
		"type":    "text",
		"modelId": req.Text.ModelID,
		"options": optionsBody,
	}, nil
}

// validateGatewayTextBatchRequests mirrors TypeScript's
// assertTextBatchRequests + validateSingleModel: every request must be text,
// and every request in the batch must use the same model.
func validateGatewayTextBatchRequests(requests []provider.BatchV4Request) (string, error) {
	if len(requests) == 0 {
		return "", providererrors.NewArgumentError("requests", "The AI Gateway Batch API requires at least one request.", nil)
	}

	// TS asserts every request is text before validating the shared model.
	for _, req := range requests {
		if req.Type != provider.BatchRequestTypeText || req.Text == nil {
			return "", unsupportedGatewayBatchRequestType(req.Type)
		}
	}

	modelID := requests[0].Text.ModelID
	for _, req := range requests {
		if req.Text.ModelID != modelID {
			return "", providererrors.NewArgumentError("requests", fmt.Sprintf(
				"The AI Gateway Batch API requires all requests in a batch to use the same model. Found \"%s\" and \"%s\".",
				modelID, req.Text.ModelID,
			), nil)
		}
	}
	return modelID, nil
}

func unsupportedGatewayBatchRequestType(requestType provider.BatchRequestType) error {
	return &providererrors.UnsupportedFunctionalityError{
		Functionality: fmt.Sprintf("batch request type: %s", requestType),
		Message:       fmt.Sprintf("The AI Gateway Batch API does not support batch requests with type \"%s\".", requestType),
	}
}

// extractGatewayBatchIdempotencyKey extracts the optional Gateway idempotency
// key from providerOptions.gateway.idempotencyKey. It is sent as the
// idempotency-key request header — the Gateway's replay contract for batch
// starts — and stripped from the forwarded body so equivalent retries don't
// produce different request digests.
func extractGatewayBatchIdempotencyKey(providerOptions map[string]interface{}) (string, map[string]interface{}) {
	if providerOptions == nil {
		return "", nil
	}
	gatewayRaw, ok := providerOptions["gateway"]
	if !ok {
		return "", providerOptions
	}
	gatewayMap, ok := gatewayRaw.(map[string]interface{})
	if !ok {
		return "", providerOptions
	}
	keyRaw, ok := gatewayMap["idempotencyKey"]
	if !ok {
		return "", providerOptions
	}
	key, _ := keyRaw.(string)

	restGateway := make(map[string]interface{}, len(gatewayMap))
	for k, v := range gatewayMap {
		if k == "idempotencyKey" {
			continue
		}
		restGateway[k] = v
	}
	restProviderOptions := make(map[string]interface{}, len(providerOptions))
	for k, v := range providerOptions {
		restProviderOptions[k] = v
	}
	if len(restGateway) == 0 {
		delete(restProviderOptions, "gateway")
	} else {
		restProviderOptions["gateway"] = restGateway
	}
	// TS omitGatewayIdempotencyKey returns undefined when stripping the key
	// leaves no provider options at all.
	if len(restProviderOptions) == 0 {
		return key, nil
	}
	return key, restProviderOptions
}

// --- Wire types -------------------------------------------------------

type gatewayBatchRequestCountsWire struct {
	Total     *float64 `json:"total"`
	Pending   *float64 `json:"pending"`
	Completed *float64 `json:"completed"`
	Failed    *float64 `json:"failed"`
}

// gatewayBatchCount keeps a wire count only when it is a safe integer, the
// values TS normalizeBatchRequestCounts accepts (Number.isSafeInteger).
func gatewayBatchCount(v *float64) *int {
	if v == nil || *v != math.Trunc(*v) || math.Abs(*v) > maxSafeInteger {
		return nil
	}
	n := int(*v)
	if float64(n) != *v {
		return nil
	}
	return &n
}

const maxSafeInteger = 1<<53 - 1

type gatewayBatchErrorWire struct {
	Message    string  `json:"message"`
	Type       *string `json:"type"`
	Code       *string `json:"code"`
	StatusCode *int    `json:"statusCode"`
}

func (e *gatewayBatchErrorWire) toBatchError() *provider.BatchError {
	if e == nil {
		return nil
	}
	out := &provider.BatchError{Message: e.Message}
	if e.Type != nil {
		out.Type = *e.Type
	}
	if e.Code != nil {
		out.Code = *e.Code
	}
	if e.StatusCode != nil {
		out.StatusCode = *e.StatusCode
	}
	return out
}

type gatewayBatchStatusFields struct {
	Status           string                            `json:"status"`
	RawStatus        *string                           `json:"rawStatus"`
	RequestCounts    *gatewayBatchRequestCountsWire    `json:"requestCounts"`
	Error            *gatewayBatchErrorWire            `json:"error"`
	CreatedAt        *string                           `json:"createdAt"`
	ExpiresAt        *string                           `json:"expiresAt"`
	ProviderMetadata map[string]map[string]interface{} `json:"providerMetadata"`
}

func (f gatewayBatchStatusFields) toStatus() provider.BatchV4Status {
	status := provider.BatchV4Status{Status: provider.BatchStatusValue(f.Status)}
	if f.RawStatus != nil {
		status.RawStatus = *f.RawStatus
	}
	// TS normalizeBatchRequestCounts: requestCounts is reported only when
	// all four counters are non-negative safe integers and
	// pending+completed+failed == total.
	if rc := f.RequestCounts; rc != nil {
		status.RequestCounts = providerutils.NormalizeBatchRequestCounts(
			gatewayBatchCount(rc.Total), gatewayBatchCount(rc.Pending),
			gatewayBatchCount(rc.Completed), gatewayBatchCount(rc.Failed))
	}
	status.Error = f.Error.toBatchError()
	if f.CreatedAt != nil {
		status.CreatedAt = *f.CreatedAt
	}
	if f.ExpiresAt != nil {
		status.ExpiresAt = *f.ExpiresAt
	}
	status.ProviderMetadata = copyGatewayProviderMetadata(f.ProviderMetadata)
	return status
}

// copyGatewayProviderMetadata is TS `providerMetadata != null`: an empty
// object is reported, an absent or null one is not.
func copyGatewayProviderMetadata(in map[string]map[string]interface{}) map[string]interface{} {
	if in == nil {
		return nil
	}
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

type gatewayBatchWarningWire struct {
	RequestID string        `json:"requestId,omitempty"`
	Warning   types.Warning `json:"warning"`
}

type gatewayBatchStartResponse struct {
	gatewayBatchStatusFields
	BatchID  string                    `json:"batchId"`
	Warnings []gatewayBatchWarningWire `json:"warnings"`
}

// gatewayBatchItemResultResponse is a succeeded item's `result.response`
// ({id, modelId, timestamp, headers, body}). TS passes it through and
// revives the ISO `timestamp` string into a Date.
type gatewayBatchItemResultResponse struct {
	ID        *string           `json:"id"`
	ModelID   *string           `json:"modelId"`
	Timestamp interface{}       `json:"timestamp"`
	Headers   map[string]string `json:"headers"`
	Body      interface{}       `json:"body"`
}

type gatewayBatchItemResultLine struct {
	Type             string                            `json:"type"`
	ID               string                            `json:"id"`
	Status           string                            `json:"status"`
	Result           json.RawMessage                   `json:"result,omitempty"`
	Error            *gatewayBatchErrorWire            `json:"error,omitempty"`
	ProviderMetadata map[string]map[string]interface{} `json:"providerMetadata,omitempty"`
}

func (w gatewayBatchItemResultLine) toItemResult() *provider.BatchV4ItemResult {
	item := &provider.BatchV4ItemResult{
		Type:             provider.BatchRequestType(w.Type),
		ID:               w.ID,
		Status:           provider.BatchItemStatus(w.Status),
		Error:            w.Error.toBatchError(),
		ProviderMetadata: copyGatewayProviderMetadata(w.ProviderMetadata),
	}
	if item.Status == provider.BatchItemSucceeded && len(w.Result) > 0 && string(w.Result) != "null" {
		item.TextResult = decodeGatewayBatchItemResult(w.Result)
	}
	return item
}

// decodeGatewayBatchItemResult decodes a succeeded item's `result`, a
// LanguageModelV4GenerateResult in the same V4 shape the non-streaming
// `/language-model` route returns (TS gateway-batch.ts
// convertGatewayBatchResultLines passes it through). Unlike doGenerate, the
// batch result keeps its `response` ({id, modelId, timestamp}).
func decodeGatewayBatchItemResult(raw json.RawMessage) *types.GenerateResult {
	result, err := decodeV4GenerateResult(raw)
	if err != nil || result == nil {
		// The line schema already accepted the JSON; a non-object result is
		// passed through by TS untouched, so report an empty result.
		return &types.GenerateResult{Warnings: []types.Warning{}}
	}
	var wire struct {
		Response *gatewayBatchItemResultResponse `json:"response"`
	}
	if jsonexact.Unmarshal(raw, &wire) == nil && wire.Response != nil {
		meta := &types.ResponseMetadata{Headers: wire.Response.Headers, Body: wire.Response.Body}
		if wire.Response.ID != nil {
			meta.ID = *wire.Response.ID
		}
		if wire.Response.ModelID != nil {
			meta.ModelID = *wire.Response.ModelID
		}
		// TS: `typeof response.timestamp === 'string'` → new Date(timestamp).
		if ts, ok := wire.Response.Timestamp.(string); ok {
			if ms, ok := jsdate.Parse(ts); ok {
				meta.Timestamp = time.UnixMilli(ms)
			}
		}
		result.ResponseMetadata = meta
		result.ResponseHeaders = meta.Headers
	}
	return result
}

var gatewayBatchItemSchema = providerutils.MediaSchemaParser(providerutils.SchemaGatewayBatchItem)

// gatewayBatchResultsStream implements provider.BatchV4ItemResultStream over
// the NDJSON body returned by `/batch/results`.
type gatewayBatchResultsStream struct {
	scanner      *bufio.Scanner
	body         io.ReadCloser
	url          string
	maxLineBytes int
	err          error
}

func newGatewayBatchResultsStream(body io.ReadCloser, url string, maxLineBytes int) *gatewayBatchResultsStream {
	// Individual result lines (a full LanguageModelV4GenerateResult) may
	// exceed bufio.Scanner's 64KiB default; rows are bounded by maxLineBytes.
	scanner := providerutils.NewJSONLinesScanner(body, maxLineBytes)
	return &gatewayBatchResultsStream{scanner: scanner, body: body, url: url, maxLineBytes: maxLineBytes}
}

func (s *gatewayBatchResultsStream) Next() (*provider.BatchV4ItemResult, error) {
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
		// TS createJsonLinesResponseHandler(gatewayBatchItemResultLineSchema):
		// a line that is not JSON (JSONParseError) or lacks a text type, a
		// string id or a known status (TypeValidationError) fails the stream.
		if err := gatewayBatchItemSchema(0, nil, line); err != nil {
			s.err = err
			_ = s.body.Close()
			return nil, err
		}
		var wire gatewayBatchItemResultLine
		if err := jsonexact.Unmarshal(line, &wire); err != nil {
			s.err = err
			_ = s.body.Close()
			return nil, err
		}
		return wire.toItemResult(), nil
	}
}

func (s *gatewayBatchResultsStream) Err() error {
	return s.err
}

func (s *gatewayBatchResultsStream) Close() error {
	return s.body.Close()
}
