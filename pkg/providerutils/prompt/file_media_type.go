package prompt

import (
	"errors"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// ErrFileMediaTypeMissing is TS convertPartToLanguageModelPart's
// `new Error('Media type is missing for file part')`
// (convert-to-language-model-prompt.ts).
var ErrFileMediaTypeMissing = errors.New("Media type is missing for file part") //nolint:staticcheck // TS text

// checkFileMediaTypes is the last step of TS convertPartToLanguageModelPart:
// after the download (which takes the response media type for a part without
// one) and the image sniffing, a user file part or a tool-result "file" item
// (in a tool or an assistant message, as TS mapToolResultOutput) without a
// media type fails the conversion. Assistant file parts and the deprecated
// tool-result item types ("file-data", "file-url", ...) are not checked, as
// in TS.
func checkFileMediaTypes(messages []types.Message) error {
	for _, message := range messages {
		for _, part := range message.Content {
			switch typed := part.(type) {
			case types.FileContent:
				if message.Role == types.RoleUser && fileContentMediaType(typed) == "" {
					return ErrFileMediaTypeMissing
				}
			case *types.FileContent:
				if typed != nil && message.Role == types.RoleUser && fileContentMediaType(*typed) == "" {
					return ErrFileMediaTypeMissing
				}
			case types.ToolResultContent:
				if err := checkToolResultFileMediaTypes(typed.Output); err != nil {
					return err
				}
			case *types.ToolResultContent:
				if typed != nil {
					if err := checkToolResultFileMediaTypes(typed.Output); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func fileContentMediaType(file types.FileContent) string {
	for _, mediaType := range []string{file.MediaType, file.MimeType, file.FileData.MediaType} {
		if mediaType != "" {
			return mediaType
		}
	}
	return ""
}

func checkToolResultFileMediaTypes(output *types.ToolResultOutput) error {
	if output == nil || output.Type != types.ToolResultOutputContent {
		return nil
	}
	for _, block := range output.Content {
		var file types.FileContentBlock
		switch typed := block.(type) {
		case types.FileContentBlock:
			file = typed
		case *types.FileContentBlock:
			if typed == nil {
				continue
			}
			file = *typed
		default:
			continue
		}
		if file.LegacyContentType() == "" && file.MediaType == "" && file.FileData.MediaType == "" {
			return ErrFileMediaTypeMissing
		}
	}
	return nil
}
