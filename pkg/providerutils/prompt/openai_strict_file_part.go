package prompt

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func unsupportedFilePart(functionality string) error {
	return &providererrors.UnsupportedFunctionalityError{Functionality: functionality}
}

// ResolveFullMediaType is TS resolveFullMediaType for a file part: it exposes
// the strict resolver to providers outside this package. inline reports that
// data holds the part's bytes (data.type === 'data').
func ResolveFullMediaType(mediaType string, data []byte, inline bool) (string, error) {
	return resolveFullMediaTypeStrict(mediaType, data, inline)
}

// resolveFullMediaTypeStrict is TS resolveFullMediaType for a file part: a full
// type/subtype is returned as is, a top-level-only or wildcard type is sniffed
// from inline bytes, and anything else is an UnsupportedFunctionalityError.
func resolveFullMediaTypeStrict(mediaType string, data []byte, inline bool) (string, error) {
	if isFullMediaType(mediaType) {
		return mediaType, nil
	}
	if inline {
		if detected, ok := fileutil.DetectMediaTypeSignature(data, topLevelMediaType(mediaType)); ok && detected != "" {
			return detected, nil
		}
		return "", unsupportedFilePart(fmt.Sprintf("file of media type \"%s\" must specify subtype since it could not be auto-detected", mediaType))
	}
	return "", unsupportedFilePart(fmt.Sprintf("file of media type \"%s\" must specify subtype since it is not passed as inline bytes", mediaType))
}

// openAIStrictFilePart converts a user file part the way the TS converter for
// mode does, including its UnsupportedFunctionalityError cases. It returns
// (nil, nil) when the legacy conversion should handle the part (provider
// references).
func openAIStrictFilePart(file types.FileContent, mode FilePartMode, refs *providerRefResolver) (map[string]interface{}, error) {
	if !file.FileData.IsZero() {
		if normalized, err := NormalizeFileContent(file); err == nil {
			file = normalized
		}
	}
	if file.FileData.Type == types.FileDataTypeReference || file.Reference != "" {
		return nil, nil
	}
	if file.FileData.Type == types.FileDataTypeText || file.Text != "" {
		// TS 5f19ea5c61: openai-compatible sends inline text data of a text/*
		// media type as a text part (the caller spreads the part metadata);
		// OpenAI chat and Groq still reject text file parts.
		if mode == FilePartsOpenAICompatible && topLevelMediaType(firstNonEmpty(file.MediaType, file.MimeType, file.FileData.MediaType)) == "text" {
			text := file.FileData.Text
			if file.FileData.Type != types.FileDataTypeText {
				text = file.Text
			}
			return map[string]interface{}{"type": "text", "text": text}, nil
		}
		return nil, unsupportedFilePart("text file parts")
	}

	mediaType := firstNonEmpty(file.MediaType, file.MimeType, file.FileData.MediaType)
	top := topLevelMediaType(mediaType)
	isURL := file.FileData.Type == types.FileDataTypeURL || (file.URL != "" && len(file.Data) == 0)
	inline := !isURL

	// TS convertToBase64(part.data.data) returns a string payload as is, and
	// detectMediaType decodes only its sniffed prefix (decodePrefix).
	payloadString := len(file.Data) == 0 && file.FileData.Type == types.FileDataTypeData && file.FileData.DataString != ""
	payload := file.FileData.DataString
	if !payloadString {
		payload = base64.StdEncoding.EncodeToString(file.Data)
	}
	resolve := func(inline bool) (string, error) {
		if payloadString && inline && !isFullMediaType(mediaType) {
			detected, ok, err := fileutil.DetectMediaTypeSignatureBase64(payload, topLevelMediaType(mediaType))
			if err != nil {
				return "", err
			}
			if ok && detected != "" {
				return detected, nil
			}
			return "", unsupportedFilePart(fmt.Sprintf("file of media type \"%s\" must specify subtype since it could not be auto-detected", mediaType))
		}
		return resolveFullMediaTypeStrict(mediaType, file.Data, inline)
	}

	dataURL := func() (string, error) {
		full, err := resolve(inline)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("data:%s;base64,%s", full, payload), nil
	}
	mediaURL := func() (string, error) {
		if isURL {
			return file.URL, nil
		}
		return dataURL()
	}

	if mode == FilePartsGroq {
		if top != "image" {
			return nil, unsupportedFilePart("Non-image file content parts")
		}
		url, err := mediaURL()
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": url}}, nil
	}

	if top == "image" {
		url, err := mediaURL()
		if err != nil {
			return nil, err
		}
		image := map[string]interface{}{"url": url}
		if mode == FilePartsOpenAIChat {
			if detail := openAIImageDetail(file.ProviderOptions); detail != nil {
				image["detail"] = detail
			}
		}
		return map[string]interface{}{"type": "image_url", "image_url": image}, nil
	}

	if mode == FilePartsOpenAICompatible && top == "video" {
		url, err := mediaURL()
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"type": "video_url", "video_url": map[string]interface{}{"url": url}}, nil
	}

	if top == "audio" {
		if isURL {
			return nil, unsupportedFilePart("audio file parts with URLs")
		}
		full, err := resolve(true)
		if err != nil {
			return nil, err
		}
		var format string
		switch full {
		case "audio/wav":
			format = "wav"
		case "audio/mp3", "audio/mpeg":
			format = "mp3"
		default:
			if mode == FilePartsOpenAICompatible {
				return nil, unsupportedFilePart("audio media type " + full)
			}
			return nil, unsupportedFilePart("audio content parts with media type " + full)
		}
		return map[string]interface{}{"type": "input_audio", "input_audio": map[string]interface{}{
			"data": payload, "format": format,
		}}, nil
	}

	if mode == FilePartsOpenAICompatible {
		switch top {
		case "application":
			if isURL {
				return nil, unsupportedFilePart("PDF file parts with URLs")
			}
			full, err := resolve(true)
			if err != nil {
				return nil, err
			}
			if full != "application/pdf" {
				return nil, unsupportedFilePart("file part media type " + full)
			}
			return pdfFilePart(file, payload), nil
		case "text":
			if isURL {
				return map[string]interface{}{"type": "text", "text": file.URL}, nil
			}
			text := file.Data
			if payloadString {
				// TS new TextDecoder().decode(convertBase64ToUint8Array(s)).
				decoded, err := fileutil.ConvertBase64ToBytes(payload)
				if err != nil {
					return nil, err
				}
				text = decoded
			}
			return map[string]interface{}{"type": "text", "text": DecodeUTF8Text(text)}, nil
		}
		return nil, unsupportedFilePart("file part media type " + mediaType)
	}

	// FilePartsOpenAIChat: everything left must be a PDF.
	full, err := resolve(inline)
	if err != nil {
		return nil, err
	}
	if full != "application/pdf" {
		return nil, unsupportedFilePart("file part media type " + full)
	}
	if isURL {
		return nil, unsupportedFilePart("PDF file parts with URLs")
	}
	return pdfFilePart(file, payload), nil
}

// pdfFilePart builds the PDF file part; payload is the base64 data (a string
// payload as given, TS convertToBase64).
func pdfFilePart(file types.FileContent, payload string) map[string]interface{} {
	fileObject := map[string]interface{}{
		"file_data": "data:application/pdf;base64," + payload,
	}
	if file.Filename != "" {
		fileObject["filename"] = file.Filename
	}
	return map[string]interface{}{"type": "file", "file": fileObject}
}

// DecodeUTF8Text is TS new TextDecoder().decode(bytes) (WHATWG UTF-8 decode,
// not fatal): a leading BOM is dropped and every maximal invalid subpart
// becomes one U+FFFD.
func DecodeUTF8Text(b []byte) string { return textdecode.UTF8(b) }

// ValidateToolChoiceType is the exhaustive-check default of the TS
// prepareTools tool choice switch (openai chat and Responses,
// openai-compatible, alibaba, moonshot, xai Responses, anthropic, google,
// groq, mistral, cohere, amazon-bedrock): with at least one
// tool, a tool choice type other than auto, none, required or tool is an
// UnsupportedFunctionalityError "tool choice type: <type>". Without tools TS
// returns before the switch, so nothing is checked.
func ValidateToolChoiceType(tools []types.Tool, choice types.ToolChoice) error {
	if len(tools) == 0 {
		return nil
	}
	switch choice.Type {
	case "", types.ToolChoiceAuto, types.ToolChoiceNone, types.ToolChoiceRequired:
		return nil
	case types.ToolChoiceTool:
		// Round 117 ruling (deliberate difference from TS): a restriction the
		// caller wrote is never silently dropped or sent against a tool the
		// request does not carry. An empty name, a name that is not in the tool
		// list (exact, case-sensitive match) is an error with zero requests.
		for _, t := range tools {
			if toolChoiceNamesTool(t, choice.ToolName) {
				return nil
			}
		}
		return &providererrors.InvalidArgumentError{
			Field:   "toolChoice",
			Message: fmt.Sprintf("tool choice names tool %q, which is not in the tool list", choice.ToolName),
		}
	}
	return unsupportedFilePart("tool choice type: " + string(choice.Type))
}

// ToolChoiceNamesTool reports whether a tool choice naming `name` selects tool t
// (the rule ValidateToolChoiceType applies; a provider that resolves the choice
// against its own tool list must use the same rule, so that a spelling the check
// accepts is never dropped later).
func ToolChoiceNamesTool(t types.Tool, name string) bool { return toolChoiceNamesTool(t, name) }

// CanonicalToolChoice rewrites a named choice to the Name of the tool it selects
// (an exact Name wins over the id spellings), for a provider whose wire names the
// tool by its Name: a spelling the check accepts then reaches the wire as that
// name. Any other choice, and a name no tool carries, is returned unchanged.
func CanonicalToolChoice(tools []types.Tool, choice types.ToolChoice) types.ToolChoice {
	if choice.Type != types.ToolChoiceTool {
		return choice
	}
	for _, t := range tools {
		if t.Name == choice.ToolName {
			return choice
		}
	}
	for _, t := range tools {
		if toolChoiceNamesTool(t, choice.ToolName) && t.Name != "" {
			choice.ToolName = t.Name
			return choice
		}
	}
	return choice
}

// toolChoiceNamesTool reports whether name selects tool t: its name, or for a
// provider-defined tool its id or the id / name without the provider prefix
// ("openai.web_search" is selected by "web_search", as TS selects a provider
// tool by its tool type). The match is exact and case-sensitive; an empty name
// selects nothing.
func toolChoiceNamesTool(t types.Tool, name string) bool {
	if name == "" {
		return false
	}
	if t.Name == name {
		return true
	}
	if !providerutils.IsProviderToolType(t) {
		return false
	}
	for _, id := range []string{providerutils.ProviderToolID(t), t.Name} {
		if id == name {
			return true
		}
		if i := strings.IndexByte(id, '.'); i >= 0 && id[i+1:] == name {
			return true
		}
		// The Anthropic wire name of a provider tool ("bash" for
		// anthropic.bash_20250124): TS selects the tool by the name it sends,
		// and Go sent that spelling as given before round 117 (round 118).
		if wire := AnthropicProviderToolName(id); wire != id && wire == name {
			return true
		}
	}
	return false
}
