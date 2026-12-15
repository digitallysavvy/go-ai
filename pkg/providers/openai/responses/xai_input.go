package responses

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	promptutil "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// ConvertPromptToXAIInput converts a prompt to the xAI Responses API input
// array. It ports TS convertToXaiResponsesInput
// (packages/xai/src/responses/convert-to-xai-responses-input.ts), which is a
// separate, simpler converter than the OpenAI one: system messages always use
// the "system" role, assistant text and function calls carry the xAI item
// ids, reasoning parts are replayed as reasoning items, tool errors are sent
// verbatim, and non-image inline files are rejected.
func ConvertPromptToXAIInput(prompt types.Prompt) ([]interface{}, []types.Warning, error) {
	if err := providerutils.CheckToolPartsEncodable(prompt.Messages); err != nil {
		return nil, nil, err
	}
	// A Go Prompt.Text prompt is one user text message, as every other
	// converter reads it (TS prompts are always messages).
	if prompt.IsSimple() {
		prompt.Messages = promptutil.SimpleTextToMessages(prompt.Text)
	}
	input := make([]interface{}, 0, len(prompt.Messages)+1)
	var warnings []types.Warning

	if prompt.System != "" {
		input = append(input, SystemMessage{Role: "system", Content: prompt.System})
	}

	for _, msg := range prompt.Messages {
		switch msg.Role {
		case types.RoleSystem:
			input = append(input, SystemMessage{Role: "system", Content: systemMessageText(msg)})
		case types.RoleUser:
			parts, err := convertXAIUserParts(msg)
			if err != nil {
				return nil, warnings, err
			}
			input = append(input, UserMessage{Role: "user", Content: parts})
		case types.RoleAssistant:
			items, w := convertXAIAssistantItems(msg)
			input = append(input, items...)
			warnings = append(warnings, w...)
		case types.RoleTool:
			for _, part := range msg.Content {
				var tr types.ToolResultContent
				switch p := part.(type) {
				case types.ToolResultContent:
					tr = p
				case *types.ToolResultContent:
					if p == nil {
						continue
					}
					tr = *p
				default:
					continue
				}
				output, outputWarnings, err := xaiToolResultOutput(tr)
				warnings = append(warnings, outputWarnings...)
				if err != nil {
					return nil, warnings, err
				}
				input = append(input, map[string]interface{}{
					"type":    "function_call_output",
					"call_id": tr.ToolCallID,
					"output":  output,
				})
			}
		}
	}
	return input, warnings, nil
}

// xaiOption reads a string option the way TS does for xAI parts: the part's
// providerOptions.xai (output-direction providerMetadata.xai is accepted too,
// since Go callers replay model output parts as-is).
func xaiPartString(options map[string]interface{}, metadata json.RawMessage, key string) (string, bool) {
	if opts, ok := providerutils.NormalizeProviderOptionsObject(options["xai"]); ok {
		if v, ok := opts[key].(string); ok {
			return v, true
		}
	}
	if len(metadata) > 0 {
		var raw map[string]interface{}
		if jsonexact.UnmarshalPlain(metadata, &raw) == nil { // ruling 4: 1e400 reads as +Inf
			if opts, ok := raw["xai"].(map[string]interface{}); ok {
				if v, ok := opts[key].(string); ok {
					return v, true
				}
			}
		}
	}
	return "", false
}

// xaiFilePartOptionsSchema mirrors TS xaiFilePartProviderOptions.
var xaiFilePartOptionsSchema = providerutils.OptionSchema{"imageDetail": providerutils.OptEnum("low", "high", "auto")}

// xaiDetailValue is the wire value of a parsed imageDetail: absent when empty
// (UserImageURLPart.Detail is an interface{} that omits only nil).
func xaiDetailValue(detail string) interface{} {
	if detail == "" {
		return nil
	}
	return detail
}

// xaiImageDetail parses providerOptions.xai on an image part the way TS
// parseProviderOptions does: an invalid imageDetail fails the call.
func xaiImageDetail(options map[string]interface{}) (string, error) {
	parsed, err := providerutils.ParseProviderOptions("xai", options, xaiFilePartOptionsSchema)
	if err != nil {
		return "", err
	}
	detail, _ := parsed["imageDetail"].(string)
	return detail, nil
}

func convertXAIUserParts(msg types.Message) ([]interface{}, error) {
	parts := make([]interface{}, 0, len(msg.Content))
	for _, part := range msg.Content {
		switch p := part.(type) {
		case types.TextContent:
			parts = append(parts, UserTextPart{Type: "input_text", Text: p.Text})
		case types.ImageContent:
			imageURL := p.URL
			if imageURL == "" && len(p.Image) > 0 {
				imageURL = fmt.Sprintf("data:%s;base64,%s", p.MimeType, base64.StdEncoding.EncodeToString(p.Image))
			}
			if imageURL == "" {
				continue
			}
			detail, err := xaiImageDetail(p.ProviderOptions)
			if err != nil {
				return nil, err
			}
			parts = append(parts, UserImageURLPart{Type: "input_image", ImageURL: imageURL, Detail: xaiDetailValue(detail)})
		case types.FileContent:
			item, err := convertXAIFilePart(p)
			if err != nil {
				return nil, err
			}
			if item != nil {
				parts = append(parts, item)
			}
		}
	}
	return parts, nil
}

func convertXAIFilePart(p types.FileContent) (interface{}, error) {
	mediaType := openAIFileMediaType(p)
	fileDataType := p.FileData.Type
	if fileDataType == "" {
		switch {
		case p.URL != "":
			fileDataType = types.FileDataTypeURL
		case p.Reference != "":
			fileDataType = types.FileDataTypeReference
		case p.Text != "":
			fileDataType = types.FileDataTypeText
		case len(p.Data) > 0:
			fileDataType = types.FileDataTypeData
		}
	}
	switch fileDataType {
	case types.FileDataTypeReference:
		reference, err := providerutils.ResolveFileReference(p.FileData.Reference, p.Reference, "xai")
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"type": "input_file", "file_id": reference}, nil
	case types.FileDataTypeText:
		return nil, &providererrors.UnsupportedFunctionalityError{Functionality: "text file parts"}
	case types.FileDataTypeURL, types.FileDataTypeData:
		fileURL := firstNonEmpty(p.FileData.URL, p.URL)
		isImage := isImageMediaType(mediaType)
		if isImage {
			imageURL := fileURL
			if fileDataType == types.FileDataTypeData {
				data := openAIFileDataBase64(p) // an empty file is sent empty, like TS
				resolvedMediaType, resolveErr := resolveInlineBase64MediaType(mediaType, data)
				if resolveErr != nil {
					return nil, resolveErr
				}
				imageURL = fmt.Sprintf("data:%s;base64,%s", resolvedMediaType, data)
			}
			if imageURL == "" {
				return nil, nil
			}
			detail, err := xaiImageDetail(p.ProviderOptions)
			if err != nil {
				return nil, err
			}
			return UserImageURLPart{Type: "input_image", ImageURL: imageURL, Detail: xaiDetailValue(detail)}, nil
		}
		if fileDataType == types.FileDataTypeURL {
			if fileURL == "" {
				return nil, nil
			}
			// xAI accepts non-image documents (PDF, text, CSV, ...) by URL.
			return UserFilePart{Type: "input_file", FileURL: fileURL}, nil
		}
		return nil, &providererrors.UnsupportedFunctionalityError{
			Functionality: fmt.Sprintf("file part media type %s as inline data (xAI Responses requires a URL or a Files API reference for non-image files)", mediaType),
		}
	}
	return nil, nil
}

func convertXAIAssistantItems(msg types.Message) ([]interface{}, []types.Warning) {
	var items []interface{}
	var warnings []types.Warning
	seenCalls := map[string]bool{}

	toolCall := func(id, callID, name, arguments string) {
		items = append(items, FunctionCallItem{
			Type:      "function_call",
			ID:        firstNonEmpty(id, callID),
			CallID:    callID,
			Name:      name,
			Arguments: arguments,
			Status:    "completed",
		})
	}

	for _, part := range msg.Content {
		switch p := part.(type) {
		case types.TextContent:
			item := map[string]interface{}{"role": "assistant", "content": p.Text}
			if id, ok := xaiPartString(p.ProviderOptions, p.ProviderMetadata, "itemId"); ok {
				item["id"] = id
			}
			items = append(items, item)
		case types.ToolCallContent:
			seenCalls[p.ToolCallID] = true
			if p.ProviderExecuted {
				continue
			}
			id, _ := xaiPartString(p.ProviderOptions, p.ProviderMetadata, "itemId")
			_, args := toolCallContentArguments(p)
			toolCall(id, p.ToolCallID, p.ToolName, args)
		case *types.ToolCallContent:
			if p == nil {
				continue
			}
			seenCalls[p.ToolCallID] = true
			if p.ProviderExecuted {
				continue
			}
			id, _ := xaiPartString(p.ProviderOptions, p.ProviderMetadata, "itemId")
			_, args := toolCallContentArguments(*p)
			toolCall(id, p.ToolCallID, p.ToolName, args)
		case types.ToolResultContent, *types.ToolResultContent:
			// Provider-executed results are not replayed.
		case types.ReasoningContent:
			itemID, hasID := xaiPartString(p.ProviderOptions, p.ProviderMetadata, "itemId")
			encrypted, hasEncrypted := xaiPartString(p.ProviderOptions, p.ProviderMetadata, "reasoningEncryptedContent")
			if !hasEncrypted && p.EncryptedContent != "" {
				encrypted, hasEncrypted = p.EncryptedContent, true
			}
			if hasID || hasEncrypted {
				summary := []map[string]interface{}{}
				if len(p.Text) > 0 {
					summary = append(summary, map[string]interface{}{"type": "summary_text", "text": p.Text})
				}
				item := map[string]interface{}{
					"type":    "reasoning",
					"id":      itemID,
					"summary": summary,
					"status":  "completed",
				}
				if hasEncrypted {
					item["encrypted_content"] = encrypted
				}
				items = append(items, item)
			} else {
				warnings = append(warnings, types.Warning{
					Type:    "other",
					Message: "Reasoning parts without itemId or encrypted content cannot be sent back to xAI. Skipping.",
				})
			}
		case types.ReasoningFileContent, *types.ReasoningFileContent:
			warnings = append(warnings, xaiUnsupportedAssistantPart("reasoning-file"))
		case types.CustomContent, *types.CustomContent:
			warnings = append(warnings, xaiUnsupportedAssistantPart("custom"))
		case types.FileContent, *types.FileContent:
			warnings = append(warnings, xaiUnsupportedAssistantPart("file"))
		}
	}

	// Legacy Message.ToolCalls carry the same client-side function calls.
	for _, tc := range msg.ToolCalls {
		if seenCalls[tc.ID] || tc.ProviderExecuted {
			continue
		}
		id := ""
		if meta, ok := providerutils.NormalizeProviderOptionsObject(tc.ProviderMetadata["xai"]); ok {
			id, _ = meta["itemId"].(string)
		}
		args := tc.RawArguments
		if args == "" {
			b, _ := jsonstr.Marshal(tc.Arguments)
			args = string(b)
		} else {
			// TS JSON.stringify(part.input): an invalid call's raw text is
			// sent as its JSON string literal.
			args = promptutil.StringifyToolCallInput(args)
		}
		toolCall(id, tc.ID, tc.ToolName, args)
	}
	return items, warnings
}

func xaiUnsupportedAssistantPart(kind string) types.Warning {
	return types.Warning{
		Type:    "other",
		Message: fmt.Sprintf("xAI Responses API does not support %s in assistant messages", kind),
	}
}

// xaiToolResultOutput maps a tool result to function_call_output.output:
// text and error text verbatim, JSON values stringified, and content blocks
// as input_text / input_image parts (other blocks are dropped).
func xaiToolResultOutput(tr types.ToolResultContent) (interface{}, []types.Warning, error) {
	var warnings []types.Warning
	out := tr.Output
	if out == nil {
		if tr.Error != "" {
			return tr.Error, nil, nil
		}
		if s, ok := tr.Result.(string); ok {
			return s, nil, nil
		}
		b, err := jsonstr.Marshal(tr.Result)
		if err != nil {
			return "", nil, nil
		}
		return string(b), nil, nil
	}
	switch out.Type {
	case types.ToolResultOutputText, types.ToolResultOutputErrorText, types.ToolResultOutputError:
		if s, ok := out.Value.(string); ok {
			return s, nil, nil
		}
		b, _ := jsonstr.Marshal(out.Value)
		return string(b), nil, nil
	case types.ToolResultOutputExecutionDenied:
		return out.ReasonOr("tool execution denied"), nil, nil
	case types.ToolResultOutputJSON, types.ToolResultOutputErrorJSON:
		b, _ := jsonstr.Marshal(out.Value)
		return string(b), nil, nil
	case types.ToolResultOutputContent:
		parts := []interface{}{}
		for _, block := range out.Content {
			switch b := block.(type) {
			case types.TextContentBlock:
				parts = append(parts, map[string]interface{}{"type": "input_text", "text": b.Text})
			case types.ImageContentBlock:
				parts = append(parts, map[string]interface{}{
					"type":      "input_image",
					"image_url": fmt.Sprintf("data:%s;base64,%s", b.MediaType, base64.StdEncoding.EncodeToString(b.Data)),
				})
			case types.FileContentBlock:
				before := len(parts)
				var err error
				if parts, err = appendXAIToolFileBlock(parts, b); err != nil {
					return nil, warnings, err
				}
				if len(parts) == before {
					// TS drops a file the xAI tool output cannot carry without
					// a word; Go says so.
					warnings = append(warnings, types.Warning{Type: "other", Message: fmt.Sprintf("unsupported tool content part type: file with data type: %s", toolResultBlockDataType(b))})
				}
			}
		}
		return parts, warnings, nil
	}
	// TS: an unknown output type sends "".
	return "", nil, nil
}

// appendXAIToolFileBlock adds the input_image part of a tool-result file block
// and leaves parts unchanged for a file the xAI tool output cannot carry.
func appendXAIToolFileBlock(parts []interface{}, b types.FileContentBlock) ([]interface{}, error) {
	// A reference with no file ID for xai is an error, not an empty output (a
	// usable reference is skipped like any other file the xAI tool output
	// cannot carry, as in TS, with a warning).
	if toolResultBlockDataType(b) == types.FileDataTypeReference {
		if _, err := providerutils.ResolveFileReference(b.FileData.Reference, b.Reference, "xai"); err != nil {
			return parts, err
		}
	}
	mediaType := firstNonEmpty(b.MediaType, b.FileData.MediaType)
	if !isImageMediaType(mediaType) {
		return parts, nil
	}
	switch {
	case b.FileData.Type == types.FileDataTypeURL || (b.FileData.Type == "" && b.URL != ""):
		if u := firstNonEmpty(b.FileData.URL, b.URL); u != "" {
			parts = append(parts, map[string]interface{}{"type": "input_image", "image_url": u})
		}
	default:
		if data := fileContentBlockDataBase64(b); data != "" {
			// TS resolveFullMediaType sniffs a bare or wildcard type.
			resolved, err := resolveInlineBase64MediaType(mediaType, data)
			if err != nil {
				return parts, err
			}
			parts = append(parts, map[string]interface{}{
				"type":      "input_image",
				"image_url": fmt.Sprintf("data:%s;base64,%s", resolved, data),
			})
		}
	}
	return parts, nil
}
