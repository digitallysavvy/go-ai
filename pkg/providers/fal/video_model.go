package fal

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/imageutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/internal/polling"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// VideoModel implements the provider.VideoModelV3 interface for Fal.ai.
//
// It ports @ai-sdk/fal's FalVideoModel (fal-video-model.ts), which only
// implements doStart/doStatus (no synchronous doGenerate in TS). DoGenerate
// here is the Go equivalent of the default start+poll behavior TS core's
// generateVideo would drive, built entirely on top of DoStart/DoStatus.
type VideoModel struct {
	prov    *Provider
	modelID string
}

// NewVideoModel creates a new Fal.ai video generation model
func NewVideoModel(prov *Provider, modelID string) *VideoModel {
	return &VideoModel{
		prov:    prov,
		modelID: modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *VideoModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *VideoModel) Provider() string {
	return "fal.video"
}

// ModelID returns the model ID
func (m *VideoModel) ModelID() string {
	return m.modelID
}

// MaxVideosPerCall returns nil (FAL generates one video per call)
func (m *VideoModel) MaxVideosPerCall() *int {
	one := 1
	return &one
}

// HandleWebhookOption implements provider.VideoModelWebhookHandler,
// forwarding the caller's webhook factory straight through (TS
// FalVideoModel#handleWebhookOption): fal.ai's queue webhook fires exactly
// once at completion, so no protocol-aware filtering is needed.
func (m *VideoModel) HandleWebhookOption(ctx context.Context, factory provider.VideoWebhookFactory) (string, provider.VideoWebhookReceived, error) {
	return factory(ctx)
}

// normalizedModelID strips the "fal-ai/" and "fal/" prefixes (in that
// order), matching TS FalVideoModel#normalizedModelId. The queue submission
// always targets "fal-ai/{normalizedModelId}" regardless of the caller's
// original prefix.
func (m *VideoModel) normalizedModelID() string {
	id := strings.TrimPrefix(m.modelID, "fal-ai/")
	id = strings.TrimPrefix(id, "fal/")
	return id
}

// falVideoOperation is the opaque operation reference returned by DoStart
// and passed back into DoStatus (TS operation: { responseUrl, submitUrl }).
type falVideoOperation struct {
	ResponseURL string `json:"responseUrl"`
	SubmitURL   string `json:"submitUrl"`
}

// falVideoHandledOptionKeys are the FalVideoModelOptions fields mapped to a
// specific wire key below; every other key is passed through as-is (TS
// buildRequestBody's Object.entries loop).
var falVideoHandledOptionKeys = map[string]bool{
	"loop": true, "motionStrength": true, "resolution": true,
	"negativePrompt": true, "promptOptimizer": true,
}

// buildStartRequestBody builds the queue submission body (TS
// FalVideoModel#buildRequestBody) in the TS insertion order: prompt,
// image_url, aspect_ratio, duration, seed, the mapped options, then the
// passthrough option keys (sorted: a Go map has no caller order). A
// passthrough key that repeats an earlier key keeps that key's position, as
// a JS property assignment does.
func (m *VideoModel) buildStartRequestBody(opts *provider.VideoModelV3CallOptions) (*jsonorder.Object, error) {
	body := jsonorder.New()

	if opts.PromptSet || opts.Prompt != "" {
		body.Set("prompt", opts.Prompt)
	}

	if opts.Image != nil {
		if opts.Image.Type == "url" {
			body.Set("image_url", opts.Image.URL)
		} else {
			body.Set("image_url", imageutil.ConvertToDataURI(opts.Image.Data, opts.Image.MediaType))
		}
	}

	if opts.AspectRatio != "" {
		body.Set("aspect_ratio", opts.AspectRatio)
	}

	// TS: `if (options.duration)` -- falsy (0 and NaN) is skipped; the
	// template literal writes the JS number text.
	if opts.Duration != nil && *opts.Duration != 0 && !math.IsNaN(*opts.Duration) {
		body.Set("duration", providerutils.JSNumberString(*opts.Duration)+"s")
	}

	// TS: `if (options.seed != null)`.
	if opts.Seed != nil {
		body.Set("seed", *opts.Seed)
	}

	if opts.ProviderOptions != nil {
		// TS parseProviderOptions: a null providerOptions.fal is absent.
		if raw, ok := providerutils.NormalizeOptionsJSON(opts.ProviderOptions)["fal"]; ok && raw != nil {
			falOpts, ok := raw.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("fal: invalid providerOptions.fal: expected object")
			}
			if v, ok := falOpts["loop"]; ok && v != nil {
				body.Set("loop", v)
			}
			if v, ok := falOpts["motionStrength"]; ok && v != nil {
				body.Set("motion_strength", v)
			}
			if v, ok := falOpts["resolution"]; ok && v != nil {
				body.Set("resolution", v)
			}
			if v, ok := falOpts["negativePrompt"]; ok && v != nil {
				body.Set("negative_prompt", v)
			}
			if v, ok := falOpts["promptOptimizer"]; ok && v != nil {
				body.Set("prompt_optimizer", v)
			}
			keys := make([]string, 0, len(falOpts))
			for k := range falOpts {
				if !falVideoHandledOptionKeys[k] {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				body.Set(k, falOpts[k])
			}
		}
	}

	return body, nil
}

// DoStart starts an asynchronous video generation via the fal.ai queue and
// returns an opaque operation reference (TS FalVideoModel#doStart).
func (m *VideoModel) DoStart(ctx context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
	if opts == nil {
		opts = &provider.VideoModelV3StartOptions{}
	}
	currentDate := time.Now()
	callOpts := &opts.VideoModelV3CallOptions

	if err := validateVideoOptions(callOpts.ProviderOptions); err != nil {
		return nil, err
	}
	body, err := m.buildStartRequestBody(callOpts)
	if err != nil {
		return nil, err
	}

	queuePath := fmt.Sprintf("%s/fal-ai/%s", m.prov.queueHost, m.normalizedModelID())
	submitURL := queuePath
	if opts.WebhookURL != "" {
		submitURL = queuePath + "?fal_webhook=" + providerutils.EncodeURIComponent(opts.WebhookURL)
	}

	var queueResp falVideoQueueResponse
	_, err = m.prov.absClient.DoJSONResponse(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    submitURL,
		Body:    body,
		Headers: callOpts.Headers,
		// TS createJsonResponseHandler(falJobResponseSchema).
		ValidateResponse: validateVideoJob,
	}, &queueResp)
	if err != nil {
		return nil, m.handleError(err)
	}

	if queueResp.ResponseURL == "" {
		return nil, providererrors.NewVideoGenerationError("fal", m.modelID, "No response URL returned from queue endpoint", nil)
	}

	// TS operation.submitUrl is the URL the job was submitted to, including
	// the fal_webhook query (fal-video-model.ts submitToQueue).
	operation, _ := json.Marshal(falVideoOperation{ResponseURL: queueResp.ResponseURL, SubmitURL: submitURL})

	return &provider.VideoModelV3OperationStartResult{
		Operation: operation,
		Warnings:  []types.Warning{},
		Response: provider.VideoModelV3ResponseInfo{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			// TS doStart: `headers: undefined` (the queue response headers are
			// not surfaced).
			Headers: nil,
		},
	}, nil
}

// falStatusFallback is the message for a status poll failure whose body does
// not match the fal error schema: TS uses response.statusText, the server's
// reason phrase (the DownloadError keeps it).
func falStatusFallback(dlErr *providererrors.DownloadError) string {
	return dlErr.StatusText
}

// falStillInProgressDetail is the special "not an error" body the fal.ai
// queue API returns while a job is still processing (TS doStatus's
// `body.detail === 'Request is still in progress'` check).
const falStillInProgressDetail = "Request is still in progress"

// DoStatus checks the status of an asynchronous video generation started
// with DoStart, fetching the queue's response_url (TS
// FalVideoModel#doStatus). The status URL is fetched through fileutil's
// validated-redirect poller: hops same-origin with the submit URL skip the
// generic SSRF blocklist (matching TS's `credentialedOrigin`/
// `trustedOrigin: submitUrl`), while every other origin is fully validated.
func (m *VideoModel) DoStatus(ctx context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
	if opts == nil {
		opts = &provider.VideoModelV3StatusOptions{}
	}
	currentDate := time.Now()

	var op falVideoOperation
	if err := jsonexact.UnmarshalPlain(opts.Operation, &op); err != nil {
		return nil, fmt.Errorf("fal: invalid operation reference: %w", err)
	}

	downloadOpts := fileutil.TrustedOriginDownloadOptions(op.SubmitURL, m.prov.client.HTTPClient())
	// The status URL comes from the queue response body: the provider
	// credentials (and call headers) are only sent when it is same-origin
	// with the submit URL (TS credentialedOrigin: submitUrl).
	if fileutil.IsSameOrigin(op.ResponseURL, op.SubmitURL) {
		downloadOpts.Headers = internalhttp.MergeHeaders(m.prov.absClient.Headers(), opts.Headers)
	}

	var statusResp falVideoStatusResponse
	result, err := fileutil.PollJSON(ctx, op.ResponseURL, downloadOpts, nil)
	if err == nil {
		// TS createJsonResponseHandler reads response.text() (TextDecoder).
		result.Data = []byte(textdecode.UTF8(result.Data))
		// TS createJsonResponseHandler(falVideoResponseSchema).
		// The schema failure is an APICallError ('Invalid JSON response'),
		// which TS doStatus reports as an error status with the response
		// headers instead of throwing.
		if verr := validateVideoStatus(http.StatusOK, headersOf(result.Headers), result.Data); verr != nil {
			var perr *providererrors.ProviderError
			if errwalk.AsTarget(verr, &perr) {
				return &provider.VideoModelV3OperationStatusResult{
					Status: provider.VideoOperationStatusError,
					Error:  perr.Message,
					Response: provider.VideoModelV3ResponseInfo{
						Timestamp: currentDate,
						ModelID:   m.modelID,
						Headers:   flattenFalHeaders(result.Headers),
					},
				}, nil
			}
			return nil, verr
		}
		if uerr := jsonexact.Unmarshal(result.Data, &statusResp); uerr != nil {
			return nil, fmt.Errorf("fal: failed to decode status response: %w", uerr)
		}
	}
	if err != nil {
		var dlErr *providererrors.DownloadError
		if errwalk.AsTarget(err, &dlErr) && dlErr.Body != nil {
			// response.clone().json() decodes the body as text (TextDecoder).
			errBody := []byte(textdecode.UTF8(dlErr.Body))
			// TS reads the failed body with `await response.clone().json()`
			// and then `body.detail`: a body that is not JSON (or is the
			// JSON null) makes that throw, and getFromApi wraps it in the
			// APICallError 'Failed to process error response'
			// (get-from-api.ts:104-122), which doStatus reports as an error
			// status with the response headers.
			if trimmed := strings.TrimSpace(string(errBody)); !json.Valid(errBody) || trimmed == "null" {
				return &provider.VideoModelV3OperationStatusResult{
					Status: provider.VideoOperationStatusError,
					Error:  "Failed to process error response",
					Response: provider.VideoModelV3ResponseInfo{
						Timestamp: currentDate,
						ModelID:   m.modelID,
						Headers:   flattenFalHeaders(dlErr.Headers),
					},
				}, nil
			}
			var detail struct {
				Detail string `json:"detail"`
			}
			// TS response.clone().json(): plain JSON.parse keeps a __proto__ key.
			if jsonErr := jsonexact.UnmarshalPlain(errBody, &detail); jsonErr == nil && detail.Detail == falStillInProgressDetail {
				return &provider.VideoModelV3OperationStatusResult{
					Status: provider.VideoOperationStatusPending,
					Response: provider.VideoModelV3ResponseInfo{
						Timestamp: currentDate,
						ModelID:   m.modelID,
						Headers:   nil, // TS: `headers: undefined`
					},
				}, nil
			}
			return &provider.VideoModelV3OperationStatusResult{
				Status: provider.VideoOperationStatusError,
				Error:  parseFalErrorMessage(errBody, falStatusFallback(dlErr)),
				Response: provider.VideoModelV3ResponseInfo{
					Timestamp: currentDate,
					ModelID:   m.modelID,
					Headers:   flattenFalHeaders(dlErr.Headers),
				},
			}, nil
		}
		// TS getFromApi handleFetchError turns a network failure into the
		// "Cannot connect to API" APICallError, which doStatus reports as an
		// error status (headers undefined); an abort is rethrown.
		if cause, ok := fileutil.TransportFailure(err); ok {
			mapped := internalhttp.TransportErrorCtx(ctx, cause)
			if _, aborted := internalhttp.NoResponseError(mapped); aborted {
				return nil, mapped
			}
			return &provider.VideoModelV3OperationStatusResult{
				Status:   provider.VideoOperationStatusError,
				Error:    mapped.Error(),
				Response: provider.VideoModelV3ResponseInfo{Timestamp: currentDate, ModelID: m.modelID},
			}, nil
		}
		return nil, err
	}

	responseInfo := provider.VideoModelV3ResponseInfo{
		Timestamp: currentDate,
		ModelID:   m.modelID,
		Headers:   flattenFalHeaders(result.Headers),
	}

	if statusResp.Video == nil || statusResp.Video.URL == "" {
		return nil, providererrors.NewVideoGenerationError("fal", m.modelID, "No video URL in response", nil)
	}

	mediaType := statusResp.Video.ContentType
	if mediaType == "" {
		mediaType = "video/mp4"
	}

	// TS builds the metadata from the zod-parsed response: `seed !== undefined`
	// keeps an explicit null, `timings` is an object stripped to its declared
	// keys, and an absent content_type is undefined (nil), not "".
	var rawTop map[string]json.RawMessage
	_ = json.Unmarshal(result.Data, &rawTop)
	isNull := func(raw json.RawMessage) bool { return strings.TrimSpace(string(raw)) == "null" }

	var contentType interface{}
	if statusResp.Video.ContentType != "" {
		contentType = statusResp.Video.ContentType
	}
	falMeta := map[string]interface{}{
		"videos": []map[string]interface{}{
			{
				"url":         statusResp.Video.URL,
				"width":       falNumberPtr(statusResp.Video.Width),
				"height":      falNumberPtr(statusResp.Video.Height),
				"duration":    statusResp.Video.Duration,
				"fps":         statusResp.Video.FPS,
				"contentType": contentType,
			},
		},
	}
	if raw, ok := rawTop["seed"]; ok {
		if isNull(raw) || statusResp.Seed == nil {
			falMeta["seed"] = nil
		} else {
			falMeta["seed"] = falNumber(*statusResp.Seed)
		}
	}
	if raw, ok := rawTop["timings"]; ok && !isNull(raw) {
		timings := map[string]interface{}{}
		var rawTimings map[string]json.RawMessage
		_ = json.Unmarshal(raw, &rawTimings)
		if inf, ok := rawTimings["inference"]; ok {
			if isNull(inf) || statusResp.Timings == nil || statusResp.Timings.Inference == nil {
				timings["inference"] = nil
			} else {
				timings["inference"] = *statusResp.Timings.Inference
			}
		}
		falMeta["timings"] = timings
	}
	if raw, ok := rawTop["has_nsfw_concepts"]; ok {
		if isNull(raw) {
			falMeta["has_nsfw_concepts"] = nil
		} else {
			falMeta["has_nsfw_concepts"] = statusResp.HasNSFWConcepts
		}
	}
	if statusResp.Prompt != "" {
		falMeta["prompt"] = statusResp.Prompt
	}

	return &provider.VideoModelV3OperationStatusResult{
		Status: provider.VideoOperationStatusCompleted,
		Videos: []provider.VideoModelV3VideoData{
			{Type: "url", URL: statusResp.Video.URL, MediaType: mediaType},
		},
		Warnings:         []types.Warning{},
		ProviderMetadata: map[string]interface{}{"fal": falMeta},
		Response:         responseInfo,
	}, nil
}

// DoGenerate generates a video synchronously by starting the operation and
// polling DoStatus until it completes. Go's VideoModelV3 always requires
// DoGenerate (unlike TS, where FalVideoModel implements only doStart/
// doStatus and the core generate-video flow polls it directly), so this
// method is the Go equivalent of that default polling behavior, built
// entirely on top of DoStart/DoStatus.
func (m *VideoModel) DoGenerate(ctx context.Context, opts *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
	if opts == nil {
		opts = &provider.VideoModelV3CallOptions{}
	}
	startResult, err := m.DoStart(ctx, &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: *opts})
	if err != nil {
		return nil, err
	}

	pollOpts := m.getPollOptions(opts.ProviderOptions)

	var finalStatus *provider.VideoModelV3OperationStatusResult
	var jobFailureErr error

	checker := func(ctx context.Context) (*polling.JobResult, error) {
		status, err := m.DoStatus(ctx, &provider.VideoModelV3StatusOptions{
			Operation: startResult.Operation,
			Headers:   opts.Headers,
		})
		if err != nil {
			return nil, err
		}
		switch status.Status {
		case provider.VideoOperationStatusCompleted:
			finalStatus = status
			return &polling.JobResult{Status: polling.JobStatusCompleted}, nil
		case provider.VideoOperationStatusError:
			jobFailureErr = providererrors.NewVideoGenerationError("fal", m.modelID, status.Error, nil)
			return &polling.JobResult{Status: polling.JobStatusFailed, Error: status.Error}, nil
		default:
			return &polling.JobResult{Status: polling.JobStatusProcessing}, nil
		}
	}

	_, pollErr := polling.PollForCompletion(ctx, checker, pollOpts)
	if pollErr != nil {
		if jobFailureErr != nil {
			return nil, jobFailureErr
		}
		return nil, providererrors.NewVideoGenerationError("fal", m.modelID, "polling failed", pollErr)
	}

	return &provider.VideoModelV3Response{
		Videos:           finalStatus.Videos,
		Warnings:         append(append([]types.Warning{}, startResult.Warnings...), finalStatus.Warnings...),
		ProviderMetadata: finalStatus.ProviderMetadata,
		Response:         finalStatus.Response,
	}, nil
}

// VideoStartStatusPollDefaults marks the model as start/status only (TS
// FalVideoModel has no doGenerate), so ai.GenerateVideo drives it through
// the core start/status flow. It returns the v0.5.2 pollIntervalMs /
// pollTimeoutMs provider options (0 when unset: the core 5000 / 600000
// defaults), which TS ignores; Go keeps honoring them (v0.5.2 contract).
func (m *VideoModel) VideoStartStatusPollDefaults(providerOptions map[string]interface{}) (intervalMs, timeoutMs int) {
	opts, _ := providerutils.NormalizeOptionsJSON(providerOptions)["fal"].(map[string]interface{})
	if v, ok := providerutils.CoerceInt(opts["pollIntervalMs"]); ok && v > 0 {
		intervalMs = v
	}
	if v, ok := providerutils.CoerceInt(opts["pollTimeoutMs"]); ok && v > 0 {
		timeoutMs = v
	}
	return intervalMs, timeoutMs
}

// getPollOptions extracts polling options from provider options
func (m *VideoModel) getPollOptions(providerOpts map[string]interface{}) polling.PollOptions {
	// TS has no synchronous doGenerate for this model: core's generateVideo
	// always drives doStart/doStatus itself, defaulting to
	// intervalMs=5000/timeoutMs=600_000 (generate-video.ts). Match that
	// default here rather than polling.DefaultPollOptions()'s 2s/5min,
	// which is unrelated to video and would poll faster/timeout sooner
	// than TS by default.
	opts := polling.PollOptions{PollIntervalMs: 5000, PollTimeoutMs: 600000}

	if providerOpts != nil {
		if falOpts, ok := providerOpts["fal"].(map[string]interface{}); ok {
			// CoerceInt (not a bare `.(int)` assertion) because
			// providerOpts commonly arrives via encoding/json.Unmarshal
			// (a JSON config file, or a request body forwarded straight
			// into ProviderOptions), which decodes JSON numbers as
			// float64, not int.
			if interval, ok := providerutils.CoerceInt(falOpts["pollIntervalMs"]); ok {
				opts.PollIntervalMs = interval
			}
			if timeout, ok := providerutils.CoerceInt(falOpts["pollTimeoutMs"]); ok {
				opts.PollTimeoutMs = timeout
			}
		}
	}

	return opts
}

func (m *VideoModel) handleError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	if providererrors.IsLoadAPIKeyError(err) {
		return err // TS throws LoadAPIKeyError unwrapped
	}
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		return falAPIError(m.Provider(), statusErr, err)
	}
	// TS postJsonToApi / getFromApi let a transport failure (an abort, "Cannot
	// connect to API") propagate unchanged.
	return err
}

func flattenFalHTTPHeaders(h map[string][]string) map[string]string {
	// TS extractResponseHeaders: repeated values joined with ", ".
	if out := providerutils.ExtractHeaders(http.Header(h)); out != nil {
		return out
	}
	return map[string]string{}
}

// flattenFalHeaders flattens a fileutil.DownloadResult's headers
// (map[string][]string) the same way flattenFalHTTPHeaders does for
// net/http.Header.
func flattenFalHeaders(h map[string][]string) map[string]string {
	return flattenFalHTTPHeaders(h)
}

// falVideoQueueResponse is the response from the queue submission endpoint
// (TS falJobResponseSchema).
type falVideoQueueResponse struct {
	RequestID   string `json:"request_id,omitempty"`
	ResponseURL string `json:"response_url,omitempty"`
}

// falVideoStatusResponse mirrors TS falVideoResponseSchema.
type falVideoStatusResponse struct {
	Video *struct {
		URL         string   `json:"url"`
		Width       *float64 `json:"width,omitempty"`
		Height      *float64 `json:"height,omitempty"`
		Duration    *float64 `json:"duration,omitempty"`
		FPS         *float64 `json:"fps,omitempty"`
		ContentType string   `json:"content_type,omitempty"`
	} `json:"video,omitempty"`
	Seed    *float64 `json:"seed,omitempty"`
	Timings *struct {
		Inference *float64 `json:"inference,omitempty"`
	} `json:"timings,omitempty"`
	HasNSFWConcepts []bool `json:"has_nsfw_concepts,omitempty"`
	Prompt          string `json:"prompt,omitempty"`
}

// falNumber keeps a whole JSON number an int (what v0.5.2 returned for the
// integer-typed fields) and a fractional or huge one a float64: TS reads these
// as z.number(), so 1280.5 or 1e21 must not fail the decode.
func falNumber(f float64) interface{} {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		// int keeps the v0.5.2 metadata type; a whole value outside the
		// platform int range (a fal seed above 2^31-1 on 32-bit builds) is an
		// int64 instead of a corrupted int.
		if f >= math.MinInt && f <= math.MaxInt {
			return int(f)
		}
		return int64(f)
	}
	return f
}

// falNumberPtr is falNumber for an optional field: an absent value stays a
// nil *int, a present one is a pointer to the int (or *float64) form.
func falNumberPtr(f *float64) interface{} {
	if f == nil {
		return (*int)(nil)
	}
	switch n := falNumber(*f).(type) {
	case int:
		return &n
	case int64:
		return &n
	default:
		return f
	}
}

// headersOf converts fileutil's header map to http.Header.
func headersOf(h map[string][]string) http.Header { return http.Header(h) }
