package gemini

import (
	"encoding/base64"
	"fmt"
	"strings"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// googleSearchArgsSchema is googleSearchToolArgsBaseSchema() (TS
// google-search.ts): a loose object (unknown keys pass), searchTypes and
// timeRangeFilter optional objects (null rejected like .optional()), both
// timeRangeFilter members required strings.
var googleSearchArgsSchema = providerutils.OptObject(providerutils.OptionSchema{
	"searchTypes": providerutils.OptObject(providerutils.OptionSchema{
		"webSearch":   providerutils.OptObject(providerutils.OptionSchema{}),
		"imageSearch": providerutils.OptObject(providerutils.OptionSchema{}),
	}),
	"timeRangeFilter": providerutils.OptObjectWith(providerutils.OptionSchema{
		"startTime": providerutils.OptString,
		"endTime":   providerutils.OptString,
	}, "startTime", "endTime"),
})

// ImageGoogleSearchArgs validates the image option googleSearch (the args of
// the google_search provider tool the image model adds to its language-model
// call) and returns them. set is false when the option is absent. A value of
// another type, or one that breaks the args schema, is an InvalidArgumentError:
// TS parses it with googleImageModelOptionsSchema, and a string used to turn
// into a search tool with default args.
func ImageGoogleSearchArgs(user map[string]interface{}) (args map[string]interface{}, set bool, err error) {
	v, present := user["googleSearch"]
	if !present {
		return nil, false, nil
	}
	if err := googleSearchArgsSchema("googleSearch", v); err != nil {
		return nil, false, providererrors.NewArgumentError("providerOptions", fmt.Sprintf("invalid googleSearch image option: %v", err), err)
	}
	wrapped, nerr := providerutils.NormalizeOptionsJSONChecked(map[string]interface{}{"v": v})
	if nerr != nil {
		return nil, false, nerr
	}
	m, _ := wrapped["v"].(map[string]interface{})
	return m, true, nil
}

// ValidateImageConfig rejects an imageConfig image option that is present and
// not an object (null counts as absent). Round 117 ruling: a wrong-type option
// is an error like the other image options, never silently ignored (TS parses
// imageConfig with the options schema).
func ValidateImageConfig(user map[string]interface{}) error {
	v, present := user["imageConfig"]
	if !present || v == nil {
		return nil
	}
	if _, isMap := v.(map[string]interface{}); !isMap {
		return providererrors.NewArgumentError("providerOptions", fmt.Sprintf("invalid imageConfig image option: expected an object, received %T", v), nil)
	}
	return nil
}

// ImageCallOptions builds the language-model provider options an image model
// passes to its underlying Gemini language model. It ports the TS
// google-image-model.ts / google-vertex-image-model.ts option handling: the
// caller's options pass through unchanged except that responseModalities is
// forced to ["IMAGE"] (a caller-supplied value is dropped), googleSearch is
// returned separately (it becomes a tool), and imageConfig is the caller's
// imageConfig overlaid with the call's aspectRatio.
//
// legacyImageSizeKeys name top-level Go-only options (e.g. "imageSize",
// "sampleImageSize") that predate imageConfig; they fill imageConfig.imageSize
// when imageConfig does not set it.
func ImageCallOptions(user map[string]interface{}, aspectRatio string, legacyImageSizeKeys ...string) (opts map[string]interface{}, googleSearch interface{}) {
	opts = map[string]interface{}{}
	for k, v := range user {
		switch k {
		case "googleSearch":
			googleSearch = v
		case "responseModalities", "imageConfig":
			// forced / merged below
		default:
			if v != nil {
				opts[k] = v
			}
		}
	}
	opts["responseModalities"] = []string{"IMAGE"}

	imageConfig := map[string]interface{}{}
	// TS sends imageConfig when aspectRatio or the caller's imageConfig is
	// set (`userImageConfig != null`), so an empty caller map is sent as {}.
	ic, userImageConfig := user["imageConfig"].(map[string]interface{})
	userImageConfig = userImageConfig && ic != nil
	if userImageConfig {
		for k, v := range ic {
			imageConfig[k] = v
		}
	}
	if aspectRatio != "" {
		imageConfig["aspectRatio"] = aspectRatio
	}
	for _, key := range legacyImageSizeKeys {
		delete(opts, key)
		if v, ok := user[key]; ok && v != nil {
			if _, set := imageConfig["imageSize"]; !set {
				imageConfig["imageSize"] = v
			}
		}
	}
	if len(imageConfig) > 0 || userImageConfig {
		opts["imageConfig"] = imageConfig
	}
	return opts, googleSearch
}

// ImageOutput is the image data extracted from a language-model result.
type ImageOutput struct {
	Images       [][]byte
	Base64Images []string
	MediaType    string // media type of the first image
}

// ExtractImages collects every inline image file part of a generate result,
// like TS (`part.type === 'file' && mediaType.startsWith('image/')`).
func ExtractImages(content []types.ContentPart) ImageOutput {
	var out ImageOutput
	for _, part := range content {
		file, ok := part.(types.GeneratedFileContent)
		if !ok || !strings.HasPrefix(file.MediaType, "image/") || len(file.Data) == 0 {
			continue
		}
		if out.MediaType == "" {
			out.MediaType = file.MediaType
		}
		out.Images = append(out.Images, file.Data)
		out.Base64Images = append(out.Base64Images, base64.StdEncoding.EncodeToString(file.Data))
	}
	return out
}
