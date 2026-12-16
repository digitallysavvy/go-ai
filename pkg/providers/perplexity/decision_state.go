package perplexity

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"regexp"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// maxDecisionImages is the number of images Perplexity Decisions accepts in
// one shared state.
const maxDecisionImages = 8

// decisionImageDataURL is TS /^data:image\/(png|jpeg|webp);base64,/i: a JS
// regexp without the u flag never folds an ASCII letter to a non-ASCII one,
// while Go (?i) matches s against U+017F, so the s is spelled out.
var decisionImageDataURL = regexp.MustCompile(`(?i)^data:image/(png|jpeg|webp);ba(?-i:[sS])e64,`)

// convertToPerplexityDecisionState maps ordered decision state parts to the
// native Perplexity state: text and JSON values pass through unchanged (no
// stringifying), images become {"type":"image_url","image_url":{"url":...}}
// objects, and a single string/object/array is sent as native state while any
// other single JSON value stays inside an array because the API rejects it at
// the top level. Mirrors TS convertToPerplexityDecisionState.
func convertToPerplexityDecisionState(parts []provider.DecisionStatePart) (interface{}, error) {
	converted := make([]interface{}, 0, len(parts))
	for _, part := range parts {
		switch part.Type {
		case "text":
			converted = append(converted, part.Text)
		case "json":
			converted = append(converted, part.Value)
		case "file":
			image, err := perplexityDecisionImage(part)
			if err != nil {
				return nil, err
			}
			converted = append(converted, image)
		default:
			return nil, fmt.Errorf("unknown decision state part type %q", part.Type)
		}
	}

	count, err := countDecisionImages(converted)
	if err != nil {
		return nil, err
	}
	if count > maxDecisionImages {
		return nil, providererrors.NewArgumentError("state", "Perplexity Decisions supports at most 8 images in the shared state.", nil)
	}

	if len(converted) == 1 && isNativeDecisionState(converted[0]) {
		return converted[0], nil
	}
	return converted, nil
}

// isNativeDecisionState is the TS check `single !== null && (typeof single
// === 'string' || typeof single === 'object')` for a Go JSON value of any
// type (typed maps, structs, slices, json.RawMessage, ordered objects): its
// JSON form is a string, an object or an array.
func isNativeDecisionState(v interface{}) bool {
	switch v.(type) {
	case nil:
		return false
	case string, map[string]interface{}, []interface{}:
		return true
	}
	b, err := jsonstr.StdMarshalRecovering(v)
	if err != nil {
		return false
	}
	b = bytes.TrimLeft(b, " \t\r\n")
	return len(b) > 0 && (b[0] == '{' || b[0] == '[' || b[0] == '"')
}

func perplexityDecisionImage(part provider.DecisionStatePart) (map[string]interface{}, error) {
	file := part.File
	if file == nil {
		return nil, &providererrors.UnsupportedFunctionalityError{Functionality: "Perplexity decision file input"}
	}
	declared := file.MediaType
	if declared == "" {
		declared = file.MimeType
	}
	if declared == "" {
		declared = file.FileData.MediaType
	}
	kind := file.FileData.Type
	if kind == "" && len(file.Data) == 0 {
		// The legacy FileContent fields map to the TS data kinds.
		switch {
		case file.URL != "":
			kind = types.FileDataTypeURL
		case file.Reference != "":
			kind = types.FileDataTypeReference
		case file.Text != "":
			kind = types.FileDataTypeText
		}
	}
	if kind != "" && kind != types.FileDataTypeData {
		return nil, &providererrors.UnsupportedFunctionalityError{
			Functionality: fmt.Sprintf("Perplexity decision file input: %s", kind),
		}
	}

	// The base64 payload: a string is forwarded as is, bytes are encoded.
	var encoded string
	var raw []byte
	switch {
	case file.FileData.DataString != "":
		encoded = file.FileData.DataString
	case len(file.FileData.Data) > 0:
		raw = file.FileData.Data
	case len(file.Data) > 0:
		raw = file.Data
	}
	if raw != nil {
		encoded = base64.StdEncoding.EncodeToString(raw)
	}

	mediaType := declared
	// TS isFullMediaType: a non-empty subtype other than "*" ("image/" is not
	// full either).
	if !isFullMediaType(mediaType) {
		// Direct DoDecide calls can bypass core's media type detection.
		var detected string
		var ok bool
		if raw == nil {
			// TS detectMediaType decodes only the sniffed prefix of the
			// string with convertBase64ToUint8Array (base64url, optional
			// padding); a prefix that is not base64 throws (atob).
			var err error
			if detected, ok, err = fileutil.DetectMediaTypeSignatureBase64(encoded, "image"); err != nil {
				return nil, err
			}
		} else {
			detected, ok = fileutil.DetectMediaTypeSignature(raw, "image")
		}
		mediaType = ""
		if ok {
			mediaType = detected
		}
	}
	switch mediaType {
	case "image/png", "image/jpeg", "image/webp":
	default:
		return nil, &providererrors.UnsupportedFunctionalityError{
			Functionality: fmt.Sprintf("Perplexity decision image media type: %s", declared),
		}
	}
	return map[string]interface{}{
		"type":      "image_url",
		"image_url": map[string]interface{}{"url": "data:" + mediaType + ";base64," + encoded},
	}, nil
}

// countDecisionImages counts native image_url objects at any depth, rejecting
// ones that are not PNG, JPEG or WebP base64 data URLs (TS countImages).
func countDecisionImages(value interface{}) (int, error) {
	return countDecisionImagesPath(value, cycleguard.New())
}

// countDecisionImagesPath is countDecisionImages with the containers on the
// current path tracked. ai.Decide rejects a state that contains itself before
// it gets here; a provider called directly can still be handed one, which is
// an argument error here, not a recursion until the stack overflows.
func countDecisionImagesPath(value interface{}, path *cycleguard.Path) (int, error) {
	// done remembers the image count of every container walked to its end
	// without an error: the count of a container does not depend on the path
	// to it, so a state that shares a container by many paths (a Go caller can
	// build one) is counted once per container. A hit is used only where a
	// fresh walk would not reach the nesting limit (cycleguard.Done.Visit).
	done := path.Done()
	tok, skip := done.Visit(value, path)
	if skip {
		return done.Hit(value), nil
	}
	ref, err := path.Enter(value)
	if err != nil {
		if errwalk.Is(err, cycleguard.ErrTooDeep) {
			return 0, providererrors.NewArgumentError("state", "Perplexity Decisions state must not be nested more than 10000 levels deep.", err)
		}
		return 0, providererrors.NewArgumentError("state", "Perplexity Decisions state must not contain a reference cycle.", err)
	}
	defer path.Leave(ref)
	switch v := value.(type) {
	case []interface{}:
		total := 0
		for _, item := range v {
			n, err := countDecisionImagesPath(item, path)
			if err != nil {
				return 0, err
			}
			total += n
		}
		done.FinishVal(tok, path, total)
		return total, nil
	case map[string]interface{}:
		if v["type"] == "image_url" {
			// TS reads the JSON object form, so a typed Go map or struct
			// counts as its JSON object.
			image, _ := decisionJSONForm(v["image_url"]).(map[string]interface{})
			url, _ := image["url"].(string)
			if image == nil || !decisionImageDataURL.MatchString(url) {
				return 0, &providererrors.UnsupportedFunctionalityError{
					Functionality: "Perplexity decision images require PNG, JPEG, or WebP base64 data URLs",
				}
			}
			done.FinishVal(tok, path, 1)
			return 1, nil
		}
		total := 0
		for _, item := range v {
			n, err := countDecisionImagesPath(item, path)
			if err != nil {
				return 0, err
			}
			total += n
		}
		done.FinishVal(tok, path, total)
		return total, nil
	case nil, string, bool, float64, int, int64, json.Number:
		return 0, nil
	default:
		// Any other Go JSON value (typed map, struct, json.RawMessage): TS
		// walks its JSON object form (Object.values).
		switch generic := decisionJSONForm(v).(type) {
		case []interface{}, map[string]interface{}:
			return countDecisionImagesPath(generic, path)
		}
		return 0, nil
	}
}

// decisionJSONForm returns the generic JSON form of a Go JSON value (typed
// map, struct, json.RawMessage); generic values come back unchanged, and a
// value that does not marshal comes back as nil.
func decisionJSONForm(v interface{}) interface{} {
	switch v.(type) {
	case nil, map[string]interface{}, []interface{}, string, bool, float64:
		return v
	}
	b, err := jsonstr.StdMarshalRecovering(v)
	if err != nil {
		return nil
	}
	var generic interface{}
	if json.Unmarshal(b, &generic) != nil {
		return nil
	}
	return generic
}
