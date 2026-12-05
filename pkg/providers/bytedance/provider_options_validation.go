package bytedance

import "github.com/digitallysavvy/go-ai/pkg/providerutils"

// byteDanceVideoOptionsSchema mirrors byteDanceVideoModelOptionsSchema (TS
// bytedance-video-model-options.ts; a looseObject, so unknown keys pass).
var byteDanceVideoOptionsSchema = providerutils.OptionSchema{
	"watermark":       providerutils.OptNullable(providerutils.OptBool),
	"generateAudio":   providerutils.OptNullable(providerutils.OptBool),
	"cameraFixed":     providerutils.OptNullable(providerutils.OptBool),
	"returnLastFrame": providerutils.OptNullable(providerutils.OptBool),
	"serviceTier":     providerutils.OptNullable(providerutils.OptEnum("default", "flex")),
	"draft":           providerutils.OptNullable(providerutils.OptBool),
	"lastFrameImage":  providerutils.OptNullable(providerutils.OptString),
	"referenceImages": providerutils.OptNullable(providerutils.OptArray(providerutils.OptString, 0, -1)),
	"referenceVideos": providerutils.OptNullable(providerutils.OptArray(providerutils.OptString, 0, -1)),
	"referenceAudio":  providerutils.OptNullable(providerutils.OptArray(providerutils.OptString, 0, -1)),
	"pollIntervalMs":  providerutils.OptNullable(providerutils.OptPositive(false)),
	"pollTimeoutMs":   providerutils.OptNullable(providerutils.OptPositive(false)),
}

// byteDanceImageOptionsSchema mirrors byteDanceImageModelOptionsSchema (TS
// bytedance-image-model-options.ts).
var byteDanceImageOptionsSchema = providerutils.OptionSchema{
	"watermark":                 providerutils.OptNullable(providerutils.OptBool),
	"outputFormat":              providerutils.OptNullable(providerutils.OptEnum("png", "jpeg")),
	"size":                      providerutils.OptNullable(providerutils.OptString),
	"sequentialImageGeneration": providerutils.OptNullable(providerutils.OptEnum("auto", "disabled")),
	"maxImages":                 providerutils.OptNullable(providerutils.OptPositive(true)),
	"optimizePromptMode":        providerutils.OptNullable(providerutils.OptEnum("standard", "fast")),
}

// validateByteDanceOptions is parseProviderOptions for providerOptions.bytedance.
// The options are read through their JSON form (typed option structs, typed
// slices and pointers validate like the equivalent JSON); a typed nil pointer
// reads as null, which is absent.
func validateByteDanceOptions(providerOptions map[string]interface{}, schema providerutils.OptionSchema) error {
	_, err := providerutils.ParseProviderOptions("bytedance", providerutils.NormalizeOptionsJSON(providerOptions), schema)
	return err
}
