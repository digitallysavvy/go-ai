package openresponses

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"math"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// ConvertToOpenResponsesInput converts AI SDK messages to Open Responses
// format using the OpenAI provider-reference key. Provider request paths should
// call ConvertToOpenResponsesInputForProvider so missing provider references
// can be returned as errors instead of ignored for compatibility.
func ConvertToOpenResponsesInput(messages []types.Message, system string) (interface{}, string, []types.Warning) {
	input, instructions, warnings, _ := ConvertToOpenResponsesInputForProvider(messages, system, "openai")
	return input, instructions, warnings
}

// ConvertToOpenResponsesInputForProvider converts messages and resolves
// provider references using the active provider key. It mirrors the TypeScript
// SDK provider adapters, which throw NoSuchProviderReferenceError when a file
// reference does not contain an ID for the current provider.
func ConvertToOpenResponsesInputForProvider(messages []types.Message, system string, providerName string) (interface{}, string, []types.Warning, error) {
	return ConvertToOpenResponsesInputForProviderStrict(messages, system, providerName, false)
}

// ConvertToOpenResponsesInputForProviderStrict is the full-featured entry
// point used by the language model. strictResponseInput mirrors the
// TypeScript SDK's `strictResponseInput` provider setting (see
// Config.StrictResponseInput / item 5 of the OR-CORE port): when true,
// assistant text without a known item ID is serialized as a plain string
// message, while assistant text with a known item ID is replayed as a
// complete output-text output item.
func ConvertToOpenResponsesInputForProviderStrict(messages []types.Message, system string, providerName string, strictResponseInput bool, extOpts ...openResponsesExtensionOptions) (interface{}, string, []types.Warning, error) {
	if err := providerutils.CheckToolPartsEncodable(messages); err != nil {
		return nil, "", nil, err
	}
	var input []interface{}
	var warnings []types.Warning
	var systemMessages []string
	if providerName == "" {
		providerName = "openai"
	}
	var extensionOptions openResponsesExtensionOptions
	if len(extOpts) > 0 {
		extensionOptions = extOpts[0]
	}
	extensionOptions.Warnings = &warnings
	extensionOptions.replayedExtensionItems = map[string]bool{}

	// Collect system messages
	if system != "" {
		systemMessages = append(systemMessages, system)
	}

	// Convert each message
	for _, msg := range messages {
		switch msg.Role {
		case types.RoleSystem:
			// System messages become instructions - extract text from content parts
			for _, part := range msg.Content {
				if textContent, ok := part.(types.TextContent); ok {
					systemMessages = append(systemMessages, textContent.Text)
				}
			}

		case types.RoleUser:
			userContent, err := convertUserContent(msg.Content, &warnings, providerName)
			if err != nil {
				return nil, "", warnings, err
			}
			input = append(input, MessageItem{
				Type:    "message",
				Role:    "user",
				Content: userContent,
			})

		case types.RoleAssistant:
			items := convertAssistantContent(msg.Content, providerName, strictResponseInput, extensionOptions)
			// TS compares against the last input item, not just the last item of
			// this message, so same-id reasoning merges across assistant messages.
			if len(items) > 0 {
				if head, ok := items[0].(ReasoningInputItem); ok && mergeAdjacentReasoning(input, head) {
					items = items[1:]
				}
			}
			input = append(input, items...)

		case types.RoleTool:
			// Convert tool results
			toolResults, err := convertToolResults(msg.Content, &warnings, providerName, extensionOptions)
			if err != nil {
				return nil, "", warnings, err
			}
			input = append(input, toolResults...)
		}
	}

	// Combine system messages into instructions
	var instructions string
	if len(systemMessages) > 0 {
		instructions = strings.Join(systemMessages, "\n")
	}

	return input, instructions, warnings, nil
}

// mergeAdjacentReasoning appends content to the last input item when both IDs
// are present and equal. An explicitly empty ID is a valid ID.
func mergeAdjacentReasoning(items []interface{}, current ReasoningInputItem) bool {
	if len(items) == 0 || (!current.idSet && current.ID == "") {
		return false
	}
	last := len(items) - 1
	previous, ok := items[last].(ReasoningInputItem)
	if !ok || (!previous.idSet && previous.ID == "") || previous.ID != current.ID {
		return false
	}
	if current.Content != nil {
		previous.Content = append(previous.Content, current.Content...)
		if previous.Content == nil {
			previous.Content = []ReasoningTextPart{}
		}
		items[last] = previous
	}
	return true
}

// convertUserContent converts user message content to Open Responses format
func convertUserContent(content []types.ContentPart, warnings *[]types.Warning, providerName string) ([]interface{}, error) {
	var result []interface{}

	for _, part := range content {
		switch p := part.(type) {
		case types.TextContent:
			result = append(result, InputTextContent{
				Type: "input_text",
				Text: p.Text,
			})

		case types.ImageContent:
			imageURL := convertImageContentToURL(p, warnings)
			if imageURL != "" {
				result = append(result, InputImageContent{
					Type:     "input_image",
					ImageURL: imageURL,
					Detail:   openResponsesImageDetail(p.ProviderOptions, nil, providerName),
				})
			}

		case types.FileContent:
			file, err := normalizeFileContentData(p)
			if err != nil {
				return nil, err
			}
			if file.MediaType == "" {
				file.MediaType = file.MimeType
			}
			mediaType := file.MediaType
			// TS resolveFullMediaType: a top-level-only or wildcard type on
			// inline bytes is sniffed (or rejected), never sent as is.
			b64 := fileDataString(file.FileData)
			if (len(file.Data) > 0 || b64 != "") && file.URL == "" && file.Reference == "" {
				resolved, err := resolveInlineMediaTypeData(mediaType, file.Data, b64)
				if err != nil {
					return nil, err
				}
				file.MediaType, mediaType = resolved, resolved
			}
			if strings.HasPrefix(mediaType, "image/") || mediaType == "image" {
				imageURL := convertFileToImageURL(file, warnings)
				if imageURL != "" {
					result = append(result, InputImageContent{
						Type:     "input_image",
						ImageURL: imageURL,
						Detail:   openResponsesImageDetail(file.ProviderOptions, nil, providerName),
					})
				}
				continue
			}
			switch {
			case file.URL != "":
				result = append(result, InputFileContent{Type: "input_file", FileURL: file.URL})
			case file.Reference != "":
				result = append(result, InputFileContent{Type: "input_file", FileID: file.Reference})
			case len(file.Data) > 0 || b64 != "":
				filename := file.Filename
				if filename == "" {
					filename = "data"
				}
				result = append(result, InputFileContent{
					Type:     "input_file",
					FileData: fmt.Sprintf("data:%s;base64,%s", mediaTypeOrDefault(file.MediaType), inlineBase64(file.Data, b64)),
					Filename: filename,
				})
			case file.Text != "":
				result = append(result, InputTextContent{Type: "input_text", Text: file.Text})
			}
		}
	}

	return result, nil
}

// convertImageContentToURL converts ImageContent to a data URL or returns the URL
func convertImageContentToURL(img types.ImageContent, warnings *[]types.Warning) string {
	// Check for URL first
	if img.URL != "" {
		return img.URL
	}

	// Convert data to base64 data URL
	if len(img.Image) > 0 {
		mediaType := img.MimeType
		if mediaType == "" {
			mediaType = "image/jpeg"
		}
		dataStr := base64.StdEncoding.EncodeToString(img.Image)
		return fmt.Sprintf("data:%s;base64,%s", mediaType, dataStr)
	}

	return ""
}

// convertFileToImageURL converts FileContent to an image data URL
func convertFileToImageURL(file types.FileContent, warnings *[]types.Warning) string {
	mediaType := file.MediaType
	if mediaType == "" {
		mediaType = file.MimeType
	}
	// Inline bytes arrive with their full media type already resolved (TS
	// resolveFullMediaType, convertUserContent); only a Go part without any
	// media type gets the image/jpeg default.
	if mediaType == "" {
		mediaType = "image/jpeg"
	}

	if file.URL != "" {
		return file.URL
	}

	if file.Reference != "" {
		return file.Reference
	}

	if file.Text != "" {
		return fmt.Sprintf("data:%s;base64,%s", mediaType, base64.StdEncoding.EncodeToString([]byte(file.Text)))
	}

	if b64 := fileDataString(file.FileData); len(file.Data) > 0 || b64 != "" {
		return fmt.Sprintf("data:%s;base64,%s", mediaType, inlineBase64(file.Data, b64))
	}

	return ""
}

// fileDataString is the base64 string of a data part given as one
// (FileData.DataString with no bytes), or "".
func fileDataString(fd types.FileData) string {
	if fd.Type == types.FileDataTypeData && len(fd.Data) == 0 {
		return fd.DataString
	}
	return ""
}

// inlineBase64 is TS convertToBase64: a base64 string is returned
// unchanged, bytes are encoded.
func inlineBase64(data []byte, b64 string) string {
	if len(data) == 0 && b64 != "" {
		return b64
	}
	return base64.StdEncoding.EncodeToString(data)
}

// resolveInlineMediaTypeData is resolveInlineMediaType for bytes or a base64
// string; a string is sniffed from its prefix only (TS decodePrefix).
func resolveInlineMediaTypeData(mediaType string, data []byte, b64 string) (string, error) {
	if len(data) > 0 || b64 == "" || mediaType == "" {
		return resolveInlineMediaType(mediaType, data)
	}
	if full, err := prompt.ResolveFullMediaType(mediaType, nil, false); err == nil {
		return full, nil
	}
	top, _, _ := strings.Cut(mediaType, "/")
	detected, ok, err := fileutil.DetectMediaTypeSignatureBase64(b64, top)
	if err != nil {
		return "", err
	}
	if ok && detected != "" {
		return detected, nil
	}
	return prompt.ResolveFullMediaType(mediaType, nil, true)
}

func normalizeFileContentData(file types.FileContent) (types.FileContent, error) {
	if file.FileData.IsZero() {
		return file, nil
	}
	switch file.FileData.Type {
	case types.FileDataTypeData:
		file.Data = file.FileData.Data
	case types.FileDataTypeURL:
		file.URL = file.FileData.URL
	case types.FileDataTypeReference:
		return types.FileContent{}, &providererrors.UnsupportedFunctionalityError{Functionality: "file parts with provider references"}
	case types.FileDataTypeText:
		return types.FileContent{}, &providererrors.UnsupportedFunctionalityError{Functionality: "text file parts"}
	}
	if file.FileData.MediaType != "" && file.MediaType == "" {
		file.MediaType = file.FileData.MediaType
	}
	return file, nil
}

// resolveInlineMediaType is TS resolveFullMediaType for inline bytes. An empty
// media type keeps the legacy application/octet-stream default.
func resolveInlineMediaType(mediaType string, data []byte) (string, error) {
	if mediaType == "" {
		return "", nil
	}
	return prompt.ResolveFullMediaType(mediaType, data, true)
}

func mediaTypeOrDefault(mediaType string) string {
	if mediaType == "" {
		return "application/octet-stream"
	}
	return mediaType
}

// convertAssistantContent converts assistant message content to an ordered
// list of Open Responses input items, mirroring the TypeScript SDK's
// convertToOpenResponsesInput assistant branch: an in-progress assistant
// message is flushed whenever a reasoning or tool-call item interrupts it, or
// whenever a text part's itemId boundary changes, so reasoning/text/tool-call
// ordering and per-item boundaries survive a round trip (OR-CORE item 3).
// openResponsesExtensionOptions carries the registry and declared tools
// needed to encode/decode Open Responses extension content on replay (row
// 9a68261, OR-EXT). The zero value disables all extension handling, so
// existing callers that don't pass it see unchanged behavior.
type openResponsesExtensionOptions struct {
	Registry *ExtensionRegistry
	Tools    []types.Tool

	// CustomToolID identifies caller-executed Open Responses custom tools by
	// provider-tool ID (mirrors Config.CustomToolID / TS customToolId). A
	// tool-call/tool-result content part whose ToolName resolves (via Tools)
	// to a "provider" tool with this ProviderID replays as
	// custom_tool_call/custom_tool_call_output instead of
	// function_call/function_call_output.
	CustomToolID string

	// replayedExtensionItems is TS replayedExtensionItems: the
	// "<type>:<id>" keys of extension items already pushed, shared by every
	// message of one conversion.
	replayedExtensionItems map[string]bool

	// Warnings, when set, collects the "provider-defined tool ... history"
	// warnings emitted when an extension cannot encode a replayed part.
	Warnings *[]types.Warning
}

func convertAssistantContent(content []types.ContentPart, providerName string, strictResponseInput bool, extOpts ...openResponsesExtensionOptions) []interface{} {
	var opts openResponsesExtensionOptions
	if len(extOpts) > 0 {
		opts = extOpts[0]
	}
	var items []interface{}
	var assistantContent []OutputTextContent
	var assistantMessageID string
	// assistantHasMessageID: the text parts carried a string itemId, ""
	// included (TS assistantMessageId is undefined otherwise).
	var assistantHasMessageID bool
	handledExtensionItemIDs := map[string]bool{}
	if opts.replayedExtensionItems == nil {
		opts.replayedExtensionItems = map[string]bool{}
	}

	flush := func() {
		if len(assistantContent) == 0 {
			return
		}
		switch {
		case strictResponseInput && !assistantHasMessageID:
			var text strings.Builder
			for _, part := range assistantContent {
				text.WriteString(part.Text)
			}
			items = append(items, MessageItem{Type: "message", Role: "assistant", Content: text.String()})
		case strictResponseInput:
			parts := make([]interface{}, 0, len(assistantContent))
			for _, part := range assistantContent {
				if part.Annotations == nil {
					part.Annotations = []Annotation{}
				}
				if part.Logprobs == nil {
					part.Logprobs = []interface{}{}
				}
				parts = append(parts, part)
			}
			items = append(items, MessageItem{
				ID:      assistantMessageID,
				idSet:   true,
				Type:    "message",
				Status:  "completed",
				Role:    "assistant",
				Content: parts,
			})
		default:
			parts := make([]interface{}, 0, len(assistantContent))
			for _, part := range assistantContent {
				parts = append(parts, part)
			}
			item := MessageItem{Type: "message", Role: "assistant", Content: parts}
			if assistantHasMessageID {
				item.ID, item.idSet = assistantMessageID, true
			}
			items = append(items, item)
		}
		assistantContent = nil
		assistantMessageID, assistantHasMessageID = "", false
	}

	for _, part := range content {
		// TS getExtensionReplay runs first for every assistant part
		// (convert-to-open-responses-input.ts:175-191): a registered
		// extension's preserved item is pushed once; a part that only
		// references one (itemId) is skipped.
		if item, ok := extensionReplay(part, providerName, opts); ok {
			flush()
			appendExtensionReplayItem(&items, item, opts)
			continue
		}
		switch p := part.(type) {
		case types.ReasoningContent:
			// Always emit reasoning as a top-level reasoning input item (OR-CORE
			// item 4/5) — do not gate on EncryptedContent being present; the TS
			// SDK never drops a reasoning part here.
			flush()

			data := openResponsesProviderData(p.ProviderOptions, p.ProviderMetadata, providerName)
			// TS `typeof x === 'string'`: a string itemId / encrypted content
			// is sent even when it is "".
			itemID, hasItemID := data["itemId"].(string)
			summary := openResponsesParseSummaryParts(data["reasoningSummary"])
			if summary == nil {
				summary = []SummaryPart{}
			}
			reasoningContent, hasReasoningContentKey := openResponsesParseReasoningTextParts(data)
			encryptedContent, hasEncryptedContent := data["reasoningEncryptedContent"].(string)
			if !hasEncryptedContent {
				// Go-only: ReasoningContent.EncryptedContent (v0.5.2).
				encryptedContent = p.EncryptedContent
			}

			reasoningItem := ReasoningInputItem{Type: "reasoning", Summary: summary}
			if hasItemID {
				reasoningItem.ID, reasoningItem.idSet = itemID, true
			}
			switch {
			case reasoningContent != nil:
				reasoningItem.Content = reasoningContent
			case !hasReasoningContentKey && p.Text != "":
				reasoningItem.Content = []ReasoningTextPart{{Type: "reasoning_text", Text: p.Text}}
			}
			if encryptedContent != "" || hasEncryptedContent {
				reasoningItem.EncryptedContent = encryptedContent
				reasoningItem.encryptedContentSet = hasEncryptedContent
			}

			if mergeAdjacentReasoning(items, reasoningItem) {
				continue
			}
			items = append(items, reasoningItem)

		case types.TextContent:
			data := openResponsesProviderData(p.ProviderOptions, p.ProviderMetadata, providerName)
			itemID, hasItemID := data["itemId"].(string)
			annotations := openResponsesParseAnnotations(data["annotations"])

			// TS assistantMessageId !== itemId (undefined only equals undefined).
			if len(assistantContent) > 0 && (assistantHasMessageID != hasItemID || assistantMessageID != itemID) {
				flush()
			}
			assistantMessageID, assistantHasMessageID = itemID, hasItemID
			assistantContent = append(assistantContent, OutputTextContent{
				Type:        "output_text",
				Text:        p.Text,
				Annotations: annotations,
			})

		case types.CustomContent:
			// Row 9a68261 (OR-EXT): replay carrier preserving an extension
			// item's original bytes verbatim, added alongside its decoded
			// content parts by decodeExtensionItem.
			if p.Kind == extensionReplayKind {
				if item, itemID := extensionReplayInputItem(p.ProviderMetadata, providerName); item != nil {
					flush()
					items = append(items, item)
					if itemID != "" {
						handledExtensionItemIDs[itemID] = true
					}
				}
			}

		case types.ToolCallContent:
			// TS: a tool-call whose provider tool has a registered extension
			// replays through the extension's encodeInputItem (or warns),
			// whether or not the provider executed it.
			if encoded, ok := encodeProviderToolHistory(p, p.ToolName, "tool-call", opts); ok {
				flush()
				items = append(items, encoded...)
				continue
			}
			if p.ProviderExecuted {
				// Row 9a68261 (OR-EXT): a provider-executed call from a
				// registered extension replays via its preserved raw item
				// (handled above, once, via the item's replay carrier) or,
				// lacking one, via the extension's EncodeInputItem.
				extensionID, itemID := extensionReferenceInfo(p.ProviderMetadata, providerName)
				if itemID != "" && handledExtensionItemIDs[itemID] {
					continue
				}
				if encoded := encodeExtensionInputItems(extensionID, p, opts); len(encoded) > 0 {
					flush()
					items = append(items, encoded...)
					continue
				}
				// TS only skips a call when getExtensionReplay resolves a
				// registered extension reference; any other provider-executed
				// call replays as a plain function_call.
				if itemID != "" && opts.Registry != nil {
					if _, registered := opts.Registry.ByExtensionID[extensionID]; registered {
						continue
					}
				}
			}
			flush()

			data := openResponsesProviderData(p.ProviderOptions, p.ProviderMetadata, providerName)
			itemID, hasItemID := data["itemId"].(string)
			namespace, _ := data["namespace"].(string)

			// A caller-executed "custom" tool (Config.CustomToolID) replays as
			// custom_tool_call, whose wire `input` is the model's raw
			// (un-escaped) text rather than a JSON arguments string, mirroring
			// TS's `customToolId != null && providerTool?.id === customToolId`
			// branch in convertToOpenResponsesInput.
			if opts.CustomToolID != "" && providerutils.ProviderToolID(findToolByName(opts.Tools, p.ToolName)) == opts.CustomToolID {
				custom := CustomToolCallItem{
					Type:   "custom_tool_call",
					CallID: p.ToolCallID,
					Name:   p.ToolName,
					Input:  customToolCallInputText(p),
				}
				if hasItemID {
					custom.ID, custom.idSet = itemID, true
				}
				items = append(items, custom)
				continue
			}

			item := FunctionCallItem{
				Type:      "function_call",
				CallID:    p.ToolCallID,
				Name:      p.ToolName,
				Arguments: serializeToolCallArguments(p),
				Namespace: namespace,
			}
			if hasItemID {
				item.ID, item.idSet = itemID, true
			}
			items = append(items, item)

		case types.ToolResultContent:
			// Row 9a68261 (OR-EXT): a provider-executed result embedded in
			// the assistant's own turn (e.g. a synchronously-resolved
			// extension tool), mirroring the ToolCallContent handling above.
			// Non-extension provider-executed results have no other replay
			// path in this package and are silently skipped, unchanged from
			// before this feature existed.
			if encoded, ok := encodeProviderToolHistory(p, p.ToolName, "tool-result", opts); ok {
				flush()
				items = append(items, encoded...)
				continue
			}
			if !p.ProviderExecuted {
				continue
			}
			extensionID, itemID := extensionReferenceInfo(p.ProviderMetadata, providerName)
			if itemID != "" && handledExtensionItemIDs[itemID] {
				continue
			}
			if encoded := encodeExtensionInputItems(extensionID, p, opts); len(encoded) > 0 {
				flush()
				items = append(items, encoded...)
			}

		// Row 9a68261 (OR-EXT): file, reasoning-file, and source content
		// are part of TS's OpenResponsesExtensionContentPart union (every
		// LanguageModelV4Content type except text/reasoning, which only
		// exist as stream deltas), so a decodeItem that returns one of
		// these must be able to replay the same way tool-call/tool-result
		// do above -- via its preserved replay carrier (already handled),
		// or lacking one, via EncodeInputItem.
		case types.GeneratedFileContent:
			extensionID, itemID := extensionReferenceInfo(p.ProviderMetadata, providerName)
			if itemID != "" && handledExtensionItemIDs[itemID] {
				continue
			}
			if encoded := encodeExtensionInputItems(extensionID, p, opts); len(encoded) > 0 {
				flush()
				items = append(items, encoded...)
			}

		case types.ReasoningFileContent:
			extensionID, itemID := extensionReferenceInfo(p.ProviderMetadata, providerName)
			if itemID != "" && handledExtensionItemIDs[itemID] {
				continue
			}
			if encoded := encodeExtensionInputItems(extensionID, p, opts); len(encoded) > 0 {
				flush()
				items = append(items, encoded...)
			}

		case types.SourceContent:
			extensionID, itemID := extensionReferenceInfo(p.ProviderMetadata, providerName)
			if itemID != "" && handledExtensionItemIDs[itemID] {
				continue
			}
			if encoded := encodeExtensionInputItems(extensionID, p, opts); len(encoded) > 0 {
				flush()
				items = append(items, encoded...)
			}
		}
	}

	flush()

	return items
}

// encodeProviderToolHistory mirrors the TS branch that replays a tool-call or
// tool-result of a provider tool owning a registered extension through
// extension.encodeInputItem; ok is false when the part does not belong to such
// a tool. A part the extension cannot encode yields an "unsupported" warning
// and no items.
func encodeProviderToolHistory(part types.ContentPart, toolName, partType string, opts openResponsesExtensionOptions) ([]interface{}, bool) {
	if opts.Registry == nil || toolName == "" {
		return nil, false
	}
	tool := findToolByName(opts.Tools, toolName)
	toolID := providerutils.ProviderToolID(tool)
	if toolID == "" {
		return nil, false
	}
	ext := opts.Registry.ByProviderToolID[toolID]
	if ext == nil {
		return nil, false
	}
	var items []interface{}
	if ext.EncodeInputItem != nil {
		if encoded, err := ext.EncodeInputItem(part, tool); err == nil && len(encoded) > 0 {
			valid := true
			allowed := ExtensionItemTypes(ext)
			for _, item := range encoded {
				if !IsExtensionItem(item) || !containsString(allowed, ExtensionRecord(item).Type()) {
					valid = false
					break
				}
			}
			if valid {
				for _, item := range encoded {
					items = append(items, map[string]interface{}(item))
				}
			}
		}
	}
	if items == nil && opts.Warnings != nil {
		*opts.Warnings = append(*opts.Warnings, types.Warning{
			Type:    "unsupported",
			Feature: fmt.Sprintf("provider-defined tool %s %s history", toolID, partType),
		})
	}
	return items, true
}

func containsString(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

// customToolCallInputText recovers the raw (un-escaped) text a custom tool
// call's input represents, for replay into the custom_tool_call wire item's
// `input` field. This package's decode path (convertResponse /
// handleStreamEvent) stores that raw text two ways -- toolCall.Arguments
// ({"input": rawText}), the analog of TS's parsed LanguageModelV4Prompt
// tool-call `input` value, and toolCall.Input (RawArguments), a JSON-encoded
// string of it -- so both are checked, preferring the already-decoded form.
func customToolCallInputText(toolCall types.ToolCallContent) string {
	if toolCall.Arguments != nil {
		if v, ok := toolCall.Arguments["input"].(string); ok {
			return v
		}
	}
	if toolCall.Input != "" {
		var text string
		if err := json.Unmarshal([]byte(toolCall.Input), &text); err == nil {
			return text
		}
		return toolCall.Input
	}
	return ""
}

func serializeToolCallArguments(toolCall types.ToolCallContent) string {
	if toolCall.Input != "" {
		// TS `typeof part.input === 'string' ? part.input :
		// JSON.stringify(part.input)`.
		return prompt.StringToolCallInput(toolCall.Input)
	}
	if toolCall.Arguments != nil {
		data, err := jsonstr.Marshal(toolCall.Arguments)
		if err == nil {
			return string(data)
		}
	}
	return "{}"
}

// openResponsesProviderKeys returns the ordered, de-duplicated set of
// provider-options/metadata keys to check for Open Responses data, mirroring
// the fallback set the language model already accepts elsewhere in this
// package (the active provider name, then the historical aliases).
func openResponsesProviderKeys(providerName string) []string {
	candidates := []string{providerName, "openai", "openResponses", "open-responses"}
	seen := make(map[string]bool, len(candidates))
	keys := make([]string, 0, len(candidates))
	for _, key := range candidates {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	return keys
}

// openResponsesProviderData extracts the provider-scoped metadata map for a
// content part, checking ProviderOptions first (the input direction; set by
// callers replaying history) and falling back to ProviderMetadata (raw JSON
// this provider attaches to model output), across all recognized provider
// keys. Mirrors the TS SDK's getProviderData helper.
func openResponsesProviderData(providerOptions map[string]interface{}, providerMetadata json.RawMessage, providerName string) map[string]interface{} {
	for _, key := range openResponsesProviderKeys(providerName) {
		if nested, ok := asStringMap(providerOptions[key]); ok {
			return nested
		}
	}
	if len(providerMetadata) > 0 {
		var values map[string]json.RawMessage
		if err := json.Unmarshal(providerMetadata, &values); err == nil {
			for _, key := range openResponsesProviderKeys(providerName) {
				raw, ok := values[key]
				if !ok {
					continue
				}
				var nested map[string]interface{}
				// ruling 4: a 1e400 value reads as Infinity, not a failure.
				if err := jsonexact.UnmarshalPlain(raw, &nested); err == nil {
					return nested
				}
			}
		}
	}
	return nil
}

// asStringMap reads a part's provider data through its JSON form (TS options
// are JSON objects), so a Go-typed literal (map[string]string, nested typed
// slices such as []map[string]string, int64) is read like the map form.
func asStringMap(value interface{}) (map[string]interface{}, bool) {
	return providerutils.NormalizeProviderOptionsObject(value)
}

// openResponsesImageDetail resolves the `detail` field for input images,
// defaulting to "auto" when unset or invalid (OR-CORE item 6). Mirrors TS
// getImageDetail(providerOptions[providerName].imageDetail).
func openResponsesImageDetail(providerOptions map[string]interface{}, providerMetadata json.RawMessage, providerName string) string {
	data := openResponsesProviderData(providerOptions, providerMetadata, providerName)
	if detail, ok := data["imageDetail"].(string); ok {
		switch detail {
		case "low", "high", "auto":
			return detail
		}
	}
	return "auto"
}

// openResponsesParseSummaryParts validates and converts a raw
// reasoningSummary provider-data value into SummaryPart entries. Returns nil
// when the value isn't a well-formed summary_text array (mirrors TS
// parseReasoningSummary, which returns undefined on any shape mismatch).
func openResponsesParseSummaryParts(value interface{}) []SummaryPart {
	list, ok := value.([]interface{})
	if !ok {
		return nil
	}
	out := make([]SummaryPart, 0, len(list))
	for _, entry := range list {
		m, ok := entry.(map[string]interface{})
		if !ok || m["type"] != "summary_text" {
			return nil
		}
		text, ok := m["text"].(string)
		if !ok {
			return nil
		}
		out = append(out, SummaryPart{Type: "summary_text", Text: text})
	}
	return out
}

// openResponsesParseReasoningTextParts validates and converts a raw
// reasoningContent provider-data value into ReasoningTextPart entries. The
// second return value reports whether the "reasoningContent" key was present
// at all (even if null/invalid), mirroring TS's `'reasoningContent' in
// providerData` check used to distinguish "no content recorded" from
// "content was explicitly empty".
func openResponsesParseReasoningTextParts(data map[string]interface{}) ([]ReasoningTextPart, bool) {
	value, hasKey := data["reasoningContent"]
	if !hasKey {
		return nil, false
	}
	list, ok := value.([]interface{})
	if !ok {
		return nil, true
	}
	out := make([]ReasoningTextPart, 0, len(list))
	for _, entry := range list {
		m, ok := entry.(map[string]interface{})
		if !ok || m["type"] != "reasoning_text" {
			return nil, true
		}
		text, ok := m["text"].(string)
		if !ok {
			return nil, true
		}
		out = append(out, ReasoningTextPart{Type: "reasoning_text", Text: text})
	}
	return out, true
}

// openResponsesParseAnnotations validates and converts a raw annotations
// provider-data value into Annotation entries, mirroring TS
// parseOutputTextAnnotations / getOutputTextAnnotations: only well-formed
// url_citation entries are accepted, otherwise nil is returned.
func openResponsesParseAnnotations(value interface{}) []Annotation {
	list, ok := value.([]interface{})
	if !ok {
		return nil
	}
	out := make([]Annotation, 0, len(list))
	for _, entry := range list {
		m, ok := entry.(map[string]interface{})
		if !ok || m["type"] != "url_citation" {
			return nil
		}
		start, ok := asInt(m["start_index"])
		if !ok {
			return nil
		}
		end, ok := asInt(m["end_index"])
		if !ok {
			return nil
		}
		url, ok := m["url"].(string)
		if !ok {
			return nil
		}
		title, ok := m["title"].(string)
		if !ok {
			return nil
		}
		out = append(out, Annotation{Type: "url_citation", StartIndex: start, EndIndex: end, URL: url, Title: title})
	}
	return out
}

func asInt(value interface{}) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		return clampInt64ToInt(v), true
	case float64:
		// TS keeps the double (typeof number); the v0.5.2 int field takes
		// the nearest int, with the same result on every platform (a Go
		// conversion of NaN, +-Inf or an out-of-range double is
		// implementation-defined).
		switch {
		case math.IsNaN(v):
			return 0, true
		case v >= math.MaxInt:
			return math.MaxInt, true
		case v <= math.MinInt:
			return math.MinInt, true
		}
		return int(v), true
	case json.Number:
		i, err := v.Int64()
		if err != nil {
			return 0, false
		}
		return clampInt64ToInt(i), true
	default:
		return 0, false
	}
}

// clampInt64ToInt is v in the platform int: clamped on 32-bit targets, where
// a plain conversion wraps past 2^31-1.
func clampInt64ToInt(v int64) int {
	switch {
	case v > math.MaxInt:
		return math.MaxInt
	case v < math.MinInt:
		return math.MinInt
	}
	return int(v)
}

// convertToolResults converts tool results to Open Responses format. A
// result whose ToolName resolves (via opts.Tools) to a "provider" tool with
// ProviderID == opts.CustomToolID replays as custom_tool_call_output instead
// of function_call_output, mirroring TS's `customToolId != null &&
// providerTool?.id === customToolId` branch in convertToOpenResponsesInput
// (the `output` value itself is computed identically either way).
func convertToolResults(content []types.ContentPart, warnings *[]types.Warning, providerName string, opts openResponsesExtensionOptions) ([]interface{}, error) {
	var results []interface{}

	for _, part := range content {
		if part.ContentType() == "tool-result" {
			if toolResult, ok := part.(types.ToolResultContent); ok {
				// TS getExtensionReplay runs first for a tool message's
				// tool-result (convert-to-open-responses-input.ts:350-365).
				if item, ok := extensionReplay(toolResult, providerName, opts); ok {
					appendExtensionReplayItem(&results, item, opts)
					continue
				}
				if encoded, ok := encodeProviderToolHistory(toolResult, toolResult.ToolName, "tool-result", opts); ok {
					results = append(results, encoded...)
					continue
				}
				output, err := convertToolResultOutput(toolResult, warnings, providerName)
				if err != nil {
					return nil, err
				}

				if opts.CustomToolID != "" && providerutils.ProviderToolID(findToolByName(opts.Tools, toolResult.ToolName)) == opts.CustomToolID {
					results = append(results, CustomToolCallOutputItem{
						Type:   "custom_tool_call_output",
						CallID: toolResult.ToolCallID,
						Output: output,
					})
					continue
				}

				results = append(results, FunctionCallOutputItem{
					Type:   "function_call_output",
					CallID: toolResult.ToolCallID,
					Output: output,
				})
			}
		}
	}

	return results, nil
}

// convertToolResultOutput converts tool result output to appropriate format
func convertToolResultOutput(toolResult types.ToolResultContent, warnings *[]types.Warning, providerName string) (interface{}, error) {
	if toolResult.Output != nil {
		return convertStructuredToolResultOutput(*toolResult.Output, warnings, providerName)
	}

	// If there's an error, return the error message
	if toolResult.Error != "" {
		return toolResult.Error, nil
	}

	// If result is nil, return empty string
	if toolResult.Result == nil {
		return "", nil
	}

	// Try to convert result to string if it's a simple type
	switch v := toolResult.Result.(type) {
	case string:
		return v, nil
	default:
		// TS JSON.stringify(value): a number is its JSON text (100000000,
		// not Go's %v "1e+08"; NaN and Infinity are null), like any value.
		jsonBytes, err := jsonstr.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("tool result %q: cannot be encoded as JSON: %w", toolResult.ToolCallID, err)
		}
		return string(jsonBytes), nil
	}
}

func convertStructuredToolResultOutput(output types.ToolResultOutput, warnings *[]types.Warning, providerName string) (interface{}, error) {
	switch output.Type {
	case types.ToolResultOutputErrorJSON:
		jsonBytes, _ := jsonstr.Marshal(output.Value)
		return string(jsonBytes), nil
	case types.ToolResultOutputText, types.ToolResultOutputError, types.ToolResultOutputErrorText:
		if output.Value == nil {
			return "", nil
		}
		if value, ok := output.Value.(string); ok {
			return value, nil
		}
		return cycleguard.Sprint(output.Value), nil
	case types.ToolResultOutputExecutionDenied:
		return output.ReasonOr("Tool call execution denied."), nil
	case types.ToolResultOutputJSON:
		jsonBytes, _ := jsonstr.Marshal(output.Value)
		return string(jsonBytes), nil
	case types.ToolResultOutputContent:
		parts := make([]interface{}, 0, len(output.Content))
		for _, block := range output.Content {
			switch item := block.(type) {
			case types.TextContentBlock:
				parts = append(parts, InputTextContent{Type: "input_text", Text: item.Text})
			case types.ImageContentBlock:
				mediaType := item.MediaType
				if mediaType == "" {
					mediaType = "image/jpeg"
				}
				parts = append(parts, InputImageContent{
					Type:     "input_image",
					ImageURL: fmt.Sprintf("data:%s;base64,%s", mediaType, base64.StdEncoding.EncodeToString(item.Data)),
					Detail:   openResponsesImageDetail(item.ProviderOptions, nil, providerName),
				})
			case types.FileContentBlock:
				converted, ok, err := convertToolFileContentBlock(item, warnings, providerName)
				if err != nil {
					return nil, err
				}
				if ok {
					parts = append(parts, converted)
				}
			default:
				*warnings = append(*warnings, types.Warning{
					Type:    "other",
					Message: fmt.Sprintf("unsupported tool content part type: %s", block.ToolResultContentType()),
				})
			}
		}
		return parts, nil
	default:
		if output.Value == nil {
			return "", nil
		}
		jsonBytes, _ := jsonstr.Marshal(output.Value)
		return string(jsonBytes), nil
	}
}

func convertToolFileContentBlock(block types.FileContentBlock, warnings *[]types.Warning, providerName string) (interface{}, bool, error) {
	if block.FileData.Type == types.FileDataTypeReference || (block.FileData.Type == "" && len(block.FileData.Reference) > 0) || block.Reference != "" {
		*warnings = append(*warnings, types.Warning{
			Type:    "other",
			Message: "unsupported tool content part type: file with data type: reference",
		})
		return nil, false, nil
	}
	if block.FileData.Type == types.FileDataTypeText || (block.FileData.Type == "" && block.FileData.Text != "") || block.Text != "" {
		*warnings = append(*warnings, types.Warning{
			Type:    "other",
			Message: "unsupported tool content part type: file with data type: text",
		})
		return nil, false, nil
	}
	file, err := normalizeFileContentBlockData(block, providerName)
	if err != nil {
		return nil, false, err
	}
	b64 := fileDataString(file.FileData)
	if (len(file.Data) > 0 || b64 != "") && file.URL == "" && file.Reference == "" {
		resolved, err := resolveInlineMediaTypeData(file.MediaType, file.Data, b64)
		if err != nil {
			return nil, false, err
		}
		file.MediaType = resolved
	}
	mediaType := mediaTypeOrDefault(file.MediaType)
	if strings.HasPrefix(mediaType, "image/") || mediaType == "image" {
		detail := openResponsesImageDetail(block.ProviderOptions, nil, providerName)
		switch {
		case file.URL != "":
			return InputImageContent{Type: "input_image", ImageURL: file.URL, Detail: detail}, true, nil
		case file.Reference != "":
			return InputImageContent{Type: "input_image", ImageURL: file.Reference, Detail: detail}, true, nil
		case len(file.Data) > 0 || b64 != "":
			return InputImageContent{
				Type:     "input_image",
				ImageURL: fmt.Sprintf("data:%s;base64,%s", mediaType, inlineBase64(file.Data, b64)),
				Detail:   detail,
			}, true, nil
		case file.Text != "":
			return InputImageContent{
				Type:     "input_image",
				ImageURL: fmt.Sprintf("data:%s;base64,%s", mediaType, base64.StdEncoding.EncodeToString([]byte(file.Text))),
				Detail:   detail,
			}, true, nil
		default:
			*warnings = append(*warnings, types.Warning{Type: "other", Message: "unsupported tool content part type: file"})
			return nil, false, nil
		}
	}

	switch {
	case file.URL != "":
		return InputFileContent{Type: "input_file", FileURL: file.URL}, true, nil
	case file.Reference != "":
		return InputFileContent{Type: "input_file", FileID: file.Reference}, true, nil
	case len(file.Data) > 0 || b64 != "":
		filename := file.Filename
		if filename == "" {
			filename = "data"
		}
		return InputFileContent{
			Type:     "input_file",
			Filename: filename,
			FileData: fmt.Sprintf("data:%s;base64,%s", mediaType, inlineBase64(file.Data, b64)),
		}, true, nil
	case file.Text != "":
		return InputTextContent{Type: "input_text", Text: file.Text}, true, nil
	default:
		*warnings = append(*warnings, types.Warning{Type: "other", Message: "unsupported tool content part type: file"})
		return nil, false, nil
	}
}

func normalizeFileContentBlockData(block types.FileContentBlock, providerName string) (types.FileContentBlock, error) {
	if block.FileData.IsZero() {
		return block, nil
	}
	switch block.FileData.Type {
	case types.FileDataTypeData:
		block.Data = block.FileData.Data
	case types.FileDataTypeURL:
		block.URL = block.FileData.URL
	case types.FileDataTypeReference:
		ref, err := providerutils.ResolveProviderReference(block.FileData.Reference, providerName)
		if err != nil {
			return types.FileContentBlock{}, err
		}
		block.Reference = ref
	case types.FileDataTypeText:
		block.Text = block.FileData.Text
	}
	if block.FileData.MediaType != "" && block.MediaType == "" {
		block.MediaType = block.FileData.MediaType
	}
	return block, nil
}

// extensionReplay is TS getExtensionReplay: the part's provider data
// (providerOptions, then providerMetadata) carries openResponsesExtension
// {id, item?, itemId?} of a registered extension. ok reports a replay; item
// is the preserved extension item to push (nil when only an itemId string
// references it, so the part is skipped).
func extensionReplay(part types.ContentPart, providerName string, opts openResponsesExtensionOptions) (map[string]interface{}, bool) {
	if opts.Registry == nil {
		return nil, false
	}
	po, pm := contentPartProviderData(part)
	if po == nil && len(pm) == 0 {
		return nil, false
	}
	var data map[string]interface{}
	if nested, ok := asStringMap(po[providerName]); ok {
		data = nested
	} else if len(pm) > 0 {
		var meta map[string]json.RawMessage
		if json.Unmarshal(pm, &meta) == nil {
			_ = jsonexact.UnmarshalPlain(meta[providerName], &data) // ruling 4: 1e400 reads as Infinity
		}
	}
	ext, ok := asStringMap(data["openResponsesExtension"])
	if !ok {
		return nil, false
	}
	id, ok := ext["id"].(string)
	if !ok {
		return nil, false
	}
	extension := opts.Registry.ByExtensionID[id]
	if extension == nil {
		return nil, false
	}
	if item, isMap := ext["item"].(map[string]interface{}); isMap && IsExtensionItem(item) && containsString(ExtensionItemTypes(extension), ExtensionRecord(item).Type()) {
		return item, true
	}
	if _, isString := ext["itemId"].(string); isString {
		return nil, true
	}
	return nil, false
}

// appendExtensionReplayItem pushes a replayed extension item once per
// "<type>:<id>" (TS replayedExtensionItems).
func appendExtensionReplayItem(items *[]interface{}, item map[string]interface{}, opts openResponsesExtensionOptions) {
	if item == nil {
		return
	}
	key := ExtensionRecord(item).Type() + ":" + ExtensionRecord(item).ID()
	if opts.replayedExtensionItems != nil {
		if opts.replayedExtensionItems[key] {
			return
		}
		opts.replayedExtensionItems[key] = true
	}
	*items = append(*items, item)
}

// contentPartProviderData returns a content part's ProviderOptions and
// ProviderMetadata.
func contentPartProviderData(part types.ContentPart) (map[string]interface{}, json.RawMessage) {
	switch p := part.(type) {
	case types.TextContent:
		return p.ProviderOptions, p.ProviderMetadata
	case types.ReasoningContent:
		return p.ProviderOptions, p.ProviderMetadata
	case types.ToolCallContent:
		return p.ProviderOptions, p.ProviderMetadata
	case types.ToolResultContent:
		return p.ProviderOptions, p.ProviderMetadata
	case types.CustomContent:
		return p.ProviderOptions, p.ProviderMetadata
	case types.GeneratedFileContent:
		return p.ProviderOptions, p.ProviderMetadata
	case types.ReasoningFileContent:
		return p.ProviderOptions, p.ProviderMetadata
	case types.SourceContent:
		return nil, p.ProviderMetadata
	case types.FileContent:
		return p.ProviderOptions, p.ProviderMetadata
	}
	return nil, nil
}
