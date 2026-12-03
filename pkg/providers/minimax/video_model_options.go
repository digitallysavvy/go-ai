package minimax

import (
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// VideoModelOptions contains MiniMax-specific options for video generation
// (TS MiniMaxVideoModelOptions).
type VideoModelOptions struct {
	// Resolution is the output resolution ("480P", "768P", or "2K").
	Resolution *string `json:"resolution,omitempty"`

	// Ratio is the aspect ratio of the generated video, overriding the
	// top-level AspectRatio call option.
	Ratio *string `json:"ratio,omitempty"`

	// ReferenceAudioUrls are reference audio URLs for reference-to-video
	// generation.
	ReferenceAudioUrls []string `json:"referenceAudioUrls,omitempty"`

	// AigcWatermark controls whether to embed an AIGC watermark in the
	// output. Defaults to false.
	AigcWatermark *bool `json:"aigcWatermark,omitempty"`

	// PollIntervalMs is the interval in milliseconds between task status
	// polls. Default: 10000.
	PollIntervalMs *int `json:"pollIntervalMs,omitempty"`

	// PollTimeoutMs is the maximum time in milliseconds to poll before
	// timing out. Default: 600000.
	PollTimeoutMs *int `json:"pollTimeoutMs,omitempty"`
}

// extractVideoProviderOptions extracts MiniMax video provider options from
// the generic options map.
func extractVideoProviderOptions(opts map[string]interface{}) (*VideoModelOptions, error) {
	if opts == nil {
		return &VideoModelOptions{}, nil
	}

	// Typed values (a *VideoModelOptions, typed slices) read through their
	// JSON form, so the typed struct is validated like the equivalent map; a
	// typed nil pointer, nil map or nil slice is null, which is absent.
	optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(opts)
	if optsErr1 != nil {
		return nil, optsErr1
	}
	normalized := optsChecked1
	mmOpts, ok := normalized["minimax"]
	if !ok || mmOpts == nil {
		return &VideoModelOptions{}, nil
	}

	if err := validateVideoOptions(normalized); err != nil {
		return nil, err
	}

	jsonData, err := jsonstr.StdMarshalOmittingUnsupported(mmOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal minimax video provider options: %w", err)
	}

	// zod matches keys exactly: drop keys that only match a field
	// case-insensitively.
	var provOpts VideoModelOptions
	if err := json.Unmarshal(jsonexact.Filter(jsonData, &provOpts), &provOpts); err != nil {
		return nil, fmt.Errorf("failed to unmarshal minimax video provider options: %w", err)
	}

	return &provOpts, nil
}
