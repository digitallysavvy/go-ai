package bedrock

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"math"
	"net/http"
	"strings"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ImageModel implements the provider.ImageModel interface for AWS Bedrock
type ImageModel struct {
	provider *Provider
	modelID  string
}

// NewImageModel creates a new AWS Bedrock image generation model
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
	return "amazon-bedrock"
}

// ModelID returns the model ID
func (m *ImageModel) ModelID() string {
	return m.modelID
}

// MaxImagesPerCall returns the maximum number of images accepted in one request.
func (m *ImageModel) MaxImagesPerCall() int {
	if m.modelID == "amazon.nova-canvas-v1:0" {
		return 5
	}
	return 1
}

// SupportsFileInputs reports whether the model accepts file inputs for image
// editing. Returns nil when support is unknown for the model ID.
func (m *ImageModel) SupportsFileInputs() *bool {
	if m.modelID == "amazon.nova-canvas-v1:0" {
		return boolPtr(true)
	}
	return nil
}

// SupportsMaskInputs reports whether the model accepts a mask input for
// inpainting. Returns nil when support is unknown for the model ID.
func (m *ImageModel) SupportsMaskInputs() *bool {
	if m.modelID == "amazon.nova-canvas-v1:0" {
		return boolPtr(true)
	}
	return nil
}

// DoGenerate performs image generation
func (m *ImageModel) DoGenerate(ctx context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
	if opts == nil {
		opts = &provider.ImageGenerateOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("amazonBedrock", opts.ProviderOptions["amazonBedrock"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("bedrock", opts.ProviderOptions["bedrock"]); err != nil {
			return nil, err
		}
	}
	reqBody, warnings, err := m.buildRequestBody(opts)
	if err != nil {
		return nil, err
	}

	bodyBytes, err := jsonstr.StdMarshalRecovering(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	baseURL, err := m.provider.runtimeBaseURL()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", baseURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	invokeURL, _, err := bedrockModelURL(baseURL, m.modelID, "/invoke")
	if err != nil {
		return nil, err
	}
	req.URL = invokeURL
	req.Host = invokeURL.Host

	// TS postJsonToApi sets only Content-Type (no Accept; the "Accept
	// header" known difference).
	req.Header.Set("Content-Type", "application/json")
	requestHeaders := map[string]string{}
	if opts != nil {
		for k, v := range opts.Headers {
			requestHeaders[k] = v
		}
	}
	m.provider.applyRequestHeaders(req, requestHeaders)

	if err := m.provider.authenticateRequest(ctx, req, bodyBytes); err != nil {
		return nil, err
	}

	// Make the request using provider-scoped transport.
	resp, err := internalhttp.WithFetchRedirects(m.provider.Client().HTTPClient()).Do(req)
	if err != nil {
		// TS handleFetchError: a rejected fetch is returned unchanged, a
		// network failure is the retryable "Cannot connect to API" error.
		return nil, providerErrorFromTransport(req.Context(), err)
	}
	defer resp.Body.Close() //nolint:errcheck

	respBody, err := readJSONResponseBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, bedrockAPIErrorText(resp.StatusCode, fileutil.ResponseStatusText(resp), respBody, providerutils.ExtractHeaders(resp.Header))
	}

	// TS createJsonResponseHandler(amazonBedrockImageResponseSchema).
	if err := bedrockValidator(zbImage)(resp.StatusCode, resp.Header, respBody); err != nil {
		return nil, err
	}
	return m.convertResponse(respBody, resp.Header, warnings)
}

func (m *ImageModel) buildRequestBody(opts *provider.ImageGenerateOptions) (map[string]interface{}, []types.Warning, error) {
	if opts == nil {
		opts = &provider.ImageGenerateOptions{}
	}
	warnings := []types.Warning{}
	// Go-typed option literals are read through their JSON form.
	optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(opts.ProviderOptions)
	if optsErr1 != nil {
		return nil, nil, optsErr1
	}
	providerOptions := optsChecked1
	if err := validateImageProviderOptions(providerOptions); err != nil {
		return nil, nil, err
	}
	options, err := parseBedrockImageOptions(providerOptions)
	if err != nil {
		return nil, nil, err
	}

	imageGenerationConfig := map[string]interface{}{}
	if opts.Size != "" {
		// TS `size.split('x').map(Number)`, each dimension sent when truthy
		// (a non-zero number; NaN is falsy).
		dims := strings.Split(opts.Size, "x")
		for i, key := range []string{"width", "height"} {
			if i >= len(dims) {
				break
			}
			n, ok := providerutils.JSNumber(dims[i])
			switch {
			case !ok || n == 0 || math.IsNaN(n):
			case math.IsInf(n, 0):
				imageGenerationConfig[key] = nil // JSON.stringify(Infinity) is null
			default:
				imageGenerationConfig[key] = n
			}
		}
	}
	if opts.Seed != nil {
		imageGenerationConfig["seed"] = *opts.Seed
	}
	if opts.N != nil && *opts.N != 0 {
		imageGenerationConfig["numberOfImages"] = *opts.N
	}
	if options.Quality != "" {
		imageGenerationConfig["quality"] = options.Quality
	}
	if options.CfgScaleSet && options.CfgScale != 0 {
		imageGenerationConfig["cfgScale"] = options.CfgScale
	}

	var args map[string]interface{}
	if len(opts.Files) > 0 {
		hasMask := opts.Mask != nil && opts.Mask.Type != ""
		hasMaskPrompt := options.MaskPromptSet
		taskType := options.TaskType
		if taskType == "" {
			if hasMask || hasMaskPrompt {
				taskType = "INPAINTING"
			} else {
				taskType = "IMAGE_VARIATION"
			}
		}
		sourceImage, err := bedrockImageFileBase64(opts.Files[0])
		if err != nil {
			return nil, nil, err
		}
		switch taskType {
		case "INPAINTING":
			params := map[string]interface{}{"image": sourceImage}
			if opts.Prompt != "" {
				params["text"] = opts.Prompt
			}
			if options.NegativeText != "" {
				params["negativeText"] = options.NegativeText
			}
			if hasMask {
				maskImage, err := bedrockImageFileBase64(*opts.Mask)
				if err != nil {
					return nil, nil, err
				}
				params["maskImage"] = maskImage
			} else if hasMaskPrompt {
				params["maskPrompt"] = options.MaskPrompt
			}
			args = map[string]interface{}{"taskType": "INPAINTING", "inPaintingParams": params, "imageGenerationConfig": imageGenerationConfig}
		case "OUTPAINTING":
			params := map[string]interface{}{"image": sourceImage}
			if opts.Prompt != "" {
				params["text"] = opts.Prompt
			}
			if options.NegativeText != "" {
				params["negativeText"] = options.NegativeText
			}
			if options.OutPaintingMode != "" {
				params["outPaintingMode"] = options.OutPaintingMode
			}
			if hasMask {
				maskImage, err := bedrockImageFileBase64(*opts.Mask)
				if err != nil {
					return nil, nil, err
				}
				params["maskImage"] = maskImage
			} else if hasMaskPrompt {
				params["maskPrompt"] = options.MaskPrompt
			}
			args = map[string]interface{}{"taskType": "OUTPAINTING", "outPaintingParams": params, "imageGenerationConfig": imageGenerationConfig}
		case "BACKGROUND_REMOVAL":
			args = map[string]interface{}{"taskType": "BACKGROUND_REMOVAL", "backgroundRemovalParams": map[string]interface{}{"image": sourceImage}}
		case "IMAGE_VARIATION":
			images := make([]string, 0, len(opts.Files))
			for _, file := range opts.Files {
				image, err := bedrockImageFileBase64(file)
				if err != nil {
					return nil, nil, err
				}
				images = append(images, image)
			}
			params := map[string]interface{}{"images": images}
			if opts.Prompt != "" {
				params["text"] = opts.Prompt
			}
			if options.NegativeText != "" {
				params["negativeText"] = options.NegativeText
			}
			if options.SimilarityStrengthSet {
				params["similarityStrength"] = options.SimilarityStrength
			}
			args = map[string]interface{}{"taskType": "IMAGE_VARIATION", "imageVariationParams": params, "imageGenerationConfig": imageGenerationConfig}
		default:
			return nil, nil, fmt.Errorf("Unsupported task type: %s", taskType) //nolint:staticcheck // matches TS SDK's exact error text
		}
	} else {
		params := map[string]interface{}{"text": opts.Prompt}
		if options.NegativeText != "" {
			params["negativeText"] = options.NegativeText
		}
		if options.Style != "" {
			params["style"] = options.Style
		}
		args = map[string]interface{}{"taskType": "TEXT_IMAGE", "textToImageParams": params, "imageGenerationConfig": imageGenerationConfig}
	}

	if opts.AspectRatio != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "aspectRatio",
			Details: "This model does not support aspect ratio. Use `size` instead.",
		})
	}
	return args, warnings, nil
}

func (m *ImageModel) convertResponse(body []byte, headers http.Header, warnings []types.Warning) (*types.ImageResult, error) {
	var response struct {
		Images  []string               `json:"images"`
		ID      string                 `json:"id"`
		Status  string                 `json:"status"`
		Details map[string]interface{} `json:"details"`
	}

	if err := jsonexact.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	if response.Status == "Request Moderated" {
		reasons := []string{"Unknown"}
		// TS: Array.isArray(reasons) ? reasons : ['Unknown'] -- an empty array stays empty.
		if rawReasons, ok := response.Details["Moderation Reasons"].([]interface{}); ok {
			// Array.prototype.join: String(element), null as "".
			reasons = reasons[:0]
			for _, reason := range rawReasons {
				if reason == nil {
					reasons = append(reasons, "")
					continue
				}
				reasons = append(reasons, providerutils.JSString(reason))
			}
		}
		return nil, fmt.Errorf("Amazon Bedrock request was moderated: %s", strings.Join(reasons, ", ")) //nolint:staticcheck // leading proper noun (provider/brand name), not a capitalization issue
	}
	if len(response.Images) == 0 {
		// Same text as TS, including the space before an absent status.
		message := "Amazon Bedrock returned no images. "
		if response.Status != "" {
			message += "Status: " + response.Status
		}
		return nil, fmt.Errorf("%s", message)
	}

	images := make([][]byte, 0, len(response.Images))
	for _, image := range response.Images {
		// Image/Images carry decoded bytes; Base64Images keeps the wire strings.
		// TS returns the strings; core decodes them with
		// convertBase64ToUint8Array (base64url, optional padding).
		data, err := fileutil.ConvertBase64ToBytes(image)
		if err != nil {
			data = nil // not valid base64: Base64Images keeps the wire text, this entry is nil
		}
		images = append(images, data)
	}
	return &types.ImageResult{
		Image:        images[0],
		Images:       images,
		Base64Image:  response.Images[0],
		Base64Images: response.Images,
		MimeType:     "image/png",
		Usage:        types.ImageUsage{},
		Warnings:     warnings,
		Response:     &types.ResponseMetadata{ID: response.ID, Timestamp: time.Now(), ModelID: m.modelID, Headers: flattenHeaders(headers)},
	}, nil
}

func bedrockImageOptions(providerOptions map[string]interface{}) map[string]interface{} {
	for _, key := range []string{"amazonBedrock", "bedrock"} {
		raw, ok := providerOptions[key]
		if !ok || raw == nil {
			// TS parseProviderOptions: a null key falls back to the next.
			continue
		}
		if values, ok := raw.(map[string]interface{}); ok {
			return values
		}
		return nil
	}
	return nil
}

func bedrockImageFileBase64(file provider.ImageFile) (string, error) {
	if file.Type == "url" || file.URL != "" {
		return "", fmt.Errorf("URL-based images are not supported for Amazon Bedrock image editing. Please provide the image data directly.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	if alreadyBase64(file.Data) {
		return string(file.Data), nil
	}
	return base64.StdEncoding.EncodeToString(file.Data), nil
}

func alreadyBase64(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return false
	}
	return base64.StdEncoding.EncodeToString(decoded) == trimmed
}

func stringOption(value interface{}) string {
	if s, ok := value.(string); ok {
		return s
	}
	return ""
}

func numberOption(value interface{}) (interface{}, bool) {
	switch v := value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return v, true
	default:
		return nil, false
	}
}

func boolPtr(b bool) *bool {
	return &b
}

func flattenHeaders(headers http.Header) map[string]string {
	// Multi-valued headers are joined with ", " like TS extractResponseHeaders.
	out := providerutils.ExtractHeaders(headers)
	if out == nil {
		return map[string]string{}
	}
	return out
}
