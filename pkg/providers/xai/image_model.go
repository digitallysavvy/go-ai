package xai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"math"
	"net/http"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ImageModel implements the provider.ImageModel interface for XAI
type ImageModel struct {
	provider *Provider
	modelID  string
}

// NewImageModel creates a new XAI image generation model
func NewImageModel(prov *Provider, modelID string) *ImageModel {
	return &ImageModel{
		provider: prov,
		modelID:  modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *ImageModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *ImageModel) Provider() string {
	return "xai.image"
}

// ModelID returns the model ID
func (m *ImageModel) ModelID() string {
	return m.modelID
}

// xaiFileInputImageModelIDs are the image models that accept reference
// images, mirroring TS fileInputModelIds.
var xaiFileInputImageModelIDs = map[string]bool{
	ModelGrokImagineImage:    true,
	ModelGrokImagineImage20:  true,
	ModelGrokImagineImagePro: true,
}

// SupportsFileInputs reports true for models that accept reference images and
// nil (unknown) for any other model ID.
func (m *ImageModel) SupportsFileInputs() *bool {
	if xaiFileInputImageModelIDs[m.modelID] {
		v := true
		return &v
	}
	return nil
}

// SupportsMaskInputs reports false for models that accept reference images
// (masks are not supported) and nil (unknown) otherwise.
func (m *ImageModel) SupportsMaskInputs() *bool {
	if xaiFileInputImageModelIDs[m.modelID] {
		v := false
		return &v
	}
	return nil
}

// MaxImagesPerCall returns the maximum number of images accepted in one request.
func (m *ImageModel) MaxImagesPerCall() int {
	return 3
}

// XAIImageProviderOptions contains provider-specific options for XAI image generation
type XAIImageProviderOptions struct {
	// AspectRatio for image generation (e.g., "16:9", "1:1", "9:16")
	AspectRatio *string `json:"aspect_ratio,omitempty"`

	// OutputFormat specifies the image format.
	// Valid values: "png", "jpeg", "b64_json".
	// Use "b64_json" to receive base64-encoded image data instead of a URL.
	OutputFormat *string `json:"output_format,omitempty"`

	// SyncMode controls synchronous vs asynchronous generation
	SyncMode *bool `json:"sync_mode,omitempty"`

	// Resolution controls the output resolution tier of the generated image.
	// Accepted values: "1k" (1024px), "1.5k", "2k" (2048px).
	// Only supported by models that accept this option (e.g., grok-imagine-image-pro).
	Resolution *string `json:"resolution,omitempty"`

	// Quality controls the output quality.
	// Valid values: "low", "medium", "high", "auto".
	Quality *string `json:"quality,omitempty"`

	// User is a unique identifier for the end user, used for abuse detection.
	User *string `json:"user,omitempty"`

	// ResponseFormat is the format in which xAI returns the generated
	// images: "url" or "b64_json" (the default). With "url" the images are
	// still downloaded, and each image's URL is returned as
	// providerMetadata.xai.images[i].url (TS cb13b44329).
	ResponseFormat *string `json:"responseFormat,omitempty"`

	// StorageOptions stores the generated images in the xAI Files API. The
	// stored file comes back as providerMetadata.xai.images[i].fileOutput, a
	// storage failure as images[i].storageError; the image is returned either
	// way.
	StorageOptions *XAIImageStorageOptions `json:"storageOptions,omitempty"`
}

// XAIImageStorageOptions requests that the generated images be stored in the
// xAI Files API (TS storageOptions of xaiImageModelOptions).
type XAIImageStorageOptions struct {
	// Filename is required and must not be empty.
	Filename string `json:"filename"`

	// ExpiresAfter is the file lifetime in seconds: an integer from 3600 to
	// 2592000.
	ExpiresAfter *int `json:"expiresAfter,omitempty"`

	// PublicURL is either a bool or an object (XAIImagePublicURLOptions or a
	// map with an "expiresAfter" key). An empty object requests a public URL
	// with the default lifetime and is sent as `public_url: {}`.
	PublicURL interface{} `json:"publicUrl,omitempty"`
}

// XAIImagePublicURLOptions is the object form of XAIImageStorageOptions.PublicURL.
type XAIImagePublicURLOptions struct {
	// ExpiresAfter is the public URL lifetime in seconds: an integer from
	// 3600 to 2592000.
	ExpiresAfter *int `json:"expiresAfter,omitempty"`
}

// XAIImageMetadata holds provider-specific metadata returned by XAI image models.
type XAIImageMetadata struct {
	// Images contains per-image metadata (e.g., revised prompts).
	Images []XAIImageItemMetadata `json:"images,omitempty"`

	// CostInUsdTicks is the cost of the image generation in USD ticks
	// (1 tick = 0.000001 USD).
	CostInUsdTicks *int64 `json:"costInUsdTicks,omitempty"`
}

// XAIImageItemMetadata holds per-image metadata from the XAI image API.
type XAIImageItemMetadata struct {
	// RevisedPrompt is the prompt that was actually used to generate the image,
	// after any safety or quality revisions applied by the model.
	RevisedPrompt *string `json:"revisedPrompt,omitempty"`

	// URL is the hosted image URL, when the response carries one.
	URL *string `json:"url,omitempty"`

	// FileOutput describes the image stored in the xAI Files API
	// (storageOptions).
	FileOutput *XAIImageFileOutput `json:"fileOutput,omitempty"`

	// StorageError is the reason xAI could not store the image; the image is
	// returned either way.
	StorageError *string `json:"storageError,omitempty"`
}

// XAIImageFileOutput is a stored image of the xAI Files API.
type XAIImageFileOutput struct {
	FileID   string `json:"fileId"`
	Filename string `json:"filename"`
	// The times are Unix seconds (a whole number is an int64, like the video
	// and Files API metadata).
	ExpiresAt          interface{} `json:"expiresAt,omitempty"`
	PublicURL          *string     `json:"publicUrl,omitempty"`
	PublicURLError     *string     `json:"publicUrlError,omitempty"`
	PublicURLExpiresAt interface{} `json:"publicUrlExpiresAt,omitempty"`
}

// DoGenerate performs image generation or editing
func (m *ImageModel) DoGenerate(ctx context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
	callCtx, cancel := imageCallContext(ctx, opts.AbortSignal)
	if cancel != nil {
		defer cancel()
	}
	warnings := []types.Warning{}

	// Extract provider options
	provOpts, err := extractImageProviderOptions(opts.ProviderOptions)
	if err != nil {
		return nil, err
	}

	// Check for unsupported options
	warnings = append(warnings, m.checkUnsupportedOptions(opts)...)

	// Determine if this is editing or generation
	hasFiles := len(opts.Files) > 0
	endpoint := "/images/generations"
	if hasFiles {
		endpoint = "/images/edits"
	}

	// Build request body
	body := m.buildRequestBody(opts, provOpts, hasFiles)
	responseTimestamp := time.Now()

	// Make API request
	var resp xaiImageResponse
	httpResp, err := m.provider.client.Do(callCtx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    endpoint,
		Body:    body,
		Headers: opts.Headers,
	})
	if err != nil {
		return nil, m.handleError(err)
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 { // TS !response.ok
		return nil, newXAIProviderErrorFrom("xai.image", httpResp.StatusError(httpResp.Body))
	}
	httpResp.Body = []byte(textdecode.UTF8(httpResp.Body)) // TS response.text(): BOM dropped, invalid UTF-8 replaced
	if err := providerutils.MediaResponseValidator("xai.image", providerutils.SchemaXAIImage)(httpResp.StatusCode, httpResp.Headers, httpResp.Body); err != nil {
		return nil, err
	}
	if err := providerutils.UnmarshalChunk(httpResp.Body, &resp); err != nil {
		return nil, providererrors.NewProviderError("xai.image", 0, "",
			fmt.Sprintf("failed to decode JSON response: %v", err), err)
	}

	// If any generated image was blocked by content moderation, the xAI API
	// still returns a 2xx response but flags the image with
	// respect_moderation: false. Surface this as an error, matching the TS
	// SDK's xai-image-model.ts behavior.
	for _, d := range resp.Data {
		if d.RespectModeration != nil && !*d.RespectModeration {
			// TS throws a plain Error (xai-image-model.ts:185-189).
			return nil, errors.New("Image generation was blocked due to a content policy violation.") //nolint:staticcheck // TS message text
		}
	}

	// TS returns an empty `images` array for an empty `data` array (core then
	// retries and throws NoImageGeneratedError), so this is not an error.
	if len(resp.Data) == 0 {
		meta := XAIImageMetadata{Images: []XAIImageItemMetadata{}}
		if resp.Usage != nil && resp.Usage.CostInUsdTicks != nil {
			meta.CostInUsdTicks = resp.Usage.CostInUsdTicks
		}
		return &types.ImageResult{
			MimeType: "image/png",
			Warnings: warnings,
			Response: &types.ResponseMetadata{
				Timestamp: responseTimestamp,
				ModelID:   m.modelID,
				Headers:   flattenHeaders(httpResp.Headers),
			},
			ProviderMetadata: map[string]interface{}{"xai": meta},
		}, nil
	}

	images, base64Images, err := m.responseImages(callCtx, resp.Data)
	if err != nil {
		return nil, err
	}

	// Build result with single image
	result := &types.ImageResult{
		Image:    images[0],
		Images:   images,
		MimeType: "image/png",
		URL:      derefString(resp.Data[0].URL),
		Usage: types.ImageUsage{
			ImageCount: len(resp.Data),
		},
		Warnings: warnings,
		Response: &types.ResponseMetadata{
			Timestamp: responseTimestamp,
			ModelID:   m.modelID,
			Headers:   flattenHeaders(httpResp.Headers),
		},
	}
	if len(base64Images) > 0 {
		result.Base64Image = base64Images[0]
		result.Base64Images = base64Images
	}

	// Always build providerMetadata with per-image array (exposes revisedPrompt).
	imagesMeta := make([]XAIImageItemMetadata, len(resp.Data))
	for i, d := range resp.Data {
		// TS `...(item.revised_prompt ? { revisedPrompt } : {})`: an empty
		// revised prompt is left out.
		if d.RevisedPrompt != nil && *d.RevisedPrompt != "" {
			imagesMeta[i] = XAIImageItemMetadata{RevisedPrompt: d.RevisedPrompt}
		}
		// TS `item.url != null`, `item.file_output != null`,
		// `item.storage_error != null`: keys are omitted when absent.
		imagesMeta[i].URL = d.URL
		imagesMeta[i].StorageError = d.StorageError
		if d.FileOutput != nil {
			fo := &XAIImageFileOutput{
				FileID: d.FileOutput.FileID, Filename: d.FileOutput.Filename,
				PublicURL: d.FileOutput.PublicURL, PublicURLError: d.FileOutput.PublicURLError,
			}
			if d.FileOutput.ExpiresAt != nil {
				fo.ExpiresAt = xaiUnixSecondsMetadataValue(*d.FileOutput.ExpiresAt)
			}
			if d.FileOutput.PublicURLExpiresAt != nil {
				fo.PublicURLExpiresAt = xaiUnixSecondsMetadataValue(*d.FileOutput.PublicURLExpiresAt)
			}
			imagesMeta[i].FileOutput = fo
		}
	}
	meta := XAIImageMetadata{Images: imagesMeta}
	if resp.Usage != nil && resp.Usage.CostInUsdTicks != nil {
		meta.CostInUsdTicks = resp.Usage.CostInUsdTicks
	}
	result.ProviderMetadata = map[string]interface{}{"xai": meta}

	return result, nil
}

func imageCallContext(ctx context.Context, abortSignal context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if abortSignal == nil {
		return ctx, nil
	}
	callCtx, cancel := context.WithCancel(ctx)
	select {
	case <-abortSignal.Done():
		cancel()
		return callCtx, cancel
	default:
	}
	stop := context.AfterFunc(abortSignal, cancel)
	return callCtx, func() {
		stop()
		cancel()
	}
}

func (m *ImageModel) responseImages(ctx context.Context, data []xaiImageData) ([][]byte, []string, error) {
	hasAllBase64 := true
	for _, image := range data {
		// TS image.b64_json != null: an empty string is base64 data.
		if image.B64JSON == nil {
			hasAllBase64 = false
			break
		}
	}

	images := make([][]byte, 0, len(data))
	if hasAllBase64 {
		base64Images := make([]string, 0, len(data))
		for _, image := range data {
			decoded, err := fileutil.ConvertBase64ToBytes(*image.B64JSON)
			if err != nil {
				return nil, nil, providererrors.NewProviderError("xai.image", 0, "",
					fmt.Sprintf("failed to decode b64_json image: %v", err), err)
			}
			images = append(images, decoded)
			base64Images = append(base64Images, *image.B64JSON)
		}
		return images, base64Images, nil
	}

	for _, image := range data {
		if derefString(image.URL) == "" {
			return nil, nil, providererrors.NewProviderError("xai.image", 0, "",
				"no image data (neither url nor b64_json) in response", nil)
		}
		imageBytes, err := m.downloadImage(ctx, *image.URL, "xai.image")
		if err != nil {
			// TS getFromApi with createStatusCodeErrorResponseHandler: an
			// HTTP failure is an APICallError with the status text; any
			// other failure (URL validation, abort) propagates unchanged,
			// and a network failure is the retryable "Cannot connect to
			// API" error (handleFetchError).
			if cause, ok := fileutil.TransportFailure(err); ok {
				return nil, nil, internalhttp.TransportErrorCtx(ctx, cause)
			}
			return nil, nil, providerutils.StatusCodeDownloadError("xai.image", err)
		}
		images = append(images, imageBytes)
	}
	return images, nil, nil
}

// flattenHeaders is TS extractResponseHeaders (repeated values joined with
// ", ", each byte decoded as one character): providerutils.ExtractHeaders.
// It kept only the first value of a repeated header.
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func flattenHeaders(headers http.Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	return providerutils.ExtractHeaders(headers)
}

// buildRequestBody constructs the API request body
func (m *ImageModel) buildRequestBody(opts *provider.ImageGenerateOptions, provOpts *XAIImageProviderOptions, hasFiles bool) map[string]interface{} {
	body := map[string]interface{}{
		"model":           m.modelID,
		"prompt":          opts.Prompt,
		"response_format": "b64_json", // The default: request base64 data directly from the API.
	}
	if provOpts.ResponseFormat != nil {
		body["response_format"] = *provOpts.ResponseFormat
	}

	if opts.N != nil {
		body["n"] = *opts.N
	}

	// Add aspect ratio (prefer standard option over provider option)
	if opts.AspectRatio != "" {
		body["aspect_ratio"] = opts.AspectRatio
	} else if provOpts.AspectRatio != nil {
		body["aspect_ratio"] = *provOpts.AspectRatio
	}

	// Add provider-specific options
	if provOpts.OutputFormat != nil {
		body["output_format"] = *provOpts.OutputFormat
	}

	if provOpts.SyncMode != nil {
		body["sync_mode"] = *provOpts.SyncMode
	}

	if provOpts.Resolution != nil {
		body["resolution"] = *provOpts.Resolution
	}

	if provOpts.Quality != nil {
		body["quality"] = *provOpts.Quality
	}

	if provOpts.User != nil {
		body["user"] = *provOpts.User
	}

	if provOpts.StorageOptions != nil {
		body["storage_options"] = imageStorageOptionsToWire(provOpts.StorageOptions)
	}

	// Add source images for editing.
	if hasFiles {
		if len(opts.Files) == 1 {
			body["image"] = map[string]interface{}{
				"url":  m.convertImageFileToDataURI(opts.Files[0]),
				"type": "image_url",
			}
		} else {
			images := make([]map[string]interface{}, 0, len(opts.Files))
			for _, f := range opts.Files {
				images = append(images, map[string]interface{}{
					"url":  m.convertImageFileToDataURI(f),
					"type": "image_url",
				})
			}
			body["images"] = images
		}
	}

	// mask is not supported by the xAI image API — omitted intentionally.

	return body
}

// convertImageFileToDataURI converts an ImageFile to a data URI
func (m *ImageModel) convertImageFileToDataURI(file provider.ImageFile) string {
	if file.Type == "url" {
		return file.URL
	}

	// Convert binary data to base64 data URL
	base64Data := base64.StdEncoding.EncodeToString(file.Data)
	mediaType := file.MediaType
	if mediaType == "" {
		mediaType = "image/png"
	}

	return fmt.Sprintf("data:%s;base64,%s", mediaType, base64Data)
}

// checkUnsupportedOptions checks for unsupported options and generates warnings
func (m *ImageModel) checkUnsupportedOptions(opts *provider.ImageGenerateOptions) []types.Warning {
	warnings := []types.Warning{}

	if opts.Size != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "size",
			Details: "This model does not support the `size` option. Use `aspectRatio` instead.",
		})
	}

	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "seed",
		})
	}

	if opts.Mask != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "mask",
		})
	}

	return warnings
}

// downloadImage downloads an image from a URL with size limits to prevent DoS
// (TS getFromApi + createBinaryResponseHandler; providerName names the
// "Response body is empty" error of a 204 / 205 reply).
func (m *ImageModel) downloadImage(ctx context.Context, url, providerName string) ([]byte, error) {
	// url comes from the response body: validated and DNS-pinned, with the
	// configured base URL origin exempt (TS getFromApi validateUrl +
	// trustedOrigin: baseURL).
	res, err := fileutil.DownloadWithMetadata(ctx, url, fileutil.TrustedOriginDownloadOptions(m.provider.config.BaseURL, m.provider.client.HTTPClient().Transport))
	if err != nil {
		return nil, err
	}
	if err := fileutil.EmptyBinaryBodyError(providerName, res.StatusCode, http.Header(res.Headers)); err != nil {
		return nil, err
	}
	return res.Data, nil
}

// extractImageProviderOptions extracts XAI-specific provider options
func extractImageProviderOptions(opts map[string]interface{}) (*XAIImageProviderOptions, error) {
	if opts == nil {
		return &XAIImageProviderOptions{}, nil
	}

	xaiOpts, ok := opts["xai"]
	if !ok || xaiOpts == nil {
		return &XAIImageProviderOptions{}, nil
	}

	// TS parseProviderOptions: a schema violation is an InvalidArgumentError
	// ("invalid xai provider options").
	invalid := func(cause error) error {
		return providererrors.NewArgumentError("providerOptions", "invalid xai provider options", cause)
	}

	// Convert to JSON and back to struct
	jsonData, err := jsonstr.StdMarshalOmittingUnsupported(xaiOpts)
	if err != nil {
		return nil, invalid(fmt.Errorf("failed to marshal provider options: %w", err))
	}

	// storageOptions is checked and decoded by parseImageStorageOptions (the
	// integer fields are read as JSON numbers, so 3600.0 is the integer 3600
	// like in JS); the rest decodes into the struct.
	var probe map[string]json.RawMessage
	var storageRaw json.RawMessage
	if json.Unmarshal(jsonData, &probe) == nil && probe != nil {
		if raw, present := probe["storageOptions"]; present {
			storageRaw = raw
			delete(probe, "storageOptions")
			if jsonData, err = json.Marshal(probe); err != nil {
				return nil, invalid(fmt.Errorf("failed to marshal provider options: %w", err))
			}
		}
	}

	var provOpts XAIImageProviderOptions
	if err := unmarshalExactKeys(jsonData, &provOpts); err != nil {
		return nil, invalid(fmt.Errorf("failed to unmarshal provider options: %w", err))
	}
	// TS xaiImageModelOptions members are .optional() (not nullish): a
	// present null is invalid.
	if storageRaw != nil && string(storageRaw) == "null" {
		return nil, invalid(fmt.Errorf("storageOptions must not be null"))
	}
	for _, key := range []string{"aspect_ratio", "output_format", "sync_mode", "resolution", "quality", "user", "responseFormat"} {
		if v, present := probe[key]; present && string(v) == "null" {
			return nil, invalid(fmt.Errorf("%s must not be null", key))
		}
	}
	if provOpts.ResponseFormat != nil && *provOpts.ResponseFormat != "url" && *provOpts.ResponseFormat != "b64_json" {
		return nil, invalid(fmt.Errorf("invalid xai image responseFormat %q: expected \"url\" or \"b64_json\"", *provOpts.ResponseFormat))
	}
	if provOpts.Resolution != nil && *provOpts.Resolution != "1k" && *provOpts.Resolution != "1.5k" && *provOpts.Resolution != "2k" {
		return nil, invalid(fmt.Errorf("invalid xai image resolution %q: expected \"1k\", \"1.5k\", or \"2k\"", *provOpts.Resolution))
	}
	if provOpts.Quality != nil {
		switch *provOpts.Quality {
		case "low", "medium", "high", "auto":
		default:
			return nil, invalid(fmt.Errorf("invalid xai image quality %q: expected \"low\", \"medium\", \"high\", or \"auto\"", *provOpts.Quality))
		}
	}
	if storageRaw != nil {
		storage, err := parseImageStorageOptions(storageRaw)
		if err != nil {
			return nil, invalid(err)
		}
		provOpts.StorageOptions = storage
	}

	return &provOpts, nil
}

// xaiImageExpiresAfterMin and xaiImageExpiresAfterMax bound every image
// expiresAfter (TS expiresAfterSchema: int, 3600 to 2592000).
const (
	xaiImageExpiresAfterMin = 3_600
	xaiImageExpiresAfterMax = 2_592_000
)

// parseImageStorageOptions checks and decodes storageOptions the way TS
// z.object({filename: string.min(1), expiresAfter: int 3600..2592000
// optional, publicUrl: boolean | object({expiresAfter optional}) optional})
// does: members are optional, not nullish; unknown members are stripped and
// names match exactly.
func parseImageStorageOptions(raw json.RawMessage) (*XAIImageStorageOptions, error) {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil || members == nil {
		return nil, errors.New("storageOptions must be an object")
	}
	var out XAIImageStorageOptions
	filenameRaw, ok := members["filename"]
	if !ok {
		return nil, errors.New("storageOptions.filename is required")
	}
	if err := json.Unmarshal(filenameRaw, &out.Filename); err != nil || string(filenameRaw) == "null" {
		return nil, errors.New("storageOptions.filename must be a string")
	}
	if out.Filename == "" {
		return nil, errors.New("storageOptions.filename must not be empty")
	}
	if v, present := members["expiresAfter"]; present {
		n, err := parseImageExpiresAfter(v, "storageOptions.expiresAfter")
		if err != nil {
			return nil, err
		}
		out.ExpiresAfter = &n
	}
	if v, present := members["publicUrl"]; present {
		var flag bool
		if json.Unmarshal(v, &flag) == nil && string(v) != "null" {
			out.PublicURL = flag
		} else {
			var obj map[string]json.RawMessage
			if json.Unmarshal(v, &obj) != nil || obj == nil {
				return nil, errors.New("storageOptions.publicUrl must be a boolean or an object")
			}
			public := XAIImagePublicURLOptions{}
			if e, present := obj["expiresAfter"]; present {
				n, err := parseImageExpiresAfter(e, "storageOptions.publicUrl.expiresAfter")
				if err != nil {
					return nil, err
				}
				public.ExpiresAfter = &n
			}
			out.PublicURL = public
		}
	}
	return &out, nil
}

// parseImageExpiresAfter reads one expiresAfter value: a JSON number that is
// an integer from 3600 to 2592000.
func parseImageExpiresAfter(raw json.RawMessage, name string) (int, error) {
	var f float64
	if string(raw) == "null" || json.Unmarshal(raw, &f) != nil {
		return 0, fmt.Errorf("%s must be an integer", name)
	}
	if f != math.Trunc(f) {
		return 0, fmt.Errorf("%s must be an integer", name)
	}
	if f < xaiImageExpiresAfterMin || f > xaiImageExpiresAfterMax {
		return 0, fmt.Errorf("%s must be between %d and %d seconds", name, xaiImageExpiresAfterMin, xaiImageExpiresAfterMax)
	}
	return int(f), nil
}

// imageStorageOptionsToWire is the request member storage_options: filename,
// expires_after and public_url (the boolean, or an object that holds
// expires_after only when set, so `publicUrl: {}` is `public_url: {}`).
func imageStorageOptionsToWire(opts *XAIImageStorageOptions) map[string]interface{} {
	wire := map[string]interface{}{"filename": opts.Filename}
	if opts.ExpiresAfter != nil {
		wire["expires_after"] = *opts.ExpiresAfter
	}
	switch v := opts.PublicURL.(type) {
	case bool:
		wire["public_url"] = v
	case XAIImagePublicURLOptions:
		obj := map[string]interface{}{}
		if v.ExpiresAfter != nil {
			obj["expires_after"] = *v.ExpiresAfter
		}
		wire["public_url"] = obj
	}
	return wire
}

// handleError converts provider errors
func (m *ImageModel) handleError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	if providererrors.IsLoadAPIKeyError(err) {
		return err // TS throws LoadAPIKeyError unwrapped
	}
	if provErr, ok := err.(*providererrors.ProviderError); ok {
		return provErr
	}
	if provErr, ok := xaiStatusError("xai.image", err); ok {
		return provErr // TS xaiFailedResponseHandler
	}
	return err // TS handleFetchError: no HTTP response, returned unchanged
}

// xaiImageResponse represents the image generation API response
type xaiImageResponse struct {
	Data  []xaiImageData `json:"data"`
	Usage *xaiImageUsage `json:"usage,omitempty"`
}

// xaiImageUsage holds top-level usage data from the image generation response.
type xaiImageUsage struct {
	CostInUsdTicks *int64 `json:"cost_in_usd_ticks,omitempty"`
}

// xaiImageData represents image data in the response
type xaiImageData struct {
	URL               *string `json:"url,omitempty"`
	B64JSON           *string `json:"b64_json,omitempty"`
	RevisedPrompt     *string `json:"revised_prompt,omitempty"`
	RespectModeration *bool   `json:"respect_moderation,omitempty"`

	// FileOutput and StorageError are set when storageOptions was sent.
	FileOutput   *xaiImageFileOutput `json:"file_output,omitempty"`
	StorageError *string             `json:"storage_error,omitempty"`
}

// xaiImageFileOutput is the stored-file member of an image response item.
type xaiImageFileOutput struct {
	FileID             string   `json:"file_id"`
	Filename           string   `json:"filename"`
	ExpiresAt          *float64 `json:"expires_at,omitempty"`
	PublicURL          *string  `json:"public_url,omitempty"`
	PublicURLError     *string  `json:"public_url_error,omitempty"`
	PublicURLExpiresAt *float64 `json:"public_url_expires_at,omitempty"`
}
