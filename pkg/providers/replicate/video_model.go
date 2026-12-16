package replicate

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

// VideoModel implements the provider.VideoModelV3 interface for Replicate.
// It ports @ai-sdk/replicate's ReplicateVideoModel (replicate-video-model.ts),
// which only implements doStart/doStatus (no synchronous doGenerate in TS).
// DoGenerate here is the Go equivalent of the default start+poll behavior TS
// core's generateVideo would drive, built entirely on top of DoStart/DoStatus.
type VideoModel struct {
	prov    *Provider
	modelID string
}

// NewVideoModel creates a new Replicate video generation model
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
	return "replicate.video"
}

// ModelID returns the model ID
func (m *VideoModel) ModelID() string {
	return m.modelID
}

// MaxVideosPerCall returns 1 (Replicate video models support 1 video at a
// time).
func (m *VideoModel) MaxVideosPerCall() *int {
	one := 1
	return &one
}

// HandleWebhookOption implements provider.VideoModelWebhookHandler,
// forwarding the caller's webhook factory straight through (TS
// ReplicateVideoModel#handleWebhookOption): Replicate's own webhook fires
// exactly once at completion, so no protocol-aware filtering is needed.
func (m *VideoModel) HandleWebhookOption(ctx context.Context, factory provider.VideoWebhookFactory) (string, provider.VideoWebhookReceived, error) {
	return factory(ctx)
}

// ReplicateVideoModelOptions mirrors TS ReplicateVideoModelOptions
// (replicate-video-model-options.ts).
var replicateVideoHandledOptionKeys = map[string]bool{
	"pollIntervalMs": true, "pollTimeoutMs": true, "maxWaitTimeInSeconds": true,
	"guidance_scale": true, "num_inference_steps": true, "motion_bucket_id": true,
	"cond_aug": true, "decoding_t": true, "video_length": true,
	"sizing_strategy": true, "frames_per_second": true, "prompt_optimizer": true,
}

// buildInput builds the Replicate prediction `input` object (TS
// ReplicateVideoModel#buildInput).
func (m *VideoModel) buildInput(opts *provider.VideoModelV3CallOptions) (map[string]interface{}, error) {
	input := map[string]interface{}{}

	if opts.PromptSet || opts.Prompt != "" {
		input["prompt"] = opts.Prompt
	}

	if opts.Image != nil {
		if opts.Image.Type == "url" {
			input["image"] = opts.Image.URL
		} else {
			input["image"] = imageutil.ConvertToDataURI(opts.Image.Data, opts.Image.MediaType)
		}
	}

	if opts.AspectRatio != "" {
		input["aspect_ratio"] = opts.AspectRatio
	}

	if opts.Resolution != "" {
		input["size"] = opts.Resolution
	}

	// TS `if (options.duration)`: 0 and NaN are falsy.
	if opts.Duration != nil && *opts.Duration != 0 && !math.IsNaN(*opts.Duration) {
		input["duration"] = *opts.Duration
	}

	if opts.FPS != nil && *opts.FPS != 0 {
		input["fps"] = *opts.FPS
	}

	if opts.Seed != nil {
		input["seed"] = *opts.Seed
	}

	if opts.ProviderOptions != nil {
		// TS parseProviderOptions: a null providerOptions.replicate is absent.
		if raw, ok := providerutils.NormalizeOptionsJSON(opts.ProviderOptions)["replicate"]; ok && raw != nil {
			repOpts, ok := raw.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("replicate: invalid providerOptions.replicate: expected object")
			}
			for _, key := range []string{
				"guidance_scale", "num_inference_steps", "motion_bucket_id",
				"cond_aug", "decoding_t", "video_length", "sizing_strategy",
				"frames_per_second", "prompt_optimizer",
			} {
				if v, ok := repOpts[key]; ok && v != nil {
					input[key] = v
				}
			}
			for k, v := range repOpts {
				if !replicateVideoHandledOptionKeys[k] {
					input[k] = v
				}
			}
		}
	}

	return input, nil
}

// replicateVideoInputOrder is the TS buildInput assignment order of the keys
// it sets itself; passthrough option keys follow, sorted (a Go map has no
// caller order).
var replicateVideoInputOrder = []string{
	"prompt", "image", "aspect_ratio", "size", "duration", "fps", "seed",
	"guidance_scale", "num_inference_steps", "motion_bucket_id", "cond_aug",
	"decoding_t", "video_length", "sizing_strategy", "frames_per_second", "prompt_optimizer",
}

// orderedVideoBody sends the prediction body in the TS literal order:
// {input, version, webhook, webhook_events_filter}, input in buildInput
// order.
func orderedVideoBody(body map[string]interface{}) *jsonorder.Object {
	out := jsonorder.New()
	if input, ok := body["input"].(map[string]interface{}); ok {
		ordered := jsonorder.New()
		for _, k := range replicateVideoInputOrder {
			if v, has := input[k]; has {
				ordered.Set(k, v)
			}
		}
		rest := make([]string, 0)
		for k := range input {
			if _, done := ordered.Get(k); !done {
				rest = append(rest, k)
			}
		}
		sort.Strings(rest)
		for _, k := range rest {
			ordered.Set(k, input[k])
		}
		out.Set("input", ordered)
	}
	for _, k := range []string{"version", "webhook", "webhook_events_filter"} {
		if v, ok := body[k]; ok {
			out.Set(k, v)
		}
	}
	return out
}

// splitReplicateModelID is TS `const [modelId, version] =
// this.modelId.split(':')`: the text before the first colon and the text
// between the first and second colon (a third part is dropped).
func splitReplicateModelID(id string) (modelID, version string, hasVersion bool) {
	parts := strings.Split(id, ":")
	if len(parts) < 2 {
		return id, "", false
	}
	return parts[0], parts[1], true
}

// replicateVideoOperation is the opaque operation reference returned by
// DoStart and passed back into DoStatus.
type replicateVideoOperation struct {
	GetURL string `json:"getUrl"`
}

// DoStart starts an asynchronous video generation via a Replicate prediction
// and returns an opaque operation reference (TS
// ReplicateVideoModel#doStart).
func (m *VideoModel) DoStart(ctx context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
	if opts == nil {
		opts = &provider.VideoModelV3StartOptions{}
	}
	currentDate := time.Now()
	callOpts := &opts.VideoModelV3CallOptions

	if err := validateVideoOptions(callOpts.ProviderOptions); err != nil {
		return nil, err
	}
	input, err := m.buildInput(callOpts)
	if err != nil {
		return nil, err
	}

	modelID, version, hasVersion := splitReplicateModelID(m.modelID)

	predictionPath := fmt.Sprintf("/models/%s/predictions", modelID)
	if hasVersion {
		predictionPath = "/predictions"
	}

	body := map[string]interface{}{"input": input}
	if hasVersion {
		body["version"] = version
	}
	if opts.WebhookURL != "" {
		body["webhook"] = opts.WebhookURL
		body["webhook_events_filter"] = []string{"completed"}
	}

	var prediction replicatePredictionWire
	httpResp, err := m.prov.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    predictionPath,
		Body:    orderedVideoBody(body),
		Headers: callOpts.Headers,
		// TS createJsonResponseHandler(replicatePredictionSchema).
		ValidateResponse: validateVideoPrediction,
	}, &prediction)
	if err != nil {
		return nil, m.handleError(err)
	}

	op, _ := json.Marshal(replicateVideoOperation{GetURL: prediction.URLs.Get})

	return &provider.VideoModelV3OperationStartResult{
		Operation: op,
		Warnings:  []types.Warning{},
		Response: provider.VideoModelV3ResponseInfo{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   convertReplicateHeaders(httpResp.Headers),
		},
	}, nil
}

// DoStatus checks the status of an asynchronous video generation started
// with DoStart via the prediction's `urls.get` endpoint (TS
// ReplicateVideoModel#doStatus). The status URL is fetched through
// fileutil's validated-redirect poller: hops same-origin with the
// provider's configured base URL skip the generic SSRF blocklist, matching
// TS's `credentialedOrigin`/`trustedOrigin: this.config.baseURL`.
func (m *VideoModel) DoStatus(ctx context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
	if opts == nil {
		opts = &provider.VideoModelV3StatusOptions{}
	}
	currentDate := time.Now()

	var op replicateVideoOperation
	if err := jsonexact.UnmarshalPlain(opts.Operation, &op); err != nil {
		return nil, fmt.Errorf("replicate: invalid operation reference: %w", err)
	}

	downloadOpts := fileutil.TrustedOriginDownloadOptions(m.prov.baseURL(), m.prov.client.HTTPClient())
	// op.GetURL comes from a response body: only same-origin URLs get the
	// provider credentials (TS credentialedOrigin: baseURL).
	downloadOpts.Headers = m.prov.credentialedHeaders(op.GetURL, opts.Headers)

	result, err := fileutil.PollJSON(ctx, op.GetURL, downloadOpts, nil)
	if err != nil {
		return nil, m.handlePollError(ctx, err)
	}
	// TS createJsonResponseHandler(replicatePredictionSchema), over
	// response.text() (TextDecoder).
	result.Data = []byte(textdecode.UTF8(result.Data))
	if err := validateVideoPrediction(http.StatusOK, headersOf(result.Headers), result.Data); err != nil {
		return nil, err
	}
	var prediction replicatePredictionWire
	if err := jsonexact.Unmarshal(result.Data, &prediction); err != nil {
		return nil, fmt.Errorf("failed to decode status response: %w", err)
	}

	responseInfo := provider.VideoModelV3ResponseInfo{
		Timestamp: currentDate,
		ModelID:   m.modelID,
		Headers:   flattenReplicateHeaders(result.Headers),
	}

	switch prediction.Status {
	case "failed":
		errMsg := "Unknown error"
		if prediction.Error != nil {
			errMsg = *prediction.Error
		}
		return &provider.VideoModelV3OperationStatusResult{
			Status:   provider.VideoOperationStatusError,
			Error:    fmt.Sprintf("Video generation failed: %s", errMsg),
			Response: responseInfo,
		}, nil

	case "canceled":
		return &provider.VideoModelV3OperationStatusResult{
			Status:   provider.VideoOperationStatusError,
			Error:    "Video generation was canceled",
			Response: responseInfo,
		}, nil

	case "succeeded":
		if prediction.Output == nil {
			return nil, providererrors.NewVideoGenerationError("replicate", m.modelID, "No video URL in response", nil)
		}
		// TS `!prediction.output`: an empty string is also "no video URL".
		outputURL, ok := prediction.Output.(string)
		if !ok || outputURL == "" {
			return nil, providererrors.NewVideoGenerationError("replicate", m.modelID, "No video URL in response", nil)
		}

		meta := map[string]interface{}{
			"videos":       []map[string]interface{}{{"url": outputURL}},
			"predictionId": prediction.ID,
		}
		if metrics, present := replicateVideoMetrics(prediction.Metrics); present {
			meta["metrics"] = metrics
		}

		return &provider.VideoModelV3OperationStatusResult{
			Status:           provider.VideoOperationStatusCompleted,
			Videos:           []provider.VideoModelV3VideoData{{Type: "url", URL: outputURL, MediaType: "video/mp4"}},
			Warnings:         []types.Warning{},
			ProviderMetadata: map[string]interface{}{"replicate": meta},
			Response:         responseInfo,
		}, nil

	default:
		// "starting" or "processing"
		return &provider.VideoModelV3OperationStatusResult{Status: provider.VideoOperationStatusPending, Response: responseInfo}, nil
	}
}

// DoGenerate generates a video synchronously by starting the operation and
// polling DoStatus until it completes. Go's VideoModelV3 always requires
// DoGenerate (unlike TS, where ReplicateVideoModel implements only
// doStart/doStatus and the core generate-video flow polls it directly), so
// this method is the Go equivalent of that default polling behavior, built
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
			jobFailureErr = providererrors.NewVideoGenerationError("replicate", m.modelID, status.Error, nil)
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
		return nil, providererrors.NewVideoGenerationError("replicate", m.modelID, "polling failed", pollErr)
	}

	return &provider.VideoModelV3Response{
		Videos:           finalStatus.Videos,
		Warnings:         append(append([]types.Warning{}, startResult.Warnings...), finalStatus.Warnings...),
		ProviderMetadata: finalStatus.ProviderMetadata,
		Response:         finalStatus.Response,
	}, nil
}

// VideoStartStatusPollDefaults marks the model as start/status only (TS
// ReplicateVideoModel has no doGenerate), so ai.GenerateVideo drives it through
// the core start/status flow. It returns the v0.5.2 pollIntervalMs /
// pollTimeoutMs provider options (0 when unset: the core 5000 / 600000
// defaults), which TS ignores; Go keeps honoring them (v0.5.2 contract).
func (m *VideoModel) VideoStartStatusPollDefaults(providerOptions map[string]interface{}) (intervalMs, timeoutMs int) {
	opts, _ := providerutils.NormalizeOptionsJSON(providerOptions)["replicate"].(map[string]interface{})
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
		// Go-typed option values (map[string]int, a typed struct) read like
		// their JSON form, as in VideoStartStatusPollDefaults.
		if repOpts, ok := providerutils.NormalizeOptionsJSON(providerOpts)["replicate"].(map[string]interface{}); ok {
			// CoerceInt (not a bare `.(int)` assertion) because
			// providerOpts commonly arrives via encoding/json.Unmarshal
			// (a JSON config file, or a request body forwarded straight
			// into ProviderOptions), which decodes JSON numbers as
			// float64, not int.
			if interval, ok := providerutils.CoerceInt(repOpts["pollIntervalMs"]); ok {
				opts.PollIntervalMs = interval
			}
			if timeout, ok := providerutils.CoerceInt(repOpts["pollTimeoutMs"]); ok {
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
	if providererrors.IsLoadAPIKeyError(err) || providerutils.IsInvalidJSONResponse(err) {
		return err // TS throws these unwrapped
	}
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		return replicateAPIErrorText(statusErr.StatusCode, statusErr.Text(), statusErr.Headers, statusErr.Body)
	}
	// TS postJsonToApi / getFromApi let a transport failure (an abort, "Cannot
	// connect to API") propagate unchanged.
	return err
}

// handlePollError converts a fileutil poll error (a providererrors.DownloadError
// for a non-2xx HTTP response, or a validation/network error) into a
// Replicate API error where possible.
func (m *VideoModel) handlePollError(ctx context.Context, err error) error {
	var dlErr *providererrors.DownloadError
	if errwalk.AsTarget(err, &dlErr) && dlErr.Body != nil {
		// TS reads the failed body as text (TextDecoder).
		return replicateAPIErrorText(dlErr.StatusCode, dlErr.StatusText, http.Header(dlErr.Headers), []byte(textdecode.UTF8(dlErr.Body)))
	}
	// TS getFromApi handleFetchError: a network failure is the retryable
	// "Cannot connect to API" error and an abort stays as is; a URL or
	// redirect rejected by validateUrl keeps its DownloadError.
	if cause, ok := fileutil.TransportFailure(err); ok {
		return internalhttp.TransportErrorCtx(ctx, cause)
	}
	return err
}

// convertReplicateHeaders flattens net/http.Header into map[string]string
// like TS extractResponseHeaders.
func convertReplicateHeaders(h http.Header) map[string]string {
	// TS extractResponseHeaders: repeated values joined with ", ".
	if out := providerutils.ExtractHeaders(h); out != nil {
		return out
	}
	return map[string]string{}
}

// flattenReplicateHeaders flattens a fileutil.DownloadResult's headers
// (map[string][]string) the same way convertReplicateHeaders does for
// net/http.Header.
func flattenReplicateHeaders(h map[string][]string) map[string]string {
	return convertReplicateHeaders(http.Header(h))
}

// replicatePredictionWire mirrors TS replicatePredictionSchema.
type replicatePredictionWire struct {
	ID     string      `json:"id"`
	Status string      `json:"status"`
	Output interface{} `json:"output,omitempty"`
	Error  *string     `json:"error,omitempty"`
	URLs   struct {
		Get string `json:"get"`
	} `json:"urls"`
	// Metrics is the raw metrics member, read with replicateVideoMetrics.
	Metrics json.RawMessage `json:"metrics,omitempty"`
}

// headersOf converts fileutil's header map to http.Header.
func headersOf(h map[string][]string) http.Header { return http.Header(h) }

// replicateVideoMetrics is the zod output of the prediction metrics
// ({predict_time?: number | null}, undeclared keys stripped) that TS passes
// as providerMetadata.replicate.metrics: an explicit null stays null, and
// present is false when the wire has no metrics key (TS undefined).
func replicateVideoMetrics(raw json.RawMessage) (interface{}, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if string(raw) == "null" || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, true
	}
	metrics := map[string]interface{}{}
	if v, ok := fields["predict_time"]; ok {
		var f *float64
		if json.Unmarshal(v, &f) == nil {
			if f == nil {
				metrics["predict_time"] = nil
			} else {
				metrics["predict_time"] = *f
			}
		}
	}
	return metrics, true
}
