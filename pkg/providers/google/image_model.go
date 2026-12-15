package google

import (
	"context"
	"encoding/json"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ImageAspectRatio constants for Gemini image generation (imageConfig.aspectRatio).
// Added in #12897.
const (
	ImageAspectRatio1x1  = "1:1"
	ImageAspectRatio3x4  = "3:4"
	ImageAspectRatio4x3  = "4:3"
	ImageAspectRatio9x16 = "9:16"
	ImageAspectRatio16x9 = "16:9"

	ImageAspectRatio2x3  = "2:3"
	ImageAspectRatio3x2  = "3:2"
	ImageAspectRatio4x5  = "4:5"
	ImageAspectRatio5x4  = "5:4"
	ImageAspectRatio21x9 = "21:9"
	ImageAspectRatio1x8  = "1:8"
	ImageAspectRatio8x1  = "8:1"
	ImageAspectRatio1x4  = "1:4"
	ImageAspectRatio4x1  = "4:1"
)

// ImageSize constants for the imageSize parameter in Gemini image generation.
// Controls the output resolution. Added in #12897.
const (
	ImageSize512 = "512"
	ImageSize1K  = "1K"
	ImageSize2K  = "2K"
	ImageSize4K  = "4K"
)

// imagenRemovedError matches TS google-image-model.ts / google-vertex-image-model.ts
// exactly: "Google image models other than Gemini are no longer supported. Use a
// model ID that starts with `gemini-`."
const imagenRemovedError = "Google image models other than Gemini are no longer supported. Use a model ID that starts with `gemini-`."

// ImageModel implements image generation for Google Generative AI.
// Only Gemini image models (model IDs starting with "gemini-") are supported;
// Imagen (:predict API) was removed to match TS `ai@7.0.113`.
type ImageModel struct {
	prov     *Provider
	modelID  string
	settings ImageModelSettings
}

// ImageModelSettings holds the per-model settings (TS GoogleImageSettings).
type ImageModelSettings struct {
	// MaxImagesPerCall overrides the maximum number of images per call
	// (default 1). Nil keeps the default.
	MaxImagesPerCall *int `json:"maxImagesPerCall,omitempty"`
}

// NewImageModelWithSettings creates an image model with settings
// (TS `new GoogleImageModel(id, settings, config)`). A nil settings pointer
// means defaults.
func NewImageModelWithSettings(prov *Provider, modelID string, settings *ImageModelSettings) *ImageModel {
	m := NewImageModel(prov, modelID)
	if settings != nil {
		m.settings = *settings
	}
	return m
}

// NewImageModel creates a new Google Generative AI image generation model
func NewImageModel(prov *Provider, modelID string) *ImageModel {
	return &ImageModel{
		prov:    prov,
		modelID: modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *ImageModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *ImageModel) Provider() string {
	if m.prov == nil {
		return "google.generative-ai"
	}
	return m.prov.Name()
}

// ModelID returns the model ID
func (m *ImageModel) ModelID() string {
	return m.modelID
}

// MaxImagesPerCall returns the maximum number of images generated per
// DoGenerate call: the ImageModelSettings override when set (TS
// settings.maxImagesPerCall), else 1. Gemini image models generate exactly one image per call
// (TS google-image-model.ts has no N/count concept at all); the core
// GenerateImage helper splits a larger request into multiple calls.
func (m *ImageModel) MaxImagesPerCall() int {
	if m.settings.MaxImagesPerCall != nil {
		return *m.settings.MaxImagesPerCall
	}
	return 1
}

// googleImageModelsWithFileInputSupport lists Gemini image model IDs known
// to accept file inputs for image editing (TS
// GoogleImageModel#supportsFileInputs).
var googleImageModelsWithFileInputSupport = map[string]bool{
	"gemini-2.5-flash-image":         true,
	"gemini-3-pro-image-preview":     true,
	"gemini-3.1-flash-image-preview": true,
	"gemini-nano-banana-2.1":         true,
}

// SupportsFileInputs reports whether the model accepts file inputs for image
// editing. Returns nil when support is unknown for the model ID.
func (m *ImageModel) SupportsFileInputs() *bool {
	if googleImageModelsWithFileInputSupport[m.modelID] {
		return boolPtr(true)
	}
	return nil
}

// SupportsMaskInputs reports whether the model accepts a mask input for
// inpainting. Gemini image-capable models do not support masks.
func (m *ImageModel) SupportsMaskInputs() *bool {
	if v := m.SupportsFileInputs(); v != nil && *v {
		return boolPtr(false)
	}
	return nil
}

func boolPtr(b bool) *bool {
	return &b
}

// DoGenerate performs image generation using Gemini models via the
// generateContent API. Non-Gemini model IDs are rejected, matching TS.
func (m *ImageModel) DoGenerate(ctx context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
	if opts == nil {
		opts = &provider.ImageGenerateOptions{}
	}
	if !isGeminiModel(m.modelID) {
		return nil, providererrors.NewProviderError("google", 0, "", imagenRemovedError, nil)
	}
	return m.doGenerateGemini(ctx, opts)
}

// doGenerateGemini generates images using Gemini models via the generateContent API
func (m *ImageModel) doGenerateGemini(ctx context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
	// Image editing with masks is not supported for Gemini image models.
	if opts.Mask != nil {
		return nil, providererrors.NewProviderError("google", 0, "", "Gemini image models do not support mask-based image editing.", nil)
	}
	content, err := googleGeminiImageContent(opts)
	if err != nil {
		return nil, err
	}
	providerOptions, googleSearch, err := geminiImageProviderOptions(opts)
	if err != nil {
		return nil, err
	}
	lmOpts := &provider.GenerateOptions{
		Prompt: types.Prompt{
			Messages: []types.Message{{
				Role:    types.RoleUser,
				Content: content,
			}},
		},
		Seed:            opts.Seed,
		Headers:         opts.Headers,
		ProviderOptions: providerOptions,
	}
	if googleSearch != nil {
		lmOpts.Tools = []types.Tool{gemini.GoogleSearchTool(googleSearch.args)}
	}

	lmResult, err := NewLanguageModel(m.prov, m.modelID).DoGenerate(ctx, lmOpts)
	if err != nil {
		return nil, err
	}
	// Every image part is returned. A response without images is not an error
	// here (TS returns an empty images array): the caller decides whether to
	// retry, and a content-filter block is marked terminal.
	out := gemini.ExtractImages(lmResult.Content)
	usage := types.ImageUsage{ImageCount: len(out.Images)}
	if lmResult.Usage.InputTokens != nil {
		usage.InputTokens = int(*lmResult.Usage.InputTokens)
	}
	if lmResult.Usage.OutputTokens != nil {
		usage.OutputTokens = int(*lmResult.Usage.OutputTokens)
	}
	// TS: totalTokens = (inputTokens.total ?? 0) + (outputTokens.total ?? 0).
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens

	// TS returns only the image model's own warnings; the inner language-model
	// call's warnings are dropped.
	warnings := googleImageWarnings(opts)
	metadata := googleImageProviderMetadata(lmResult.ProviderMetadata, firstNonEmpty(lmResult.RawFinishReason, rawFinishReason(lmResult.RawResponse)))
	metadata["images"] = make([]map[string]interface{}, len(out.Images))
	for i := range out.Images {
		metadata["images"].([]map[string]interface{})[i] = map[string]interface{}{}
	}
	result := &types.ImageResult{
		Images:           out.Images,
		Base64Images:     out.Base64Images,
		MimeType:         out.MediaType,
		Usage:            usage,
		Warnings:         warnings,
		ProviderMetadata: map[string]interface{}{"google": metadata},
		Response:         imageResponseMetadata(m.modelID, lmResult.ResponseHeaders),
	}
	if len(out.Images) > 0 {
		result.Image = out.Images[0]
		result.Base64Image = out.Base64Images[0]
	}
	if lmResult.FinishReason == types.FinishReasonContentFilter {
		retryable := false
		result.IsRetryable = &retryable
	}
	return result, nil
}

// rawFinishReason extracts the raw Gemini candidate finishReason string from
// a GenerateResult's RawResponse, mirroring TS `result.finishReason.raw`.
// Returns "" when unavailable.
func rawFinishReason(raw interface{}) string {
	resp, ok := raw.(gemini.Response)
	if !ok || len(resp.Candidates) == 0 {
		return ""
	}
	return resp.Candidates[0].FinishReason
}

// googleGeminiImageContent builds the single user message of a Gemini image
// call. A URL file is sent by TS as a file part with media type "image/*",
// which the Google prompt conversion rejects (resolveFullMediaType needs a
// subtype and cannot detect one without inline bytes), so image editing with
// URL inputs throws an UnsupportedFunctionalityError there.
func googleGeminiImageContent(opts *provider.ImageGenerateOptions) ([]types.ContentPart, error) {
	parts := []types.ContentPart{}
	if opts.Prompt != "" {
		parts = append(parts, types.TextContent{Text: opts.Prompt})
	}
	for _, file := range opts.Files {
		if file.URL != "" {
			functionality := `file of media type "image/*" must specify subtype since it is not passed as inline bytes`
			return nil, &providererrors.UnsupportedFunctionalityError{
				Functionality: functionality,
				Message:       "'" + functionality + "' functionality not supported.",
			}
		}
		mediaType := file.MediaType
		if mediaType == "" {
			mediaType = "image/*"
		}
		parts = append(parts, types.FileContent{
			Data:      file.Data,
			MediaType: mediaType,
			MimeType:  mediaType,
		})
	}
	return parts, nil
}

// googleImageSearch is the validated googleSearch image option.
type googleImageSearch struct{ args map[string]interface{} }

func geminiImageProviderOptions(opts *provider.ImageGenerateOptions) (map[string]interface{}, *googleImageSearch, error) {
	user := extractGoogleOptions(opts.ProviderOptions)
	args, set, err := gemini.ImageGoogleSearchArgs(user)
	if err != nil {
		return nil, nil, err
	}
	if err := gemini.ValidateImageConfig(user); err != nil {
		return nil, nil, err
	}
	googleOpts, _ := gemini.ImageCallOptions(user, opts.AspectRatio, "imageSize")
	if !set {
		return map[string]interface{}{"google": googleOpts}, nil, nil
	}
	return map[string]interface{}{"google": googleOpts}, &googleImageSearch{args: args}, nil
}

func googleImageProviderMetadata(providerMetadata map[string]interface{}, finishReason string) map[string]interface{} {
	googleMetadata := map[string]interface{}{"images": []map[string]interface{}{{}}}
	raw, ok := providerMetadata["google"]
	if ok {
		switch meta := raw.(type) {
		case map[string]json.RawMessage:
			for key, value := range meta {
				googleMetadata[key] = value
			}
		case map[string]interface{}:
			for key, value := range meta {
				googleMetadata[key] = value
			}
		}
	}
	if _, ok := googleMetadata["images"]; !ok {
		googleMetadata["images"] = []map[string]interface{}{{}}
	}
	// finishReason (raw) mirrors TS: `finishReason: result.finishReason.raw ?? null`.
	if finishReason != "" {
		googleMetadata["finishReason"] = finishReason
	} else {
		googleMetadata["finishReason"] = nil
	}
	return googleMetadata
}

func googleImageWarnings(opts *provider.ImageGenerateOptions) []types.Warning {
	if opts == nil {
		return nil
	}
	var warnings []types.Warning
	if opts.Size != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "size",
			Details: "This model does not support the `size` option. Use `aspectRatio` instead.",
		})
	}
	return warnings
}

// isGeminiModel checks if the model ID is a Gemini image model
func isGeminiModel(modelID string) bool {
	// Gemini image models start with "gemini-"
	return len(modelID) >= 7 && modelID[:7] == "gemini-"
}

// resolveAspectRatio returns the aspect ratio to send to the API.
// If aspectRatio is already set (e.g., "16:9"), it is used directly.
// Otherwise, size (e.g., "1920x1080") is converted to an aspect ratio.
func resolveAspectRatio(aspectRatio, size string) string {
	if aspectRatio != "" {
		return aspectRatio
	}
	return convertSizeToAspectRatio(size)
}

// convertSizeToAspectRatio converts size format (e.g., "1024x1024") to aspect ratio (e.g., "1:1")
func convertSizeToAspectRatio(size string) string {
	switch size {
	case "1024x1024", "512x512", "256x256":
		return "1:1"
	case "1024x768":
		return "4:3"
	case "768x1024":
		return "3:4"
	case "1920x1080", "1792x1024":
		return "16:9"
	case "1080x1920", "1024x1792":
		return "9:16"
	default:
		return ""
	}
}

// extractGoogleStringOption extracts a string value from ProviderOptions["google"][key].
func extractGoogleStringOption(providerOptions map[string]interface{}, key string) string {
	googleOpts := extractGoogleOptions(providerOptions)
	if googleOpts == nil {
		return ""
	}
	val, _ := googleOpts[key].(string)
	return val
}

func extractGoogleOptions(providerOptions map[string]interface{}) map[string]interface{} {
	if providerOptions == nil {
		return nil
	}
	googleOpts, ok := providerutils.NormalizeOptionsJSON(providerOptions)["google"].(map[string]interface{})
	if !ok {
		return nil
	}
	return googleOpts
}

// resolveImageSize extracts the imageSize option from provider options for Gemini image models.
// Provider options format: map["google"]map["imageSize"] = "1K"
func resolveImageSize(providerOptions map[string]interface{}) string {
	return extractGoogleStringOption(providerOptions, "imageSize")
}

// getIntValue safely gets int value or default
func getIntValue(ptr *int, defaultVal int) int {
	if ptr != nil {
		return *ptr
	}
	return defaultVal
}

// Response types for Gemini image API
type geminiImageResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text       string      `json:"text,omitempty"`
				InlineData *InlineData `json:"inlineData,omitempty"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		TotalTokenCount      int `json:"totalTokenCount"`
	} `json:"usageMetadata,omitempty"`
}

type InlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"` // base64-encoded
}

// imageResponseMetadata is the TS image-model response: the call time, this
// model's id (not the language model's response id) and the HTTP headers.
func imageResponseMetadata(modelID string, headers map[string]string) *types.ResponseMetadata {
	return &types.ResponseMetadata{Timestamp: time.Now(), ModelID: modelID, Headers: headers}
}
