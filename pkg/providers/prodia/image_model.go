package prodia

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"math"
	"strings"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ImageModel implements the provider.ImageModel interface for Prodia
type ImageModel struct {
	prov    *Provider
	modelID string
}

// NewImageModel creates a new Prodia image generation model
func NewImageModel(prov *Provider, modelID string) *ImageModel {
	return &ImageModel{
		prov:    prov,
		modelID: modelID,
	}
}

// MaxImagesPerCall is 1: Prodia generates one image per request (TS
// maxImagesPerCall = 1).
func (m *ImageModel) MaxImagesPerCall() int { return 1 }

// SpecificationVersion returns the specification version
func (m *ImageModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider identifier for this model type.
// Matches the TypeScript SDK's config.provider value: "prodia.image".
func (m *ImageModel) Provider() string {
	return "prodia.image"
}

// ModelID returns the model ID
func (m *ImageModel) ModelID() string {
	return m.modelID
}

// SupportsFileInputs always reports false: Prodia's image models are
// text-to-image only (TS ProdiaImageModel#supportsFileInputs).
func (m *ImageModel) SupportsFileInputs() *bool {
	return boolPtr(false)
}

// SupportsMaskInputs always reports false, for the same reason as
// SupportsFileInputs.
func (m *ImageModel) SupportsMaskInputs() *bool {
	return boolPtr(false)
}

func boolPtr(b bool) *bool {
	return &b
}

// ProdiaImageProviderOptions contains Prodia-specific image generation options.
type ProdiaImageProviderOptions struct {
	// Steps is the number of computational iterations (1–4).
	Steps *int `json:"steps,omitempty"`

	// Width of the output image in pixels (256–1920).
	Width *int `json:"width,omitempty"`

	// Height of the output image in pixels (256–1920).
	Height *int `json:"height,omitempty"`

	// StylePreset applies a visual theme to the output image.
	StylePreset *string `json:"stylePreset,omitempty"`

	// Loras specifies LoRA model augmentations (max 3).
	Loras []string `json:"loras,omitempty"`

	// Progressive returns a progressive JPEG when using JPEG output.
	Progressive *bool `json:"progressive,omitempty"`
}

// extractProviderOptions reads Prodia-specific options from the provider options map.
func extractProviderOptions(opts *provider.ImageGenerateOptions) *ProdiaImageProviderOptions {
	if opts.ProviderOptions == nil {
		return nil
	}
	raw, ok := opts.ProviderOptions["prodia"]
	if !ok || raw == nil {
		return nil
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(raw)
	if err != nil {
		return nil
	}
	var provOpts ProdiaImageProviderOptions
	if err := json.Unmarshal(jsonexact.Filter(b, &provOpts), &provOpts); err != nil {
		return nil
	}
	return &provOpts
}

// DoGenerate performs image generation using the Prodia API.
func (m *ImageModel) DoGenerate(ctx context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
	if opts == nil {
		opts = &provider.ImageGenerateOptions{}
	}
	if err := validateImageOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	currentDate := time.Now()
	var warnings []types.Warning

	// Warn about invalid size format — matches TS getArgs warning.
	if opts.Size != "" {
		if _, _, ok := parseProdiaSize(opts.Size); !ok {
			msg := fmt.Sprintf("Invalid size format: %s. Expected format: WIDTHxHEIGHT (e.g., 1024x1024)", opts.Size)
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "size",
				Details: msg,
				Message: msg,
			})
		}
	}

	if err := providerutils.CheckProviderOptionsEncodable(opts.ProviderOptions, "prodia"); err != nil {
		return nil, err
	}
	provOpts := extractProviderOptions(opts)

	reqBody := m.buildRequestBody(opts, provOpts)

	orderedBody, err := providerutils.StringifyOrderedErr(reqBody, prodiaJobBodyOrder)
	if err != nil {
		return nil, err
	}
	resp, err := m.prov.client.Do(ctx, internalhttp.Request{
		Method: "POST",
		Path:   "/job",
		// TS postToApi content JSON.stringify(body) in the getArgs key
		// order, and headers {...combined, Accept, 'Content-Type'}: the
		// fixed Accept wins over a call header.
		Body:    bytes.NewBufferString(orderedBody),
		Query:   m.buildQuery(),
		Headers: internalhttp.MergeHeaders(opts.Headers, map[string]string{"Accept": "multipart/form-data; image/png", "Content-Type": "application/json"}),
	})
	if err != nil {
		return nil, internalhttp.UnwrapFetchRejection(err) // TS postToApi lets a transport failure propagate unchanged
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newProdiaProviderErrorFrom(resp.StatusError(resp.Body))
	}

	// TS response.headers.get('content-type') ?? '': repeated lines joined,
	// each byte one character (the boundary is then UTF-8 encoded, as TS
	// TextEncoder does).
	contentType := providerutils.FetchHeaderText(resp.Headers, "Content-Type")
	jobResp, imageData, mimeType, err := parseMultipartResponseFor(contentType, resp.Body, "image/")
	if err != nil {
		return nil, err
	}

	// TS: 'Prodia multipart response missing output image' (no legacy imageUrl
	// fallback).
	// TS `!imageBytes`: an empty output part is still an image.
	if imageData == nil {
		return nil, fmt.Errorf("Prodia multipart response missing output image") //nolint:staticcheck // matches TS SDK's exact error text
	}

	if mimeType == "" {
		mimeType = "image/png"
	}

	result := &types.ImageResult{
		Image:    imageData,
		MimeType: mimeType,
		Warnings: warnings,
		ProviderMetadata: map[string]interface{}{
			"prodia": map[string]interface{}{
				"images": []interface{}{buildProdiaProviderMetadata(jobResp)},
			},
		},
	}
	result.Response = &types.ResponseMetadata{Timestamp: currentDate, ModelID: m.modelID, Headers: providerutils.ExtractHeaders(resp.Headers)}

	return result, nil
}

// parseProdiaSize mirrors TS getArgs: size.split('x'), both parts non-empty
// and Number() finite; anything else is an invalid size. Zero, negative and
// fractional values are not invalid there.
func parseProdiaSize(size string) (width, height float64, ok bool) {
	parts := strings.Split(size, "x")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return 0, 0, false
	}
	num := func(s string) (float64, bool) {
		f, ok := providerutils.JSNumber(s)
		return f, ok && !math.IsInf(f, 0)
	}
	w, wok := num(parts[0])
	h, hok := num(parts[1])
	if !wok || !hok {
		return 0, 0, false
	}
	return w, h, true
}

// prodiaNumber keeps a whole number an int (the wire and callers' view of
// 1024), and a fractional one a float64. A whole number that does not fit
// in int (above 2^31-1 where int is 32 bits) is an int64 instead of being
// corrupted by int(f) (provc-03).
func prodiaNumber(f float64) interface{} {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		if f >= math.MinInt && f <= math.MaxInt {
			return int(f)
		}
		return int64(f)
	}
	return f
}

// buildRequestBody builds the Prodia API request body.
func (m *ImageModel) buildRequestBody(opts *provider.ImageGenerateOptions, provOpts *ProdiaImageProviderOptions) map[string]interface{} {
	jobConfig := map[string]interface{}{
		"prompt": opts.Prompt,
	}

	// Parse size (e.g., "1024x1024")
	if opts.Size != "" {
		if width, height, ok := parseProdiaSize(opts.Size); ok {
			jobConfig["width"] = prodiaNumber(width)
			jobConfig["height"] = prodiaNumber(height)
		}
	}

	if opts.Seed != nil {
		jobConfig["seed"] = *opts.Seed
	}

	if provOpts != nil {
		if provOpts.Width != nil {
			jobConfig["width"] = *provOpts.Width
		}
		if provOpts.Height != nil {
			jobConfig["height"] = *provOpts.Height
		}
		if provOpts.Steps != nil {
			jobConfig["steps"] = *provOpts.Steps
		}
		if provOpts.StylePreset != nil {
			jobConfig["style_preset"] = *provOpts.StylePreset
		}
		if len(provOpts.Loras) > 0 {
			jobConfig["loras"] = provOpts.Loras
		}
		if provOpts.Progressive != nil {
			jobConfig["progressive"] = *provOpts.Progressive
		}
	}

	return map[string]interface{}{
		"type":   m.modelID,
		"config": jobConfig,
	}
}

// buildQuery returns the URL query parameters for the Prodia request.
// price=true is always included to receive pricing information in the response.
func (m *ImageModel) buildQuery() map[string]string {
	return map[string]string{"price": "true"}
}
