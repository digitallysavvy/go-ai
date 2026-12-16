package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// VideoModel implements the provider.VideoModelV3 interface for AI Gateway
type VideoModel struct {
	provider *Provider
	modelID  string
}

// NewVideoModel creates a new AI Gateway video model
func NewVideoModel(provider *Provider, modelID string) *VideoModel {
	return &VideoModel{
		provider: provider,
		modelID:  modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *VideoModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *VideoModel) Provider() string {
	return "gateway"
}

// ModelID returns the model ID
func (m *VideoModel) ModelID() string {
	return m.modelID
}

// MaxVideosPerCall returns the maximum videos per call
// Gateway sets a very large number to prevent client-side splitting
func (m *VideoModel) MaxVideosPerCall() *int {
	// JavaScript Number.MAX_SAFE_INTEGER, clamped so 32-bit builds compile.
	maxVideos := min(9007199254740991, math.MaxInt)
	return &maxVideos
}

// buildRequestBody builds the shared JSON request body for DoGenerate and
// DoStart from call options (TS GatewayVideoModel#buildRequestBody).
func (m *VideoModel) buildRequestBody(opts *provider.VideoModelV3CallOptions) (map[string]interface{}, error) {
	body := map[string]interface{}{}

	// TS drops an undefined prompt (image-only generation); PromptSet carries
	// the distinction between prompt: "" and an omitted prompt.
	if opts.PromptSet || opts.Prompt != "" {
		body["prompt"] = opts.Prompt
	}
	body["n"] = opts.N

	if opts.AspectRatio != "" {
		body["aspectRatio"] = opts.AspectRatio
	}

	if opts.Resolution != "" {
		body["resolution"] = opts.Resolution
	}

	if opts.Duration != nil && *opts.Duration != 0 {
		body["duration"] = *opts.Duration
	}

	if opts.FPS != nil && *opts.FPS != 0 {
		body["fps"] = *opts.FPS
	}

	if opts.Seed != nil {
		body["seed"] = *opts.Seed
	}

	if opts.GenerateAudio != nil {
		body["generateAudio"] = *opts.GenerateAudio
	}

	if opts.ProviderOptions != nil {
		if err := checkWireProviderOptions(opts.ProviderOptions); err != nil {
			return nil, err
		}
		body["providerOptions"] = gatewayWireProviderOptions(opts.ProviderOptions)
	}

	// Handle image file for image-to-video generation
	if opts.Image != nil {
		encodedImage, err := m.encodeVideoFile(opts.Image)
		if err != nil {
			return nil, fmt.Errorf("failed to encode image file: %w", err)
		}
		body["image"] = encodedImage
	}

	// TS `frameImages && ...` / `inputReferences && ...`: a present empty
	// list is sent as [].
	if opts.FrameImages != nil {
		frames := make([]map[string]interface{}, 0, len(opts.FrameImages))
		for _, frame := range opts.FrameImages {
			encodedImage, err := m.encodeVideoFile(&frame.Image)
			if err != nil {
				return nil, fmt.Errorf("failed to encode frame image: %w", err)
			}
			frames = append(frames, map[string]interface{}{
				"frameType": frame.FrameType,
				"image":     encodedImage,
			})
		}
		body["frameImages"] = frames
	}

	if opts.InputReferences != nil {
		refs := make([]interface{}, 0, len(opts.InputReferences))
		for i := range opts.InputReferences {
			encoded, err := m.encodeVideoFile(&opts.InputReferences[i])
			if err != nil {
				return nil, fmt.Errorf("failed to encode input reference: %w", err)
			}
			refs = append(refs, encoded)
		}
		body["inputReferences"] = refs
	}

	return body, nil
}

// DoGenerate generates videos based on the given options via SSE stream
func (m *VideoModel) DoGenerate(ctx context.Context, opts *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
	if opts == nil {
		opts = &provider.VideoModelV3CallOptions{}
	}
	// Build request body
	body, err := m.buildRequestBody(opts)
	if err != nil {
		return nil, err
	}

	// TS combineHeaders(config, options.headers, model headers, o11y,
	// {accept}): the SSE accept comes last and replaces a call header of
	// any case.
	headers := internalhttp.MergeHeaders(gatewayRequestHeaders(ctx, opts.Headers, m.getModelConfigHeaders()), map[string]string{"accept": "text/event-stream"})

	// Make streaming request for SSE
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/video-model",
		Body:    body,
		Headers: headers,
		// TS handles the null body of a 204 / 205 in its own handler.
		KeepNullBody: true,
	})
	if err != nil {
		return nil, m.handleErrorWithContext(ctx, err)
	}
	defer httpResp.Body.Close() //nolint:errcheck

	// TS `response.body == null`: fetch gives a 204 / 205 a null body, and
	// the handler throws the APICallError "SSE response body is empty"
	// (statusCode, no headers or body), which asGatewayError converts.
	if httpResp.StatusCode == http.StatusNoContent || httpResp.StatusCode == http.StatusResetContent {
		return nil, m.handleErrorWithContext(ctx, m.sseAPICallError(ctx, httpResp.StatusCode, "SSE response body is empty", nil, "", nil))
	}

	// Read and parse the SSE stream
	result, err := m.readSSEVideoResponse(ctx, httpResp.StatusCode, httpResp.Body)
	if err != nil {
		return nil, m.handleErrorWithContext(ctx, err)
	}

	// TS Object.fromEntries([...response.headers]): a repeated header joins
	// its values with ", " (fetch Headers), as DoStart and DoStatus report.
	result.Response = provider.VideoModelV3ResponseInfo{
		Timestamp: time.Now(),
		ModelID:   m.modelID,
		Headers:   flattenHeaders(httpResp.Header),
	}

	return result, nil
}

// HandleWebhookOption signals that the Gateway natively supports webhooks for
// the start/status flow: the Gateway notifies the caller's URL on completion
// (DoStart maps it to the `callbackUrl` wire field), so the factory's URL and
// `received` pass straight through (TS GatewayVideoModel#handleWebhookOption).
func (m *VideoModel) HandleWebhookOption(ctx context.Context, factory provider.VideoWebhookFactory) (string, provider.VideoWebhookReceived, error) {
	url, received, err := factory(ctx)
	if err != nil {
		return "", nil, err
	}
	return url, received, nil
}

// DoStart starts an asynchronous video generation via the Gateway's
// /video-model/start endpoint and returns an opaque operation reference.
func (m *VideoModel) DoStart(ctx context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
	if opts == nil {
		opts = &provider.VideoModelV3StartOptions{}
	}
	body, err := m.buildRequestBody(&opts.VideoModelV3CallOptions)
	if err != nil {
		return nil, err
	}
	// The spec option is webhookUrl; the Gateway's wire contract for a
	// completion webhook is callbackUrl.
	if opts.WebhookURL != "" {
		body["callbackUrl"] = opts.WebhookURL
	}

	headers := gatewayRequestHeaders(ctx, opts.Headers, m.getModelConfigHeaders())

	var response gatewayVideoStartResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator("gateway", providerutils.SchemaGatewayVideoStart),
		Method:           http.MethodPost,
		Path:             "/video-model/start",
		Body:             body,
		Headers:          headers,
	}, &response)
	if err != nil {
		return nil, m.handleErrorWithContext(ctx, err)
	}

	return &provider.VideoModelV3OperationStartResult{
		Operation:        response.Operation,
		Warnings:         convertWarningData(response.Warnings),
		ProviderMetadata: response.ProviderMetadata,
		Response: provider.VideoModelV3ResponseInfo{
			Timestamp: time.Now(),
			ModelID:   m.modelID,
			Headers:   flattenHeaders(httpResp.Headers),
		},
	}, nil
}

// DoStatus checks the status of an asynchronous video generation started
// with DoStart via the Gateway's /video-model/status endpoint.
func (m *VideoModel) DoStatus(ctx context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
	if opts == nil {
		opts = &provider.VideoModelV3StatusOptions{}
	}
	headers := gatewayRequestHeaders(ctx, opts.Headers, m.getModelConfigHeaders())

	var response gatewayVideoStatusResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator("gateway", providerutils.SchemaGatewayVideoStatus),
		Method:           http.MethodPost,
		Path:             "/video-model/status",
		Body:             map[string]interface{}{"operation": opts.Operation},
		Headers:          headers,
	}, &response)
	if err != nil {
		return nil, m.handleErrorWithContext(ctx, err)
	}

	responseInfo := provider.VideoModelV3ResponseInfo{
		Timestamp: time.Now(),
		ModelID:   m.modelID,
		Headers:   flattenHeaders(httpResp.Headers),
	}

	switch response.Status {
	case "completed":
		videos := make([]provider.VideoModelV3VideoData, 0, len(response.Videos))
		for _, v := range response.Videos {
			videos = append(videos, provider.VideoModelV3VideoData{
				Type:      v.Type,
				URL:       v.URL,
				Data:      v.Data,
				MediaType: v.MediaType,
			})
		}
		return &provider.VideoModelV3OperationStatusResult{
			Status:           provider.VideoOperationStatusCompleted,
			Videos:           videos,
			Warnings:         convertWarningData(response.Warnings),
			ProviderMetadata: response.ProviderMetadata,
			Response:         responseInfo,
		}, nil

	case "error":
		return &provider.VideoModelV3OperationStatusResult{
			Status:           provider.VideoOperationStatusError,
			Error:            response.Error,
			ProviderMetadata: response.ProviderMetadata,
			Response:         responseInfo,
		}, nil

	case "cancelled":
		// The Gateway reports cooperative cancellation as its own terminal
		// status; the v4 operation union has no cancelled state, so surface
		// it as a terminal error rather than polling forever.
		return &provider.VideoModelV3OperationStatusResult{
			Status:           provider.VideoOperationStatusError,
			Error:            "Video generation was cancelled.",
			ProviderMetadata: response.ProviderMetadata,
			Response:         responseInfo,
		}, nil

	default:
		return &provider.VideoModelV3OperationStatusResult{
			Status:           provider.VideoOperationStatusPending,
			Warnings:         convertWarningData(response.Warnings),
			ProviderMetadata: response.ProviderMetadata,
			Response:         responseInfo,
		}, nil
	}
}

// gatewayVideoStartResponse is the JSON body returned by /video-model/start.
type gatewayVideoStartResponse struct {
	Operation        json.RawMessage        `json:"operation"`
	Warnings         []warningData          `json:"warnings,omitempty"`
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`
}

// gatewayVideoStatusResponse is the JSON body returned by /video-model/status.
type gatewayVideoStatusResponse struct {
	Status           string                 `json:"status"`
	Videos           []videoData            `json:"videos,omitempty"`
	Warnings         []warningData          `json:"warnings,omitempty"`
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`
	Error            string                 `json:"error,omitempty"`
}

func convertWarningData(warnings []warningData) []types.Warning {
	out := make([]types.Warning, 0, len(warnings))
	for _, w := range warnings {
		out = append(out, types.Warning{
			Type:    w.Type,
			Feature: w.Feature,
			Setting: w.Setting,
			Details: w.Details,
			Message: w.Message,
		})
	}
	return warningsOrEmpty(out)
}

// SSEVideoEvent represents a result or error event in the gateway video SSE stream.
type SSEVideoEvent struct {
	Type string `json:"type"`

	// Heartbeat fields (type="heartbeat")
	Timestamp *int64 `json:"timestamp,omitempty"`

	// Progress fields (type="progress")
	Percent *int `json:"percent,omitempty"`

	// Result fields (type="result") — the current gateway SSE completion format
	Videos           []videoData            `json:"videos,omitempty"`
	Warnings         []warningData          `json:"warnings,omitempty"`
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`

	// Error fields (type="error")
	Message    string      `json:"message,omitempty"`
	ErrorType  string      `json:"errorType,omitempty"`
	StatusCode *int        `json:"statusCode,omitempty"`
	Param      interface{} `json:"param,omitempty"`
}

// newVideoSSEParser creates the parser of the video stream with TS
// parseJsonEventStream's maxEventSize MAX_RESULT_EVENT_SIZE
// (gateway-video-model.ts, aa7cb79b9c): 512 * 1024 * 1024 characters. The
// result event carries every generated video, which can be base64 encoded, so
// it can be far larger than the default maximum event size (64 MiB).
func newVideoSSEParser(r io.Reader) *streaming.SSEParser {
	return streaming.NewSSEParserWithOptions(r, streaming.WithMaxEventSize(streaming.LargeEventMaxSize))
}

// readSSEVideoResponse reads the first data event from an SSE stream.
// Like the TypeScript SDK parser, only result and error events are accepted.
// Context cancellation is checked on each iteration to stop reading immediately.
// status is the response status TS reports on the stream's APICallErrors.
func (m *VideoModel) readSSEVideoResponse(ctx context.Context, status int, body io.Reader) (*provider.VideoModelV3Response, error) {
	// The shared SSEParser is TS parseJsonEventStream's EventSourceParserStream:
	// an event is its data lines joined once a blank line ends it, and the
	// '[DONE]' event is skipped.
	parser := newVideoSSEParser(body)

	for {
		// Check for context cancellation before processing each event
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		sseEvent, err := parser.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			// The parser stopped due to context cancellation or a read error
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			default:
			}
			return nil, fmt.Errorf("SSE stream read error: %w", err)
		}
		if sseEvent.Data == "[DONE]" {
			continue
		}
		data := sseEvent.Data

		// TS parseJsonEventStream validates each event against
		// gatewayVideoEventSchema; a malformed event (bad JSON, unknown
		// type such as a heartbeat, a missing field) is an APICallError
		// "Failed to parse video SSE event".
		if bad := providerutils.MediaSchemaParser(providerutils.SchemaGatewayVideoEvent)(http.StatusOK, nil, []byte(data)); bad != nil {
			return nil, m.sseAPICallError(ctx, status, "Failed to parse video SSE event", nil, "", bad)
		}
		var event SSEVideoEvent
		if err := jsonexact.Unmarshal([]byte(data), &event); err != nil {
			return nil, m.sseAPICallError(ctx, status, "Failed to parse video SSE event", nil, "", err)
		}

		if event.Type == "error" {
			// TS throws an APICallError carrying data.error {message, type,
			// param}, which asGatewayError turns into the typed gateway error.
			statusCode := 0
			if event.StatusCode != nil {
				statusCode = *event.StatusCode
			}
			errBody, _ := jsonstr.Marshal(map[string]interface{}{
				"error": map[string]interface{}{"message": event.Message, "type": event.ErrorType, "param": event.Param},
			})
			// TS responseBody: JSON.stringify(event), the parsed error event
			// in its schema's key order.
			return nil, m.sseAPICallError(ctx, statusCode, event.Message, errBody, gatewayVideoErrorEventText([]byte(data), event), nil, event.ErrorType)
		}
		return m.buildResponseFromSSEEvent(&event)
	}

	// Stream ended without a result or error event
	return nil, m.sseAPICallError(ctx, status, "SSE stream ended without a data event", nil, "", nil)
}

// sseAPICallError converts a failure of the video SSE stream the way TS
// asGatewayError converts the APICallError its successfulResponseHandler
// throws: the error's data (or `{}` when it has none) is read as a gateway
// error response, so an error event becomes the typed gateway error for its
// errorType and anything malformed becomes a GatewayResponseError with the
// HTTP status of the stream.
//
// body is the error's data ({error: {message, type, param}}); responseBody,
// when not empty, is the APICallError responseBody (TS JSON.stringify of
// the error event), else body.
func (m *VideoModel) sseAPICallError(ctx context.Context, statusCode int, message string, body []byte, responseBody string, cause error, errorType ...string) error {
	authMethod := m.provider.requestAuthMethod(ctx)
	apiErr := &providererrors.ProviderError{Provider: "gateway", StatusCode: statusCode, Message: message}
	if len(errorType) > 0 {
		apiErr.ErrorCode = errorType[0]
	}
	if len(body) > 0 {
		apiErr.ResponseBody = string(body)
		apiErr.Data = gatewayErrorData(body)
	}
	if responseBody != "" {
		apiErr.ResponseBody = responseBody
	}
	if cause != nil {
		apiErr.Cause = cause
	}
	if body == nil {
		body = []byte("{}")
	}
	return gatewayerrors.CreateGatewayErrorFromResponse(body, statusCode, "Gateway request failed", apiErr, authMethod)
}

// buildResponseFromSSEEvent converts a result SSEVideoEvent into a VideoModelV3Response.
func (m *VideoModel) buildResponseFromSSEEvent(event *SSEVideoEvent) (*provider.VideoModelV3Response, error) {
	result := &provider.VideoModelV3Response{
		Videos:           make([]provider.VideoModelV3VideoData, 0, len(event.Videos)),
		Warnings:         make([]types.Warning, 0, len(event.Warnings)),
		ProviderMetadata: event.ProviderMetadata,
	}

	for _, video := range event.Videos {
		result.Videos = append(result.Videos, provider.VideoModelV3VideoData{
			Type:      video.Type,
			URL:       video.URL,
			Data:      video.Data,
			MediaType: video.MediaType,
		})
	}

	result.Warnings = convertWarningData(event.Warnings)

	return result, nil
}

// videoData represents video data in the API response
type videoData struct {
	Type      string `json:"type"` // "url" or "base64"
	URL       string `json:"url,omitempty"`
	Data      string `json:"data,omitempty"`
	MediaType string `json:"mediaType"`
}

// warningData represents a warning in the API response
type warningData struct {
	Type    string `json:"type"`
	Message string `json:"message,omitempty"`
	Feature string `json:"feature,omitempty"`
	Setting string `json:"setting,omitempty"`
	Details string `json:"details,omitempty"`
}

// encodeVideoFile encodes a video file for transmission.
// URL-type files are sent as-is as a full object {type, url}.
// Binary file data is base64-encoded; the rest of the object is preserved.
func (m *VideoModel) encodeVideoFile(file *provider.VideoModelV3File) (interface{}, error) {
	if file.Type == "url" {
		result := map[string]interface{}{
			"type": "url",
			"url":  file.URL,
		}
		if file.MediaType != "" {
			result["mediaType"] = file.MediaType
		}
		addVideoFileProviderOptions(result, file.ProviderOptions)
		return result, nil
	}

	if file.Type == "file" && file.Data != nil {
		encoded := base64.StdEncoding.EncodeToString(file.Data)
		result := map[string]interface{}{
			"type": "file",
			"data": encoded,
		}
		if file.MediaType != "" {
			result["mediaType"] = file.MediaType
		}
		addVideoFileProviderOptions(result, file.ProviderOptions)
		return result, nil
	}

	return nil, fmt.Errorf("invalid video file: must have either URL or binary data")
}

// addVideoFileProviderOptions copies file.ProviderOptions into the encoded
// wire body, mirroring TS maybeEncodeVideoFile's `{...file, data: ...}`
// spread, which preserves providerOptions (and any other keys) on the
// original file object instead of dropping them.
func addVideoFileProviderOptions(result map[string]interface{}, providerOptions map[string]interface{}) {
	providerOptions = gatewayWireProviderOptions(providerOptions)
	if providerOptions != nil {
		result["providerOptions"] = providerOptions
	}
}

// getModelConfigHeaders returns headers specific to the gateway model configuration
func (m *VideoModel) getModelConfigHeaders() map[string]string {
	return map[string]string{
		"ai-video-model-specification-version": "4",
		"ai-model-id":                          m.modelID,
	}
}

func (m *VideoModel) handleErrorWithContext(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	// Caller cancellation is not a gateway failure (TS 9ca8bcf731).
	if isGatewayCallerCancellation(ctx, err) {
		return err
	}

	// Check if it's a timeout error and convert to GatewayTimeoutError
	if gatewayerrors.IsTimeoutError(err) {
		return gatewayerrors.ConvertToGatewayTimeoutError(err, "gateway")
	}

	if ge, ok := gatewayErrorIn(err); ok {
		return ge
	}

	// Check if it's already a provider error
	if providererrors.IsProviderError(err) {
		return err
	}

	var httpStatusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &httpStatusErr) {
		return m.provider.gatewayAPIErrorWithContext(ctx, httpStatusErr.Response())
	}

	return m.provider.gatewayUnknownError(err)
}

// gatewayVideoErrorEventText is TS JSON.stringify(event) for a parsed video
// SSE error event: the keys of gatewayVideoEventSchema's error variant in
// schema order (type, message, errorType, statusCode, param), param as
// received (left out when absent).
func gatewayVideoErrorEventText(data []byte, event SSEVideoEvent) string {
	out := jsonorder.New()
	out.Set("type", "error")
	out.Set("message", event.Message)
	out.Set("errorType", event.ErrorType)
	parsed, _ := jsonorder.Parse(data)
	if obj, ok := parsed.(*jsonorder.Object); ok {
		if v, ok := obj.Get("statusCode"); ok {
			out.Set("statusCode", v)
		}
		if v, ok := obj.Get("param"); ok {
			out.Set("param", v)
		}
	}
	return jsonorder.Stringify(out)
}
