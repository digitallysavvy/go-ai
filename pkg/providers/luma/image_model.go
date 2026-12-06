package luma

import (
	"context"
	"fmt"
	stdhttp "net/http"
	"sort"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Default polling configuration (TS LumaImageModel.pollIntervalMillis /
// maxPollAttempts): 500ms interval, 120 attempts (60s total).
const (
	defaultPollIntervalMillis = 500
	defaultMaxPollAttempts    = 60000 / defaultPollIntervalMillis
)

// ImageModel implements the provider.ImageModel interface for Luma AI.
// Luma exposes an asynchronous image generation queue: DoGenerate submits a
// generation, polls its status, and downloads the resulting image.
type ImageModel struct {
	prov    *Provider
	modelID string
}

// NewImageModel creates a new Luma image generation model.
func NewImageModel(prov *Provider, modelID string) *ImageModel {
	return &ImageModel{prov: prov, modelID: modelID}
}

// SpecificationVersion returns the specification version.
func (m *ImageModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *ImageModel) Provider() string { return "luma.image" }

// ModelID returns the model ID.
func (m *ImageModel) ModelID() string { return m.modelID }

// MaxImagesPerCall returns 1 (Luma generates a single image per call,
// matching TS LumaImageModel's `readonly maxImagesPerCall = 1`).
func (m *ImageModel) MaxImagesPerCall() int { return 1 }

// SupportsFileInputs reports whether the model accepts file inputs for image
// editing. Returns nil when support is unknown for the model ID.
func (m *ImageModel) SupportsFileInputs() *bool {
	if m.modelID == "photon-1" || m.modelID == "photon-flash-1" {
		return boolPtr(true)
	}
	return nil
}

// SupportsMaskInputs reports whether the model accepts a mask input for
// inpainting. Luma's photon models do not support masks.
func (m *ImageModel) SupportsMaskInputs() *bool {
	if v := m.SupportsFileInputs(); v != nil && *v {
		return boolPtr(false)
	}
	return nil
}

func boolPtr(b bool) *bool {
	return &b
}

// DoGenerate submits a generation request, polls until it completes, and
// downloads the resulting image (TS LumaImageModel#doGenerate).
func (m *ImageModel) DoGenerate(ctx context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
	if opts == nil {
		opts = &provider.ImageGenerateOptions{}
	}

	var warnings []types.Warning
	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{
			Type: "unsupported", Feature: "seed",
			Details: "This model does not support the `seed` option.",
		})
	}
	if opts.Size != "" {
		warnings = append(warnings, types.Warning{
			Type: "unsupported", Feature: "size",
			Details: "This model does not support the `size` option. Use `aspectRatio` instead.",
		})
	}

	if err := validateLumaImageOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	lumaOpts := parseImageModelOptions(opts.ProviderOptions)

	editingOptions, err := m.getEditingOptions(opts.Files, opts.Mask, lumaOpts)
	if err != nil {
		return nil, err
	}

	// TS body literal: prompt, aspect_ratio, model, ...editingOptions,
	// ...providerRequestOptions (sorted: a Go map has no caller order; a
	// repeated key keeps its first position, as a JS spread does).
	body := jsonorder.New()
	body.Set("prompt", opts.Prompt)
	if opts.AspectRatio != "" {
		body.Set("aspect_ratio", opts.AspectRatio)
	}
	body.Set("model", m.modelID)
	for _, k := range []string{"image", "style", "character", "modify_image"} {
		if v, ok := editingOptions[k]; ok {
			body.Set(k, orderedEditingValue(k, v, opts.Files, lumaOpts))
		}
	}
	if lumaOpts != nil {
		keys := make([]string, 0, len(lumaOpts.Additional))
		for k := range lumaOpts.Additional {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			body.Set(k, lumaOpts.Additional[k])
		}
	}

	currentDate := time.Now()
	resp, err := m.prov.client.Do(ctx, internalhttp.Request{
		Method:  "POST",
		Path:    "/dream-machine/v1/generations/image",
		Body:    body,
		Headers: opts.Headers,
	})
	if err != nil {
		// TS postJsonToApi lets a transport failure propagate unchanged.
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, m.parseStatusError(resp.StatusError(resp.Body))
	}

	// TS createJsonResponseHandler(lumaGenerationResponseSchema).
	// TS createJsonResponseHandler reads response.text() (TextDecoder).
	if err := validateLumaGeneration(resp.StatusCode, resp.Headers, []byte(textdecode.UTF8(resp.Body))); err != nil {
		return nil, err
	}
	var genResp lumaGenerationResponse
	if err := jsonexact.Unmarshal([]byte(textdecode.UTF8(resp.Body)), &genResp); err != nil {
		return nil, fmt.Errorf("luma: failed to decode generation response: %w", err)
	}

	pollIntervalMillis := float64(defaultPollIntervalMillis)
	maxPollAttempts := float64(defaultMaxPollAttempts)
	if lumaOpts != nil {
		if lumaOpts.pollIntervalMillisF != nil {
			pollIntervalMillis = *lumaOpts.pollIntervalMillisF
		} else if lumaOpts.PollIntervalMillis != nil {
			pollIntervalMillis = float64(*lumaOpts.PollIntervalMillis)
		}
		if lumaOpts.maxPollAttemptsF != nil {
			maxPollAttempts = *lumaOpts.maxPollAttemptsF
		} else if lumaOpts.MaxPollAttempts != nil {
			maxPollAttempts = float64(*lumaOpts.MaxPollAttempts)
		}
	}

	imageURL, err := m.pollForImageURL(ctx, genResp.ID, opts.Headers, pollIntervalMillis, maxPollAttempts)
	if err != nil {
		return nil, err
	}

	imageData, contentType, err := m.downloadImage(ctx, imageURL)
	if err != nil {
		// TS getFromApi with createStatusCodeErrorResponseHandler.
		return nil, providerutils.StatusCodeDownloadError("luma", err)
	}

	mimeType := contentType
	if mimeType == "" || mimeType == "application/octet-stream" {
		// TS signature tables (also bmp/tiff/avif/heic); undetected bytes
		// fall through to the image/png default below, as in TS.
		mimeType = ""
		if detected, ok := fileutil.DetectMediaTypeSignature(imageData, "image"); ok {
			mimeType = detected
		}
	}
	if mimeType == "" {
		mimeType = "image/png"
	}

	return &types.ImageResult{
		Image:    imageData,
		Images:   [][]byte{imageData},
		MimeType: mimeType,
		URL:      imageURL,
		Usage:    types.ImageUsage{},
		Warnings: warnings,
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   flattenHeaders(resp.Headers),
		},
	}, nil
}

// pollForImageURL polls the generation's status endpoint until it completes,
// fails, or maxPollAttempts is exhausted (TS LumaImageModel#pollForImageUrl).
// The status URL is built from the provider's own base URL and an opaque
// generation id (never a full URL taken from a response), matching TS's
// `getFromApi({ validateUrl: false })` for this call, so no additional SSRF
// validation is required here -- only the final image download (below) needs
// it, since that URL comes from the response body.
func (m *ImageModel) pollForImageURL(ctx context.Context, generationID string, headers map[string]string, pollIntervalMillis, maxPollAttempts float64) (string, error) {
	path := "/dream-machine/v1/generations/" + providerutils.EncodePathSegment(generationID)

	for i := 0; float64(i) < maxPollAttempts; i++ {
		select {
		case <-ctx.Done():
			return "", context.Cause(ctx) // TS getFromApi rejects with the abort reason
		default:
		}

		resp, err := m.prov.client.Do(ctx, internalhttp.Request{
			Method:  "GET",
			Path:    path,
			Headers: headers,
		})
		if err != nil {
			return "", err // TS getFromApi lets a transport failure propagate unchanged
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", m.parseStatusError(resp.StatusError(resp.Body))
		}

		if err := validateLumaGeneration(resp.StatusCode, resp.Headers, []byte(textdecode.UTF8(resp.Body))); err != nil {
			return "", err
		}
		var status lumaGenerationResponse
		if err := jsonexact.Unmarshal([]byte(textdecode.UTF8(resp.Body)), &status); err != nil {
			return "", fmt.Errorf("luma: failed to parse status response: %w", err)
		}

		switch status.State {
		case "completed":
			if status.Assets == nil || status.Assets.Image == "" {
				return "", providererrors.NewInvalidResponseDataError(status, "Image generation completed but no image was found.")
			}
			return status.Assets.Image, nil
		case "failed":
			return "", providererrors.NewInvalidResponseDataError(status, "Image generation failed.")
		}

		select {
		case <-ctx.Done():
			// TS delay(pollIntervalMillis) has no signal: the next getFromApi
			// rejects with the abort reason.
			return "", context.Cause(ctx)
		case <-time.After(time.Duration(pollIntervalMillis * float64(time.Millisecond))):
		}
	}

	// TS reports the class-level default maxPollAttempts in this message
	// even when a call overrode it for the loop itself; matched here for
	// fidelity.
	return "", fmt.Errorf("Image generation timed out after %d attempts.", defaultMaxPollAttempts) //nolint:staticcheck // matches TS SDK's exact error text
}

// downloadImage downloads the generated image. imageUrl is provider-response
// data (the generation's assets.image URL), so it is validated and
// DNS-pinned exactly like every other response-supplied download URL in this
// SDK (TS getFromApi({ validateUrl: true, trustedOrigin: baseURL })).
func (m *ImageModel) downloadImage(ctx context.Context, imageURL string) ([]byte, string, error) {
	opts := fileutil.TrustedOriginDownloadOptions(m.prov.baseURL(), m.prov.client.HTTPClient().Transport)
	result, err := fileutil.DownloadWithMetadata(ctx, imageURL, opts)
	if err != nil {
		// TS getFromApi handleFetchError: a network failure is the retryable
		// "Cannot connect to API" error, an abort stays as is.
		if cause, ok := fileutil.TransportFailure(err); ok {
			return nil, "", internalhttp.TransportErrorCtx(ctx, cause)
		}
		return nil, "", err
	}
	// TS createBinaryResponseHandler: a 204 / 205 has a null body.
	if err := fileutil.EmptyBinaryBodyError("luma", result.StatusCode, stdhttp.Header(result.Headers)); err != nil {
		return nil, "", err
	}
	return result.Data, result.ContentType, nil
}

// getEditingOptions builds the reference-image request fields from Files and
// Mask, routed by ReferenceType (TS LumaImageModel#getEditingOptions). Luma
// has no mask-based inpainting and only accepts URL-based images.
func (m *ImageModel) getEditingOptions(files []provider.ImageFile, mask *provider.ImageFile, lumaOpts *ImageModelOptions) (map[string]interface{}, error) {
	options := map[string]interface{}{}

	if mask != nil {
		return nil, fmt.Errorf("Luma AI does not support mask-based image editing. " + //nolint:staticcheck // matches TS SDK's exact error text
			"Use the prompt to describe the changes you want to make, along with " +
			"`prompt.images` containing the source image URL.")
	}

	if len(files) == 0 {
		return options, nil
	}

	for _, f := range files {
		if f.Type != "url" {
			return nil, fmt.Errorf("Luma AI only supports URL-based images. " + //nolint:staticcheck // matches TS SDK's exact error text
				"Please provide image URLs using `prompt.images` with publicly accessible URLs. " +
				"Base64 and Uint8Array data are not supported.")
		}
	}

	referenceType := ReferenceTypeImage
	if lumaOpts != nil && lumaOpts.ReferenceType != nil {
		referenceType = *lumaOpts.ReferenceType
	}

	defaultWeights := map[string]float64{
		"image": 0.85, "style": 0.8, "character": 1.0, "modify_image": 1.0,
	}

	switch referenceType {
	case ReferenceTypeImage:
		if len(files) > 4 {
			return nil, fmt.Errorf("Luma AI image supports up to 4 reference images. You provided %d images.", len(files)) //nolint:staticcheck // matches TS SDK's exact error text
		}
		images := make([]map[string]interface{}, 0, len(files))
		for i, f := range files {
			weight := defaultWeights["image"]
			if cfg := lumaOpts.imageConfig(i); cfg.Weight != nil {
				weight = *cfg.Weight
			}
			images = append(images, map[string]interface{}{"url": f.URL, "weight": weight})
		}
		options["image"] = images

	case ReferenceTypeStyle:
		images := make([]map[string]interface{}, 0, len(files))
		for i, f := range files {
			weight := defaultWeights["style"]
			if cfg := lumaOpts.imageConfig(i); cfg.Weight != nil {
				weight = *cfg.Weight
			}
			images = append(images, map[string]interface{}{"url": f.URL, "weight": weight})
		}
		options["style"] = images

	case ReferenceTypeCharacter:
		identities := map[string][]string{}
		order := make([]string, 0, len(files))
		for i, f := range files {
			id := "identity0"
			if cfg := lumaOpts.imageConfig(i); cfg.ID != nil {
				id = *cfg.ID
			}
			if _, exists := identities[id]; !exists {
				order = append(order, id)
			}
			identities[id] = append(identities[id], f.URL)
		}
		// TS validates in insertion order, so the first oversized identity
		// is the one reported.
		// Object.entries(identities) lists integer-like ids first, ascending.
		order = jsonorder.JSKeyOrder(order)
		for _, id := range order {
			imgs := identities[id]
			if len(imgs) > 4 {
				return nil, fmt.Errorf("Luma AI character supports up to 4 images per identity. Identity '%s' has %d images.", id, len(imgs)) //nolint:staticcheck // matches TS SDK's exact error text
			}
		}
		character := map[string]interface{}{}
		for _, id := range order {
			character[id] = map[string]interface{}{"images": identities[id]}
		}
		options["character"] = character

	case ReferenceTypeModifyImage:
		if len(files) > 1 {
			return nil, fmt.Errorf("Luma AI modify_image only supports a single input image. You provided %d images.", len(files)) //nolint:staticcheck // matches TS SDK's exact error text
		}
		weight := defaultWeights["modify_image"]
		if cfg := lumaOpts.imageConfig(0); cfg.Weight != nil {
			weight = *cfg.Weight
		}
		options["modify_image"] = map[string]interface{}{"url": files[0].URL, "weight": weight}
	}

	return options, nil
}

// parseErrorResponse converts a Luma error envelope
// ({detail: [{msg, ...}]}) into a provider error.
func (m *ImageModel) parseErrorResponse(body []byte, statusCode int) error {
	return m.parseErrorResponseWithHeaders(body, statusCode, nil)
}

// parseErrorResponseWithHeaders is parseErrorResponse keeping the failed
// response's headers on the error (TS APICallError.responseHeaders).
func (m *ImageModel) parseErrorResponseWithHeaders(body []byte, statusCode int, headers stdhttp.Header) error {
	return m.parseStatusError(&internalhttp.HTTPStatusError{StatusCode: statusCode, Headers: headers, Body: body})
}

// parseStatusError is parseErrorResponse for the failed response's status
// error.
func (m *ImageModel) parseStatusError(cause *internalhttp.HTTPStatusError) error {
	body := cause.Body
	// TS createJsonErrorResponseHandler: a body that does not match the error
	// schema (or is empty) gives the response status text (the server's
	// reason phrase) as the message.
	msg := cause.Text()
	var data interface{}
	var errResp lumaErrorResponse
	if err := securejson.Unmarshal([]byte(textdecode.UTF8(body)), &errResp); err == nil && errResp.valid() {
		// detail[0].msg is a required string, so `?? 'Unknown error'` never
		// applies; an empty detail array makes errorToMessage throw, which
		// the handler also turns into the status text.
		msg = *errResp.Detail[0].Msg
		data = lumaErrorData(body)
	}
	perr := providererrors.NewProviderErrorFromResponse("luma", 0, "", msg, cause)
	// TS APICallError.data: the zod-parsed body when it matches
	// lumaErrorSchema (undeclared keys stripped), else undefined.
	perr.Data = data
	return perr
}

// lumaErrorData is the zod output of lumaErrorSchema for a body that
// matched it (valid): each detail entry keeps type, loc, msg, input and a
// present ctx ({expected}, or an explicit null), nothing else.
func lumaErrorData(body []byte) interface{} {
	var top struct {
		Detail []map[string]interface{} `json:"detail"`
	}
	if securejson.Unmarshal([]byte(textdecode.UTF8(body)), &top) != nil {
		return nil
	}
	detail := make([]interface{}, 0, len(top.Detail))
	for _, d := range top.Detail {
		entry := map[string]interface{}{"type": d["type"], "loc": d["loc"], "msg": d["msg"], "input": d["input"]}
		if ctx, ok := d["ctx"]; ok {
			if obj, isObj := ctx.(map[string]interface{}); isObj {
				entry["ctx"] = map[string]interface{}{"expected": obj["expected"]}
			} else {
				entry["ctx"] = nil
			}
		}
		detail = append(detail, entry)
	}
	return map[string]interface{}{"detail": detail}
}

// flattenHeaders is TS extractResponseHeaders: repeated values joined with
// ", " (providerutils.ExtractHeaders); an empty set is an empty map.
func flattenHeaders(headers map[string][]string) map[string]string {
	if out := providerutils.ExtractHeaders(stdhttp.Header(headers)); out != nil {
		return out
	}
	return map[string]string{}
}

// orderedEditingValue writes an editing option the way TS builds it:
// image / style entries and modify_image as {url, weight}, character
// identities in Object.entries order.
func orderedEditingValue(key string, v interface{}, files []provider.ImageFile, lumaOpts *ImageModelOptions) interface{} {
	urlWeight := func(m map[string]interface{}) *jsonorder.Object {
		o := jsonorder.New()
		o.Set("url", m["url"])
		o.Set("weight", m["weight"])
		return o
	}
	switch key {
	case "image", "style":
		if entries, ok := v.([]map[string]interface{}); ok {
			out := make([]interface{}, len(entries))
			for i, e := range entries {
				out[i] = urlWeight(e)
			}
			return out
		}
	case "modify_image":
		if m, ok := v.(map[string]interface{}); ok {
			return urlWeight(m)
		}
	case "character":
		character, ok := v.(map[string]interface{})
		if !ok {
			return v
		}
		var order []string
		seen := map[string]bool{}
		for i := range files {
			id := "identity0"
			if cfg := lumaOpts.imageConfig(i); cfg.ID != nil {
				id = *cfg.ID
			}
			if !seen[id] {
				seen[id] = true
				order = append(order, id)
			}
		}
		o := jsonorder.New()
		for _, id := range jsonorder.JSKeyOrder(order) {
			if entry, ok := character[id]; ok {
				o.Set(id, entry)
			}
		}
		return o
	}
	return v
}

// lumaGenerationResponse is a limited version of Luma's generation response
// schema, covering only what the implementation needs (TS
// lumaGenerationResponseSchema).
type lumaGenerationResponse struct {
	ID            string  `json:"id"`
	State         string  `json:"state"` // "queued" | "dreaming" | "completed" | "failed"
	FailureReason *string `json:"failure_reason"`
	Assets        *struct {
		Image string `json:"image"`
	} `json:"assets"`
}

// lumaErrorDetail mirrors one entry of TS lumaErrorSchema.detail: type, loc
// (string array), msg and input are all required strings, ctx is an optional
// object with a required string `expected`. Pointers distinguish absent from
// zero.
type lumaErrorDetail struct {
	Type  *string   `json:"type"`
	Loc   *[]string `json:"loc"`
	Msg   *string   `json:"msg"`
	Input *string   `json:"input"`
	Ctx   *struct {
		Expected *string `json:"expected"`
	} `json:"ctx"`
}

type lumaErrorResponse struct {
	Detail []lumaErrorDetail `json:"detail"`
}

// valid reports whether the body matches lumaErrorSchema and detail[0]
// exists.
func (r lumaErrorResponse) valid() bool {
	if len(r.Detail) == 0 {
		return false
	}
	for _, d := range r.Detail {
		if d.Type == nil || d.Loc == nil || d.Msg == nil || d.Input == nil {
			return false
		}
		if d.Ctx != nil && d.Ctx.Expected == nil {
			return false
		}
	}
	return true
}
