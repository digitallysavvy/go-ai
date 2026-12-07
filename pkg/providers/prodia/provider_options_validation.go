package prodia

import "github.com/digitallysavvy/go-ai/pkg/providerutils"

// prodiaImageOptionsSchema is prodiaImageModelOptionsSchema
// (prodia-image-model-options.ts).
var prodiaImageOptionsSchema = func() providerutils.OptionSchema {
	one, four, min, max := 1, 4, 256, 1920
	return providerutils.OptionSchema{
		"steps":  providerutils.OptInt(&one, &four),
		"width":  providerutils.OptInt(&min, &max),
		"height": providerutils.OptInt(&min, &max),
		"stylePreset": providerutils.OptEnum("3d-model", "analog-film", "anime", "cinematic", "comic-book",
			"digital-art", "enhance", "fantasy-art", "isometric", "line-art", "low-poly", "neon-punk", "origami",
			"photographic", "pixel-art", "texture", "craft-clay"),
		"loras":       providerutils.OptArray(providerutils.OptString, 0, 3),
		"progressive": providerutils.OptBool,
	}
}()

// prodiaLanguageOptionsSchema is prodiaLanguageModelOptionsSchema.
var prodiaLanguageOptionsSchema = providerutils.OptionSchema{
	"aspectRatio": providerutils.OptEnum("1:1", "2:3", "3:2", "4:5", "5:4", "4:7", "7:4", "9:16", "16:9", "9:21", "21:9"),
}

// prodiaVideoOptionsSchema is prodiaVideoModelOptionsSchema.
var prodiaVideoOptionsSchema = providerutils.OptionSchema{
	"resolution": providerutils.OptString,
}

func validateImageOptions(providerOptions map[string]interface{}) error {
	return validateProdiaOptions(providerOptions, prodiaImageOptionsSchema)
}

func validateLanguageOptions(providerOptions map[string]interface{}) error {
	return validateProdiaOptions(providerOptions, prodiaLanguageOptionsSchema)
}

func validateVideoOptions(providerOptions map[string]interface{}) error {
	return validateProdiaOptions(providerOptions, prodiaVideoOptionsSchema)
}

// validateProdiaOptions is parseProviderOptions: a typed options struct is read
// through its JSON form (json tags are the TS keys), so it is validated like the
// equivalent map; a typed nil pointer, nil map or nil slice is absent.
func validateProdiaOptions(providerOptions map[string]interface{}, schema providerutils.OptionSchema) error {
	_, err := providerutils.ParseProviderOptions("prodia", providerutils.NormalizeOptionsJSON(providerOptions), schema)
	return err
}
