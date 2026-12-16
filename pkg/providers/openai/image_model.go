package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// ImageModel implements the provider.ImageModel interface for OpenAI DALL-E
type ImageModel struct {
	provider *Provider
	modelID  string
}

// OpenAIImageModelOptions contains OpenAI image-generation specific options.
type OpenAIImageModelOptions struct {
	Quality           string `json:"quality,omitempty"`
	Size              string `json:"size,omitempty"`
	Style             string `json:"style,omitempty"`
	Background        string `json:"background,omitempty"`
	Moderation        string `json:"moderation,omitempty"`
	OutputFormat      string `json:"outputFormat,omitempty"`
	OutputCompression *int   `json:"outputCompression,omitempty"`
	InputFidelity     string `json:"inputFidelity,omitempty"`
	User              string `json:"user,omitempty"`

	// Complexity is how much detail the model puts into the image: "low",
	// "medium" or "high" (GPT Image 2.6; TS 6549344e0a).
	Complexity string `json:"complexity,omitempty"`
	// SafetyIdentifier is a stable end-user identifier (at most 128
	// characters) for abuse detection.
	SafetyIdentifier string `json:"safetyIdentifier,omitempty"`
	// FrameCount is the number of frames (2-64) of an animated GIF
	// (OutputFormat "gif", generation only).
	FrameCount *int `json:"frameCount,omitempty"`
	// FrameDurationMs is the duration of each GIF frame in milliseconds
	// (20-2000, generation only).
	FrameDurationMs *int `json:"frameDurationMs,omitempty"`
	// Markup is a transparent PNG overlaid on the first input image to mark
	// the regions to change, as an HTTPS URL or a base64 data URL (edits
	// only; cannot be combined with a mask).
	Markup string `json:"markup,omitempty"`
}

// OpenAIImageProviderOptions is kept as an alias for backward compatibility.
type OpenAIImageProviderOptions = OpenAIImageModelOptions

// NewImageModel creates a new OpenAI image generation model
func NewImageModel(provider *Provider, modelID string) *ImageModel {
	return &ImageModel{
		provider: provider,
		modelID:  modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *ImageModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *ImageModel) Provider() string {
	return m.provider.Name() + ".image"
}

// ModelID returns the model ID
func (m *ImageModel) ModelID() string {
	return m.modelID
}

// openaiFileInputSupportedModels lists OpenAI image model IDs known to
// accept file inputs for image editing (TS
// OpenAIImageModel#supportsFileInputs).
var openaiFileInputSupportedModels = map[string]bool{
	"dall-e-2":                          true,
	"gpt-image-1":                       true,
	"gpt-image-1-mini":                  true,
	"gpt-image-1.5":                     true,
	"gpt-image-2":                       true,
	"gpt-image-2.5-flare":               true,
	"gpt-image-2.5-flare-2026-09-08":    true,
	"gpt-image-2.5-sunburst":            true,
	"gpt-image-2.5-sunburst-2026-09-08": true,
	"gpt-image-2.6-flare":               true,
	"gpt-image-2.6-sunburst":            true,
	"chatgpt-image-latest":              true,
}

// openaiModelMaxImagesPerCall mirrors TS modelMaxImagesPerCall.
var openaiModelMaxImagesPerCall = map[string]int{
	"dall-e-3":                          1,
	"dall-e-2":                          10,
	"gpt-image-1":                       10,
	"gpt-image-1-mini":                  10,
	"gpt-image-1.5":                     10,
	"gpt-image-2":                       10,
	"gpt-image-2.5-flare":               10,
	"gpt-image-2.5-flare-2026-09-08":    10,
	"gpt-image-2.5-sunburst":            10,
	"gpt-image-2.5-sunburst-2026-09-08": 10,
	"gpt-image-2.6-flare":               10,
	"gpt-image-2.6-sunburst":            10,
	"chatgpt-image-latest":              10,
}

// ImageMaxImagesPerCall returns the per-call image limit for an OpenAI image
// model ID (TS getMaxImagesPerCall): known IDs per the table, any other
// gpt-image-* ID 10, everything else 1.
func ImageMaxImagesPerCall(modelID string) int {
	if n, ok := openaiModelMaxImagesPerCall[modelID]; ok {
		return n
	}
	if strings.HasPrefix(modelID, "gpt-image-") {
		return 10
	}
	return 1
}

// MaxImagesPerCall returns the number of images the model can generate in a
// single call (TS OpenAIImageModel#maxImagesPerCall).
func (m *ImageModel) MaxImagesPerCall() int {
	if m.provider.config.OpenAICompatible {
		// TS OpenAICompatibleImageModel#maxImagesPerCall is a constant 10.
		return 10
	}
	return ImageMaxImagesPerCall(m.modelID)
}

// SupportsFileInputs reports whether the model accepts file inputs for image
// editing. Returns nil when support is unknown for the model ID.
func (m *ImageModel) SupportsFileInputs() *bool {
	if m.provider.config.OpenAICompatible {
		// TS OpenAICompatibleImageModel#supportsFileInputs is undefined.
		return nil
	}
	if openaiFileInputSupportedModels[m.modelID] {
		return boolPtr(true)
	}
	if m.modelID == "dall-e-3" {
		return boolPtr(false)
	}
	return nil
}

// SupportsMaskInputs mirrors SupportsFileInputs (TS returns the same value
// for both capabilities).
func (m *ImageModel) SupportsMaskInputs() *bool {
	return m.SupportsFileInputs()
}

func boolPtr(b bool) *bool {
	return &b
}

// DoGenerate performs image generation
func (m *ImageModel) DoGenerate(ctx context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
	if opts != nil {
		if err := m.provider.checkOptionCycle(opts.ProviderOptions, "openai"); err != nil {
			return nil, err
		}
	}
	if opts == nil {
		opts = &provider.ImageGenerateOptions{}
	}
	if m.provider.config.OpenAICompatible {
		return m.doCompat(ctx, opts)
	}
	if len(opts.Files) > 0 {
		if err := validateOpenAIImageProviderOptions(opts.ProviderOptions, true); err != nil {
			return nil, err
		}
		markup, err := openAIImageMarkup(opts)
		if err != nil {
			return nil, err
		}
		return m.doEdit(ctx, opts, markup)
	}

	if err := validateOpenAIImageProviderOptions(opts.ProviderOptions, false); err != nil {
		return nil, err
	}
	reqBody := m.buildRequestBody(opts)
	var response openaiImageResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaOpenAIImage),
		Method:           http.MethodPost,
		Path:             "/images/generations",
		Query:            m.provider.query(m.provider.config.ImageQuery),
		Body:             reqBody,
		Headers:          opts.Headers,
	}, &response)
	if err != nil {
		if cause, ok := internalhttp.FetchRejectionCause(err); ok {
			return nil, cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
		}
		if noResp, ok := internalhttp.NoResponseError(err); ok {
			return nil, noResp // TS handleFetchError: an abort or timeout is returned unchanged
		}
		if providererrors.IsLoadAPIKeyError(err) {
			return nil, err // TS throws LoadAPIKeyError unwrapped
		}
		if pe, ok := m.provider.apiError(m.Provider(), err); ok {
			return nil, pe // TS openaiFailedResponseHandler / defaultOpenAICompatibleErrorStructure
		}
		return nil, providererrors.NewProviderError(m.Provider(), 0, "", err.Error(), err)
	}
	result, err := m.convertResponse(response)
	if err != nil {
		return nil, err
	}
	result.Warnings = imageWarnings(opts)
	result.Response = &types.ResponseMetadata{Timestamp: time.Now(), ModelID: m.modelID, Headers: providerutils.ExtractHeaders(httpResp.Headers)}
	return result, nil
}

// defaultResponseFormatPrefixes lists model ID prefixes that have their own
// default response format and should not receive an explicit "response_format"
// override. Setting response_format: "b64_json" on these models causes errors
// because they use a different default format (#12838).
var defaultResponseFormatPrefixes = []string{
	"chatgpt-image-",
	"gpt-image-",
}

// hasDefaultResponseFormat returns true when the model has its own built-in
// response format and must not be sent an explicit response_format field.
func hasDefaultResponseFormat(modelID string) bool {
	for _, prefix := range defaultResponseFormatPrefixes {
		if len(modelID) >= len(prefix) && modelID[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

func (m *ImageModel) buildRequestBody(opts *provider.ImageGenerateOptions) map[string]interface{} {
	openaiOpts := extractOpenAIImageProviderOptions(opts.ProviderOptions)
	body := map[string]interface{}{
		"model":  m.modelID,
		"prompt": opts.Prompt,
	}

	// Only set response_format for models that don't have a built-in default.
	// chatgpt-image and gpt-image-1 variants manage their own format (#12838).
	if !hasDefaultResponseFormat(m.modelID) {
		body["response_format"] = "b64_json"
	}
	if opts.N != nil {
		body["n"] = *opts.N
	}
	if size := firstNonEmpty(openaiOpts.Size, opts.Size); size != "" {
		body["size"] = size
	}
	if quality := firstNonEmpty(openaiOpts.Quality, opts.Quality); quality != "" {
		body["quality"] = quality
	}
	if style := firstNonEmpty(openaiOpts.Style, opts.Style); style != "" {
		body["style"] = style
	}
	if openaiOpts.Background != "" {
		body["background"] = openaiOpts.Background
	}
	if openaiOpts.Moderation != "" {
		body["moderation"] = openaiOpts.Moderation
	}
	if openaiOpts.OutputFormat != "" {
		body["output_format"] = openaiOpts.OutputFormat
	}
	if openaiOpts.OutputCompression != nil {
		body["output_compression"] = *openaiOpts.OutputCompression
	}
	// TS 6549344e0a: GPT Image 2.6 options.
	if openaiOpts.Complexity != "" {
		body["complexity"] = openaiOpts.Complexity
	}
	if openaiOpts.FrameCount != nil {
		body["frame_count"] = *openaiOpts.FrameCount
	}
	if openaiOpts.FrameDurationMs != nil {
		body["frame_duration_ms"] = *openaiOpts.FrameDurationMs
	}
	if openaiOpts.User != "" {
		body["user"] = openaiOpts.User
	}
	if openaiOpts.SafetyIdentifier != "" {
		body["safety_identifier"] = openaiOpts.SafetyIdentifier
	}
	return body
}

// openAIImageMarkupInput is the edit markup image: inline bytes from a base64
// data URL, or an URL to download (TS markupToBlob).
type openAIImageMarkupInput struct {
	set       bool
	url       string
	data      []byte
	mediaType string
}

var openAIImageMarkupDataURL = regexp.MustCompile(`(?s)^data:([^;,]*)(;base64)?,(.*)$`)

// openAIImageMarkup checks providerOptions.openai.markup before the request:
// it cannot be combined with a mask, and a data URL must be base64 encoded
// (TS 6549344e0a).
func openAIImageMarkup(opts *provider.ImageGenerateOptions) (openAIImageMarkupInput, error) {
	raw, _ := providerutils.NormalizeProviderOptionsObject(opts.ProviderOptions["openai"])
	markup, isString := raw["markup"].(string)
	if !isString {
		if typed := extractOpenAIImageProviderOptions(opts.ProviderOptions); typed.Markup != "" {
			markup, isString = typed.Markup, true
		}
	}
	if !isString {
		return openAIImageMarkupInput{}, nil
	}
	if opts.Mask != nil {
		return openAIImageMarkupInput{}, providererrors.NewArgumentError("providerOptions.openai.markup", "`markup` cannot be combined with `mask`.", nil)
	}
	m := openAIImageMarkupDataURL.FindStringSubmatch(markup)
	if m == nil {
		return openAIImageMarkupInput{set: true, url: markup}, nil
	}
	if m[2] == "" {
		return openAIImageMarkupInput{}, providererrors.NewArgumentError("providerOptions.openai.markup", "`markup` data URLs must be base64 encoded.", nil)
	}
	data, err := fileutil.ConvertBase64ToBytes(m[3])
	if err != nil {
		return openAIImageMarkupInput{}, err
	}
	mediaType := m[1]
	if mediaType == "" {
		mediaType = "image/png"
	}
	return openAIImageMarkupInput{set: true, data: data, mediaType: mediaType}, nil
}

func (m *ImageModel) doEdit(ctx context.Context, opts *provider.ImageGenerateOptions, markup openAIImageMarkupInput) (*types.ImageResult, error) {
	// TS resolves config.headers before it downloads the inputs.
	client, err := m.provider.resolvedClient(ctx)
	if err != nil {
		return nil, err
	}
	opts, err = prefetchOpenAIImageInputs(ctx, opts)
	if err != nil {
		return nil, err
	}
	if markup.url != "" {
		// TS awaits markupToBlob (downloadBlob) before the request.
		res, err := fileutil.DownloadWithMetadata(ctx, markup.url, fileutil.NoTimeoutDownloadOptions())
		if err != nil {
			return nil, err
		}
		markup = openAIImageMarkupInput{set: true, data: res.Data, mediaType: res.ContentType}
	}
	body, contentType, err := m.buildEditMultipartBody(ctx, opts, markup)
	if err != nil {
		return nil, err
	}

	var response openaiImageResponse
	httpResp, err := client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaOpenAIImage),
		Method:           http.MethodPost,
		Path:             "/images/edits",
		Query:            m.provider.query(m.provider.config.ImageQuery),
		Headers:          internalhttp.MergeHeaders(opts.Headers, map[string]string{"Content-Type": contentType}),
		Body:             body,
	}, &response)
	if err != nil {
		if cause, ok := internalhttp.FetchRejectionCause(err); ok {
			return nil, cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
		}
		if noResp, ok := internalhttp.NoResponseError(err); ok {
			return nil, noResp // TS handleFetchError: an abort or timeout is returned unchanged
		}
		if providererrors.IsLoadAPIKeyError(err) {
			return nil, err // TS throws LoadAPIKeyError unwrapped
		}
		if pe, ok := m.provider.apiError(m.Provider(), err); ok {
			return nil, pe // TS openaiFailedResponseHandler / defaultOpenAICompatibleErrorStructure
		}
		return nil, providererrors.NewProviderError(m.Provider(), 0, "", err.Error(), err)
	}
	result, err := m.convertResponse(response)
	if err != nil {
		return nil, err
	}
	result.Warnings = imageWarnings(opts)
	result.Response = &types.ResponseMetadata{Timestamp: time.Now(), ModelID: m.modelID, Headers: providerutils.ExtractHeaders(httpResp.Headers)}
	return result, nil
}

func (m *ImageModel) buildEditMultipartBody(ctx context.Context, opts *provider.ImageGenerateOptions, markup ...openAIImageMarkupInput) (io.Reader, string, error) {
	openaiOpts := extractOpenAIImageProviderOptions(opts.ProviderOptions)
	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)

	go func() {
		err := func() error {
			field := func(key, value string) error {
				if value == "" {
					return nil
				}
				return providerutils.WriteFormDataField(writer, key, value)
			}
			// TS 5f9bb8eea4 / 6549344e0a convertToFormData order: model,
			// prompt, image, mask, markup, n, size, quality, background,
			// output_format, output_compression, complexity, input_fidelity,
			// moderation, user, safety_identifier.
			if err := providerutils.WriteFormDataField(writer, "model", m.modelID); err != nil {
				return err
			}
			if err := field("prompt", opts.Prompt); err != nil {
				return err
			}
			imageField := "image"
			if len(opts.Files) > 1 {
				imageField = "image[]"
			}
			for i, file := range opts.Files {
				if err := m.writeImageFilePart(ctx, writer, imageField, fmt.Sprintf("image-%d%s", i, imageExtension(file.MediaType)), file); err != nil {
					return err
				}
			}
			if opts.Mask != nil {
				if err := m.writeImageFilePart(ctx, writer, "mask", "mask"+imageExtension(opts.Mask.MediaType), *opts.Mask); err != nil {
					return err
				}
			}
			if len(markup) > 0 && markup[0].set {
				if err := writeOpenAIImageMarkup(ctx, writer, markup[0]); err != nil {
					return err
				}
			}
			if opts.N != nil {
				if err := providerutils.WriteFormDataField(writer, "n", fmt.Sprintf("%d", *opts.N)); err != nil {
					return err
				}
			}
			if err := field("size", firstNonEmpty(openaiOpts.Size, opts.Size)); err != nil {
				return err
			}
			for _, kv := range [][2]string{
				{"quality", openaiOpts.Quality},
				{"background", openaiOpts.Background},
				{"output_format", openaiOpts.OutputFormat},
			} {
				if err := field(kv[0], kv[1]); err != nil {
					return err
				}
			}
			if openaiOpts.OutputCompression != nil {
				if err := providerutils.WriteFormDataField(writer, "output_compression", fmt.Sprintf("%d", *openaiOpts.OutputCompression)); err != nil {
					return err
				}
			}
			for _, kv := range [][2]string{
				{"complexity", openaiOpts.Complexity},
				{"input_fidelity", openaiOpts.InputFidelity},
				{"moderation", openaiOpts.Moderation},
				{"user", openaiOpts.User},
				{"safety_identifier", openaiOpts.SafetyIdentifier},
			} {
				if err := field(kv[0], kv[1]); err != nil {
					return err
				}
			}
			return writer.Close()
		}()
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = pw.Close()
	}()

	return pr, writer.FormDataContentType(), nil
}

// writeOpenAIImageMarkup appends the markup image as a typed Blob: a URL is
// downloaded through the validated downloader and typed by its content type
// (TS downloadBlob), a data URL carries its own type.
func writeOpenAIImageMarkup(ctx context.Context, writer *multipart.Writer, markup openAIImageMarkupInput) error {
	data, mediaType := markup.data, markup.mediaType
	if markup.url != "" {
		res, err := fileutil.DownloadWithMetadata(ctx, markup.url, fileutil.NoTimeoutDownloadOptions())
		if err != nil {
			return err
		}
		data, mediaType = res.Data, res.ContentType
	}
	part, err := providerutils.CreateTypedFormFile(writer, "markup", "blob", mediaType)
	if err != nil {
		return err
	}
	_, err = part.Write(data)
	return err
}

// prefetchOpenAIImageInputs downloads URL image and mask inputs before the
// request is sent, as TS awaits fileToBlob / downloadBlob for each before
// posting: a failed download is returned as is and nothing is posted. A
// downloaded input is typed by its response content type (TS downloadBlob).
func prefetchOpenAIImageInputs(ctx context.Context, opts *provider.ImageGenerateOptions) (*provider.ImageGenerateOptions, error) {
	fetch := func(file provider.ImageFile) (provider.ImageFile, error) {
		if file.Type != "url" {
			return file, nil
		}
		res, err := fileutil.DownloadWithMetadata(ctx, file.URL, fileutil.NoTimeoutDownloadOptions())
		if err != nil {
			return file, err
		}
		mediaType := file.MediaType
		if res.ContentType != "" {
			mediaType = res.ContentType
		}
		return provider.ImageFile{Type: "file", Data: res.Data, MediaType: mediaType, ProviderOptions: file.ProviderOptions}, nil
	}
	out := *opts
	out.Files = make([]provider.ImageFile, len(opts.Files))
	for i, f := range opts.Files {
		resolved, err := fetch(f)
		if err != nil {
			return nil, err
		}
		out.Files[i] = resolved
	}
	if opts.Mask != nil {
		resolved, err := fetch(*opts.Mask)
		if err != nil {
			return nil, err
		}
		out.Mask = &resolved
	}
	return &out, nil
}

func (m *ImageModel) writeImageFilePart(ctx context.Context, writer *multipart.Writer, fieldName, filename string, file provider.ImageFile) error {
	// TS appends a Blob typed with the file's media type; FormData names a
	// Blob "blob". Providers reject application/octet-stream image parts.
	data, mediaType := file.Data, file.MediaType
	if file.Type == "url" {
		// file.URL is caller-supplied data (an image-edit input or mask
		// URL), not the provider's own endpoint, so it must go through the
		// same validated, DNS-pinned download path as any other
		// response/caller-supplied URL (TS fileToBlob -> downloadBlob ->
		// fetchWithValidatedRedirects) instead of the provider's plain HTTP
		// client. Before this fix, an attacker-controlled URL here could
		// reach an internal address (e.g. a cloud metadata endpoint) with no
		// SSRF check, no DNS pinning and no size limit; its response body
		// would be forwarded to OpenAI as image data.
		res, err := fileutil.DownloadWithMetadata(ctx, file.URL, fileutil.NoTimeoutDownloadOptions())
		if err != nil {
			return err // TS downloadBlob throws its DownloadError as is
		}
		// TS downloadBlob types the Blob with the response content type.
		data = res.Data
		if res.ContentType != "" {
			mediaType = res.ContentType
		}
	}
	part, err := providerutils.CreateTypedFormFile(writer, fieldName, "blob", mediaType)
	if err != nil {
		return err
	}
	_, err = part.Write(data)
	return err
}

func imageExtension(mediaType string) string {
	switch strings.ToLower(mediaType) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".png"
	}
}

func imageWarnings(opts *provider.ImageGenerateOptions) []types.Warning {
	warnings := []types.Warning{}
	if opts.AspectRatio != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "aspectRatio",
			Details: "This model does not support aspect ratio. Use `size` instead.",
		})
	}
	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "seed"})
	}
	return warnings
}

func extractOpenAIImageProviderOptions(providerOptions map[string]interface{}) OpenAIImageModelOptions {
	if providerOptions == nil {
		return OpenAIImageModelOptions{}
	}
	raw, ok := providerOptions["openai"]
	if !ok {
		return OpenAIImageModelOptions{}
	}
	data, err := jsonstr.StdMarshalOmittingUnsupported(raw)
	if err != nil {
		return OpenAIImageModelOptions{}
	}
	var opts OpenAIImageModelOptions
	_ = json.Unmarshal(jsonexact.Filter(data, &opts), &opts) // zod matches keys exactly
	return opts
}

// openAIImageBaseOptionsSchema is baseImageModelOptionsObject in
// openai-image-model-options.ts; generation adds style/moderation and edit
// adds inputFidelity (unknown keys pass, like z.object).
func openAIImageOptionsSchema(edit bool) providerutils.OptionSchema {
	zero, hundred := 0, 100
	schema := providerutils.OptionSchema{
		"quality":           providerutils.OptEnum("standard", "hd", "low", "medium", "high", "xhigh", "max", "auto"),
		"background":        providerutils.OptEnum("transparent", "opaque", "auto"),
		"outputFormat":      providerutils.OptEnum("png", "jpeg", "webp"),
		"complexity":        providerutils.OptEnum("low", "medium", "high"),
		"outputCompression": providerutils.OptInt(&zero, &hundred),
		"user":              providerutils.OptString,
		"safetyIdentifier":  providerutils.OptStringMax(128),
		// size is read as a string (OpenAIImageModelOptions.Size) and was
		// ignored in any other type, with a request sent without it. TS
		// spreads providerOptions.openai into the body (any type is sent,
		// an unencodable one fails JSON.stringify); Go fails the call with
		// the type error, never a silent drop (round 116, class "dropped").
		"size": providerutils.OptString,
	}
	// TS 5f9bb8eea4 / 6549344e0a: edits add markup and moderation;
	// generation adds gif and the frame options.
	schema["moderation"] = providerutils.OptEnum("auto", "low")
	if edit {
		schema["inputFidelity"] = providerutils.OptEnum("high", "low")
		schema["markup"] = providerutils.OptString
	} else {
		two, sixtyFour, twenty, twoThousand := 2, 64, 20, 2000
		schema["style"] = providerutils.OptEnum("vivid", "natural")
		schema["outputFormat"] = providerutils.OptEnum("png", "jpeg", "webp", "gif")
		schema["frameCount"] = providerutils.OptInt(&two, &sixtyFour)
		schema["frameDurationMs"] = providerutils.OptInt(&twenty, &twoThousand)
	}
	return schema
}

// validateOpenAIImageProviderOptions is parseProviderOptions with the
// generation or edit schema: invalid options fail with an InvalidArgumentError.
func validateOpenAIImageProviderOptions(providerOptions map[string]interface{}, edit bool) error {
	raw := providerOptions["openai"]
	if raw == nil {
		return nil
	}
	if err := providerutils.CheckProviderOptionsEncodable(providerOptions, "openai"); err != nil {
		return err
	}
	// Typed option structs (OpenAIImageModelOptions) validate through their
	// JSON form too: an out-of-range value in a struct is as invalid as in a map.
	if encoded, err := jsonstr.StdMarshalOmittingUnsupported(raw); err == nil {
		var normalized interface{}
		if json.Unmarshal(encoded, &normalized) == nil {
			raw = normalized
		}
	}
	_, err := providerutils.ParseProviderOptions("openai", map[string]interface{}{"openai": raw}, openAIImageOptionsSchema(edit))
	return err
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func (m *ImageModel) convertResponse(response openaiImageResponse) (*types.ImageResult, error) {
	if len(response.Data) == 0 {
		// TS returns an empty `images` array; core then retries and finally
		// throws NoImageGeneratedError, so this is not a provider error.
		empty := &types.ImageResult{
			MimeType:         "image/png",
			ProviderMetadata: map[string]interface{}{"openai": map[string]interface{}{"images": []map[string]interface{}{}}},
		}
		if u := response.Usage; u != nil {
			empty.Usage.InputTokens = u.InputTokens
			empty.Usage.OutputTokens = u.OutputTokens
			empty.Usage.TotalTokens = u.TotalTokens
		}
		return empty, nil
	}
	images := make([][]byte, 0, len(response.Data))
	b64 := make([]string, 0, len(response.Data))
	for _, d := range response.Data {
		// TS passes the b64_json string through and decodes it only when the
		// bytes are asked for. A string that is not base64 therefore stays
		// available in Base64Images, its Images entry is nil (never partial
		// bytes), and the decode error surfaces where the bytes are needed
		// (ai.GenerateImage reads Base64Images).
		raw, err := fileutil.ConvertBase64ToBytes(d.B64JSON)
		if err != nil {
			raw = nil
		}
		images = append(images, raw)
		b64 = append(b64, d.B64JSON)
	}
	result := &types.ImageResult{
		Image:        images[0],
		Images:       images,
		Base64Image:  b64[0],
		Base64Images: b64,
		MimeType:     "image/png",
		URL:          response.Data[0].URL,
		Usage:        types.ImageUsage{ImageCount: len(response.Data)},
	}
	if u := response.Usage; u != nil {
		result.Usage.InputTokens = u.InputTokens
		result.Usage.OutputTokens = u.OutputTokens
		result.Usage.TotalTokens = u.TotalTokens
	}
	// TS providerMetadata.openai.images: per-image revisedPrompt plus response
	// fields, with input token details split evenly (remainder on the last).
	total := len(response.Data)
	imagesMeta := make([]map[string]interface{}, total)
	for i, d := range response.Data {
		item := map[string]interface{}{}
		if d.RevisedPrompt != "" {
			item["revisedPrompt"] = d.RevisedPrompt
		}
		if response.Created != nil {
			item["created"] = unixSecondsMetadataValue(*response.Created)
		}
		if response.Size != nil {
			item["size"] = *response.Size
		}
		if response.Quality != nil {
			item["quality"] = *response.Quality
		}
		if response.Background != nil {
			item["background"] = *response.Background
		}
		if response.OutputFormat != nil {
			item["outputFormat"] = *response.OutputFormat
		}
		if det := response.Usage; det != nil && det.InputTokensDetails != nil {
			if det.InputTokensDetails.ImageTokens != nil {
				item["imageTokens"] = distributeTokens(*det.InputTokensDetails.ImageTokens, i, total)
			}
			if det.InputTokensDetails.TextTokens != nil {
				item["textTokens"] = distributeTokens(*det.InputTokensDetails.TextTokens, i, total)
			}
		}
		imagesMeta[i] = item
	}
	result.ProviderMetadata = map[string]interface{}{"openai": map[string]interface{}{"images": imagesMeta}}
	return result, nil
}

func distributeTokens(totalTokens, index, count int) int {
	base := totalTokens / count
	if index == count-1 {
		return totalTokens - base*(count-1)
	}
	return base
}

type openaiImageResponse struct {
	// Pointers: TS reports each as `response.x ?? undefined`, so a present
	// 0 or "" is reported and only an absent/null one is left out.
	Created      *float64 `json:"created"`
	Size         *string  `json:"size"`
	Quality      *string  `json:"quality"`
	Background   *string  `json:"background"`
	OutputFormat *string  `json:"output_format"`
	Data         []struct {
		B64JSON       string `json:"b64_json"`
		URL           string `json:"url"`
		RevisedPrompt string `json:"revised_prompt"`
	} `json:"data"`
	Usage *struct {
		InputTokens        int `json:"input_tokens"`
		OutputTokens       int `json:"output_tokens"`
		TotalTokens        int `json:"total_tokens"`
		InputTokensDetails *struct {
			ImageTokens *int `json:"image_tokens"`
			TextTokens  *int `json:"text_tokens"`
		} `json:"input_tokens_details"`
	} `json:"usage"`
}
