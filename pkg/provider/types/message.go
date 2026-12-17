package types

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/jscase"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// MessageRole represents the role of a message sender in a conversation
type MessageRole string

const (
	// RoleSystem represents system instructions
	RoleSystem MessageRole = "system"
	// RoleUser represents user input
	RoleUser MessageRole = "user"
	// RoleAssistant represents model responses
	RoleAssistant MessageRole = "assistant"
	// RoleTool represents tool execution results
	RoleTool MessageRole = "tool"
)

// Message represents a single message in a conversation
type Message struct {
	// Role of the message sender
	Role MessageRole `json:"role"`

	// Content parts of the message (text, images, tool results, etc.)
	Content []ContentPart `json:"content"`

	// ToolCalls holds tool calls made in this message (assistant messages only).
	// Providers that require tool calls as a top-level field (e.g. OpenAI) use
	// this field when converting messages to their wire format.
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`

	// Optional name for the message sender
	Name string `json:"name,omitempty"`

	// ProviderOptions holds provider-specific options for the whole message.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
}

// ContentPart represents a part of message content
// This is an interface to support different content types
type ContentPart interface {
	// ContentType returns the type of content ("text", "image", "tool-result", etc.)
	ContentType() string
}

// TextContent represents text content in a message
type TextContent struct {
	Text string `json:"text"`

	// ProviderOptions holds provider-specific options for the input direction.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`

	// ProviderMetadata holds optional raw JSON metadata from the provider.
	// Used by Google/Vertex providers to carry thoughtSignature for text parts
	// that are associated with model reasoning.
	ProviderMetadata json.RawMessage `json:"providerMetadata,omitempty"`

	// Citations are references supporting this text, separate from the set of
	// retrieved sources (TS LanguageModelV4Text.citations).
	Citations []Citation `json:"citations,omitempty"`
}

// ContentType implements ContentPart interface
func (t TextContent) ContentType() string {
	return "text"
}

// MarshalJSON emits the TypeScript SDK discriminated content-part shape.
func (t TextContent) MarshalJSON() ([]byte, error) {
	type textContentAlias TextContent
	return jsonstr.Marshal(struct {
		Type string `json:"type"`
		textContentAlias
	}{
		Type:             t.ContentType(),
		textContentAlias: textContentAlias(t),
	})
}

// ReasoningContent represents reasoning/thinking content in a message.
// This is used by models that expose their reasoning process (e.g., OpenAI o1, Anthropic Claude with thinking).
//
// For Anthropic models with extended thinking, Signature and RedactedData carry the
// fields required to re-send this block in message history. When the Anthropic API
// returns a thinking block its response includes a cryptographic Signature; callers
// who pass conversation history back to the API must include that signature intact.
// RedactedData is set instead when the API returns a redacted_thinking block.
type ReasoningContent struct {
	Text string `json:"text"`

	// Signature is the cryptographic signature attached to Anthropic thinking blocks.
	// Required when re-sending a thinking block as part of message history.
	// Populated by the Anthropic provider when parsing API responses.
	Signature string `json:"signature,omitempty"`

	// RedactedData is set for redacted_thinking blocks returned by the Anthropic API.
	// When non-empty, the block was redacted and only this opaque blob is available.
	RedactedData string `json:"redacted_data,omitempty"`

	// EncryptedContent is the opaque encrypted reasoning blob returned by the
	// OpenAI Responses API. When present, callers must forward it verbatim in
	// subsequent turns so the API can reconstruct the reasoning context.
	EncryptedContent string `json:"encrypted_content,omitempty"`

	// ProviderMetadata holds optional raw JSON metadata from the provider.
	// Used to carry provider-specific fields (e.g. xAI reasoning item ID).
	ProviderMetadata json.RawMessage `json:"providerMetadata,omitempty"`

	// ProviderOptions holds provider-specific options for the input direction.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
}

// ContentType implements ContentPart interface
func (r ReasoningContent) ContentType() string {
	return "reasoning"
}

// MarshalJSON emits the TypeScript SDK discriminated content-part shape.
func (r ReasoningContent) MarshalJSON() ([]byte, error) {
	type reasoningContentAlias ReasoningContent
	return jsonstr.Marshal(struct {
		Type string `json:"type"`
		reasoningContentAlias
	}{
		Type:                  r.ContentType(),
		reasoningContentAlias: reasoningContentAlias(r),
	})
}

// ImageContent represents image content in a message
type ImageContent struct {
	// Image data as bytes
	Image []byte `json:"image"`

	// MIME type of the image (e.g., "image/png", "image/jpeg")
	MimeType string `json:"mimeType"`

	// Optional URL if image is hosted remotely
	URL string `json:"url,omitempty"`

	// ProviderOptions holds provider-specific options for the input direction.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
}

// ContentType implements ContentPart interface
func (i ImageContent) ContentType() string {
	return "image"
}

// MarshalJSON emits the TypeScript SDK discriminated content-part shape.
func (i ImageContent) MarshalJSON() ([]byte, error) {
	type imageContentAlias ImageContent
	return jsonstr.Marshal(struct {
		Type string `json:"type"`
		imageContentAlias
	}{
		Type:              i.ContentType(),
		imageContentAlias: imageContentAlias(i),
	})
}

// FileContent represents file content in a message
type FileContent struct {
	// FileData is the normalized provider-facing tagged file data shape.
	// When unset, legacy Data/URL fields are normalized before provider calls.
	// omitzero: an unset FileData is left out of the JSON, as TS file parts
	// carry no such field (omitempty never omits a struct).
	FileData FileData `json:"fileData,omitzero"`

	// File data as bytes
	Data []byte `json:"data,omitempty"`

	// MIME type of the file.
	// Deprecated: use MediaType. Kept for existing callers.
	MimeType string `json:"mimeType,omitempty"`

	// MediaType is the IANA media type of the file.
	MediaType string `json:"mediaType,omitempty"`

	// Optional filename
	Filename string `json:"filename,omitempty"`

	// URL holds a legacy remote file URL. It is normalized into FileData.
	URL string `json:"url,omitempty"`

	// Reference holds a provider file reference. It is normalized into FileData.
	Reference string `json:"reference,omitempty"`

	// Text holds inline text document content. It is normalized into FileData.
	Text string `json:"text,omitempty"`

	// ProviderOptions holds provider-specific options for the input direction.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`

	// ProviderMetadata holds optional raw JSON metadata from the provider when
	// this file appears in model output.
	ProviderMetadata json.RawMessage `json:"providerMetadata,omitempty"`
}

// ContentType implements ContentPart interface
func (f FileContent) ContentType() string {
	return "file"
}

// MarshalJSON emits the TypeScript SDK discriminated content-part shape.
func (f FileContent) MarshalJSON() ([]byte, error) {
	type fileContentAlias FileContent
	return jsonstr.Marshal(struct {
		Type string `json:"type"`
		fileContentAlias
	}{
		Type:             f.ContentType(),
		fileContentAlias: fileContentAlias(f),
	})
}

// SourceContent is a source reference generated alongside model output —
// typically a citation or grounding reference.
// Matches LanguageModelV4Source in the TypeScript SDK.
//
// SourceType is either "url" (web citation) or "document" (file/document citation).
// For "url" sources, URL is required. For "document" sources, MediaType and Title
// are required.
type SourceContent struct {
	// SourceType is "url" or "document".
	SourceType string `json:"sourceType"`

	// ID is the provider-assigned identifier for this source.
	ID string `json:"id"`

	// URL is the web address of the source (sourceType="url").
	URL string `json:"url,omitempty"`

	// MediaType is the IANA media type of the document (sourceType="document").
	MediaType string `json:"mediaType,omitempty"`

	// Title is the human-readable title of the source.
	Title string `json:"title,omitempty"`

	// Filename is the optional filename for document sources (sourceType="document").
	Filename string `json:"filename,omitempty"`

	// ProviderMetadata holds optional raw JSON metadata from the provider.
	ProviderMetadata json.RawMessage `json:"providerMetadata,omitempty"`
}

// ContentType implements ContentPart interface
func (s SourceContent) ContentType() string {
	return "source"
}

// MarshalJSON emits the TypeScript SDK discriminated content-part shape.
func (s SourceContent) MarshalJSON() ([]byte, error) {
	type sourceContentAlias SourceContent
	return jsonstr.Marshal(struct {
		Type string `json:"type"`
		sourceContentAlias
	}{
		Type:               s.ContentType(),
		sourceContentAlias: sourceContentAlias(s),
	})
}

// GeneratedFileContent is a file produced by the model as part of its response
// (e.g., a chart image, an audio clip, or a PDF).
//
// This is distinct from FileContent (which represents a file sent TO the model
// as part of a message). GeneratedFileContent represents output FROM the model.
//
// Data is []byte; encoding/json automatically base64-encodes it when marshaling
// and decodes base64 back to []byte when unmarshaling.
// Matches LanguageModelV4File in the TypeScript SDK.
type GeneratedFileContent struct {
	// MediaType is the IANA media type of the generated file (e.g., "image/png").
	MediaType string `json:"mediaType"`

	// FileData holds the TypeScript-compatible tagged file-data shape when the
	// provider returns a URL or another non-inline file representation.
	FileData FileData `json:"fileData,omitempty"`

	// Data holds the raw file bytes.
	// encoding/json marshals []byte as base64 and unmarshals base64 to []byte.
	Data []byte `json:"data,omitempty"`

	// URL is a convenience mirror for FileData.URL when FileData.Type is "url".
	URL string `json:"url,omitempty"`

	// ProviderMetadata holds optional raw JSON metadata from the provider.
	ProviderMetadata json.RawMessage `json:"providerMetadata,omitempty"`

	// ProviderOptions holds provider-specific options when replaying this file
	// in an assistant message.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
}

// ContentType implements ContentPart interface
func (f GeneratedFileContent) ContentType() string {
	return "file"
}

// MarshalJSON emits the TypeScript SDK file shape:
// { mediaType, data: { type: "data"|"url", ... }, providerMetadata? }.
func (f GeneratedFileContent) MarshalJSON() ([]byte, error) {
	type generatedFileJSON struct {
		Type             string                 `json:"type"`
		MediaType        string                 `json:"mediaType"`
		Data             interface{}            `json:"data"`
		ProviderMetadata json.RawMessage        `json:"providerMetadata,omitempty"`
		ProviderOptions  map[string]interface{} `json:"providerOptions,omitempty"`
	}
	var data interface{}
	switch {
	case f.FileData.Type == FileDataTypeURL || f.URL != "":
		data = map[string]interface{}{
			"type": "url",
			"url":  firstNonEmptyString(f.FileData.URL, f.URL),
		}
	case f.FileData.Type == FileDataTypeData && f.FileData.DataString != "":
		data = map[string]interface{}{"type": "data", "data": f.FileData.DataString}
	case f.FileData.Type == FileDataTypeData && len(f.FileData.Data) > 0:
		data = map[string]interface{}{"type": "data", "data": base64.StdEncoding.EncodeToString(f.FileData.Data)}
	default:
		data = map[string]interface{}{"type": "data", "data": base64.StdEncoding.EncodeToString(f.Data)}
	}
	return jsonstr.Marshal(generatedFileJSON{
		Type:             f.ContentType(),
		MediaType:        f.MediaType,
		Data:             data,
		ProviderMetadata: f.ProviderMetadata,
		ProviderOptions:  f.ProviderOptions,
	})
}

// UnmarshalJSON accepts both the TypeScript tagged data union and the older Go
// base64-string data shape for backward compatibility.
func (f *GeneratedFileContent) UnmarshalJSON(data []byte) error {
	type generatedFileJSON struct {
		MediaType        string                 `json:"mediaType"`
		Data             json.RawMessage        `json:"data"`
		URL              string                 `json:"url,omitempty"`
		FileData         FileData               `json:"fileData,omitempty"`
		ProviderMetadata json.RawMessage        `json:"providerMetadata,omitempty"`
		ProviderOptions  map[string]interface{} `json:"providerOptions,omitempty"`
	}
	var raw generatedFileJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	f.MediaType = raw.MediaType
	f.URL = raw.URL
	f.FileData = raw.FileData
	f.ProviderMetadata = raw.ProviderMetadata
	f.ProviderOptions = raw.ProviderOptions
	if len(raw.Data) == 0 || string(raw.Data) == "null" {
		return nil
	}
	if raw.Data[0] == '"' {
		return json.Unmarshal(raw.Data, &f.Data)
	}
	var tagged struct {
		Type string `json:"type"`
		Data string `json:"data,omitempty"`
		URL  string `json:"url,omitempty"`
	}
	if err := json.Unmarshal(raw.Data, &tagged); err != nil {
		return err
	}
	switch tagged.Type {
	case "url":
		f.URL = tagged.URL
		f.FileData = FileData{Type: FileDataTypeURL, URL: tagged.URL, MediaType: raw.MediaType}
	case "data", "":
		f.FileData = FileData{Type: FileDataTypeData, DataString: tagged.Data, MediaType: raw.MediaType}
		decoded, err := DecodeFileDataString(tagged.Data)
		if err == nil {
			f.Data = decoded
		}
	}
	return nil
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// ToolCallContent represents a tool call in ordered model output content.
// It mirrors the TypeScript SDK's `type: "tool-call"` content part while the
// top-level GenerateResult.ToolCalls field remains available for callers that
// consume tool calls separately.
type ToolCallContent struct {
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
	Title      string `json:"title,omitempty"`

	// Input preserves the raw JSON-string tool input used by the TypeScript SDK.
	Input string `json:"input,omitempty"`

	// Arguments is the decoded form of Input for idiomatic Go callers.
	Arguments map[string]interface{} `json:"arguments,omitempty"`

	ProviderExecuted bool                   `json:"providerExecuted,omitempty"`
	ProviderOptions  map[string]interface{} `json:"providerOptions,omitempty"`
	ProviderMetadata json.RawMessage        `json:"providerMetadata,omitempty"`
	ToolMetadata     map[string]interface{} `json:"toolMetadata,omitempty"`
	Dynamic          bool                   `json:"dynamic,omitempty"`
	Invalid          bool                   `json:"invalid,omitempty"`
	Error            interface{}            `json:"error,omitempty"`
	ThoughtSignature string                 `json:"thoughtSignature,omitempty"`
}

func (t ToolCallContent) ContentType() string {
	return "tool-call"
}

// MarshalJSON emits the TypeScript SDK content-part shape. Arguments remains
// available to Go callers and provider converters, but JSON uses input.
func (t ToolCallContent) MarshalJSON() ([]byte, error) {
	type toolCallContentJSON struct {
		Type             string                 `json:"type"`
		ToolCallID       string                 `json:"toolCallId"`
		ToolName         string                 `json:"toolName"`
		Title            string                 `json:"title,omitempty"`
		Input            interface{}            `json:"input"`
		ProviderExecuted bool                   `json:"providerExecuted,omitempty"`
		ProviderOptions  map[string]interface{} `json:"providerOptions,omitempty"`
		ProviderMetadata json.RawMessage        `json:"providerMetadata,omitempty"`
		ToolMetadata     map[string]interface{} `json:"toolMetadata,omitempty"`
		Dynamic          bool                   `json:"dynamic,omitempty"`
		Invalid          bool                   `json:"invalid,omitempty"`
		Error            interface{}            `json:"error,omitempty"`
		ThoughtSignature string                 `json:"thoughtSignature,omitempty"`
	}
	return jsonstr.Marshal(toolCallContentJSON{
		Type:             t.ContentType(),
		ToolCallID:       t.ToolCallID,
		ToolName:         t.ToolName,
		Title:            t.Title,
		Input:            toolCallContentInput(t),
		ProviderExecuted: t.ProviderExecuted,
		ProviderOptions:  t.ProviderOptions,
		ProviderMetadata: t.ProviderMetadata,
		ToolMetadata:     t.ToolMetadata,
		Dynamic:          t.Dynamic,
		Invalid:          t.Invalid,
		Error:            t.Error,
		ThoughtSignature: t.ThoughtSignature,
	})
}

func toolCallContentInput(t ToolCallContent) interface{} {
	if t.Arguments != nil {
		return t.Arguments
	}
	if t.Input == "" {
		// TS always carries an input; a call without arguments has {}.
		return map[string]interface{}{}
	}
	var parsed interface{}
	if err := jsonexact.Unmarshal([]byte(t.Input), &parsed); err == nil {
		return parsed
	}
	return t.Input
}

// CustomContent is a provider-specific content block with no standard mapping.
// Kind follows the format "{provider}.{provider-type}" (e.g., "xai.citation").
//
// This type serves dual duty matching both TS SDK roles:
//   - Output (LanguageModelV4CustomContent): ProviderMetadata carries raw JSON
//     returned by the provider.
//   - Input (LanguageModelV4CustomPart in assistant messages): ProviderOptions
//     carries provider-specific options to forward to the provider.
type CustomContent struct {
	// Kind identifies the provider-specific content type.
	// Format: "{provider}.{provider-type}" (e.g. "openai.compaction").
	Kind string `json:"kind"`

	// ProviderOptions holds provider-specific options for the input (prompt) direction.
	// Keyed by provider name (e.g., "anthropic", "openai"). Used when this part
	// is included in an assistant message sent back to a provider.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`

	// ProviderMetadata holds raw JSON metadata from the provider (output direction).
	// json.RawMessage round-trips cleanly and avoids interface{} allocations.
	ProviderMetadata json.RawMessage `json:"providerMetadata,omitempty"`
}

// ContentType implements ContentPart interface
func (c CustomContent) ContentType() string {
	return "custom"
}

// MarshalJSON emits the TypeScript SDK discriminated content-part shape.
func (c CustomContent) MarshalJSON() ([]byte, error) {
	type customContentAlias CustomContent
	return jsonstr.Marshal(struct {
		Type string `json:"type"`
		customContentAlias
	}{
		Type:               c.ContentType(),
		customContentAlias: customContentAlias(c),
	})
}

// ReasoningFileContent is a file generated by the model during reasoning.
// Data is []byte; encoding/json automatically base64-encodes it when marshaling
// and decodes base64 back to []byte when unmarshaling — no DataBase64 field needed.
//
// This type serves dual duty matching both TS SDK roles:
//   - Output (LanguageModelV4ReasoningFile): ProviderMetadata carries raw JSON
//     returned by the provider.
//   - Input (LanguageModelV4ReasoningFilePart in assistant messages): ProviderOptions
//     carries provider-specific options to forward to the provider.
type ReasoningFileContent struct {
	// FileData is the normalized provider-facing tagged file data shape. Only
	// data and url variants are valid for reasoning-file parts.
	FileData FileData `json:"fileData,omitempty"`

	// MediaType is the IANA media type of the file (e.g., "image/png").
	MediaType string `json:"mediaType"`

	// Data holds the raw file bytes.
	// encoding/json marshals []byte as base64 and unmarshals base64 to []byte.
	Data []byte `json:"data"`

	// ProviderOptions holds provider-specific options for the input (prompt) direction.
	// Keyed by provider name (e.g., "anthropic", "openai"). Used when this part
	// is included in an assistant message sent back to a provider.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`

	// ProviderMetadata holds optional raw JSON metadata from the provider (output direction).
	ProviderMetadata json.RawMessage `json:"providerMetadata,omitempty"`
}

// ContentType implements ContentPart interface
func (r ReasoningFileContent) ContentType() string {
	return "reasoning-file"
}

// MarshalJSON emits the TypeScript SDK ModelMessage ReasoningFilePart shape
// (TS generate-text/to-response-messages.ts): `data` is the file's base64
// string (FileData.DataString, else base64 of FileData.Data, else base64 of
// Data), or the tagged `{"type":"url","url":...}` shape for a URL file, with
// `mediaType`, `providerOptions` and `providerMetadata`. No `fileData` key is
// written; UnmarshalJSON reads this shape and the v0.5 shape.
func (r ReasoningFileContent) MarshalJSON() ([]byte, error) {
	type reasoningFileJSON struct {
		Type             string                 `json:"type"`
		Data             interface{}            `json:"data"`
		MediaType        string                 `json:"mediaType"`
		ProviderOptions  map[string]interface{} `json:"providerOptions,omitempty"`
		ProviderMetadata json.RawMessage        `json:"providerMetadata,omitempty"`
	}
	var data interface{}
	switch {
	case r.FileData.Type == FileDataTypeURL:
		data = FileData{Type: FileDataTypeURL, URL: r.FileData.URL, OriginalURL: r.FileData.OriginalURL}
	case r.FileData.DataString != "":
		data = r.FileData.DataString
	case len(r.FileData.Data) > 0:
		data = base64.StdEncoding.EncodeToString(r.FileData.Data)
	default:
		data = base64.StdEncoding.EncodeToString(r.Data)
	}
	return jsonstr.Marshal(reasoningFileJSON{
		Type:             r.ContentType(),
		Data:             data,
		MediaType:        r.MediaType,
		ProviderOptions:  r.ProviderOptions,
		ProviderMetadata: r.ProviderMetadata,
	})
}

// UnmarshalJSON reads the TS ReasoningFilePart shape (`data` as a base64
// string or a tagged `{type: "data" | "url"}` object) and the v0.5 Go shape
// (`fileData` plus a base64 `data`). A base64 string fills Data with the
// decoded bytes when it decodes; FileData keeps the string as given.
func (r *ReasoningFileContent) UnmarshalJSON(b []byte) error {
	type taggedFileData struct {
		Type        FileDataType `json:"type"`
		Data        *string      `json:"data"`
		URL         string       `json:"url"`
		OriginalURL string       `json:"originalUrl"`
	}
	var raw struct {
		Data             json.RawMessage        `json:"data"`
		FileData         *taggedFileData        `json:"fileData"`
		MediaType        string                 `json:"mediaType"`
		ProviderOptions  map[string]interface{} `json:"providerOptions"`
		ProviderMetadata json.RawMessage        `json:"providerMetadata"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*r = ReasoningFileContent{MediaType: raw.MediaType, ProviderOptions: raw.ProviderOptions, ProviderMetadata: raw.ProviderMetadata}
	fromTagged := func(t taggedFileData) {
		switch t.Type {
		case FileDataTypeURL:
			r.FileData = FileData{Type: FileDataTypeURL, URL: t.URL, OriginalURL: t.OriginalURL}
		default:
			r.FileData = FileData{Type: t.Type}
			if t.Data != nil {
				r.FileData.DataString = *t.Data
			}
		}
	}
	if raw.FileData != nil {
		fromTagged(*raw.FileData)
	}
	data := raw.Data
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	switch data[0] {
	case '"':
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		if decoded, err := DecodeFileDataString(s); err == nil {
			r.Data = decoded
		}
		if raw.FileData == nil {
			r.FileData = FileData{Type: FileDataTypeData, DataString: s}
		}
	case '{':
		var t taggedFileData
		if err := json.Unmarshal(data, &t); err != nil {
			return err
		}
		fromTagged(t)
		if t.Type != FileDataTypeURL && t.Data != nil {
			if decoded, err := DecodeFileDataString(*t.Data); err == nil {
				r.Data = decoded
			}
		}
	}
	return nil
}

// ToolResultContent represents a tool execution result in a message
type ToolResultContent struct {
	// ID of the tool call this result corresponds to
	ToolCallID string `json:"toolCallId"`

	// Name of the tool that was executed
	ToolName string `json:"toolName"`

	// Title is a short, human-readable title for the tool result.
	Title string `json:"title,omitempty"`

	// Input contains the tool input associated with this result.
	Input map[string]interface{} `json:"input,omitempty"`

	// Result of the tool execution (can be any type)
	// DEPRECATED: Use Output for new code. Kept for backward compatibility.
	Result interface{} `json:"result,omitempty"`

	// Optional error if tool execution failed
	Error string `json:"error,omitempty"`

	// IsError is the TS tool-result isError flag of a provider-executed
	// result: nil when the provider did not say, true or false when it did
	// (an explicit false stays distinguishable from unset). Error carries the
	// error text of a failed result.
	IsError *bool `json:"isError,omitempty"`

	// Structured output (takes precedence over Result)
	// Use this for rich tool outputs with multiple content blocks
	Output *ToolResultOutput `json:"output,omitempty"`

	// ProviderExecuted indicates the result was produced by the model provider
	// and belongs in the assistant response content instead of a separate tool message.
	ProviderExecuted bool `json:"providerExecuted,omitempty"`

	// ProviderOptions holds provider-specific options for the input direction.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`

	// ProviderMetadata holds provider-specific metadata from output content.
	ProviderMetadata json.RawMessage `json:"providerMetadata,omitempty"`

	// ToolMetadata carries tool-specific metadata associated with this result.
	ToolMetadata map[string]interface{} `json:"toolMetadata,omitempty"`

	// Dynamic indicates this result belongs to a dynamic tool call.
	Dynamic bool `json:"dynamic,omitempty"`

	// Preliminary indicates this is an intermediate streamed result rather than
	// the final result for the tool call.
	Preliminary bool `json:"preliminary,omitempty"`
}

// ContentType implements ContentPart interface
func (t ToolResultContent) ContentType() string {
	return "tool-result"
}

// MarshalJSON emits the TypeScript SDK content-part shape. Result is retained
// as a deprecated Go field, but JSON uses output when present.
func (t ToolResultContent) MarshalJSON() ([]byte, error) {
	type toolResultContentJSON struct {
		Type             string                 `json:"type"`
		ToolCallID       string                 `json:"toolCallId"`
		ToolName         string                 `json:"toolName"`
		Title            string                 `json:"title,omitempty"`
		Input            map[string]interface{} `json:"input,omitempty"`
		Result           interface{}            `json:"result,omitempty"`
		Error            string                 `json:"error,omitempty"`
		IsError          *bool                  `json:"isError,omitempty"`
		Output           *ToolResultOutput      `json:"output,omitempty"`
		ProviderExecuted bool                   `json:"providerExecuted,omitempty"`
		ProviderOptions  map[string]interface{} `json:"providerOptions,omitempty"`
		ProviderMetadata json.RawMessage        `json:"providerMetadata,omitempty"`
		ToolMetadata     map[string]interface{} `json:"toolMetadata,omitempty"`
		Dynamic          bool                   `json:"dynamic,omitempty"`
		Preliminary      bool                   `json:"preliminary,omitempty"`
	}
	return jsonstr.Marshal(toolResultContentJSON{
		Type:             t.ContentType(),
		ToolCallID:       t.ToolCallID,
		ToolName:         t.ToolName,
		Title:            t.Title,
		Input:            t.Input,
		Result:           t.Result,
		Error:            t.Error,
		IsError:          t.IsError,
		Output:           t.Output,
		ProviderExecuted: t.ProviderExecuted,
		ProviderOptions:  t.ProviderOptions,
		ProviderMetadata: t.ProviderMetadata,
		ToolMetadata:     t.ToolMetadata,
		Dynamic:          t.Dynamic,
		Preliminary:      t.Preliminary,
	})
}

// ToolErrorContent represents a failed tool execution in ordered content.
type ToolErrorContent struct {
	ToolCallID string                 `json:"toolCallId"`
	ToolName   string                 `json:"toolName"`
	Title      string                 `json:"title,omitempty"`
	Input      map[string]interface{} `json:"input,omitempty"`
	Error      interface{}            `json:"error"`
	// ErrorText is the text the model sees for this error in the tool result
	// message: TS getErrorMessage(error), which is error.toString() ("Error:
	// message", "AI_InvalidToolInputError: message"). Empty means Error is used.
	ErrorText        string                 `json:"errorText,omitempty"`
	ProviderExecuted bool                   `json:"providerExecuted,omitempty"`
	ProviderOptions  map[string]interface{} `json:"providerOptions,omitempty"`
	ProviderMetadata json.RawMessage        `json:"providerMetadata,omitempty"`
	ToolMetadata     map[string]interface{} `json:"toolMetadata,omitempty"`
	Dynamic          bool                   `json:"dynamic,omitempty"`

	// Err is the typed error behind a failed tool call: the error the tool's
	// Execute returned, or the SDK's own error (an InvalidToolInputError, a
	// NoSuchToolError, ...), as TS keeps the thrown value as the tool-error
	// part's error. Error stays its text, so match the type with
	// errors.As(part.Err, &target). Err is nil for parts decoded from JSON and
	// for provider-executed failures whose error is not a Go error (a
	// structured provider error value). It is never serialized.
	Err error `json:"-"`
}

func (t ToolErrorContent) ContentType() string {
	return "tool-error"
}

// MarshalJSON emits the TypeScript SDK discriminated content-part shape
// (`type: "tool-error"`), like every other content part.
func (t ToolErrorContent) MarshalJSON() ([]byte, error) {
	type toolErrorContentAlias ToolErrorContent
	return jsonstr.Marshal(struct {
		Type string `json:"type"`
		toolErrorContentAlias
	}{
		Type:                  t.ContentType(),
		toolErrorContentAlias: toolErrorContentAlias(t),
	})
}

// ToolApprovalRequestContent indicates that a tool call requires approval before execution.
type ToolApprovalRequestContent struct {
	ApprovalID  string   `json:"approvalId"`
	ToolCallID  string   `json:"toolCallId"`
	ToolCall    ToolCall `json:"toolCall,omitempty"`
	Signature   string   `json:"signature,omitempty"`
	IsAutomatic bool     `json:"isAutomatic,omitempty"`

	// Reason explains why approval is required (user-approval status with a
	// reason). It is shown to the approver; approved/denied reasons live on
	// ToolApprovalResponseContent.
	Reason string `json:"reason,omitempty"`

	// ReasonSet marks an empty Reason as given (TS `reason: ''`), which
	// telemetry and the marshaled part keep. A non-empty Reason is always
	// given.
	ReasonSet bool `json:"-"`

	// InputSchemaInput is the tool input as it was before schema parsing and
	// input refinement, present only when it differs from the approved input.
	// Approval revalidation re-validates and re-refines this value and
	// requires the result to equal the approved input.
	InputSchemaInput interface{} `json:"inputSchemaInput,omitempty"`

	// InputSchemaInputSet marks InputSchemaInput as present even when it is
	// nil: a JSON null schema input from a UI approval (TS keeps the own
	// property, so approval revalidation validates null and the part
	// serializes `"inputSchemaInput": null`). A non-nil InputSchemaInput is
	// present without it.
	InputSchemaInputSet bool `json:"-"`
}

// hasInputSchemaInput reports whether the request carries an inputSchemaInput,
// including a JSON null (TS hasOwnProperty).
func (t ToolApprovalRequestContent) hasInputSchemaInput() bool {
	return t.InputSchemaInput != nil || t.InputSchemaInputSet
}

// HasReason reports whether the request carries a reason, also an empty one
// (TS `reason !== undefined`).
func (t ToolApprovalRequestContent) HasReason() bool {
	return t.Reason != "" || t.ReasonSet
}

func (t ToolApprovalRequestContent) ContentType() string {
	return "tool-approval-request"
}

// MarshalJSON omits the full tool call when the part has been normalized for
// provider replay. Public result content still includes ToolCall when present.
func (t ToolApprovalRequestContent) MarshalJSON() ([]byte, error) {
	type toolApprovalRequestContentJSON struct {
		Type             string           `json:"type"`
		ApprovalID       string           `json:"approvalId"`
		ToolCallID       string           `json:"toolCallId,omitempty"`
		ToolCall         *ToolCallContent `json:"toolCall,omitempty"`
		Reason           *string          `json:"reason,omitempty"`
		Signature        string           `json:"signature,omitempty"`
		IsAutomatic      bool             `json:"isAutomatic,omitempty"`
		InputSchemaInput json.RawMessage  `json:"inputSchemaInput,omitempty"`
	}
	out := toolApprovalRequestContentJSON{
		Type:        t.ContentType(),
		ApprovalID:  t.ApprovalID,
		Signature:   t.Signature,
		IsAutomatic: t.IsAutomatic,
	}
	if t.HasReason() {
		out.Reason = &t.Reason
	}
	if t.hasInputSchemaInput() {
		raw, err := jsonstr.Marshal(t.InputSchemaInput)
		if err != nil {
			return nil, err
		}
		out.InputSchemaInput = raw
	}
	if !toolCallIsZero(t.ToolCall) {
		toolCall, err := toolCallContentFromToolCall(t.ToolCall)
		if err != nil {
			return nil, err
		}
		out.ToolCall = &toolCall
	} else {
		out.ToolCallID = t.ToolCallID
	}
	return jsonstr.Marshal(out)
}

// UnmarshalJSON decodes the part with the default field mapping, reads back
// the `toolCall` object MarshalJSON writes (toolCallId, toolName, input, ...,
// the TS content-part shape) into ToolCall, and restores the presence flags
// the wire form carries: an empty reason string (ReasonSet) and a JSON null
// inputSchemaInput (InputSchemaInputSet). Like the default
// decoder it leaves the part unchanged for a JSON null and keeps the fields
// the JSON does not mention.
func (t *ToolApprovalRequestContent) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type plain ToolApprovalRequestContent
	decoded := plain(*t)
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var probe struct {
		Reason           *string         `json:"reason"`
		InputSchemaInput json.RawMessage `json:"inputSchemaInput"`
		ToolCall         json.RawMessage `json:"toolCall"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	if len(probe.ToolCall) > 0 && !bytes.Equal(bytes.TrimSpace(probe.ToolCall), []byte("null")) {
		call, err := toolCallFromWire(probe.ToolCall, decoded.ToolCall)
		if err != nil {
			return err
		}
		decoded.ToolCall = call
		if decoded.ToolCallID == "" {
			decoded.ToolCallID = call.ID
		}
	}
	if probe.Reason != nil {
		decoded.ReasonSet = *probe.Reason == ""
	}
	if probe.InputSchemaInput != nil && decoded.InputSchemaInput == nil {
		decoded.InputSchemaInputSet = true
	}
	*t = ToolApprovalRequestContent(decoded)
	return nil
}

// toolCallFromWire decodes the `toolCall` object of a tool approval request:
// the TS content-part keys MarshalJSON writes (toolCallId, toolName, input, ...)
// win, and the ToolCall struct keys (id, arguments) are still read for JSON
// written by earlier versions. base is the default decoding of the same object.
func toolCallFromWire(raw json.RawMessage, base ToolCall) (ToolCall, error) {
	var w struct {
		ToolCallID       *string                `json:"toolCallId"`
		ToolName         *string                `json:"toolName"`
		Title            *string                `json:"title"`
		Input            json.RawMessage        `json:"input"`
		ProviderExecuted *bool                  `json:"providerExecuted"`
		ProviderMetadata map[string]interface{} `json:"providerMetadata"`
		ToolMetadata     map[string]interface{} `json:"toolMetadata"`
		Dynamic          *bool                  `json:"dynamic"`
		Invalid          *bool                  `json:"invalid"`
		Error            json.RawMessage        `json:"error"`
		ThoughtSignature *string                `json:"thoughtSignature"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return base, err
	}
	call := base
	if w.ToolCallID != nil {
		call.ID = *w.ToolCallID
	}
	if w.ToolName != nil {
		call.ToolName = *w.ToolName
	}
	if w.Title != nil {
		call.Title = *w.Title
	}
	if len(w.Input) > 0 {
		var parsed interface{}
		if err := jsonexact.Unmarshal(w.Input, &parsed); err != nil {
			return base, err
		}
		switch v := parsed.(type) {
		case map[string]interface{}:
			call.Arguments = nil
			if len(v) > 0 {
				call.Arguments = v
			}
			call.RawArguments = ""
		case string:
			call.Arguments = nil
			call.RawArguments = v
		default:
			call.Arguments = nil
			call.RawArguments = string(bytes.TrimSpace(w.Input))
		}
	}
	if w.ProviderExecuted != nil {
		call.ProviderExecuted = *w.ProviderExecuted
	}
	if w.ProviderMetadata != nil {
		call.ProviderMetadata = w.ProviderMetadata
	}
	if w.ToolMetadata != nil {
		call.ToolMetadata = w.ToolMetadata
	}
	if w.Dynamic != nil {
		call.Dynamic = *w.Dynamic
	}
	if w.Invalid != nil {
		call.Invalid = *w.Invalid
	}
	if w.ThoughtSignature != nil {
		call.ThoughtSignature = *w.ThoughtSignature
	}
	if len(w.Error) > 0 && !bytes.Equal(bytes.TrimSpace(w.Error), []byte("null")) {
		var msg string
		if err := json.Unmarshal(w.Error, &msg); err != nil {
			msg = string(bytes.TrimSpace(w.Error))
		}
		call.Error = errors.New(msg)
	}
	return call, nil
}

// ToolApprovalResponseContent indicates that approval was granted or denied.
type ToolApprovalResponseContent struct {
	ApprovalID string   `json:"approvalId"`
	ToolCallID string   `json:"toolCallId,omitempty"`
	ToolCall   ToolCall `json:"toolCall,omitempty"`
	Approved   bool     `json:"approved"`
	// Reason is an optional reason for the approval or denial. For denied tool
	// calls, the reason is included in the execution-denied tool result that
	// is sent to the model. For approved tool calls executed by the SDK, the
	// reason remains in the message history: it is not included in the model
	// prompt and is not exposed through a dedicated tool execution option. For
	// provider-executed tools, the approval response (including the reason) is
	// forwarded to the provider.
	Reason           string `json:"reason,omitempty"`
	ProviderExecuted bool   `json:"providerExecuted,omitempty"`
	// ProviderExecutedSet marks ProviderExecuted as explicitly set, so an
	// explicit `providerExecuted: false` is kept (in the UI chunk and in the
	// marshaled part) where TS sends one, for example on an automatic denial
	// of a tool call that carried an explicit false. It follows
	// ToolCall.ProviderExecutedSet.
	ProviderExecutedSet bool `json:"-"`
	// ReasonSet marks an empty Reason as given (TS `reason: ''`), which the
	// execution-denied tool result keeps instead of the provider's default
	// denial text (TS `reason ?? default`). A non-empty Reason is always
	// given. JSON decoding sets it for `"reason": ""`.
	ReasonSet bool `json:"-"`
}

// HasReason reports whether the response carries a reason, also an empty
// one (TS `reason !== undefined`).
func (t ToolApprovalResponseContent) HasReason() bool {
	return t.Reason != "" || t.ReasonSet
}

func (t ToolApprovalResponseContent) ContentType() string {
	return "tool-approval-response"
}

// MarshalJSON omits the full tool call when the part has been normalized for
// provider replay. Public result content still includes ToolCall when present.
func (t ToolApprovalResponseContent) MarshalJSON() ([]byte, error) {
	type toolApprovalResponseContentJSON struct {
		Type             string           `json:"type"`
		ApprovalID       string           `json:"approvalId"`
		ToolCall         *ToolCallContent `json:"toolCall,omitempty"`
		Approved         bool             `json:"approved"`
		Reason           *string          `json:"reason,omitempty"`
		ProviderExecuted *bool            `json:"providerExecuted,omitempty"`
	}
	out := toolApprovalResponseContentJSON{
		Type:       t.ContentType(),
		ApprovalID: t.ApprovalID,
		Approved:   t.Approved,
	}
	if t.HasReason() {
		reason := t.Reason
		out.Reason = &reason
	}
	if t.ProviderExecuted || t.ProviderExecutedSet {
		providerExecuted := t.ProviderExecuted
		out.ProviderExecuted = &providerExecuted
	}
	if !toolCallIsZero(t.ToolCall) {
		toolCall, err := toolCallContentFromToolCall(t.ToolCall)
		if err != nil {
			return nil, err
		}
		out.ToolCall = &toolCall
	}
	return jsonstr.Marshal(out)
}

// UnmarshalJSON decodes the part with the default field mapping, reads back
// the `toolCall` object MarshalJSON writes (toolCallId, toolName, input, ...,
// the TS content-part shape) into ToolCall like ToolApprovalRequestContent
// does, and marks an empty reason string (ReasonSet) and an explicit
// providerExecuted (ProviderExecutedSet) as given.
func (t *ToolApprovalResponseContent) UnmarshalJSON(data []byte) error {
	type plain ToolApprovalResponseContent
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var probe struct {
		Reason           *string         `json:"reason"`
		ProviderExecuted *bool           `json:"providerExecuted"`
		ToolCall         json.RawMessage `json:"toolCall"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	if len(probe.ToolCall) > 0 && !bytes.Equal(bytes.TrimSpace(probe.ToolCall), []byte("null")) {
		call, err := toolCallFromWire(probe.ToolCall, decoded.ToolCall)
		if err != nil {
			return err
		}
		decoded.ToolCall = call
		if decoded.ToolCallID == "" {
			decoded.ToolCallID = call.ID
		}
	}
	*t = ToolApprovalResponseContent(decoded)
	t.ReasonSet = probe.Reason != nil && *probe.Reason == ""
	t.ProviderExecutedSet = probe.ProviderExecuted != nil && !*probe.ProviderExecuted
	return nil
}

func toolCallContentFromToolCall(call ToolCall) (ToolCallContent, error) {
	metadata, err := providerMetadataRawFromMap(call.ProviderMetadata)
	if err != nil {
		return ToolCallContent{}, err
	}
	return ToolCallContent{
		ToolCallID:       call.ID,
		ToolName:         call.ToolName,
		Title:            call.Title,
		Input:            call.RawArguments,
		Arguments:        call.Arguments,
		ProviderExecuted: call.ProviderExecuted,
		ProviderMetadata: metadata,
		ToolMetadata:     call.ToolMetadata,
		Dynamic:          call.Dynamic,
		Invalid:          call.Invalid,
		Error:            toolCallErrorValue(call.Error),
		ThoughtSignature: call.ThoughtSignature,
	}, nil
}

func toolCallErrorValue(err error) interface{} {
	if err == nil {
		return nil
	}
	return err.Error()
}

func providerMetadataRawFromMap(metadata map[string]interface{}) (json.RawMessage, error) {
	if len(metadata) == 0 {
		return nil, nil
	}
	raw, err := jsonstr.Marshal(metadata)
	if err != nil {
		// A tool call's provider metadata that cannot be encoded fails the
		// encoding of the call instead of being sent without it.
		return nil, fmt.Errorf("tool call provider metadata cannot be encoded as JSON: %w", err)
	}
	return raw, nil
}

func toolCallIsZero(call ToolCall) bool {
	return call.ID == "" &&
		call.ToolName == "" &&
		call.Title == "" &&
		len(call.Arguments) == 0 &&
		!call.ProviderExecuted &&
		len(call.ProviderMetadata) == 0 &&
		len(call.ToolMetadata) == 0 &&
		call.ThoughtSignature == "" &&
		!call.Dynamic &&
		!call.Invalid &&
		call.Error == nil
}

// ToolResultOutputType represents the type of tool result output
type ToolResultOutputType string

const (
	// ToolResultOutputText represents simple text output
	ToolResultOutputText ToolResultOutputType = "text"

	// ToolResultOutputJSON represents JSON output
	ToolResultOutputJSON ToolResultOutputType = "json"

	// ToolResultOutputContent represents structured content with multiple blocks
	ToolResultOutputContent ToolResultOutputType = "content"

	// ToolResultOutputError represents error output
	ToolResultOutputError ToolResultOutputType = "error"

	// ToolResultOutputErrorText represents a text error output.
	ToolResultOutputErrorText ToolResultOutputType = "error-text"

	// ToolResultOutputErrorJSON represents a JSON error output.
	ToolResultOutputErrorJSON ToolResultOutputType = "error-json"

	// ToolResultOutputExecutionDenied represents a tool call that was denied by
	// the user approval gate before execution. The provider should receive a
	// clear signal that the tool was not run so it can decide how to proceed.
	ToolResultOutputExecutionDenied ToolResultOutputType = "execution-denied"
)

var ErrMissingProviderReferenceContext = errors.New("cannot marshal legacy file reference without provider reference map")

// ToolResultOutput represents structured tool result output
type ToolResultOutput struct {
	// Type of the output
	Type ToolResultOutputType `json:"type"`

	// Value for text/json/error types
	Value interface{} `json:"value,omitempty"`

	// Content blocks for content type (array of content blocks)
	Content []ToolResultContentBlock `json:"content,omitempty"`

	// Reason is an optional human-readable explanation used with
	// ToolResultOutputExecutionDenied to describe why the tool was not run.
	// Forwarded to the provider so the model understands the denial context.
	Reason string `json:"reason,omitempty"`

	// ReasonSet marks an empty Reason as given (TS `reason: ''`): provider
	// converters then send "" instead of their default denial text (TS
	// `output.reason ?? 'Tool call execution denied.'`). A non-empty Reason
	// is always given. JSON decoding sets it for `"reason": ""`.
	ReasonSet bool `json:"-"`

	// ProviderOptions holds provider-specific options for the output direction.
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
}

// HasReason reports whether the output carries a reason, also an empty one
// (TS `reason !== undefined`).
func (o ToolResultOutput) HasReason() bool {
	return o.Reason != "" || o.ReasonSet
}

// ReasonOr returns Reason when the output has one (HasReason), else
// defaultReason: TS `output.reason ?? defaultReason`, as provider converters
// build the text of an execution-denied result.
func (o ToolResultOutput) ReasonOr(defaultReason string) string {
	if o.HasReason() {
		return o.Reason
	}
	return defaultReason
}

// MarshalJSON emits the TypeScript SDK ToolResultOutput union shape. Content
// output uses "value" for the block array; the Content field is the idiomatic
// Go mirror used by provider converters.
func (o ToolResultOutput) MarshalJSON() ([]byte, error) {
	type outputJSON struct {
		Type            ToolResultOutputType   `json:"type"`
		Value           json.RawMessage        `json:"value,omitempty"`
		Reason          *string                `json:"reason,omitempty"`
		ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
	}
	out := outputJSON{
		Type:            o.Type,
		ProviderOptions: o.ProviderOptions,
	}
	if o.HasReason() {
		reason := o.Reason
		out.Reason = &reason
	}
	marshalValue := func(value interface{}) error {
		if value == nil {
			out.Value = json.RawMessage("null")
			return nil
		}
		data, err := jsonstr.Marshal(value)
		if err != nil {
			return err
		}
		out.Value = data
		return nil
	}
	switch o.Type {
	case ToolResultOutputContent:
		if o.Value != nil {
			if err := marshalValue(o.Value); err != nil {
				return nil, err
			}
		} else if o.Content != nil {
			if err := marshalValue(o.Content); err != nil {
				return nil, err
			}
		} else {
			if err := marshalValue([]ToolResultContentBlock{}); err != nil {
				return nil, err
			}
		}
	case ToolResultOutputExecutionDenied:
	default:
		if err := marshalValue(o.Value); err != nil {
			return nil, err
		}
	}
	return jsonstr.Marshal(out)
}

// UnmarshalJSON accepts the TypeScript SDK ToolResultOutput union shape and the
// older Go "content" field for backward compatibility.
func (o *ToolResultOutput) UnmarshalJSON(data []byte) error {
	type outputJSON struct {
		Type            ToolResultOutputType   `json:"type"`
		Value           json.RawMessage        `json:"value"`
		Content         json.RawMessage        `json:"content"`
		Reason          *string                `json:"reason"`
		ProviderOptions map[string]interface{} `json:"providerOptions"`
	}
	var raw outputJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	o.Type = raw.Type
	o.Reason = ""
	o.ReasonSet = false
	if raw.Reason != nil {
		o.Reason = *raw.Reason
		o.ReasonSet = *raw.Reason == ""
	}
	o.ProviderOptions = raw.ProviderOptions
	o.Value = nil
	o.Content = nil

	if raw.Type == ToolResultOutputContent {
		contentRaw := raw.Value
		if len(contentRaw) == 0 {
			contentRaw = raw.Content
		}
		if len(contentRaw) == 0 || string(contentRaw) == "null" {
			o.Content = []ToolResultContentBlock{}
			return nil
		}
		blocks, err := unmarshalToolResultContentBlocks(contentRaw)
		if err != nil {
			return err
		}
		o.Content = blocks
		return nil
	}
	if len(raw.Value) > 0 {
		if err := json.Unmarshal(raw.Value, &o.Value); err != nil {
			return err
		}
	}
	return nil
}

func unmarshalToolResultContentBlocks(data []byte) ([]ToolResultContentBlock, error) {
	var rawBlocks []json.RawMessage
	if err := json.Unmarshal(data, &rawBlocks); err != nil {
		return nil, err
	}
	blocks := make([]ToolResultContentBlock, 0, len(rawBlocks))
	for _, rawBlock := range rawBlocks {
		var envelope struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(rawBlock, &envelope); err != nil {
			return nil, err
		}
		switch envelope.Type {
		case "text":
			var block TextContentBlock
			if err := json.Unmarshal(rawBlock, &block); err != nil {
				return nil, err
			}
			blocks = append(blocks, block)
		case "file":
			var block FileContentBlock
			if err := json.Unmarshal(rawBlock, &block); err != nil {
				return nil, err
			}
			blocks = append(blocks, block)
		case "file-data", "file-url", "file-id", "file-reference", "image-data", "image-url", "image-file-id", "image-file-reference":
			block, err := unmarshalLegacyToolResultFileContentBlock(envelope.Type, rawBlock)
			if err != nil {
				return nil, err
			}
			blocks = append(blocks, block)
		case "image":
			var block ImageContentBlock
			if err := json.Unmarshal(rawBlock, &block); err != nil {
				return nil, err
			}
			blocks = append(blocks, block)
		case "custom":
			var block CustomContentBlock
			if err := json.Unmarshal(rawBlock, &block); err != nil {
				return nil, err
			}
			blocks = append(blocks, block)
		default:
			var block RawToolResultContentBlock
			if err := json.Unmarshal(rawBlock, &block); err != nil {
				return nil, err
			}
			blocks = append(blocks, block)
		}
	}
	return blocks, nil
}

func unmarshalLegacyToolResultFileContentBlock(blockType string, data []byte) (FileContentBlock, error) {
	type legacyBlock struct {
		Data              string                 `json:"data"`
		URL               string                 `json:"url"`
		FileID            interface{}            `json:"fileId"`
		ProviderReference ProviderReference      `json:"providerReference"`
		MediaType         *string                `json:"mediaType"`
		Filename          string                 `json:"filename"`
		ProviderOptions   map[string]interface{} `json:"providerOptions"`
	}
	var raw legacyBlock
	if err := json.Unmarshal(data, &raw); err != nil {
		return FileContentBlock{}, err
	}
	mediaType := ""
	if raw.MediaType != nil {
		mediaType = *raw.MediaType
	}
	// TS mapToolResultOutput: only "file-data" keeps filename, and only
	// "file-data", "image-data" and "file-url" read item.mediaType (the
	// other legacy types have none in the TS schema, so it is dropped).
	block := FileContentBlock{
		ProviderOptions: raw.ProviderOptions,
		legacyType:      blockType,
	}
	switch blockType {
	case "file-data", "image-data":
		block.FileData = FileData{Type: FileDataTypeData, DataString: raw.Data}
		block.MediaType = mediaType
		if blockType == "file-data" {
			block.Filename = raw.Filename
		} else if raw.MediaType == nil {
			// Required by the TS schema; Go keeps its v0.5 default.
			block.MediaType = "image"
		}
	case "file-url", "image-url":
		// TS: url = new URL(item.url), with originalUrl: item.url when
		// url.toString() differs. Core prompt conversion normalizes URL
		// (and fails with "Invalid URL" when it does not parse).
		block.FileData = FileData{Type: FileDataTypeURL, URL: raw.URL}
		if href, err := urlnorm.Href(raw.URL); err == nil && href != raw.URL {
			block.FileData.OriginalURL = raw.URL
		}
		block.URL = raw.URL
		switch {
		case blockType == "image-url":
			block.MediaType = "image"
		case raw.MediaType != nil:
			// TS `item.mediaType ?? getMediaTypeFromUrl(item.url)`: "" is
			// kept, but still counts as missing in the warning.
			block.MediaType = mediaType
			block.legacyMediaTypeMissing = mediaType == ""
		default:
			block.MediaType = inferToolResultMediaTypeFromURL(raw.URL)
			block.legacyMediaTypeMissing = true
		}
	case "file-id", "image-file-id":
		block.FileData = FileData{Type: FileDataTypeReference, Reference: providerReferenceFromLegacyFileID(raw.FileID)}
		block.MediaType = legacyReferenceMediaType(blockType)
	case "file-reference", "image-file-reference":
		block.FileData = FileData{Type: FileDataTypeReference, Reference: raw.ProviderReference}
		block.MediaType = legacyReferenceMediaType(blockType)
	}
	return block, nil
}

func providerReferenceFromLegacyFileID(fileID interface{}) ProviderReference {
	switch value := fileID.(type) {
	case string:
		return ProviderReference{"": value}
	case map[string]interface{}:
		ref := make(ProviderReference, len(value))
		for provider, id := range value {
			if text, ok := id.(string); ok {
				ref[provider] = text
			}
		}
		return ref
	default:
		return nil
	}
}

func legacyReferenceMediaType(blockType string) string {
	if strings.HasPrefix(blockType, "image-") {
		return "image"
	}
	return "application"
}

// inferToolResultMediaTypeFromURL mirrors TS getMediaTypeFromUrl: the text
// after the last "." of the WHATWG pathname (`new URL(url).pathname`), the
// whole pathname when it has no "." (JS `split('.').pop()`), or
// application/octet-stream when the URL does not parse.
func inferToolResultMediaTypeFromURL(value string) string {
	parsed, err := urlnorm.Parse(value)
	if err != nil {
		return "application/octet-stream"
	}
	path := parsed.Pathname()
	ext := path[strings.LastIndex(path, ".")+1:]
	if ext == "" {
		return "application/octet-stream"
	}
	switch jscase.ToLower(ext) {
	case "jpg", "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "svg":
		return "image/svg+xml"
	case "avif":
		return "image/avif"
	case "heic":
		return "image/heic"
	case "bmp":
		return "image/bmp"
	case "tiff", "tif":
		return "image/tiff"
	case "pdf":
		return "application/pdf"
	case "mp4":
		return "video/mp4"
	case "webm":
		return "video/webm"
	case "mp3":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "ogg":
		return "audio/ogg"
	default:
		return "application/octet-stream"
	}
}

// ToolResultContentBlock represents a content block in tool results
// This interface allows different types of content in tool results
type ToolResultContentBlock interface {
	ToolResultContentType() string
}

// RawToolResultContentBlock preserves unknown tool-result content variants.
// TypeScript's mapToolResultOutput returns unknown variants unchanged.
type RawToolResultContentBlock struct {
	Type   string
	Fields map[string]json.RawMessage
}

func (r RawToolResultContentBlock) ToolResultContentType() string {
	return r.Type
}

func (r RawToolResultContentBlock) MarshalJSON() ([]byte, error) {
	fields := make(map[string]json.RawMessage, len(r.Fields)+1)
	for key, value := range r.Fields {
		fields[key] = value
	}
	if r.Type != "" {
		typeData, err := jsonstr.Marshal(r.Type)
		if err != nil {
			return nil, err
		}
		fields["type"] = typeData
	}
	return jsonstr.Marshal(fields)
}

func (r *RawToolResultContentBlock) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	r.Fields = fields
	if typeData, ok := fields["type"]; ok {
		_ = json.Unmarshal(typeData, &r.Type)
	}
	return nil
}

// TextContentBlock represents text content in tool results
type TextContentBlock struct {
	// Text content
	Text string `json:"text"`

	// Provider-specific options (e.g., for tool-reference)
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
}

// ToolResultContentType implements ToolResultContentBlock interface
func (t TextContentBlock) ToolResultContentType() string {
	return "text"
}

// MarshalJSON emits the TypeScript SDK discriminated tool-result content shape.
func (t TextContentBlock) MarshalJSON() ([]byte, error) {
	type textContentBlockAlias TextContentBlock
	return jsonstr.Marshal(struct {
		Type string `json:"type"`
		textContentBlockAlias
	}{
		Type:                  t.ToolResultContentType(),
		textContentBlockAlias: textContentBlockAlias(t),
	})
}

// ImageContentBlock represents an image in tool results
type ImageContentBlock struct {
	// Image data as bytes
	Data []byte `json:"data"`

	// MIME type of the image (e.g., "image/png", "image/jpeg")
	MediaType string `json:"mediaType"`

	// Provider-specific options
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
}

// ToolResultContentType implements ToolResultContentBlock interface
func (i ImageContentBlock) ToolResultContentType() string {
	return "image"
}

// MarshalJSON emits the modern TypeScript SDK file tool-result shape for image
// content. Legacy image-* aliases are accepted on input but not emitted.
func (i ImageContentBlock) MarshalJSON() ([]byte, error) {
	type imageContentBlockJSON struct {
		Type            string                 `json:"type"`
		Data            FileData               `json:"data"`
		MediaType       string                 `json:"mediaType"`
		ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
	}
	return jsonstr.Marshal(imageContentBlockJSON{
		Type:            "file",
		Data:            FileData{Type: FileDataTypeData, Data: i.Data},
		MediaType:       i.MediaType,
		ProviderOptions: i.ProviderOptions,
	})
}

// FileContentBlock represents a file in tool results.
// Set URL for file-url references (a remote URL, no data bytes required);
// set Data + MediaType for file-data (inline bytes).
type FileContentBlock struct {
	// FileData is the normalized provider-facing tagged file data shape.
	// When unset, legacy Data/URL/Text/Reference fields are normalized.
	FileData FileData `json:"fileData,omitempty"`

	// File data as bytes (file-data).
	Data []byte `json:"data,omitempty"`

	// MIME type of the file.
	MediaType string `json:"mediaType,omitempty"`

	// Optional filename.
	Filename string `json:"filename,omitempty"`

	// URL for file-url references (mutually exclusive with Data).
	URL string `json:"url,omitempty"`

	// Reference holds a provider file reference.
	Reference string `json:"reference,omitempty"`

	// Text holds inline text file content.
	Text string `json:"text,omitempty"`

	// Provider-specific options
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`

	// legacyType is the deprecated TS tool-result content type the block was
	// decoded from ("file-data", "file-url", "file-id", "file-reference",
	// "image-data", "image-url", "image-file-id", "image-file-reference"),
	// "" otherwise.
	legacyType string
	// legacyMediaTypeMissing is set for a legacy "file-url" block decoded
	// without a mediaType (TS `!item.mediaType`).
	legacyMediaTypeMissing bool
}

// ToolResultContentType implements ToolResultContentBlock interface
func (f FileContentBlock) ToolResultContentType() string {
	return "file"
}

// LegacyContentType is the deprecated TS tool-result content type the block
// was decoded from ("file-data", "file-url", "file-id", "file-reference",
// "image-data", "image-url", "image-file-id", "image-file-reference"), or ""
// for a "file" block or one built in Go.
func (f FileContentBlock) LegacyContentType() string {
	return f.legacyType
}

// DeprecationWarning returns the deprecation warning TS mapToolResultOutput
// logs when it converts a tool-result content item of a legacy type
// ("file-data", "file-url", "file-id", "file-reference", "image-data",
// "image-url", "image-file-id", "image-file-reference"), and false for a
// block that was not decoded from one of those JSON types.
func (f FileContentBlock) DeprecationWarning() (Warning, bool) {
	var message string
	switch f.legacyType {
	case "":
		return Warning{}, false
	case "file-data", "image-data":
		message = `The "` + f.legacyType + `" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'data', data } instead.`
	case "file-url":
		message = `The "file-url" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'url', url } instead.`
		if f.legacyMediaTypeMissing {
			inferenceSuffix := `Inferred media type '` + f.MediaType + `' from URL.`
			if f.MediaType == "application/octet-stream" {
				inferenceSuffix = `Unable to infer media type from URL. Defaulting to 'application/octet-stream'.`
			}
			// TS d834c5bb35 leaves the URL out: warnings reach step results and
			// telemetry, and a URL can carry a credential.
			message = `A "file-url" tool result content part is missing a "mediaType". ` + inferenceSuffix + " " + message
		}
	case "image-url":
		message = `The "image-url" type for tool result content is deprecated. Use the "file" type with mediaType 'image' (or a specific image/* subtype) and { type: 'url', url } instead.`
	default:
		message = `The "` + f.legacyType + `" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'reference', reference } instead.`
	}
	return Warning{
		Type:    "deprecated",
		Setting: `"tool-result" content of type "` + f.legacyType + `"`,
		Message: message,
	}, true
}

// WithoutLegacyType returns the block as the modern "file" item TS
// mapToolResultOutput hands to a provider: the same content, but no longer
// marked as decoded from a legacy type, so it encodes as {"type":"file",...}
// and reports no deprecation warning.
func (f FileContentBlock) WithoutLegacyType() FileContentBlock {
	f.legacyType = ""
	f.legacyMediaTypeMissing = false
	return f
}

// marshalLegacyJSON re-emits a block decoded from a legacy tool-result type in
// that type's TS schema shape (content-part.ts outputSchema): TS keeps such an
// item as given and converts it only at the provider boundary.
func (f FileContentBlock) marshalLegacyJSON() ([]byte, error) {
	type legacyJSON struct {
		Type              string                 `json:"type"`
		Data              *string                `json:"data,omitempty"`
		URL               *string                `json:"url,omitempty"`
		FileID            interface{}            `json:"fileId,omitempty"`
		ProviderReference *ProviderReference     `json:"providerReference,omitempty"`
		MediaType         *string                `json:"mediaType,omitempty"`
		Filename          string                 `json:"filename,omitempty"`
		ProviderOptions   map[string]interface{} `json:"providerOptions,omitempty"`
	}
	out := legacyJSON{Type: f.legacyType, ProviderOptions: f.ProviderOptions}
	switch f.legacyType {
	case "file-data", "image-data":
		data, mediaType := f.FileData.DataString, f.MediaType
		out.Data, out.MediaType = &data, &mediaType
		if f.legacyType == "file-data" {
			out.Filename = f.Filename
		}
	case "file-url", "image-url":
		url := f.URL
		out.URL = &url
		// A file-url mediaType is kept when it was given: not missing, or
		// given as "" (an absent one was inferred, which is never "").
		if f.legacyType == "file-url" && (!f.legacyMediaTypeMissing || f.MediaType == "") {
			mediaType := f.MediaType
			out.MediaType = &mediaType
		}
	case "file-id", "image-file-id":
		ref := f.FileData.Reference
		if id, ok := ref[""]; ok && len(ref) == 1 {
			out.FileID = id
		} else {
			out.FileID = ref
		}
	case "file-reference", "image-file-reference":
		ref := f.FileData.Reference
		out.ProviderReference = &ref
	}
	return jsonstr.Marshal(out)
}

// MarshalJSON emits the TypeScript SDK tagged file tool-result shape, or, for
// a block decoded from a legacy type ("image-url", "file-data", ...), that
// legacy shape as given (see WithoutLegacyType for the provider form).
func (f FileContentBlock) MarshalJSON() ([]byte, error) {
	if f.legacyType != "" {
		return f.marshalLegacyJSON()
	}
	type fileContentBlockJSON struct {
		Type            string                 `json:"type"`
		Data            interface{}            `json:"data"`
		MediaType       string                 `json:"mediaType"`
		Filename        string                 `json:"filename,omitempty"`
		ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
	}
	data := interface{}(f.FileData)
	switch {
	case !f.FileData.IsZero():
	case f.URL != "":
		data = FileData{Type: FileDataTypeURL, URL: f.URL}
	case f.Reference != "":
		return nil, ErrMissingProviderReferenceContext
	case f.Text != "":
		data = FileData{Type: FileDataTypeText, Text: f.Text}
	default:
		data = FileData{Type: FileDataTypeData, Data: f.Data}
	}
	return jsonstr.Marshal(fileContentBlockJSON{
		Type:            f.ToolResultContentType(),
		Data:            data,
		MediaType:       firstNonEmptyString(f.MediaType, f.FileData.MediaType),
		Filename:        f.Filename,
		ProviderOptions: f.ProviderOptions,
	})
}

// UnmarshalJSON accepts the TypeScript SDK tagged file tool-result shape.
func (f *FileContentBlock) UnmarshalJSON(data []byte) error {
	type fileContentBlockJSON struct {
		Data            FileData               `json:"data"`
		MediaType       string                 `json:"mediaType"`
		Filename        string                 `json:"filename"`
		ProviderOptions map[string]interface{} `json:"providerOptions"`
	}
	var raw fileContentBlockJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	f.FileData = raw.Data
	f.MediaType = raw.MediaType
	f.Filename = raw.Filename
	f.ProviderOptions = raw.ProviderOptions
	f.legacyType = ""
	f.legacyMediaTypeMissing = false
	switch raw.Data.Type {
	case FileDataTypeURL:
		f.URL = raw.Data.URL
	case FileDataTypeReference:
		if len(raw.Data.Reference) == 1 {
			for _, value := range raw.Data.Reference {
				f.Reference = value
			}
		}
	case FileDataTypeText:
		f.Text = raw.Data.Text
	case FileDataTypeData:
		f.Data = raw.Data.Data
	}
	return nil
}

// CustomContentBlock represents provider-specific content
// This is used for features like tool-reference (Anthropic) or other
// provider-specific content types that don't fit standard categories
type CustomContentBlock struct {
	// Provider-specific options that define what this custom block represents
	// For example: map[string]interface{}{"anthropic": map[string]interface{}{"type": "tool-reference", "toolName": "calc"}}
	ProviderOptions map[string]interface{} `json:"providerOptions"`
}

// ToolResultContentType implements ToolResultContentBlock interface
func (c CustomContentBlock) ToolResultContentType() string {
	return "custom"
}

// MarshalJSON emits the TypeScript SDK custom tool-result content shape.
func (c CustomContentBlock) MarshalJSON() ([]byte, error) {
	return jsonstr.Marshal(struct {
		Type            string                 `json:"type"`
		ProviderOptions map[string]interface{} `json:"providerOptions"`
	}{
		Type:            c.ToolResultContentType(),
		ProviderOptions: c.ProviderOptions,
	})
}

// Prompt represents a prompt that can be either a simple string or a list of messages
type Prompt struct {
	// Messages in the conversation (nil if using simple text prompt)
	Messages []Message

	// System message (optional, can be empty)
	System string

	// Simple text prompt (empty if using messages)
	Text string
}

// IsSimple returns true if this is a simple text prompt
func (p Prompt) IsSimple() bool {
	return p.Text != "" && len(p.Messages) == 0
}

// IsMessages returns true if this uses message-based prompts
func (p Prompt) IsMessages() bool {
	return len(p.Messages) > 0
}

// Helper functions for creating tool results

// SimpleTextResult creates a tool result with simple text (backward compatible)
// This is the old style and is maintained for backward compatibility.
//
// Example:
//
//	result := types.SimpleTextResult("call_123", "search", "Found 3 results")
func SimpleTextResult(toolCallID, toolName, result string) ToolResultContent {
	return ToolResultContent{
		ToolCallID: toolCallID,
		ToolName:   toolName,
		Result:     result,
	}
}

// SimpleJSONResult creates a tool result with JSON value (backward compatible)
//
// Example:
//
//	result := types.SimpleJSONResult("call_123", "calculate", map[string]interface{}{"answer": 42})
func SimpleJSONResult(toolCallID, toolName string, result interface{}) ToolResultContent {
	return ToolResultContent{
		ToolCallID: toolCallID,
		ToolName:   toolName,
		Result:     result,
	}
}

// ContentResult creates a tool result with structured content blocks (new style)
// This is the recommended way to create tool results with rich content.
//
// Example:
//
//	result := types.ContentResult("call_123", "search",
//	    types.TextContentBlock{Text: "Search results:"},
//	    types.ImageContentBlock{Data: imageBytes, MediaType: "image/png"},
//	)
func ContentResult(toolCallID, toolName string, blocks ...ToolResultContentBlock) ToolResultContent {
	return ToolResultContent{
		ToolCallID: toolCallID,
		ToolName:   toolName,
		Output: &ToolResultOutput{
			Type:    ToolResultOutputContent,
			Content: blocks,
		},
	}
}

// ErrorResult creates a tool result representing an error
//
// Example:
//
//	result := types.ErrorResult("call_123", "search", "Network timeout")
func ErrorResult(toolCallID, toolName, errorMsg string) ToolResultContent {
	return ToolResultContent{
		ToolCallID: toolCallID,
		ToolName:   toolName,
		Error:      errorMsg,
		Output: &ToolResultOutput{
			Type:  ToolResultOutputErrorText,
			Value: errorMsg,
		},
	}
}
