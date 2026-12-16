package bytedance

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"math"
	stdhttp "net/http"
	"sort"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/internal/polling"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodjson"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// default polling configuration matching the AI SDK core's own default
// (5s interval / 10min timeout), used by DoGenerate's synthesized
// doStart+doStatus loop when the caller has not overridden the provider's
// (now deprecated) pollIntervalMs/pollTimeoutMs options.
const (
	defaultPollIntervalMs = 5000   // 5 seconds
	defaultPollTimeoutMs  = 600000 // 10 minutes
)

// VideoModel implements the provider.VideoModelV3 interface for ByteDance.
type VideoModel struct {
	prov    *Provider
	modelID string
}

// newVideoModel creates a new ByteDance video generation model
func newVideoModel(prov *Provider, modelID string) *VideoModel {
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
	return "bytedance.video"
}

// ModelID returns the model ID
func (m *VideoModel) ModelID() string {
	return m.modelID
}

// MaxVideosPerCall returns the maximum videos accepted per provider call.
func (m *VideoModel) MaxVideosPerCall() *int {
	maxVideos := 1
	return &maxVideos
}

func bytedanceGetFirstFrameImage(opts *provider.VideoModelV3CallOptions) *provider.VideoModelV3File {
	for i := range opts.FrameImages {
		if opts.FrameImages[i].FrameType == provider.VideoFrameTypeFirstFrame {
			return &opts.FrameImages[i].Image
		}
	}
	return nil
}

func bytedanceGetLastFrameImage(opts *provider.VideoModelV3CallOptions) *provider.VideoModelV3File {
	for i := range opts.FrameImages {
		if opts.FrameImages[i].FrameType == provider.VideoFrameTypeLastFrame {
			return &opts.FrameImages[i].Image
		}
	}
	return nil
}

func bytedanceResolveStartImage(opts *provider.VideoModelV3CallOptions) *provider.VideoModelV3File {
	if img := bytedanceGetFirstFrameImage(opts); img != nil {
		return img
	}
	return opts.Image
}

func bytedanceIsVideoFile(f *provider.VideoModelV3File) bool {
	// TS getTopLevelMediaType(mediaType) === 'video': the part before the first "/".
	top, _, _ := strings.Cut(f.MediaType, "/")
	return f.MediaType != "" && top == "video"
}

// bytedanceResolveReferenceContent builds the reference image_url/video_url
// content entries, preferring inputReferences over the legacy
// referenceImages/referenceVideos provider options, and skipping all
// reference content when frameImages are provided (TS resolveReferenceContent).
func bytedanceResolveReferenceContent(opts *provider.VideoModelV3CallOptions, provOpts *ProviderOptions, warnings *[]types.Warning) ([]map[string]interface{}, error) {
	if len(opts.FrameImages) > 0 {
		return nil, nil
	}

	if len(opts.InputReferences) > 0 {
		content := make([]map[string]interface{}, 0, len(opts.InputReferences))
		for i := range opts.InputReferences {
			reference := &opts.InputReferences[i]
			if reference.Type == "url" && reference.MediaType == "" {
				*warnings = append(*warnings, types.Warning{
					Type:    "unsupported",
					Feature: "inputReferences",
					Details: "ByteDance requires an explicit mediaType to route URL references as video or image. Pass { data: url, mediaType: \"video/mp4\" } for video references. The reference was treated as an image.",
				})
			}

			url, err := encodeImage(reference)
			if err != nil {
				// A reference that cannot be encoded fails the call: sending the
				// request without it would give a video that ignores the caller's
				// reference (the start frame already fails the same way).
				return nil, fmt.Errorf("failed to encode input reference %d: %w", i, err)
			}
			if bytedanceIsVideoFile(reference) {
				content = append(content, map[string]interface{}{
					"type":      "video_url",
					"video_url": map[string]interface{}{"url": url},
					"role":      "reference_video",
				})
			} else {
				content = append(content, map[string]interface{}{
					"type":      "image_url",
					"image_url": map[string]interface{}{"url": url},
					"role":      "reference_image",
				})
			}
		}
		return content, nil
	}

	var content []map[string]interface{}
	for _, imageURL := range provOpts.ReferenceImages {
		content = append(content, map[string]interface{}{
			"type":      "image_url",
			"image_url": map[string]interface{}{"url": imageURL},
			"role":      "reference_image",
		})
	}
	for _, videoURL := range provOpts.ReferenceVideos {
		content = append(content, map[string]interface{}{
			"type":      "video_url",
			"video_url": map[string]interface{}{"url": videoURL},
			"role":      "reference_video",
		})
	}
	return content, nil
}

// bytedanceResolveLastFrameImage resolves the last_frame image URL/data URI,
// preferring a frameImages last_frame over the (legacy) lastFrameImage
// provider option.
func bytedanceResolveLastFrameImage(opts *provider.VideoModelV3CallOptions, provOpts *ProviderOptions) (*string, error) {
	if lastFrame := bytedanceGetLastFrameImage(opts); lastFrame != nil {
		encoded, err := encodeImage(lastFrame)
		if err != nil {
			// not the legacy option in its place: the caller's frame image is
			// the one that cannot be sent
			return nil, fmt.Errorf("failed to encode last frame image: %w", err)
		}
		return &encoded, nil
	}
	return provOpts.LastFrameImage, nil
}

// DoStart starts an asynchronous video generation via ByteDance's task
// creation endpoint and returns an opaque operation reference
// (TS ByteDanceVideoModel#doStart).
func (m *VideoModel) DoStart(ctx context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
	if opts == nil {
		opts = &provider.VideoModelV3StartOptions{}
	}
	// TS: the response timestamp is taken before the request is built and sent.
	currentDate := time.Now()
	provOpts, err := extractProviderOptions(opts.ProviderOptions)
	if err != nil {
		return nil, err
	}

	warnings := []types.Warning{}

	// Polling is orchestrated by the AI SDK core via doStart/doStatus, so the
	// legacy provider-level poll options no longer have any effect on real
	// (poll/webhook-driven) calls; DoGenerate still honors them internally as
	// its own default poll behavior (see the doc comment on DoGenerate).
	if provOpts.PollIntervalMs != nil {
		warnings = append(warnings, types.Warning{
			Type:    "deprecated",
			Setting: "pollIntervalMs",
			Message: "`pollIntervalMs` is ignored. Polling is orchestrated by the AI SDK: pass `poll: { intervalMs, timeoutMs }` to `generateVideo` instead.",
		})
	}
	if provOpts.PollTimeoutMs != nil {
		warnings = append(warnings, types.Warning{
			Type:    "deprecated",
			Setting: "pollTimeoutMs",
			Message: "`pollTimeoutMs` is ignored. Polling is orchestrated by the AI SDK: pass `poll: { intervalMs, timeoutMs }` to `generateVideo` instead.",
		})
	}

	if opts.FPS != nil && *opts.FPS != 0 {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "fps",
			Details: "ByteDance video models do not support custom FPS. Frame rate is fixed at 24 fps.",
		})
	}

	if opts.N > 1 {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "n",
			Details: "ByteDance video models do not support generating multiple videos per call. Only 1 video will be generated.",
		})
	}

	body, bodyWarnings, err := m.buildRequestBodyWithWarnings(&opts.VideoModelV3CallOptions, provOpts)
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, bodyWarnings...)

	// Progress notifications require a protocol-aware receiver, so we don't
	// implement VideoModelWebhookHandler; forward webhookUrl as callback_url
	// for a caller-owned receiver that filters progress notifications.
	if opts.WebhookURL != "" {
		body["callback_url"] = opts.WebhookURL
	}

	submitResp, err := m.prov.client.Do(ctx, internalhttp.Request{
		Method:  "POST",
		Path:    "/contents/generations/tasks",
		Headers: opts.Headers,
		Body:    orderedVideoBody(body, provOpts.Additional),
	})
	if err != nil {
		// TS postJsonToApi lets a transport failure (an abort, or the
		// "Cannot connect to API" APICallError) propagate unchanged.
		return nil, err
	}
	if submitResp.StatusCode < 200 || submitResp.StatusCode >= 300 {
		return nil, newHTTPErrorText(submitResp.StatusCode, submitResp.HTTPStatusText(), submitResp.Headers, submitResp.Body)
	}

	// TS createJsonResponseHandler reads response.text() (TextDecoder).
	submitBody := []byte(textdecode.UTF8(submitResp.Body))
	if err := providerutils.MediaResponseValidator("bytedance", providerutils.SchemaByteDanceTask)(submitResp.StatusCode, submitResp.Headers, submitBody); err != nil {
		return nil, err
	}
	var createResp taskCreateResponse
	if err := jsonexact.Unmarshal(submitBody, &createResp); err != nil {
		return nil, NewVideoGenerationError(fmt.Sprintf("failed to parse creation response: %v", err))
	}
	if createResp.ID == "" {
		return nil, newVideoGenerationErrorText("No task ID returned from API")
	}

	operation, _ := jsonstr.StdMarshalRecovering(bytedanceOperation{TaskID: createResp.ID})

	return &provider.VideoModelV3OperationStartResult{
		Operation: operation,
		Warnings:  warnings,
		Response: provider.VideoModelV3ResponseInfo{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   flattenHeaders(submitResp.Headers),
		},
	}, nil
}

// DoStatus checks the status of an asynchronous video generation started
// with DoStart via ByteDance's task status endpoint
// (TS ByteDanceVideoModel#doStatus). The status URL is fetched through
// fileutil's validated-redirect poller, matching TS's
// `getFromApi({ validateUrl: true, trustedOrigin })`: any redirect away from
// the provider's own base URL is SSRF-validated and dialed through a
// DNS-pinning transport, and credentials are only forwarded on the trusted
// hop.
func (m *VideoModel) DoStatus(ctx context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
	if opts == nil {
		opts = &provider.VideoModelV3StatusOptions{}
	}
	currentDate := time.Now() // TS: taken before the status request
	var operation bytedanceOperation
	if err := jsonexact.UnmarshalPlain(opts.Operation, &operation); err != nil {
		return nil, fmt.Errorf("bytedance: invalid operation reference: %w", err)
	}

	// TS combineHeaders(await resolve(config.headers), options.headers): the
	// key is loaded per request, so a missing key is a LoadAPIKeyError
	// before any request (bytedance-provider.ts:77).
	providerHeaders, err := m.prov.requestHeaders()
	if err != nil {
		return nil, err
	}
	downloadOpts := fileutil.TrustedOriginDownloadOptions(m.prov.config.BaseURL, m.prov.client.HTTPClient())
	downloadOpts.Headers = internalhttp.MergeHeaders(providerHeaders, opts.Headers)

	pollURL := m.prov.config.BaseURL + "/contents/generations/tasks/" + providerutils.EncodePathSegment(operation.TaskID)

	result, err := fileutil.DownloadWithMetadata(ctx, pollURL, downloadOpts)
	if err != nil {
		return nil, m.handlePollError(ctx, err)
	}
	// TS createJsonResponseHandler(byteDanceStatusResponseSchema), over
	// response.text() (TextDecoder).
	result.Data = []byte(textdecode.UTF8(result.Data))
	if err := providerutils.MediaResponseValidator("bytedance", providerutils.SchemaByteDanceStatus)(200, stdhttp.Header(result.Headers), result.Data); err != nil {
		return nil, err
	}
	var statusResp taskStatusResponse
	if err := jsonexact.Unmarshal(result.Data, &statusResp); err != nil {
		return nil, fmt.Errorf("bytedance: failed to decode status response: %w", err)
	}

	responseInfo := provider.VideoModelV3ResponseInfo{
		Timestamp: currentDate,
		ModelID:   m.modelID,
		Headers:   flattenHeaderSlice(result.Headers),
	}

	switch statusResp.Status {
	case "succeeded":
		videoURL := ""
		var lastFrameURL *string
		if statusResp.Content != nil {
			videoURL = statusResp.Content.VideoURL
			lastFrameURL = statusResp.Content.LastFrameURL
		}
		if videoURL == "" {
			return nil, newVideoGenerationErrorText("No video URL in response. Task ID: " + operation.TaskID)
		}

		// TS `usage: statusResponse.usage`: the zod-parsed usage object, an
		// explicit null kept as null, and no key when the wire has none
		// (JSON drops the undefined value).
		meta := map[string]interface{}{"taskId": operation.TaskID}
		if usage, present := bytedanceStatusUsage(statusResp.Usage); present {
			meta["usage"] = usage
		}
		if lastFrameURL != nil {
			meta["lastFrameUrl"] = *lastFrameURL
		}

		return &provider.VideoModelV3OperationStatusResult{
			Status: provider.VideoOperationStatusCompleted,
			Videos: []provider.VideoModelV3VideoData{
				{Type: "url", URL: videoURL, MediaType: "video/mp4"},
			},
			ProviderMetadata: map[string]interface{}{"bytedance": meta},
			Response:         responseInfo,
		}, nil

	// ModelArk documents "cancelled"; "canceled" is handled defensively.
	case "failed", "expired", "cancelled", "canceled":
		var details string
		haveDetails := false
		if statusResp.Error != nil {
			switch {
			case statusResp.Error.Message != nil:
				details, haveDetails = *statusResp.Error.Message, true
			case statusResp.Error.Code != nil:
				details, haveDetails = *statusResp.Error.Code, true
			}
		}
		if !haveDetails {
			// TS JSON.stringify(statusResponse): the zod-parsed body, so the
			// schema's keys in schema order and no unknown wire keys.
			details = zodjson.Stringify(result.Data, bytedanceStatusSpec)
		}
		return &provider.VideoModelV3OperationStatusResult{
			Status:   provider.VideoOperationStatusError,
			Error:    fmt.Sprintf("Video generation %s. Task ID: %s. %s", statusResp.Status, operation.TaskID, details),
			Response: responseInfo,
		}, nil

	default:
		return &provider.VideoModelV3OperationStatusResult{
			Status:   provider.VideoOperationStatusPending,
			Response: responseInfo,
		}, nil
	}
}

// DoGenerate generates a video synchronously by starting the operation and
// polling DoStatus until it completes. Go's VideoModelV3 always requires
// DoGenerate (unlike TS, where this model implements only
// doStart/doStatus and the core generate-video flow polls it directly), so
// this method is the Go equivalent of that default polling behavior, built
// entirely on top of DoStart/DoStatus rather than a separate request
// implementation.
func (m *VideoModel) DoGenerate(ctx context.Context, opts *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
	if opts == nil {
		opts = &provider.VideoModelV3CallOptions{}
	}
	startResult, err := m.DoStart(ctx, &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: *opts})
	if err != nil {
		return nil, err
	}

	provOpts, _ := extractProviderOptions(opts.ProviderOptions)
	pollIntervalMs := defaultPollIntervalMs
	pollTimeoutMs := defaultPollTimeoutMs
	if provOpts.PollIntervalMs != nil {
		pollIntervalMs = *provOpts.PollIntervalMs
	}
	if provOpts.PollTimeoutMs != nil {
		pollTimeoutMs = *provOpts.PollTimeoutMs
	}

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
			jobFailureErr = errors.New(status.Error)
			return &polling.JobResult{Status: polling.JobStatusFailed, Error: status.Error}, nil
		default:
			return &polling.JobResult{Status: polling.JobStatusProcessing}, nil
		}
	}

	pollOpts := polling.PollOptions{PollIntervalMs: pollIntervalMs, PollTimeoutMs: pollTimeoutMs}
	_, pollErr := polling.PollForCompletion(ctx, checker, pollOpts)
	if pollErr != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("video generation aborted: %w", ctx.Err())
		}
		if jobFailureErr != nil {
			return nil, jobFailureErr
		}
		// A genuine DoStatus error (e.g. "No video URL in response") comes
		// back from the checker and is wrapped by PollForCompletion as
		// "status check failed: ...": propagate it as-is rather than
		// reporting a misleading timeout. Only an actual elapsed-timeout
		// (or max-attempts) error from PollForCompletion becomes
		// NewTimeoutError.
		if strings.Contains(pollErr.Error(), "polling timeout") || strings.Contains(pollErr.Error(), "max polling attempts") {
			return nil, NewTimeoutError(fmt.Sprintf("%dms", pollTimeoutMs))
		}
		return nil, pollErr
	}

	return &provider.VideoModelV3Response{
		Videos:           finalStatus.Videos,
		Warnings:         append(append([]types.Warning{}, startResult.Warnings...), finalStatus.Warnings...),
		ProviderMetadata: finalStatus.ProviderMetadata,
		Response:         finalStatus.Response,
	}, nil
}

// VideoStartStatusPollDefaults marks the model as start/status only (TS
// ByteDanceVideoModel has no doGenerate), so ai.GenerateVideo drives it
// through the core start/status flow. It returns the deprecated
// pollIntervalMs / pollTimeoutMs provider options (0 when unset: the core
// 5000 / 600000 defaults): TS warns that they are ignored, Go keeps honoring
// them (v0.5.2 contract) and still reports the deprecation warning.
func (m *VideoModel) VideoStartStatusPollDefaults(providerOptions map[string]interface{}) (intervalMs, timeoutMs int) {
	provOpts, err := extractProviderOptions(providerOptions)
	if err != nil || provOpts == nil {
		return 0, 0
	}
	if provOpts.PollIntervalMs != nil {
		intervalMs = *provOpts.PollIntervalMs
	}
	if provOpts.PollTimeoutMs != nil {
		timeoutMs = *provOpts.PollTimeoutMs
	}
	return intervalMs, timeoutMs
}

// buildRequestBody builds the API request body from call options
func (m *VideoModel) buildRequestBody(opts *provider.VideoModelV3CallOptions, provOpts *ProviderOptions) (map[string]interface{}, error) {
	body, _, err := m.buildRequestBodyWithWarnings(opts, provOpts)
	return body, err
}

// buildRequestBodyWithWarnings is buildRequestBody plus the warnings the
// request construction raises (for example a URL input reference without a
// media type), which DoStart reports.
func (m *VideoModel) buildRequestBodyWithWarnings(opts *provider.VideoModelV3CallOptions, provOpts *ProviderOptions) (map[string]interface{}, []types.Warning, error) {
	var warnings []types.Warning

	content := []map[string]interface{}{}

	// TS `prompt != null`: an explicit empty prompt is sent (PromptSet), an
	// omitted one is not.
	if opts.PromptSet || opts.Prompt != "" {
		content = append(content, map[string]interface{}{
			"type": "text",
			"text": opts.Prompt,
		})
	}

	startImage := bytedanceResolveStartImage(opts)
	lastFrameImageURL, err := bytedanceResolveLastFrameImage(opts, provOpts)
	if err != nil {
		return nil, nil, err
	}
	referenceContent, err := bytedanceResolveReferenceContent(opts, provOpts, &warnings)
	if err != nil {
		return nil, nil, err
	}

	if startImage != nil {
		imageURL, err := encodeImage(startImage)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to encode image: %w", err)
		}
		imagePart := map[string]interface{}{
			"type": "image_url",
			"image_url": map[string]interface{}{
				"url": imageURL,
			},
		}
		if lastFrameImageURL != nil {
			imagePart["role"] = "first_frame"
		} else if len(referenceContent) > 0 {
			imagePart["role"] = "reference_image"
		}
		content = append(content, imagePart)
	}

	// Add last frame image if provided
	if lastFrameImageURL != nil {
		content = append(content, map[string]interface{}{
			"type": "image_url",
			"image_url": map[string]interface{}{
				"url": *lastFrameImageURL,
			},
			"role": "last_frame",
		})
	}

	content = append(content, referenceContent...)

	// Add reference audio if provided
	for _, refURL := range provOpts.ReferenceAudio {
		content = append(content, map[string]interface{}{
			"type": "audio_url",
			"audio_url": map[string]interface{}{
				"url": refURL,
			},
			"role": "reference_audio",
		})
	}

	body := map[string]interface{}{
		"model":   m.modelID,
		"content": content,
	}

	// Standard options
	if opts.AspectRatio != "" {
		body["ratio"] = opts.AspectRatio
	}

	// TS `if (options.duration)`: 0 and NaN are falsy.
	if opts.Duration != nil && *opts.Duration != 0 && !math.IsNaN(*opts.Duration) {
		body["duration"] = *opts.Duration
	}

	if opts.Seed != nil {
		body["seed"] = *opts.Seed
	}

	if opts.Resolution != "" {
		body["resolution"] = mapResolution(opts.Resolution)
	}

	// Provider-specific options
	generateAudio := opts.GenerateAudio
	if generateAudio == nil {
		generateAudio = provOpts.GenerateAudio
	}
	if generateAudio != nil {
		body["generate_audio"] = *generateAudio
	}

	if provOpts.Watermark != nil {
		body["watermark"] = *provOpts.Watermark
	}

	if provOpts.CameraFixed != nil {
		body["camera_fixed"] = *provOpts.CameraFixed
	}

	if provOpts.ReturnLastFrame != nil {
		body["return_last_frame"] = *provOpts.ReturnLastFrame
	}

	if provOpts.ServiceTier != nil {
		body["service_tier"] = *provOpts.ServiceTier
	}

	if provOpts.Draft != nil {
		body["draft"] = *provOpts.Draft
	}

	// Passthrough additional options
	for k, v := range provOpts.Additional {
		body[k] = v
	}

	return body, warnings, nil
}

// handlePollError converts a fileutil poll error (a providererrors.DownloadError
// for a non-2xx HTTP response, or a validation/network error) into a
// ByteDance API error where possible.
func (m *VideoModel) handlePollError(ctx context.Context, err error) error {
	var dlErr *providererrors.DownloadError
	if errwalk.AsTarget(err, &dlErr) && dlErr.Body != nil {
		return newHTTPErrorText(dlErr.StatusCode, dlErr.StatusText, stdhttp.Header(dlErr.Headers), dlErr.Body)
	}
	// TS getFromApi handleFetchError: a network failure is the retryable
	// "Cannot connect to API" error and an abort stays as is; a URL or
	// redirect rejected by validateUrl keeps its DownloadError.
	if cause, ok := fileutil.TransportFailure(err); ok {
		return internalhttp.TransportErrorCtx(ctx, cause)
	}
	return err
}

// encodeImage encodes a VideoModelV3File to a URL or data URI
func encodeImage(img *provider.VideoModelV3File) (string, error) {
	if img.Type == "url" {
		return img.URL, nil
	}
	if img.Type == "file" {
		encoded := base64.StdEncoding.EncodeToString(img.Data)
		return fmt.Sprintf("data:%s;base64,%s", img.MediaType, encoded), nil
	}
	return "", fmt.Errorf("unsupported image type: %s", img.Type)
}

// handledVideoProviderOptionKeys are the keys ProviderOptions handles (TS
// HANDLED_PROVIDER_OPTIONS); any other key is passthrough.
var handledVideoProviderOptionKeys = map[string]bool{
	"watermark":       true,
	"generateAudio":   true,
	"cameraFixed":     true,
	"returnLastFrame": true,
	"serviceTier":     true,
	"draft":           true,
	"lastFrameImage":  true,
	"referenceImages": true,
	"referenceVideos": true,
	"referenceAudio":  true,
	"pollIntervalMs":  true,
	"pollTimeoutMs":   true,
}

// exactKeyJSON returns the JSON object data reduced to the members whose key
// is in keys (an exact, case-sensitive match). Data that is not an object is
// returned as is.
func exactKeyJSON(data []byte, keys map[string]bool) []byte {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil || members == nil {
		return data
	}
	kept := make(map[string]json.RawMessage, len(keys))
	for k, v := range members {
		if keys[k] {
			kept[k] = v
		}
	}
	out, err := jsonstr.StdMarshalRecovering(kept)
	if err != nil {
		return data
	}
	return out
}

// extractProviderOptions extracts ByteDance provider options from the generic options map
func extractProviderOptions(opts map[string]interface{}) (*ProviderOptions, error) {
	if opts == nil {
		return &ProviderOptions{}, nil
	}

	bdOpts, ok := opts["bytedance"]
	if !ok {
		return &ProviderOptions{}, nil
	}
	if err := validateByteDanceOptions(opts, byteDanceVideoOptionsSchema); err != nil {
		return nil, err
	}

	// Convert to JSON and back to get proper typed struct
	jsonData, err := jsonstr.StdMarshalOmittingUnsupported(bdOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal bytedance provider options: %w", err)
	}

	// TS pollIntervalMs / pollTimeoutMs are numbers: a fractional value is
	// valid there. Go keeps honoring them (whole milliseconds), so round a
	// fraction up (and clamp a value past the int range) before the *int
	// decode instead of failing it.
	var pollFix map[string]interface{}
	if json.Unmarshal(jsonData, &pollFix) == nil {
		changed := false
		for _, k := range []string{"pollIntervalMs", "pollTimeoutMs"} {
			if f, ok := pollFix[k].(float64); ok && (f != math.Trunc(f) || f > math.MaxInt32) {
				pollFix[k] = math.Min(math.Ceil(f), math.MaxInt32)
				changed = true
			}
		}
		if changed {
			if fixed, mErr := jsonstr.StdMarshalRecovering(pollFix); mErr == nil {
				jsonData = fixed
			}
		}
	}

	// z.looseObject declares only the handled keys: "Watermark" is an unknown
	// passthrough key, not the watermark option (encoding/json would match it
	// to the field case-insensitively), so decode the exact keys only.
	decodeData := exactKeyJSON(jsonData, handledVideoProviderOptionKeys)

	var provOpts ProviderOptions
	if err := json.Unmarshal(decodeData, &provOpts); err != nil {
		return nil, fmt.Errorf("failed to unmarshal bytedance provider options: %w", err)
	}
	if provOpts.PollIntervalMs != nil && *provOpts.PollIntervalMs <= 0 {
		return nil, fmt.Errorf("invalid bytedance provider option pollIntervalMs: must be positive")
	}
	if provOpts.PollTimeoutMs != nil && *provOpts.PollTimeoutMs <= 0 {
		return nil, fmt.Errorf("invalid bytedance provider option pollTimeoutMs: must be positive")
	}

	// Collect additional/passthrough options not in the struct
	var rawMap map[string]interface{}
	if err := json.Unmarshal(jsonData, &rawMap); err != nil {
		return &provOpts, nil
	}

	handled := handledVideoProviderOptionKeys

	additional := map[string]interface{}{}
	for k, v := range rawMap {
		if !handled[k] {
			additional[k] = v
		}
	}
	if len(additional) > 0 {
		provOpts.Additional = additional
	}

	return &provOpts, nil
}

// videoBodyKeyOrder is the TS buildRequestBody insertion order of the keys
// it sets itself.
var videoBodyKeyOrder = []string{"model", "content", "ratio", "duration", "seed", "resolution", "generate_audio", "watermark", "camera_fixed", "return_last_frame", "service_tier", "draft"}

// orderedVideoBody sends body in the TS JSON.stringify order: the built keys
// in buildRequestBody order, then the passthrough option keys (sorted: a Go
// map has no caller order; a passthrough key that repeats a built key keeps
// that key's position), then doStart's callback_url.
func orderedVideoBody(body, passthrough map[string]interface{}) *jsonorder.Object {
	out := jsonorder.New()
	for _, k := range videoBodyKeyOrder {
		if v, ok := body[k]; ok {
			if k == "content" {
				v = orderedContent(v)
			}
			out.Set(k, v)
		}
	}
	extra := make([]string, 0, len(passthrough))
	for k := range passthrough {
		extra = append(extra, k)
	}
	sort.Strings(extra)
	for _, k := range extra {
		if v, ok := body[k]; ok {
			out.Set(k, v)
		}
	}
	rest := make([]string, 0)
	for k := range body {
		if _, done := out.Get(k); !done {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		out.Set(k, body[k])
	}
	return out
}

// orderedContent writes each content entry as TS builds it: type, then the
// text or media member, then role.
func orderedContent(v interface{}) interface{} {
	entries, ok := v.([]map[string]interface{})
	if !ok {
		return v
	}
	out := make([]interface{}, len(entries))
	for i, entry := range entries {
		o := jsonorder.New()
		for _, k := range []string{"type", "text", "image_url", "video_url", "audio_url", "role"} {
			if val, ok := entry[k]; ok {
				o.Set(k, val)
			}
		}
		rest := make([]string, 0)
		for k := range entry {
			if _, done := o.Get(k); !done {
				rest = append(rest, k)
			}
		}
		sort.Strings(rest)
		for _, k := range rest {
			o.Set(k, entry[k])
		}
		out[i] = o
	}
	return out
}

// bytedanceStatusSpec is TS byteDanceStatusResponseSchema's shape.
var bytedanceStatusSpec = zodjson.Obj([]string{"id", "model", "status", "content", "usage", "error"}, map[string]*zodjson.Node{
	"content": zodjson.Obj([]string{"video_url", "last_frame_url"}, nil),
	"usage":   zodjson.Obj([]string{"completion_tokens"}, nil),
	"error":   zodjson.Obj([]string{"code", "message"}, nil),
})

// flattenHeaders is TS extractResponseHeaders: repeated values are joined
// with ", " (providerutils.ExtractHeaders); an empty set is an empty map.
func flattenHeaders(headers map[string][]string) map[string]string {
	if out := providerutils.ExtractHeaders(stdhttp.Header(headers)); out != nil {
		return out
	}
	return map[string]string{}
}

// bytedanceStatusUsage is the zod output of the status usage object
// ({completion_tokens?: number | null}, undeclared keys stripped). present is
// false when the wire has no usage key. A whole completion_tokens is an int
// (the v0.5.2 type when it fits), a fractional one a float64.
func bytedanceStatusUsage(raw json.RawMessage) (interface{}, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	if string(raw) == "null" {
		return nil, true
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, true
	}
	usage := map[string]interface{}{}
	if tokens, ok := fields["completion_tokens"]; ok {
		var f *float64
		if json.Unmarshal(tokens, &f) == nil {
			switch {
			case f == nil:
				usage["completion_tokens"] = nil
			case *f == math.Trunc(*f) && *f >= math.MinInt && *f <= math.MaxInt && math.Abs(*f) < 1e15:
				usage["completion_tokens"] = int(*f)
			default:
				usage["completion_tokens"] = *f
			}
		}
	}
	return usage, true
}

func flattenHeaderSlice(headers map[string][]string) map[string]string {
	return flattenHeaders(headers)
}

// bytedanceOperation is the opaque operation reference returned by DoStart
// and passed back into DoStatus.
type bytedanceOperation struct {
	TaskID string `json:"taskId"`
}

// API response types

// taskCreateResponse is the response from task creation
type taskCreateResponse struct {
	ID string `json:"id"`
}

// taskStatusResponse is the response from task status polling
type taskStatusResponse struct {
	ID      string            `json:"id"`
	Model   string            `json:"model"`
	Status  string            `json:"status"`
	Content *taskContentField `json:"content"`
	// Usage is the raw usage member, read with bytedanceStatusUsage (a
	// fractional completion_tokens must not fail the whole decode).
	Usage json.RawMessage `json:"usage"`
	// Error is present on failed tasks (the HTTP response itself is still 200).
	Error *errorDetail `json:"error"`
}

// taskContentField holds the video URL in the status response
type taskContentField struct {
	VideoURL string `json:"video_url"`
	// LastFrameURL is a pointer: TS keeps `last_frame_url != null` even when "".
	LastFrameURL *string `json:"last_frame_url"`
}

// errorDetail holds the error message and code
type errorDetail struct {
	// Pointers: TS `error?.message ?? error?.code ?? JSON.stringify(...)` only
	// skips null/absent, so an empty string is a real diagnostic.
	Message *string `json:"message"`
	Code    *string `json:"code"`
}
