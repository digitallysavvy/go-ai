package heygen

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"reflect"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Asset types accepted in HeyGen provider options.
const (
	AssetTypeURL     = "url"
	AssetTypeAssetID = "asset_id"
	AssetTypeBase64  = "base64"
)

// VideoAsset is an input asset: an HTTPS URL, an existing HeyGen asset ID, or
// inline base64 data (TS HeyGenVideoAsset).
type VideoAsset struct {
	// Type is "url", "asset_id", or "base64".
	Type string `json:"type"`
	// URL is the HTTPS URL for type "url".
	URL string `json:"url,omitempty"`
	// AssetID is the existing workspace asset for type "asset_id".
	AssetID string `json:"assetId,omitempty"`
	// MediaType is the media type for type "base64".
	MediaType string `json:"mediaType,omitempty"`
	// Data is the base64 payload for type "base64".
	Data string `json:"data,omitempty"`
}

// VideoModelOptions are the providerOptions.heygen options for video
// generation (TS HeyGenVideoModelOptions).
type VideoModelOptions struct {
	// Mode is inferred from the supplied image and references when empty:
	// "text_to_video", "image_to_video", or "reference_to_video".
	Mode string `json:"mode,omitempty"`
	// Resolution is the output size class ("480p", "768p", "1080p", "2k"). It
	// takes precedence over the standard resolution option.
	Resolution string `json:"resolution,omitempty"`
	// PromptEnhancement is "turbo", "quality", "ultraquality", or
	// "disabled". The API default is quality; use "disabled" to preserve the
	// original prompt.
	PromptEnhancement string `json:"promptEnhancement,omitempty"`
	// Image is the first frame, including an existing HeyGen asset. It cannot
	// be combined with a standard image.
	Image *VideoAsset `json:"image,omitempty"`
	// ReferenceImages are appended after standard image references (max 9).
	ReferenceImages []VideoAsset `json:"referenceImages,omitempty"`
	// ReferenceVideos are appended after standard video references (max 3).
	ReferenceVideos []VideoAsset `json:"referenceVideos,omitempty"`
	// ReferenceAudio are appended after standard audio references (max 3).
	ReferenceAudio []VideoAsset `json:"referenceAudio,omitempty"`
}

// invalidOptions is the TS parseProviderOptions failure: the message is
// "invalid heygen provider options" and the schema problem is the cause.
func invalidOptions(msg string) error {
	return providererrors.NewArgumentError("providerOptions", "invalid heygen provider options", errors.New(msg))
}

// zodHTTPSURL is TS z.url().startsWith('https://'): zod 4 $ZodURL accepts
// the value when the WHATWG URL parser parses its JS-trimmed form
// (URL.canParse), and then replaces it with that form minus every ASCII tab,
// LF and CR (ZodURLValue), which the startsWith check reads. It returns the
// parsed value and whether both checks pass.
func zodHTTPSURL(raw string) (string, bool) {
	if _, err := urlnorm.Parse(providerutils.JSTrim(raw)); err != nil {
		return raw, false
	}
	value := providerutils.ZodURLValue(raw)
	return value, strings.HasPrefix(value, "https://")
}

func isHTTPSURL(raw string) bool {
	_, ok := zodHTTPSURL(raw)
	return ok
}

// validateAssetShape checks one heygenVideoAssetSchema member. A url asset's
// URL becomes the z.url() output, as TS parseProviderOptions returns it.
func validateAssetShape(a *VideoAsset, field string) error {
	switch a.Type {
	case AssetTypeURL:
		value, ok := zodHTTPSURL(a.URL)
		if !ok {
			return invalidOptions(field + ".url must be an absolute HTTPS URL")
		}
		a.URL = value
	case AssetTypeAssetID:
		if a.AssetID == "" {
			return invalidOptions(field + ".assetId must not be empty")
		}
	case AssetTypeBase64:
		if a.MediaType == "" || a.Data == "" {
			return invalidOptions(field + " base64 assets require mediaType and data")
		}
	default:
		return invalidOptions(field + ".type must be one of url, asset_id, base64")
	}
	return nil
}

// parseVideoModelOptions parses and validates providerOptions.heygen,
// mirroring parseProviderOptions with heygenVideoModelOptionsSchema. It
// returns nil options when no heygen options were supplied.
func parseVideoModelOptions(providerOptions map[string]interface{}) (*VideoModelOptions, error) {
	raw, ok := providerOptions["heygen"]
	if !ok || raw == nil {
		return nil, nil
	}
	// A typed nil pointer is an absent option, like undefined in TS (it used
	// to panic in validateVideoModelOptions).
	// A nil map or slice is absent too.
	if rv := reflect.ValueOf(raw); (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Map || rv.Kind() == reflect.Slice) && rv.IsNil() {
		return nil, nil
	}
	if _, isMap := raw.(map[string]interface{}); !isMap {
		if typed, isTyped := raw.(*VideoModelOptions); isTyped {
			return validateVideoModelOptions(typed)
		}
		if typed, isTyped := raw.(VideoModelOptions); isTyped {
			return validateVideoModelOptions(&typed)
		}
		// Typed-option ruling: another Go-typed object (map[string]string,
		// a struct) is read in its JSON form.
		if _, isObject := providerutils.NormalizeOptionsJSON(map[string]interface{}{"heygen": raw})["heygen"].(map[string]interface{}); !isObject {
			return nil, invalidOptions("expected an object")
		}
	}
	// heygenVideoOptions fields are .optional(): an explicit null fails
	// (zod accepts undefined, not null).
	if m, ok := providerutils.NormalizeOptionsJSON(map[string]interface{}{"heygen": raw})["heygen"].(map[string]interface{}); ok {
		for _, key := range []string{"mode", "resolution", "promptEnhancement", "image", "referenceImages", "referenceVideos", "referenceAudio"} {
			if v, present := m[key]; present && v == nil {
				return nil, invalidOptions(key + ": invalid input, received null")
			}
		}
	}
	data, err := jsonstr.StdMarshalOmittingUnsupported(raw)
	if err != nil {
		return nil, invalidOptions(err.Error())
	}
	// z.object ignores a key it does not declare; encoding/json would match
	// "Mode" or "MODE" to the mode field, so keep only the exact keys.
	data, err = exactKeyJSON(data, videoModelOptionKeys)
	if err != nil {
		return nil, invalidOptions(err.Error())
	}
	var opts VideoModelOptions
	if err := json.Unmarshal(data, &opts); err != nil {
		return nil, invalidOptions(err.Error())
	}
	return validateVideoModelOptions(&opts)
}

var videoModelOptionKeys = []string{"mode", "resolution", "promptEnhancement", "image", "referenceImages", "referenceVideos", "referenceAudio"}

// exactKeyJSON returns the JSON object data reduced to the members whose key
// is exactly one of keys. A value that is not an object is returned as is.
func exactKeyJSON(data []byte, keys []string) ([]byte, error) {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil || members == nil {
		return data, nil
	}
	kept := make(map[string]json.RawMessage, len(keys))
	for _, k := range keys {
		if v, ok := members[k]; ok {
			kept[k] = v
		}
	}
	return json.Marshal(kept)
}

// UnmarshalJSON reads one heygenVideoAssetSchema member. The zod
// discriminated union parses only the fields of the variant its type names,
// so a field of another variant (for example data on a url asset) is
// ignored whatever its type, and keys match exactly.
func (a *VideoAsset) UnmarshalJSON(data []byte) error {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	if members == nil {
		return errors.New("expected an asset object, received null")
	}
	*a = VideoAsset{}
	var kind interface{}
	if raw, ok := members["type"]; ok {
		if err := json.Unmarshal(raw, &kind); err != nil {
			return err
		}
	}
	typeName, isString := kind.(string)
	if !isString {
		return nil // Type stays empty: the shape check rejects it
	}
	a.Type = typeName
	var fields []string
	switch typeName {
	case AssetTypeURL:
		fields = []string{"url"}
	case AssetTypeAssetID:
		fields = []string{"assetId"}
	case AssetTypeBase64:
		fields = []string{"mediaType", "data"}
	default:
		return nil
	}
	for _, name := range fields {
		raw, ok := members[name]
		if !ok {
			continue
		}
		var value interface{}
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		if value == nil {
			continue // null: left empty, rejected by the shape check
		}
		text, isText := value.(string)
		if !isText {
			return fmt.Errorf("%s.%s: expected string", typeName, name)
		}
		switch name {
		case "url":
			a.URL = text
		case "assetId":
			a.AssetID = text
		case "mediaType":
			a.MediaType = text
		case "data":
			a.Data = text
		}
	}
	return nil
}

func validateVideoModelOptions(in *VideoModelOptions) (*VideoModelOptions, error) {
	// Work on a copy: the parsed url values must not write into a caller's
	// typed options.
	copied := *in
	opts := &copied
	opts.ReferenceImages = append([]VideoAsset(nil), in.ReferenceImages...)
	opts.ReferenceVideos = append([]VideoAsset(nil), in.ReferenceVideos...)
	opts.ReferenceAudio = append([]VideoAsset(nil), in.ReferenceAudio...)
	switch opts.Mode {
	case "", "text_to_video", "image_to_video", "reference_to_video":
	default:
		return nil, invalidOptions(fmt.Sprintf("mode %q is not one of text_to_video, image_to_video, reference_to_video", opts.Mode))
	}
	switch opts.Resolution {
	case "", "480p", "768p", "1080p", "2k":
	default:
		return nil, invalidOptions(fmt.Sprintf("resolution %q is not one of 480p, 768p, 1080p, 2k", opts.Resolution))
	}
	switch opts.PromptEnhancement {
	case "", "turbo", "quality", "ultraquality", "disabled":
	default:
		return nil, invalidOptions(fmt.Sprintf("promptEnhancement %q is not one of turbo, quality, ultraquality, disabled", opts.PromptEnhancement))
	}
	if opts.Image != nil {
		image := *opts.Image
		if err := validateAssetShape(&image, "image"); err != nil {
			return nil, err
		}
		opts.Image = &image
	}
	for _, group := range []struct {
		name   string
		assets []VideoAsset
		max    int
	}{
		{"referenceImages", opts.ReferenceImages, 9},
		{"referenceVideos", opts.ReferenceVideos, 3},
		{"referenceAudio", opts.ReferenceAudio, 3},
	} {
		if len(group.assets) > group.max {
			return nil, invalidOptions(fmt.Sprintf("%s accepts at most %d assets", group.name, group.max))
		}
		for i := range group.assets {
			if err := validateAssetShape(&group.assets[i], group.name); err != nil {
				return nil, err
			}
		}
	}
	return opts, nil
}
