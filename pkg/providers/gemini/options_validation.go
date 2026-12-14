package gemini

import (
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"math"
	"reflect"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

var (
	harmCategories = []string{
		"HARM_CATEGORY_UNSPECIFIED", "HARM_CATEGORY_HATE_SPEECH", "HARM_CATEGORY_DANGEROUS_CONTENT",
		"HARM_CATEGORY_HARASSMENT", "HARM_CATEGORY_SEXUALLY_EXPLICIT", "HARM_CATEGORY_CIVIC_INTEGRITY",
		"HARM_CATEGORY_IMAGE_HATE", "HARM_CATEGORY_IMAGE_DANGEROUS_CONTENT", "HARM_CATEGORY_IMAGE_HARASSMENT",
		"HARM_CATEGORY_IMAGE_SEXUALLY_EXPLICIT", "HARM_CATEGORY_JAILBREAK",
	}
	harmThresholds = []string{
		"HARM_BLOCK_THRESHOLD_UNSPECIFIED", "BLOCK_LOW_AND_ABOVE", "BLOCK_MEDIUM_AND_ABOVE",
		"BLOCK_ONLY_HIGH", "BLOCK_NONE", "OFF",
	}
	mediaResolutions = []string{
		"MEDIA_RESOLUTION_UNSPECIFIED", "MEDIA_RESOLUTION_LOW", "MEDIA_RESOLUTION_MEDIUM", "MEDIA_RESOLUTION_HIGH",
	}
	imageAspectRatios = []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9", "1:8", "8:1", "1:4", "4:1"}
)

// validateLanguageModelOptions mirrors the zod validation TS runs on
// providerOptions.<name> with googleLanguageModelOptions: a value of the wrong
// type or outside an enum fails the call with an InvalidArgumentError (unknown
// keys are ignored, like z.object).
func validateLanguageModelOptions(name string, opts map[string]interface{}) error {
	if err := checkLanguageModelOptions(opts); err != nil {
		return providererrors.NewArgumentError("providerOptions", fmt.Sprintf("invalid %s provider options", name), err)
	}
	return nil
}

// languageOptionKeys are the optional (not nullable) keys of
// googleLanguageModelOptions and of its nested objects: zod `.optional()`
// accepts undefined but rejects null, so a key present with a nil value fails.
var languageOptionKeys = map[string][]string{
	"": {"responseModalities", "thinkingConfig", "cachedContent", "structuredOutputs", "safetySettings", "threshold",
		"audioTimestamp", "labels", "mediaResolution", "imageConfig", "retrievalConfig", "streamFunctionCallArguments",
		"serviceTier", "continuationToken", "sharedRequestType", "requestType"},
	"thinkingConfig":                 {"thinkingBudget", "includeThoughts", "thinkingLevel"},
	"imageConfig":                    {"aspectRatio", "imageSize", "personGeneration", "prominentPeople", "imageOutputOptions"},
	"imageConfig.imageOutputOptions": {"mimeType", "compressionQuality"},
	"retrievalConfig":                {"latLng"},
}

func rejectNullOptionKeys(path string, m map[string]interface{}) error {
	for _, k := range languageOptionKeys[path] {
		if v, present := m[k]; present && v == nil {
			name := k
			if path != "" {
				name = path + "." + k
			}
			return fmt.Errorf("%s: expected %s, received null", name, "value")
		}
	}
	return nil
}

func checkLanguageModelOptions(opts map[string]interface{}) error {
	if err := rejectNullOptionKeys("", opts); err != nil {
		return err
	}
	for _, path := range []string{"thinkingConfig", "imageConfig", "retrievalConfig"} {
		if m, ok := opts[path].(map[string]interface{}); ok {
			if err := rejectNullOptionKeys(path, m); err != nil {
				return err
			}
			if path == "imageConfig" {
				if o, ok := m["imageOutputOptions"].(map[string]interface{}); ok {
					if err := rejectNullOptionKeys("imageConfig.imageOutputOptions", o); err != nil {
						return err
					}
				}
			}
			if path == "retrievalConfig" {
				if ll, ok := m["latLng"].(map[string]interface{}); ok {
					for _, k := range []string{"latitude", "longitude"} {
						if v, present := ll[k]; present && v == nil {
							return fmt.Errorf("retrievalConfig.latLng.%s: expected number, received null", k)
						}
					}
				}
			}
		}
	}
	if v, ok := opts["responseModalities"]; ok && v != nil {
		list, isList := toInterfaceSlice(v)
		if !isList {
			return cycleguard.Errorf("responseModalities: expected array, received %T", v)
		}
		for i, e := range list {
			if e == nil {
				// z.enum rejects null; enumValue treats nil as an absent optional.
				return fmt.Errorf("responseModalities[%d]: invalid option <nil>, expected one of [TEXT IMAGE AUDIO]", i)
			}
			if err := enumValue(fmt.Sprintf("responseModalities[%d]", i), e, "TEXT", "IMAGE", "AUDIO"); err != nil {
				return err
			}
		}
	}
	if v, ok := opts["thinkingConfig"]; ok && v != nil {
		m, isMap := v.(map[string]interface{})
		if !isMap {
			return cycleguard.Errorf("thinkingConfig: expected object, received %T", v)
		}
		if err := numberField("thinkingConfig.thinkingBudget", m["thinkingBudget"]); err != nil {
			return err
		}
		if err := boolField("thinkingConfig.includeThoughts", m["includeThoughts"]); err != nil {
			return err
		}
		if err := enumValue("thinkingConfig.thinkingLevel", m["thinkingLevel"], "minimal", "low", "medium", "high", "xhigh"); err != nil {
			return err
		}
	}
	if err := stringField("cachedContent", opts["cachedContent"]); err != nil {
		return err
	}
	if err := boolField("structuredOutputs", opts["structuredOutputs"]); err != nil {
		return err
	}
	if v, ok := opts["safetySettings"]; ok && v != nil {
		list, isList := toInterfaceSlice(v)
		if !isList {
			return cycleguard.Errorf("safetySettings: expected array, received %T", v)
		}
		for i, e := range list {
			m, isMap := e.(map[string]interface{})
			if !isMap {
				return cycleguard.Errorf("safetySettings[%d]: expected object, received %T", i, e)
			}
			if m["category"] == nil {
				return fmt.Errorf("safetySettings[%d].category: required", i)
			}
			if m["threshold"] == nil {
				return fmt.Errorf("safetySettings[%d].threshold: required", i)
			}
			if err := enumValue(fmt.Sprintf("safetySettings[%d].category", i), m["category"], harmCategories...); err != nil {
				return err
			}
			if err := enumValue(fmt.Sprintf("safetySettings[%d].threshold", i), m["threshold"], harmThresholds...); err != nil {
				return err
			}
		}
	}
	if err := enumValue("threshold", opts["threshold"], harmThresholds...); err != nil {
		return err
	}
	if err := boolField("audioTimestamp", opts["audioTimestamp"]); err != nil {
		return err
	}
	if v, ok := opts["labels"]; ok && v != nil {
		m, isMap := v.(map[string]interface{})
		if !isMap {
			if sm, isStrMap := v.(map[string]string); isStrMap {
				_ = sm
				m = nil
			} else {
				return cycleguard.Errorf("labels: expected object, received %T", v)
			}
		}
		for k, val := range m {
			if _, isStr := val.(string); !isStr {
				return cycleguard.Errorf("labels.%s: expected string, received %T", k, val)
			}
		}
	}
	if err := enumValue("mediaResolution", opts["mediaResolution"], mediaResolutions...); err != nil {
		return err
	}
	if v, ok := opts["imageConfig"]; ok && v != nil {
		m, isMap := v.(map[string]interface{})
		if !isMap {
			return cycleguard.Errorf("imageConfig: expected object, received %T", v)
		}
		if err := enumValue("imageConfig.aspectRatio", m["aspectRatio"], imageAspectRatios...); err != nil {
			return err
		}
		if err := enumValue("imageConfig.imageSize", m["imageSize"], "1K", "2K", "4K", "512"); err != nil {
			return err
		}
		if err := enumValue("imageConfig.personGeneration", m["personGeneration"],
			"PERSON_GENERATION_UNSPECIFIED", "ALLOW_ALL", "ALLOW_ADULT", "ALLOW_NONE"); err != nil {
			return err
		}
		if err := enumValue("imageConfig.prominentPeople", m["prominentPeople"],
			"PROMINENT_PEOPLE_UNSPECIFIED", "ALLOW_PROMINENT_PEOPLE", "BLOCK_PROMINENT_PEOPLE"); err != nil {
			return err
		}
		if o, ok := m["imageOutputOptions"]; ok && o != nil {
			om, isMap := o.(map[string]interface{})
			if !isMap {
				return cycleguard.Errorf("imageConfig.imageOutputOptions: expected object, received %T", o)
			}
			if err := enumValue("imageConfig.imageOutputOptions.mimeType", om["mimeType"], "image/jpeg", "image/png"); err != nil {
				return err
			}
			if err := numberField("imageConfig.imageOutputOptions.compressionQuality", om["compressionQuality"]); err != nil {
				return err
			}
		}
	}
	if v, ok := opts["retrievalConfig"]; ok && v != nil {
		m, isMap := v.(map[string]interface{})
		if !isMap {
			return cycleguard.Errorf("retrievalConfig: expected object, received %T", v)
		}
		if ll, ok := m["latLng"]; ok && ll != nil {
			lm, isMap := ll.(map[string]interface{})
			if !isMap {
				return cycleguard.Errorf("retrievalConfig.latLng: expected object, received %T", ll)
			}
			for _, k := range []string{"latitude", "longitude"} {
				if lm[k] == nil {
					return fmt.Errorf("retrievalConfig.latLng.%s: required", k)
				}
				if err := numberField("retrievalConfig.latLng."+k, lm[k]); err != nil {
					return err
				}
			}
		}
	}
	if err := boolField("streamFunctionCallArguments", opts["streamFunctionCallArguments"]); err != nil {
		return err
	}
	if err := enumValue("serviceTier", opts["serviceTier"], "standard", "flex", "priority"); err != nil {
		return err
	}
	if err := stringField("continuationToken", opts["continuationToken"]); err != nil {
		return err
	}
	if err := enumValue("sharedRequestType", opts["sharedRequestType"], "priority", "flex", "standard"); err != nil {
		return err
	}
	return enumValue("requestType", opts["requestType"], "shared")
}

func toInterfaceSlice(v interface{}) ([]interface{}, bool) {
	switch x := v.(type) {
	case []interface{}:
		return x, true
	case []string:
		out := make([]interface{}, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out, true
	}
	return nil, false
}

func enumValue(field string, v interface{}, allowed ...string) error {
	if v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		for _, a := range allowed {
			if s == a {
				return nil
			}
		}
	}
	return fmt.Errorf("%s: invalid option %s, expected one of %v", field, cycleguard.Sprint(v), allowed)
}

func boolField(field string, v interface{}) error {
	if v == nil {
		return nil
	}
	if _, ok := v.(bool); !ok {
		return cycleguard.Errorf("%s: expected boolean, received %T", field, v)
	}
	return nil
}

func stringField(field string, v interface{}) error {
	if v == nil {
		return nil
	}
	if _, ok := v.(string); !ok {
		return cycleguard.Errorf("%s: expected string, received %T", field, v)
	}
	return nil
}

// numberField is z.number(): any Go integer kind, or a finite float (zod 4
// rejects NaN and ±Infinity).
func numberField(field string, v interface{}) error {
	if v == nil {
		return nil
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return nil
	case reflect.Float32, reflect.Float64:
		if f := rv.Float(); !math.IsNaN(f) && !math.IsInf(f, 0) {
			return nil
		}
	}
	return cycleguard.Errorf("%s: expected number, received %T", field, v)
}

// pickKeys is z.object({...}) output: only the declared keys survive the
// parse; an unknown key is dropped, not forwarded.
func pickKeys(m map[string]interface{}, keys ...string) map[string]interface{} {
	out := make(map[string]interface{}, len(keys))
	for _, k := range keys {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}

// stripLanguageModelOptions returns opts as the TS zod parse of
// googleLanguageModelOptions outputs it: nested z.object values (thinkingConfig,
// safetySettings items, imageConfig and its imageOutputOptions, retrievalConfig
// and its latLng) keep only their declared keys. opts is validated first and is
// not modified.
func stripLanguageModelOptions(opts map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(opts))
	for k, v := range opts {
		out[k] = v
	}
	if m, ok := opts["thinkingConfig"].(map[string]interface{}); ok {
		out["thinkingConfig"] = pickKeys(m, "thinkingBudget", "includeThoughts", "thinkingLevel")
	}
	if list, ok := toInterfaceSlice(opts["safetySettings"]); ok {
		items := make([]interface{}, len(list))
		for i, e := range list {
			if m, isMap := e.(map[string]interface{}); isMap {
				e = pickKeys(m, "category", "threshold")
			}
			items[i] = e
		}
		out["safetySettings"] = items
	}
	if m, ok := opts["imageConfig"].(map[string]interface{}); ok {
		ic := pickKeys(m, "aspectRatio", "imageSize", "personGeneration", "prominentPeople", "imageOutputOptions")
		if o, isMap := ic["imageOutputOptions"].(map[string]interface{}); isMap {
			ic["imageOutputOptions"] = pickKeys(o, "mimeType", "compressionQuality")
		}
		out["imageConfig"] = ic
	}
	if m, ok := opts["retrievalConfig"].(map[string]interface{}); ok {
		rc := pickKeys(m, "latLng")
		if ll, isMap := rc["latLng"].(map[string]interface{}); isMap {
			rc["latLng"] = pickKeys(ll, "latitude", "longitude")
		}
		out["retrievalConfig"] = rc
	}
	return out
}
