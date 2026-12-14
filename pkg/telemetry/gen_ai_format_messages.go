package telemetry

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jscase"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// This file is the Go port of TS's otel/src/gen-ai-format-messages.ts: it
// converts go-ai's internal prompt/content representations into the OTel
// GenAI semantic-convention message shape used for the gen_ai.input.messages,
// gen_ai.output.messages and gen_ai.system_instructions span attributes
// (fc15550, 5ad6abf, 12cfe40). Tests in gen_ai_format_messages_test.go port
// TS's gen-ai-format-messages.test.ts cases as goldens.

// SemConvPart is a single {type, ...} part of an OTel GenAI semantic
// convention message, mirroring TS's exported SemConvPart union
// (@ai-sdk/otel). Field sets vary by "type", so a map (rather than a Go
// struct per variant) mirrors the TS union most directly. It marshals its
// keys in the order the TS object literals declare them, not sorted.
type SemConvPart map[string]interface{}

// semConvPart is the unexported name the integration uses.
type semConvPart = SemConvPart

// semConvPartKeyOrder is the key order of every TS SemConvPart literal:
// {type, content}, {type, id, name, arguments}, {type, id, response},
// {type, modality, mime_type, uri|content}, {type, approval_id, approved,
// reason} and {type, kind} all follow it.
var semConvPartKeyOrder = []string{"type", "id", "name", "arguments", "response", "modality", "mime_type", "uri", "content", "approval_id", "tool_call_id", "approved", "reason", "kind"}

// MarshalJSON writes the part's keys in TS literal order; keys outside that
// order follow, sorted.
func (p SemConvPart) MarshalJSON() (out []byte, err error) {
	// A part value (caller data) whose own marshaler panics is an error, and a
	// runtime.Goexit in a caller's marshaler below is an error too: isolated.
	if f := guard.CallIsolated(context.Background(), "part marshaler", func() { out, err = p.marshalJSON() }, nil); f != nil {
		if f.Kind == guard.Goexit {
			return nil, errors.New("telemetry: encoding a part: a value's marshaler ended its goroutine")
		}
		return nil, fmt.Errorf("telemetry: encoding a part: %s", f.Text)
	}
	return out, err
}

func (p SemConvPart) marshalJSON() (_ []byte, err error) {
	keys := make([]string, 0, len(p))
	seen := make(map[string]bool, len(p))
	for _, k := range semConvPartKeyOrder {
		if _, ok := p[k]; ok {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	var rest []string
	for k := range p {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	out := []byte{'{'}
	for i, k := range keys {
		if i > 0 {
			out = append(out, ',')
		}
		buf.Reset()
		if err := enc.Encode(k); err != nil {
			return nil, err
		}
		out = append(out, bytes.TrimRight(buf.Bytes(), "\n")...)
		out = append(out, ':')
		buf.Reset()
		if err := jsonstr.StdEncode(enc, p[k]); err != nil {
			return nil, err
		}
		out = append(out, bytes.TrimRight(buf.Bytes(), "\n")...)
	}
	return append(out, '}'), nil
}

// SemConvSystemInstruction is one entry of gen_ai.system_instructions
// ({type, content?, ...}), mirroring TS's exported SemConvSystemInstruction.
// It marshals like a SemConvPart.
type SemConvSystemInstruction map[string]interface{}

// MarshalJSON writes the instruction's keys in the SemConvPart order.
func (s SemConvSystemInstruction) MarshalJSON() ([]byte, error) {
	return SemConvPart(s).MarshalJSON()
}

// SemConvInputMessage is one gen_ai.input.messages entry ({role, parts}),
// mirroring TS's exported SemConvInputMessage.
type SemConvInputMessage struct {
	Role  string        `json:"role"`
	Parts []SemConvPart `json:"parts"`
}

// semConvInputMessage is the unexported name the integration uses.
type semConvInputMessage = SemConvInputMessage

// SemConvOutputMessage is one gen_ai.output.messages entry ({role, parts,
// finish_reason}), mirroring TS's exported SemConvOutputMessage.
type SemConvOutputMessage struct {
	Role         string        `json:"role"`
	Parts        []SemConvPart `json:"parts"`
	FinishReason string        `json:"finish_reason"`
}

// semConvOutputMessage is the unexported name the integration uses.
type semConvOutputMessage = SemConvOutputMessage

// ---------------------------------------------------------------------------
// mapProviderName / mapOperationName
// ---------------------------------------------------------------------------

type providerNameMapping struct{ prefix, mapped string }

// wellKnownProviderPrefixes is checked longest-prefix-first (declaration
// order matters for multi-segment prefixes like "google.vertex" needing to
// win over the single-segment "google"), mirroring TS mapProviderName.
var wellKnownProviderPrefixes = []providerNameMapping{
	{"google.vertex", "gcp.vertex_ai"},
	{"google.generative-ai", "gcp.gemini"},
	{"google-vertex", "gcp.vertex_ai"},
	{"amazon-bedrock", "aws.bedrock"},
	{"azure-openai", "azure.ai.openai"},
	{"anthropic", "anthropic"},
	{"openai", "openai"},
	{"azure", "azure.ai.inference"},
	{"google", "gcp.gemini"},
	{"mistral", "mistral_ai"},
	{"cohere", "cohere"},
	{"bedrock", "aws.bedrock"},
	{"groq", "groq"},
	{"deepseek", "deepseek"},
	{"perplexity", "perplexity"},
	{"xai", "x_ai"},
}

// mapProviderName maps a go-ai provider string to a well-known
// gen_ai.provider.name value per the OTel GenAI SemConv, mirroring TS's
// mapProviderName (eb70e72, fc15550).
func mapProviderName(provider string) string {
	lower := jscase.ToLower(provider)
	for _, m := range wellKnownProviderPrefixes {
		if lower == m.prefix || strings.HasPrefix(lower, m.prefix+".") || strings.HasPrefix(lower, m.prefix+"-") {
			return m.mapped
		}
	}
	return provider
}

var operationNameMapping = map[string]string{
	"ai.generateText":   "invoke_agent",
	"ai.streamText":     "invoke_agent",
	"ai.generateObject": "invoke_agent",
	"ai.streamObject":   "invoke_agent",
	// The WorkflowAgent root (TS 4d6d830c14).
	"ai.workflowAgent.stream": "invoke_agent",
	"ai.embed":                "embeddings",
	"ai.embedMany":            "embeddings",
	"ai.rerank":               "rerank",
	// generateSpeech/transcribe have no standardized GenAI operation name
	// yet, so TS maps them to themselves (identity); mapOperationName's
	// default fallback already does this without an explicit entry, but
	// these are listed for parity with TS's mapping object.
	"ai.generateSpeech":   "ai.generateSpeech",
	"ai.transcribe":       "ai.transcribe",
	"ai.streamTranscribe": "ai.streamTranscribe",
}

// mapOperationName maps a go-ai operationId to a gen_ai.operation.name value,
// mirroring TS's mapOperationName (fc15550).
func mapOperationName(operationID string) string {
	if v, ok := operationNameMapping[operationID]; ok {
		return v
	}
	return operationID
}

// ---------------------------------------------------------------------------
// formatSystemInstructions / extractSystemFromPrompt
// ---------------------------------------------------------------------------

// formatSystemInstructions converts a system string into the
// gen_ai.system_instructions SemConv format, mirroring TS's
// formatSystemInstructions. go-ai always carries a single flattened system
// string (unlike TS, which also accepts an array of system messages), so
// only the string variant is ported.
func formatSystemInstructions(system string) []semConvPart {
	if system == "" {
		return nil
	}
	return []semConvPart{{"type": "text", "content": system}}
}

// extractSystemFromPrompt is the text of the first system message of a
// language model prompt, mirroring TS extractSystemFromPrompt; false when
// there is none (TS undefined).
func extractSystemFromPrompt(prompt []types.Message) (string, bool) {
	for _, m := range prompt {
		if m.Role == types.RoleSystem {
			return systemMessageText(m), true
		}
	}
	return "", false
}

// FormatSystemInstructions converts a system string to the
// gen_ai.system_instructions SemConv format ([{type: "text", content}]),
// mirroring TS's exported formatSystemInstructions(string). An empty string
// gives one empty text instruction, as in TS.
func FormatSystemInstructions(system string) []SemConvSystemInstruction {
	return []SemConvSystemInstruction{{"type": "text", "content": system}}
}

// FormatSystemMessages converts system messages to the
// gen_ai.system_instructions SemConv format, one text instruction per
// message, mirroring TS's formatSystemInstructions for a system message or
// an array of them.
func FormatSystemMessages(messages []types.Message) []SemConvSystemInstruction {
	out := make([]SemConvSystemInstruction, 0, len(messages))
	for _, m := range messages {
		out = append(out, SemConvSystemInstruction{"type": "text", "content": systemMessageText(m)})
	}
	return out
}

// ---------------------------------------------------------------------------
// Content-part conversion
// ---------------------------------------------------------------------------

// nullableString returns nil for an empty string, matching TS's `?? null`
// pattern for optional ids.
func nullableString(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// toolCallArgumentsValue decodes a ToolCallContent's input the same way
// types.ToolCallContent.MarshalJSON does (Arguments when present, else the
// raw JSON string parsed, else nil), matching TS's `part.input`.
func toolCallArgumentsValue(t types.ToolCallContent) interface{} {
	return orderedToolInput(t.Arguments, t.Input)
}

// orderedToolInput is TS `toolCall.input` for telemetry: the parsed input in
// the key order the model sent it (raw, the call's input text), with the
// values of args when set (the parsed, possibly refined input), else the raw
// text parsed, else the raw text itself (an input that is not JSON), else
// nil. A Go map alone would be written in sorted key order.
func orderedToolInput(args map[string]interface{}, raw string) interface{} {
	tree, parsed := jsonorder.Parse([]byte(raw))
	if args != nil {
		if parsed {
			return jsonorder.Hinted{V: args, Hint: tree}
		}
		return args
	}
	if raw == "" {
		return nil
	}
	if parsed {
		return tree
	}
	return raw
}

// toolResultResponseValue derives the "response" field for a tool_call_response
// SemConv part, mirroring TS's output.type switch in convertMessagePartToSemConv.
// go-ai also supports legacy Result/Error fields (pre-dating the structured
// Output union); those are used as a fallback when Output is nil.
func toolResultResponseValue(t types.ToolResultContent) interface{} {
	out := t.Output
	if out == nil {
		if t.Error != "" {
			return t.Error
		}
		return t.Result
	}
	switch out.Type {
	case types.ToolResultOutputText, types.ToolResultOutputErrorText,
		types.ToolResultOutputJSON, types.ToolResultOutputErrorJSON:
		return out.Value
	case types.ToolResultOutputExecutionDenied:
		// TS {denied: true, reason: output.reason}: JSON.stringify drops an
		// undefined reason and keeps an empty one.
		denied := map[string]interface{}{"denied": true}
		if out.HasReason() {
			denied["reason"] = out.Reason
		}
		return denied
	default:
		return out
	}
}

// modalityForMediaType mirrors TS's getModality helper.
func modalityForMediaType(mediaType string) string {
	switch {
	case strings.HasPrefix(mediaType, "video/"):
		return "video"
	case strings.HasPrefix(mediaType, "audio/"):
		return "audio"
	default:
		return "image"
	}
}

func fileMediaType(f types.FileContent) string {
	return firstNonEmptyStr(f.MediaType, f.FileData.MediaType, f.MimeType)
}

// convertFilePartToSemConv converts a FileContent part to a "uri" or "blob"
// SemConv part, mirroring TS's 'file' case in convertMessagePartToSemConv
// (and in convertModelMessageToSemConv, which is the same).
func convertFilePartToSemConv(f types.FileContent) semConvPart {
	mediaType := fileMediaType(f)
	modality := modalityForMediaType(mediaType)
	mimeType := nullableString(mediaType)
	uri := func(u string) semConvPart {
		return semConvPart{"type": "uri", "modality": modality, "mime_type": mimeType, "uri": u}
	}
	// TS: a string datum that starts with http:// or https:// is a uri, any
	// other string is the blob content as is.
	fromString := func(s string) semConvPart {
		if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
			return uri(s)
		}
		return semConvPart{"type": "blob", "modality": modality, "mime_type": mimeType, "content": s}
	}

	switch f.FileData.Type {
	case types.FileDataTypeURL:
		return uri(firstNonEmptyStr(f.FileData.URL, f.URL))
	case types.FileDataTypeText:
		return fromString(f.FileData.Text)
	case types.FileDataTypeReference:
		// TS: a reference has no data, so the datum is ''.
		return fromString("")
	case types.FileDataTypeData:
		if f.FileData.DataString != "" {
			return fromString(f.FileData.DataString)
		}
		return semConvPart{"type": "blob", "modality": modality, "mime_type": mimeType, "content": base64.StdEncoding.EncodeToString(f.FileData.Data)}
	default:
		if f.URL != "" {
			return uri(f.URL)
		}
		return semConvPart{"type": "blob", "modality": modality, "mime_type": mimeType, "content": base64.StdEncoding.EncodeToString(f.Data)}
	}
}

// convertImagePartToSemConv converts a user message image part, mirroring
// the 'image' case of TS convertModelMessageToSemConv: always the image
// modality, a URL as a uri, a string datum as a uri when it is an http(s)
// URL and as blob content otherwise, bytes as base64 blob content.
func convertImagePartToSemConv(img types.ImageContent) semConvPart {
	mimeType := nullableString(img.MimeType)
	if img.URL != "" {
		return semConvPart{"type": "uri", "modality": "image", "mime_type": mimeType, "uri": img.URL}
	}
	return semConvPart{"type": "blob", "modality": "image", "mime_type": mimeType, "content": base64.StdEncoding.EncodeToString(img.Image)}
}

// formatModelMessages converts caller-facing messages (and an optional
// string prompt, first, as a user message) into the gen_ai.input.messages
// SemConv format, mirroring TS formatModelMessages /
// convertModelMessageToSemConv. Unlike formatInputMessages (the language
// model prompt), a part the TS ModelMessage converter does not map is
// reported by its type only.
func formatModelMessages(prompt string, messages []types.Message) []semConvInputMessage {
	result := make([]semConvInputMessage, 0, len(messages)+1)
	if prompt != "" {
		result = append(result, semConvInputMessage{Role: "user", Parts: []semConvPart{{"type": "text", "content": prompt}}})
	}
	for _, m := range messages {
		if m.Role == types.RoleSystem {
			result = append(result, semConvInputMessage{
				Role:  "system",
				Parts: []semConvPart{{"type": "text", "content": systemMessageText(m)}},
			})
			continue
		}
		parts := make([]semConvPart, 0, len(m.Content))
		for _, c := range m.Content {
			parts = append(parts, convertModelPartToSemConv(m.Role, c))
		}
		result = append(result, semConvInputMessage{Role: string(m.Role), Parts: parts})
	}
	return result
}

func convertModelPartToSemConv(role types.MessageRole, part types.ContentPart) semConvPart {
	switch role {
	case types.RoleUser:
		switch p := part.(type) {
		case types.TextContent:
			return semConvPart{"type": "text", "content": p.Text}
		case types.ImageContent:
			return convertImagePartToSemConv(p)
		case types.FileContent:
			return convertFilePartToSemConv(p)
		}
	case types.RoleAssistant:
		switch p := part.(type) {
		case types.TextContent:
			return semConvPart{"type": "text", "content": p.Text}
		case types.ReasoningContent:
			return semConvPart{"type": "reasoning", "content": p.Text}
		case types.FileContent:
			return convertFilePartToSemConv(p)
		case types.GeneratedFileContent:
			return fileLikeToSemConv(p.MediaType, p.FileData, p.Data, p.URL)
		case types.ReasoningFileContent:
			return fileLikeToSemConv(p.MediaType, p.FileData, p.Data, "")
		case types.CustomContent:
			return semConvPart{"type": "custom", "kind": p.Kind}
		case types.ToolApprovalRequestContent:
			return toolApprovalRequestToSemConv(p)
		case types.ToolCallContent, types.ToolResultContent:
			return convertMessagePartToSemConv(p)
		}
	case types.RoleTool:
		switch p := part.(type) {
		case types.ToolResultContent, types.ToolApprovalResponseContent:
			return convertMessagePartToSemConv(p)
		}
	}
	return semConvPart{"type": part.ContentType()}
}

// convertMessagePartToSemConv converts a single content part to its SemConv
// shape, mirroring TS's convertMessagePartToSemConv.
func convertMessagePartToSemConv(part types.ContentPart) semConvPart {
	switch p := part.(type) {
	case types.TextContent:
		return semConvPart{"type": "text", "content": p.Text}
	case types.ReasoningContent:
		return semConvPart{"type": "reasoning", "content": p.Text}
	case types.ToolCallContent:
		return semConvPart{
			"type":      "tool_call",
			"id":        nullableString(p.ToolCallID),
			"name":      p.ToolName,
			"arguments": toolCallArgumentsValue(p),
		}
	case types.ToolResultContent:
		return semConvPart{
			"type":     "tool_call_response",
			"id":       nullableString(p.ToolCallID),
			"response": toolResultResponseValue(p),
		}
	case types.FileContent:
		return convertFilePartToSemConv(p)
	case types.ToolApprovalResponseContent:
		out := semConvPart{
			"type":        "tool_approval_response",
			"approval_id": p.ApprovalID,
			"approved":    p.Approved,
		}
		// TS `reason: part.reason` serializes away when undefined.
		if p.HasReason() {
			out["reason"] = p.Reason
		}
		return out
	case types.CustomContent:
		return semConvPart{"type": "custom", "kind": p.Kind}
	case types.ReasoningFileContent:
		return fileLikeToSemConv(p.MediaType, p.FileData, p.Data, "")
	default:
		return semConvPart{"type": part.ContentType()}
	}
}

// ---------------------------------------------------------------------------
// formatInputMessages
// ---------------------------------------------------------------------------

// systemMessageText extracts the flattened text of a role="system" message's
// content parts (go-ai models a system message's content as a single
// TextContent part).
func systemMessageText(m types.Message) string {
	for _, c := range m.Content {
		if t, ok := c.(types.TextContent); ok {
			return t.Text
		}
	}
	return ""
}

// formatInputMessages converts a normalized message list into the
// gen_ai.input.messages SemConv format, preserving message order (including
// any inline system messages, when AllowSystemInMessages let one through),
// mirroring TS's formatInputMessages.
func formatInputMessages(messages []types.Message) []semConvInputMessage {
	result := make([]semConvInputMessage, 0, len(messages))
	for _, m := range messages {
		if m.Role == types.RoleSystem {
			result = append(result, semConvInputMessage{
				Role:  "system",
				Parts: []semConvPart{{"type": "text", "content": systemMessageText(m)}},
			})
			continue
		}
		parts := make([]semConvPart, 0, len(m.Content))
		for _, c := range m.Content {
			parts = append(parts, convertMessagePartToSemConv(c))
		}
		result = append(result, semConvInputMessage{Role: string(m.Role), Parts: parts})
	}
	return result
}

// ---------------------------------------------------------------------------
// formatOutputMessagesFromContent / formatObjectOutputMessages
// ---------------------------------------------------------------------------

// mapFinishReasonSemConv mirrors TS's mapFinishReason.
func mapFinishReasonSemConv(reason string) string {
	switch reason {
	case "stop":
		return "stop"
	case "length":
		return "length"
	case "content-filter":
		return "content_filter"
	case "tool-calls":
		return "tool_call"
	case "error":
		return "error"
	case "other", "unknown":
		return "stop"
	default:
		return reason
	}
}

// generatedFileBase64 is TS `file.base64` for a generated file: the base64
// text the provider gave, else the bytes encoded, else "".
func generatedFileBase64(f types.GeneratedFileContent) string {
	switch {
	case f.FileData.Type == types.FileDataTypeData && f.FileData.DataString != "":
		return f.FileData.DataString
	case f.FileData.Type == types.FileDataTypeData && len(f.FileData.Data) > 0:
		return base64.StdEncoding.EncodeToString(f.FileData.Data)
	case len(f.Data) > 0:
		return base64.StdEncoding.EncodeToString(f.Data)
	}
	return ""
}

func generatedFileToSemConv(f types.GeneratedFileContent) semConvPart {
	mediaType := f.MediaType
	// TS formatOutputMessages: `mime_type: file.mediaType`, as given.
	return semConvPart{"type": "blob", "modality": modalityForMediaType(mediaType), "mime_type": mediaType, "content": generatedFileBase64(f)}
}

// fileLikeToSemConv is TS convertFileDataToSemConv for a Go file-shaped
// part (a generated file, a reasoning file): a url as a "uri" part, bytes as
// base64 "blob" content. These parts always carry a media type in TS, so
// mime_type is the media type as given.
func fileLikeToSemConv(mediaType string, data types.FileData, raw []byte, url string) semConvPart {
	part := convertFilePartToSemConv(types.FileContent{MediaType: mediaType, FileData: data, Data: raw, URL: url})
	part["mime_type"] = mediaType
	return part
}

// toolErrorText is TS getErrorMessage(part.error) for a tool error.
func toolErrorText(p types.ToolErrorContent) string {
	if p.ErrorText != "" {
		return p.ErrorText
	}
	switch e := p.Error.(type) {
	case string:
		return e
	case error:
		// TS getErrorMessage(Error) is error.toString(): "<name>: <message>",
		// the name being "Error" unless the error carries its own (the same
		// structural interfaces as providerutils.ToolErrorText, which this
		// package cannot import).
		if text, ok := e.(interface{ ToolErrorText() string }); ok {
			return text.ToolErrorText()
		}
		name := "Error"
		if named, ok := e.(interface{ ErrorName() string }); ok {
			name = named.ErrorName()
		}
		return name + ": " + e.Error()
	case nil:
		return "unknown error"
	default:
		if b, err := jsonstr.Marshal(e); err == nil {
			return string(b)
		}
		return cycleguard.Sprint(e)
	}
}

// toolApprovalRequestToSemConv is the TS tool_approval_request part
// ({approval_id, tool_call_id, reason}); an unset reason is left out.
func toolApprovalRequestToSemConv(p types.ToolApprovalRequestContent) semConvPart {
	part := semConvPart{
		"type":         "tool_approval_request",
		"approval_id":  p.ApprovalID,
		"tool_call_id": firstNonEmptyStr(p.ToolCall.ID, p.ToolCallID),
	}
	// TS `reason: part.reason` serializes away only when undefined: a given
	// "" is kept.
	if p.HasReason() {
		part["reason"] = p.Reason
	}
	return part
}

// hasProviderMetadata is TS `providerMetadata != null`: an empty object
// counts, JSON null does not.
func hasProviderMetadata(raw json.RawMessage) bool {
	return len(raw) > 0 && string(bytes.TrimSpace(raw)) != "null"
}

// formatOutputContent converts the content parts a model call or step
// produced into the gen_ai.output.messages SemConv format in one pass, in the
// order they were produced (TS formatOutputContent, 71410a4755): text blocks
// are not merged, and file, reasoning-file, custom, tool-error and tool
// approval parts are kept.
func formatOutputContent(content []types.ContentPart, finishReason string) []semConvOutputMessage {
	parts := make([]semConvPart, 0, len(content))
	for _, c := range content {
		switch p := c.(type) {
		case types.TextContent:
			// An empty text without provider metadata is skipped, as in
			// response messages.
			if p.Text != "" || hasProviderMetadata(p.ProviderMetadata) {
				parts = append(parts, semConvPart{"type": "text", "content": p.Text})
			}
		case types.ReasoningContent:
			parts = append(parts, semConvPart{"type": "reasoning", "content": p.Text})
		case types.GeneratedFileContent:
			parts = append(parts, fileLikeToSemConv(p.MediaType, p.FileData, p.Data, p.URL))
		case types.ReasoningFileContent:
			parts = append(parts, fileLikeToSemConv(p.MediaType, p.FileData, p.Data, ""))
		case types.CustomContent:
			parts = append(parts, semConvPart{"type": "custom", "kind": p.Kind})
		case types.ToolCallContent:
			// TS: `id: part.toolCallId`, as given.
			parts = append(parts, semConvPart{
				"type":      "tool_call",
				"id":        p.ToolCallID,
				"name":      p.ToolName,
				"arguments": toolCallArgumentsValue(p),
			})
		case types.ToolResultContent:
			if p.Preliminary {
				continue
			}
			// TS `response: part.output`: the raw tool output of the step
			// content, not the model-facing output (ToolResultContent.Output,
			// which toModelOutput produced for the response messages).
			response := toolResultResponseValue(p)
			if p.Result != nil {
				response = p.Result
			}
			parts = append(parts, semConvPart{
				"type":     "tool_call_response",
				"id":       p.ToolCallID,
				"response": response,
			})
		case types.ToolErrorContent:
			var response interface{} = toolErrorText(p)
			if p.ProviderExecuted {
				response = p.Error
			}
			parts = append(parts, semConvPart{"type": "tool_call_response", "id": p.ToolCallID, "response": response})
		case types.ToolApprovalRequestContent:
			parts = append(parts, toolApprovalRequestToSemConv(p))
		case types.ToolApprovalResponseContent:
			parts = append(parts, convertMessagePartToSemConv(p))
		case types.SourceContent:
			// Sources are response metadata, not message parts.
		default:
			parts = append(parts, semConvPart{"type": c.ContentType()})
		}
	}
	return []semConvOutputMessage{{
		Role:         "assistant",
		Parts:        parts,
		FinishReason: mapFinishReasonSemConv(finishReason),
	}}
}

// formatObjectOutputMessages converts a generateObject/streamObject result's
// serialized object text into the gen_ai.output.messages SemConv format,
// mirroring TS's formatObjectOutputMessages.
func formatObjectOutputMessages(objectText, finishReason string) []semConvOutputMessage {
	return []semConvOutputMessage{{
		Role:         "assistant",
		Parts:        []semConvPart{{"type": "text", "content": objectText}},
		FinishReason: mapFinishReasonSemConv(finishReason),
	}}
}

// promptMessages extracts the message list from a LanguageModelCallStartEvent
// / TelemetryStartEvent's untyped Prompt field, when it holds a types.Prompt
// (the shape genOpts.Prompt / GenerateOptions.Prompt use).
func promptMessages(prompt interface{}) ([]types.Message, bool) {
	switch p := prompt.(type) {
	case types.Prompt:
		return p.Messages, true
	case *types.Prompt:
		if p == nil {
			return nil, false
		}
		return p.Messages, true
	default:
		return nil, false
	}
}

// ---------------------------------------------------------------------------
// Exported formatters (TS 382d0b8eaf exports them from @ai-sdk/otel)
// ---------------------------------------------------------------------------

// FormatInputMessages converts a language model prompt (the provider-level
// message list) to the gen_ai.input.messages SemConv format, preserving
// message order, mirroring TS's exported formatInputMessages.
func FormatInputMessages(prompt []types.Message) []SemConvInputMessage {
	return formatInputMessages(prompt)
}

// FormatModelMessagesOptions are the inputs of FormatModelMessages (TS
// `{prompt, messages}`).
type FormatModelMessagesOptions struct {
	// Prompt is a string prompt, reported first as a user text message. An
	// empty Prompt is treated as absent unless PromptSet. TS's array form of `prompt` maps
	// to Messages.
	Prompt string
	// PromptSet marks Prompt as given when it is "": TS `typeof prompt ===
	// 'string'` reports an empty user text message for it.
	PromptSet bool
	// Messages are the caller-facing messages, reported in order after
	// Prompt.
	Messages []types.Message
}

// FormatModelMessages converts caller-facing messages (and an optional
// string prompt) to the gen_ai.input.messages SemConv format, preserving
// message order, mirroring TS's exported formatModelMessages. With neither
// a prompt nor messages it returns an empty slice.
func FormatModelMessages(opts FormatModelMessagesOptions) []SemConvInputMessage {
	out := formatModelMessages(opts.Prompt, opts.Messages)
	if opts.Prompt == "" && opts.PromptSet {
		out = append([]SemConvInputMessage{{Role: "user", Parts: []SemConvPart{{"type": "text", "content": ""}}}}, out...)
	}
	return out
}

// FormatOutputMessagesOptions are the inputs of FormatOutputMessages (TS
// `{text, reasoning, toolCalls, toolResults, files, finishReason}`).
type FormatOutputMessagesOptions struct {
	// Text is the generated text; an empty Text adds no text part.
	Text string
	// Reasoning parts; one with empty Text adds no part.
	Reasoning []types.ReasoningContent
	// ToolCalls become tool_call parts ({id, name, arguments}).
	ToolCalls []types.ToolCall
	// ToolResults become tool_call_response parts ({id, response}, the
	// response being ToolResult.Result). Results with an Error and
	// preliminary results are skipped: TS's toolResults hold final
	// successful results only (errors are separate tool-error parts).
	ToolResults []types.ToolResult
	// Files become blob parts with their base64 content.
	Files []types.GeneratedFileContent
	// FinishReason is the AI SDK finish reason, mapped to the SemConv value
	// ("tool-calls" -> "tool_call", "content-filter" -> "content_filter",
	// "other" / "unknown" -> "stop").
	FinishReason string
}

// FormatOutputMessages converts step result data to the
// gen_ai.output.messages SemConv format, mirroring TS's exported
// formatOutputMessages: one assistant message whose parts are the
// reasoning, the text, the tool calls, the tool results and the files, in
// that order.
func FormatOutputMessages(opts FormatOutputMessagesOptions) []SemConvOutputMessage {
	parts := make([]SemConvPart, 0)
	for _, r := range opts.Reasoning {
		if r.Text != "" {
			parts = append(parts, SemConvPart{"type": "reasoning", "content": r.Text})
		}
	}
	if opts.Text != "" {
		parts = append(parts, SemConvPart{"type": "text", "content": opts.Text})
	}
	for _, tc := range opts.ToolCalls {
		parts = append(parts, SemConvPart{"type": "tool_call", "id": tc.ID, "name": tc.ToolName, "arguments": orderedToolInput(tc.Arguments, tc.RawArguments)})
	}
	for _, tr := range opts.ToolResults {
		if tr.Error != nil || tr.Preliminary {
			continue
		}
		parts = append(parts, SemConvPart{"type": "tool_call_response", "id": tr.ToolCallID, "response": tr.Result})
	}
	for _, f := range opts.Files {
		parts = append(parts, generatedFileToSemConv(f))
	}
	return []SemConvOutputMessage{{
		Role:         "assistant",
		Parts:        parts,
		FinishReason: mapFinishReasonSemConv(opts.FinishReason),
	}}
}

// FormatObjectOutputMessages converts a generateObject / streamObject
// result's object text to the gen_ai.output.messages SemConv format,
// mirroring TS's exported formatObjectOutputMessages.
func FormatObjectOutputMessages(objectText, finishReason string) []SemConvOutputMessage {
	return formatObjectOutputMessages(objectText, finishReason)
}
