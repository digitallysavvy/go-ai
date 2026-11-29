package ai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// UIMessageRole is the role of a UI message. Mirrors the TypeScript
// UIMessage['role'] union.
type UIMessageRole string

const (
	UIMessageRoleSystem    UIMessageRole = "system"
	UIMessageRoleUser      UIMessageRole = "user"
	UIMessageRoleAssistant UIMessageRole = "assistant"
)

// UIMessage is the AI SDK UI message shape used between a chat frontend and
// server routes. Mirrors the TypeScript UIMessage interface; its JSON form
// uses the same camelCase keys and `type` discriminators.
type UIMessage struct {
	// ID is a unique identifier for the message.
	ID string
	// Role is system, user or assistant.
	Role UIMessageRole
	// Metadata is optional application metadata (omitted when nil).
	Metadata interface{}
	// Parts are the message parts. Parts decoded from JSON are pointers to
	// the concrete part types (*TextUIPart, *ToolUIPart, ...).
	Parts []UIMessagePart
}

// UIMessagePart is one part of a UI message. Implemented by TextUIPart,
// CustomContentUIPart, ReasoningUIPart, ToolUIPart (static and dynamic tools),
// SourceURLUIPart, SourceDocumentUIPart, FileUIPart, ReasoningFileUIPart,
// DataUIPart, SteeringMessageUIPart and StepStartUIPart (value or pointer).
type UIMessagePart interface {
	// UIPartType returns the part's `type` discriminator.
	UIPartType() string
}

// UIPartState is the streaming state of text and reasoning parts.
type UIPartState string

const (
	UIPartStateStreaming UIPartState = "streaming"
	UIPartStateDone      UIPartState = "done"
)

// ToolUIPartState is the state of a tool invocation part.
type ToolUIPartState string

const (
	ToolStateInputStreaming    ToolUIPartState = "input-streaming"
	ToolStateInputAvailable    ToolUIPartState = "input-available"
	ToolStateApprovalRequested ToolUIPartState = "approval-requested"
	ToolStateApprovalResponded ToolUIPartState = "approval-responded"
	ToolStateOutputAvailable   ToolUIPartState = "output-available"
	ToolStateOutputError       ToolUIPartState = "output-error"
	ToolStateOutputDenied      ToolUIPartState = "output-denied"
)

// TextUIPart is a text part of a message.
type TextUIPart struct {
	Text  string
	State UIPartState
	// Citations are references supporting this text, separate from retrieved
	// sources.
	Citations        []types.Citation
	ProviderMetadata map[string]interface{}
}

// CustomContentUIPart is a provider-specific part of a message. Kind has the
// format `{provider}.{provider-type}`.
type CustomContentUIPart struct {
	Kind             string
	ProviderMetadata map[string]interface{}
}

// ReasoningUIPart is a reasoning part of a message.
type ReasoningUIPart struct {
	ID               string
	Text             string
	State            UIPartState
	ProviderMetadata map[string]interface{}
}

// SourceURLUIPart is a URL source part of a message.
type SourceURLUIPart struct {
	SourceID         string
	URL              string
	Title            string
	ProviderMetadata map[string]interface{}
}

// SourceDocumentUIPart is a document source part of a message.
type SourceDocumentUIPart struct {
	SourceID         string
	MediaType        string
	Title            string
	Filename         string
	ProviderMetadata map[string]interface{}
}

// FileUIPart is a file part of a message. URL is a hosted URL or a data URL.
// ProviderReference (files uploaded via UploadFile) takes precedence over URL
// when converting to model messages.
type FileUIPart struct {
	MediaType         string
	Filename          string
	URL               string
	ProviderReference map[string]string
	ProviderMetadata  map[string]interface{}
}

// ReasoningFileUIPart is a file generated during reasoning.
type ReasoningFileUIPart struct {
	MediaType        string
	URL              string
	ProviderMetadata map[string]interface{}
}

// StepStartUIPart marks a step boundary in an assistant message.
type StepStartUIPart struct{}

// SteeringMessageUIPart is a user message that was added to the run with
// steering while the assistant message was generated. It is placed before the
// output of the step that received it. Experimental. Mirrors TS
// Experimental_SteeringMessageUIPart.
type SteeringMessageUIPart struct {
	// ID is the id of the steering message.
	ID string
	// Parts is the content of the user message: TextUIPart and FileUIPart
	// parts (pointers when decoded from JSON).
	Parts []UIMessagePart
}

// DataUIPart is a custom data part. Type is the full discriminator
// (`data-<name>`).
type DataUIPart struct {
	Type string
	ID   string
	Data interface{}
}

// DataName returns the data part name (Type without the `data-` prefix).
func (p DataUIPart) DataName() string { return strings.TrimPrefix(p.Type, "data-") }

// ToolUIPartApproval is the approval object of a tool part. Mirrors the
// TypeScript `approval` field across approval-requested / approval-responded /
// output-* states.
type ToolUIPartApproval struct {
	ID string
	// Approved is nil while approval is requested.
	Approved *bool
	// Descriptor is an application-defined approval descriptor.
	Descriptor interface{}
	// RequestReason is the reason the approval was requested (user-approval
	// status with a reason).
	RequestReason string
	// Reason is the approval response reason.
	Reason      string
	IsAutomatic *bool
	Signature   string
	// InputSchemaInput is the tool input before schema parsing and input
	// refinement (present only when it differs from Input).
	InputSchemaInput interface{}

	// inputSchemaInputNull records a decoded `"inputSchemaInput": null`
	// (TS keeps the own property, so a null schema input is validated and
	// serialized). Unexported so the struct's exported shape is unchanged.
	inputSchemaInputNull bool
	// reasonSet records a decoded `"reason"` string, an empty one included
	// (TS `approval.reason ?? default` keeps ""). Unexported so the
	// struct's exported shape is unchanged.
	reasonSet bool
	// requestReasonSet records a decoded `"requestReason"` string, an empty
	// one included (TS `requestReason != null` forwards ""). Unexported so
	// the struct's exported shape is unchanged.
	requestReasonSet bool
}

// hasRequestReason reports whether the approval carries a request reason,
// including a decoded empty string.
func (a *ToolUIPartApproval) hasRequestReason() bool {
	return a != nil && (a.RequestReason != "" || a.requestReasonSet)
}

// hasReason reports whether the approval carries a response reason,
// including a decoded empty string.
func (a *ToolUIPartApproval) hasReason() bool {
	return a != nil && (a.Reason != "" || a.reasonSet)
}

// hasInputSchemaInput reports whether the approval carries an
// inputSchemaInput, including a JSON null (TS
// `Object.prototype.hasOwnProperty.call(approval, 'inputSchemaInput')`).
func (a *ToolUIPartApproval) hasInputSchemaInput() bool {
	return a != nil && (a.InputSchemaInput != nil || a.inputSchemaInputNull)
}

// ToolUIPart is a tool invocation part. It represents both static tool parts
// (Type `tool-<name>`, TS ToolUIPart) and dynamic tool parts (Type
// `dynamic-tool` with ToolName set, TS DynamicToolUIPart).
type ToolUIPart struct {
	// Type is `tool-<name>` for static tools or `dynamic-tool`.
	Type string
	// ToolName is set (and serialized) for dynamic tools only.
	ToolName string
	// Dynamic is non-nil (pointing at false) when a static tool part was
	// normalized to a dynamic-tool part because its current tool schema was
	// unavailable or incompatible. It preserves the static origin across
	// persistence boundaries. Serialized as `"dynamic": false` for
	// dynamic-tool parts only.
	Dynamic          *bool
	ToolCallID       string
	State            ToolUIPartState
	Title            string
	ToolMetadata     map[string]interface{}
	ProviderExecuted *bool
	// Input is the tool input. For input-streaming and output-error nil means
	// absent; for other states nil is serialized as null.
	Input interface{}
	// Output is the tool output (output-available).
	Output interface{}
	// RawInput serves two purposes depending on State:
	//   - input-streaming: the accumulated raw (partial-JSON) tool input text
	//     received so far. Used to continue input streaming when a message is
	//     persisted and later resumed (see seedPartialToolCalls).
	//   - output-error: the deprecated raw input of an output-error part.
	//
	// Deprecated: for output-error, use Input instead.
	RawInput interface{}
	// InputEncoding is the encoding of RawInput on an input-streaming part:
	// "json" (the default when empty) or "text" (raw text deltas, e.g. OpenAI
	// custom tools).
	InputEncoding          string
	ErrorText              string
	Preliminary            *bool
	CallProviderMetadata   map[string]interface{}
	ResultProviderMetadata map[string]interface{}
	Approval               *ToolUIPartApproval

	// inputNull records a decoded `"input": null` on a state where a nil
	// Input otherwise means absent (input-streaming, output-error): TS keeps
	// the null, validates it and serializes it.
	inputNull bool
	// inputAbsent records a decoded part without an "input" key on a state
	// where a nil Input is otherwise serialized as null: TS keeps the key
	// absent (a part that got its output or approval request before any
	// input), so a decode/encode round trip and ReadUIMessages snapshots
	// leave it out too.
	inputAbsent bool
	// rawInputNull records a decoded `"rawInput": null` (TS keeps the own
	// property: it is serialized and logs the rawInput deprecation).
	rawInputNull bool
}

// hasInput reports whether the part carries an input, including a JSON null
// (TS `toolPart.input !== undefined`).
func (p *ToolUIPart) hasInput() bool {
	return p.Input != nil || p.inputNull
}

// DynamicToolUIPart is the TS name for a ToolUIPart whose Type is
// `dynamic-tool`.
type DynamicToolUIPart = ToolUIPart

// ToolOutputErrorUIPart is the TS name for a (static or dynamic) tool part in
// the output-error state. Use IsToolOutputErrorUIPart to identify it.
type ToolOutputErrorUIPart = ToolUIPart

func (TextUIPart) UIPartType() string            { return "text" }
func (CustomContentUIPart) UIPartType() string   { return "custom" }
func (ReasoningUIPart) UIPartType() string       { return "reasoning" }
func (SourceURLUIPart) UIPartType() string       { return "source-url" }
func (SourceDocumentUIPart) UIPartType() string  { return "source-document" }
func (FileUIPart) UIPartType() string            { return "file" }
func (ReasoningFileUIPart) UIPartType() string   { return "reasoning-file" }
func (StepStartUIPart) UIPartType() string       { return "step-start" }
func (SteeringMessageUIPart) UIPartType() string { return "steering-message" }
func (p DataUIPart) UIPartType() string          { return p.Type }
func (p ToolUIPart) UIPartType() string          { return p.Type }

// ---------------------------------------------------------------------------
// Type guards (TS isTextUIPart, isToolUIPart, ...)
// ---------------------------------------------------------------------------

// IsTextUIPart reports whether part is a text part.
func IsTextUIPart(part UIMessagePart) bool { return partType(part) == "text" }

// IsCustomContentUIPart reports whether part is a custom part.
func IsCustomContentUIPart(part UIMessagePart) bool { return partType(part) == "custom" }

// IsFileUIPart reports whether part is a file part.
func IsFileUIPart(part UIMessagePart) bool { return partType(part) == "file" }

// IsReasoningFileUIPart reports whether part is a reasoning file part.
func IsReasoningFileUIPart(part UIMessagePart) bool { return partType(part) == "reasoning-file" }

// IsReasoningUIPart reports whether part is a reasoning part.
func IsReasoningUIPart(part UIMessagePart) bool { return partType(part) == "reasoning" }

// IsDataUIPart reports whether part is a data part.
func IsDataUIPart(part UIMessagePart) bool { return strings.HasPrefix(partType(part), "data-") }

// IsStaticToolUIPart reports whether part is a static tool part (`tool-*`).
func IsStaticToolUIPart(part UIMessagePart) bool {
	return strings.HasPrefix(partType(part), "tool-")
}

// IsDynamicToolUIPart reports whether part is a dynamic tool part.
func IsDynamicToolUIPart(part UIMessagePart) bool { return partType(part) == "dynamic-tool" }

// IsToolUIPart reports whether part is a static or dynamic tool part.
func IsToolUIPart(part UIMessagePart) bool {
	return IsStaticToolUIPart(part) || IsDynamicToolUIPart(part)
}

// IsToolOutputErrorUIPart reports whether part is a static or dynamic tool
// part in the output-error state.
func IsToolOutputErrorUIPart(part UIMessagePart) bool {
	tool, ok := AsToolUIPart(part)
	return ok && tool.State == ToolStateOutputError
}

// rawInputDeprecationWarning mirrors TS
// warn-if-ui-message-has-deprecated-raw-input.ts's rawInputDeprecationWarning.
var rawInputDeprecationWarning = types.Warning{
	Type:    "deprecated",
	Setting: "rawInput in output-error UI message parts",
	Message: `Use the "input" field instead. The "rawInput" field will be removed in the next major version.`,
}

// warnIfUIMessagesHaveDeprecatedRawInput logs a deprecation warning (via
// LogWarnings) when any message has an output-error tool part still carrying
// the deprecated RawInput field. Mirrors TS
// warnIfUIMessageHasDeprecatedRawInput.
func warnIfUIMessagesHaveDeprecatedRawInput(messages []UIMessage) {
	for _, message := range messages {
		for _, part := range message.Parts {
			tool, ok := AsToolUIPart(part)
			if ok && tool.State == ToolStateOutputError && (tool.RawInput != nil || tool.rawInputNull) {
				LogWarnings(LogWarningsOptions{Warnings: []types.Warning{rawInputDeprecationWarning}})
				return
			}
		}
	}
}

// AsToolUIPart returns the tool part behind part (value or pointer).
func AsToolUIPart(part UIMessagePart) (*ToolUIPart, bool) {
	switch p := part.(type) {
	case *ToolUIPart:
		if p != nil && IsToolUIPart(p) {
			return p, true
		}
	case ToolUIPart:
		if IsToolUIPart(p) {
			return &p, true
		}
	}
	return nil, false
}

// GetStaticToolName returns the tool name of a static tool part.
func GetStaticToolName(part *ToolUIPart) string {
	parts := strings.Split(part.Type, "-")
	return strings.Join(parts[1:], "-")
}

// GetToolName returns the tool name of a static or dynamic tool part.
func GetToolName(part *ToolUIPart) string {
	if part.Type == "dynamic-tool" {
		return part.ToolName
	}
	return GetStaticToolName(part)
}

// GetToolOrDynamicToolName is a deprecated alias for GetToolName.
//
// Deprecated: use GetToolName.
func GetToolOrDynamicToolName(part *ToolUIPart) string { return GetToolName(part) }

func partType(part UIMessagePart) string {
	if part == nil {
		return ""
	}
	return part.UIPartType()
}

// ---------------------------------------------------------------------------
// JSON
// ---------------------------------------------------------------------------

// orderedJSON writes a JSON object with keys in insertion order so the output
// matches the TypeScript object key order.
type orderedJSON struct {
	buf bytes.Buffer
	err error
	n   int
}

func (o *orderedJSON) field(key string, value interface{}) {
	if o.err != nil {
		return
	}
	data, err := jsonstr.Marshal(value)
	if err != nil {
		o.err = err
		return
	}
	if o.n == 0 {
		o.buf.WriteByte('{')
	} else {
		o.buf.WriteByte(',')
	}
	k, _ := jsonstr.Marshal(key)
	o.buf.Write(k)
	o.buf.WriteByte(':')
	o.buf.Write(data)
	o.n++
}

func (o *orderedJSON) str(key, value string) {
	if value != "" {
		o.field(key, value)
	}
}

func (o *orderedJSON) mapField(key string, value map[string]interface{}) {
	if value != nil {
		o.field(key, value)
	}
}

func (o *orderedJSON) bytes() ([]byte, error) {
	if o.err != nil {
		return nil, o.err
	}
	if o.n == 0 {
		return []byte("{}"), nil
	}
	o.buf.WriteByte('}')
	return o.buf.Bytes(), nil
}

// MarshalJSON emits the TypeScript UIMessage shape.
func (m UIMessage) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("id", m.ID)
	o.field("role", m.Role)
	if m.Metadata != nil {
		o.field("metadata", m.Metadata)
	}
	parts := m.Parts
	if parts == nil {
		parts = []UIMessagePart{}
	}
	o.field("parts", parts)
	return o.bytes()
}

// UnmarshalJSON decodes the TypeScript UIMessage shape. Unknown keys are
// ignored; unknown part types are an error.
func (m *UIMessage) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID       string            `json:"id"`
		Role     UIMessageRole     `json:"role"`
		Metadata interface{}       `json:"metadata"`
		Parts    []json.RawMessage `json:"parts"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	m.ID = raw.ID
	m.Role = raw.Role
	m.Metadata = raw.Metadata
	m.Parts = make([]UIMessagePart, 0, len(raw.Parts))
	for i, rawPart := range raw.Parts {
		part, err := UnmarshalUIMessagePart(rawPart)
		if err != nil {
			return fmt.Errorf("parts[%d]: %w", i, err)
		}
		m.Parts = append(m.Parts, part)
	}
	return nil
}

// UnmarshalUIMessagePart decodes a single UI message part into a pointer to
// its concrete type.
func UnmarshalUIMessagePart(data []byte) (UIMessagePart, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, err
	}
	var part UIMessagePart
	switch {
	case head.Type == "text":
		part = &TextUIPart{}
	case head.Type == "custom":
		part = &CustomContentUIPart{}
	case head.Type == "reasoning":
		part = &ReasoningUIPart{}
	case head.Type == "source-url":
		part = &SourceURLUIPart{}
	case head.Type == "source-document":
		part = &SourceDocumentUIPart{}
	case head.Type == "file":
		part = &FileUIPart{}
	case head.Type == "reasoning-file":
		part = &ReasoningFileUIPart{}
	case head.Type == "step-start":
		return &StepStartUIPart{}, nil
	case head.Type == "steering-message":
		part = &SteeringMessageUIPart{}
	case strings.HasPrefix(head.Type, "data-"):
		part = &DataUIPart{}
	case head.Type == "dynamic-tool" || strings.HasPrefix(head.Type, "tool-"):
		part = &ToolUIPart{}
	default:
		return nil, fmt.Errorf("unsupported UI message part type %q", head.Type)
	}
	if err := json.Unmarshal(data, part); err != nil {
		return nil, err
	}
	return part, nil
}

func (p TextUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", "text")
	o.field("text", p.Text)
	if len(p.Citations) > 0 {
		o.field("citations", p.Citations)
	}
	o.str("state", string(p.State))
	o.mapField("providerMetadata", p.ProviderMetadata)
	return o.bytes()
}

func (p *TextUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		Text             string                 `json:"text"`
		State            UIPartState            `json:"state"`
		Citations        []types.Citation       `json:"citations"`
		ProviderMetadata map[string]interface{} `json:"providerMetadata"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if len(raw.Citations) > 0 {
		// The source's string fields are checked for presence on the raw
		// JSON: a decoded "" and a missing key look the same.
		var sources struct {
			Citations []struct {
				Source map[string]interface{} `json:"source"`
			} `json:"citations"`
		}
		if err := json.Unmarshal(data, &sources); err != nil {
			return err
		}
		for i, c := range raw.Citations {
			if err := validateUICitation(c, sources.Citations[i].Source); err != nil {
				return fmt.Errorf("invalid citation at index %d: %w", i, err)
			}
		}
	}
	*p = TextUIPart{Text: raw.Text, State: raw.State, Citations: raw.Citations, ProviderMetadata: raw.ProviderMetadata}
	return nil
}

// validateUICitation mirrors the TS citationSchema: a url source has id and
// url, a document source has id, mediaType and title, and offsets are
// non-negative. Those source fields are z.string(), so an empty string is
// valid (types/citation.ts); source is the citation's raw JSON source.
func validateUICitation(c types.Citation, source map[string]interface{}) error {
	switch c.Source.SourceType {
	case "url":
		if requireString(source, "id") != "" || requireString(source, "url") != "" {
			return fmt.Errorf("url source requires id and url")
		}
	case "document":
		if requireString(source, "id") != "" || requireString(source, "mediaType") != "" || requireString(source, "title") != "" {
			return fmt.Errorf("document source requires id, mediaType and title")
		}
	default:
		return fmt.Errorf("unsupported source type %q", c.Source.SourceType)
	}
	if (c.StartIndex != nil && *c.StartIndex < 0) || (c.EndIndex != nil && *c.EndIndex < 0) {
		return fmt.Errorf("startIndex and endIndex must be non-negative")
	}
	return nil
}

func (p CustomContentUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", "custom")
	o.field("kind", p.Kind)
	o.mapField("providerMetadata", p.ProviderMetadata)
	return o.bytes()
}

func (p *CustomContentUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		Kind             string                 `json:"kind"`
		ProviderMetadata map[string]interface{} `json:"providerMetadata"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = CustomContentUIPart(raw)
	return nil
}

func (p ReasoningUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", "reasoning")
	o.str("id", p.ID)
	o.field("text", p.Text)
	o.str("state", string(p.State))
	o.mapField("providerMetadata", p.ProviderMetadata)
	return o.bytes()
}

func (p *ReasoningUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID               string                 `json:"id"`
		Text             string                 `json:"text"`
		State            UIPartState            `json:"state"`
		ProviderMetadata map[string]interface{} `json:"providerMetadata"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = ReasoningUIPart(raw)
	return nil
}

func (p SourceURLUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", "source-url")
	o.field("sourceId", p.SourceID)
	o.field("url", p.URL)
	o.str("title", p.Title)
	o.mapField("providerMetadata", p.ProviderMetadata)
	return o.bytes()
}

func (p *SourceURLUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		SourceID         string                 `json:"sourceId"`
		URL              string                 `json:"url"`
		Title            string                 `json:"title"`
		ProviderMetadata map[string]interface{} `json:"providerMetadata"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = SourceURLUIPart(raw)
	return nil
}

func (p SourceDocumentUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", "source-document")
	o.field("sourceId", p.SourceID)
	o.field("mediaType", p.MediaType)
	o.field("title", p.Title)
	o.str("filename", p.Filename)
	o.mapField("providerMetadata", p.ProviderMetadata)
	return o.bytes()
}

func (p *SourceDocumentUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		SourceID         string                 `json:"sourceId"`
		MediaType        string                 `json:"mediaType"`
		Title            string                 `json:"title"`
		Filename         string                 `json:"filename"`
		ProviderMetadata map[string]interface{} `json:"providerMetadata"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = SourceDocumentUIPart(raw)
	return nil
}

func (p FileUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", "file")
	o.field("mediaType", p.MediaType)
	o.str("filename", p.Filename)
	o.field("url", p.URL)
	if p.ProviderReference != nil {
		o.field("providerReference", p.ProviderReference)
	}
	o.mapField("providerMetadata", p.ProviderMetadata)
	return o.bytes()
}

func (p *FileUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		MediaType         string                 `json:"mediaType"`
		Filename          string                 `json:"filename"`
		URL               string                 `json:"url"`
		ProviderReference map[string]string      `json:"providerReference"`
		ProviderMetadata  map[string]interface{} `json:"providerMetadata"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = FileUIPart(raw)
	return nil
}

func (p ReasoningFileUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", "reasoning-file")
	o.field("mediaType", p.MediaType)
	o.field("url", p.URL)
	o.mapField("providerMetadata", p.ProviderMetadata)
	return o.bytes()
}

func (p *ReasoningFileUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		MediaType        string                 `json:"mediaType"`
		URL              string                 `json:"url"`
		ProviderMetadata map[string]interface{} `json:"providerMetadata"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = ReasoningFileUIPart(raw)
	return nil
}

func (StepStartUIPart) MarshalJSON() ([]byte, error) {
	return []byte(`{"type":"step-start"}`), nil
}

func (p SteeringMessageUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", "steering-message")
	o.field("id", p.ID)
	parts := p.Parts
	if parts == nil {
		parts = []UIMessagePart{}
	}
	o.field("parts", parts)
	return o.bytes()
}

func (p *SteeringMessageUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID    string            `json:"id"`
		Parts []json.RawMessage `json:"parts"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	parts := make([]UIMessagePart, 0, len(raw.Parts))
	for i, rawPart := range raw.Parts {
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(rawPart, &head); err != nil {
			return err
		}
		var part UIMessagePart
		switch head.Type {
		case "text":
			text, err := decodeSteeringTextUIPart(rawPart)
			if err != nil {
				return fmt.Errorf("parts[%d]: %w", i, err)
			}
			part = text
		case "file":
			part = &FileUIPart{}
			if err := json.Unmarshal(rawPart, part); err != nil {
				return fmt.Errorf("parts[%d]: %w", i, err)
			}
		default:
			return fmt.Errorf("parts[%d]: unsupported steering message part type %q", i, head.Type)
		}
		parts = append(parts, part)
	}
	*p = SteeringMessageUIPart{ID: raw.ID, Parts: parts}
	return nil
}

// decodeSteeringTextUIPart decodes a text part of a steering message. TS
// declares these parts as {type, text, providerMetadata?}
// (validate-ui-messages.ts 144-164), so a state or citations on them are not
// part of the schema: they are kept as decoded (TS JSON.parse) but not
// validated, and ValidateUIMessages strips them (zod strips undeclared keys).
// Citations that do not decode into types.Citation are dropped.
func decodeSteeringTextUIPart(data []byte) (*TextUIPart, error) {
	var raw struct {
		Text             string                 `json:"text"`
		State            UIPartState            `json:"state"`
		Citations        json.RawMessage        `json:"citations"`
		ProviderMetadata map[string]interface{} `json:"providerMetadata"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	part := &TextUIPart{Text: raw.Text, State: raw.State, ProviderMetadata: raw.ProviderMetadata}
	if len(raw.Citations) > 0 {
		var citations []types.Citation
		if json.Unmarshal(raw.Citations, &citations) == nil {
			part.Citations = citations
		}
	}
	return part, nil
}

func (p DataUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", p.Type)
	o.str("id", p.ID)
	o.field("data", p.Data)
	return o.bytes()
}

func (p *DataUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type string      `json:"type"`
		ID   string      `json:"id"`
		Data interface{} `json:"data"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = DataUIPart(raw)
	return nil
}

func (a ToolUIPartApproval) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("id", a.ID)
	if a.Approved != nil {
		o.field("approved", *a.Approved)
	}
	if a.Descriptor != nil {
		o.field("descriptor", a.Descriptor)
	}
	if a.hasRequestReason() {
		o.field("requestReason", a.RequestReason)
	}
	if a.hasReason() {
		o.field("reason", a.Reason)
	}
	if a.IsAutomatic != nil {
		o.field("isAutomatic", *a.IsAutomatic)
	}
	o.str("signature", a.Signature)
	if a.hasInputSchemaInput() {
		o.field("inputSchemaInput", a.InputSchemaInput)
	}
	return o.bytes()
}

func (a *ToolUIPartApproval) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID               string          `json:"id"`
		Approved         *bool           `json:"approved"`
		Descriptor       interface{}     `json:"descriptor"`
		RequestReason    *string         `json:"requestReason"`
		Reason           *string         `json:"reason"`
		IsAutomatic      *bool           `json:"isAutomatic"`
		Signature        string          `json:"signature"`
		InputSchemaInput json.RawMessage `json:"inputSchemaInput"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*a = ToolUIPartApproval{
		ID:          raw.ID,
		Approved:    raw.Approved,
		Descriptor:  raw.Descriptor,
		IsAutomatic: raw.IsAutomatic,
		Signature:   raw.Signature,
	}
	if raw.RequestReason != nil {
		a.RequestReason, a.requestReasonSet = *raw.RequestReason, true
	}
	if raw.Reason != nil {
		a.Reason, a.reasonSet = *raw.Reason, true
	}
	if raw.InputSchemaInput != nil {
		if err := json.Unmarshal(raw.InputSchemaInput, &a.InputSchemaInput); err != nil {
			return err
		}
		a.inputSchemaInputNull = a.InputSchemaInput == nil
	}
	return nil
}

// toolStateRequiresInput reports whether the TS type declares `input` as a
// required key for the state (so a nil Input is serialized as null).
func toolStateRequiresInput(state ToolUIPartState) bool {
	switch state {
	case ToolStateInputStreaming, ToolStateOutputError, "":
		return false
	default:
		return true
	}
}

func (p ToolUIPart) MarshalJSON() ([]byte, error) {
	var o orderedJSON
	o.field("type", p.Type)
	if p.Type == "dynamic-tool" {
		if p.Dynamic != nil {
			o.field("dynamic", *p.Dynamic)
		}
		o.field("toolName", p.ToolName)
	}
	o.field("toolCallId", p.ToolCallID)
	o.field("state", p.State)
	o.str("title", p.Title)
	o.mapField("toolMetadata", p.ToolMetadata)
	if p.hasInput() || (toolStateRequiresInput(p.State) && !p.inputAbsent) {
		o.field("input", p.Input)
	}
	if p.Output != nil || p.State == ToolStateOutputAvailable {
		o.field("output", p.Output)
	}
	if p.RawInput != nil || p.rawInputNull {
		o.field("rawInput", p.RawInput)
	}
	if p.InputEncoding != "" {
		o.field("inputEncoding", p.InputEncoding)
	}
	if p.ErrorText != "" || p.State == ToolStateOutputError {
		o.field("errorText", p.ErrorText)
	}
	if p.ProviderExecuted != nil {
		o.field("providerExecuted", *p.ProviderExecuted)
	}
	if p.Preliminary != nil {
		o.field("preliminary", *p.Preliminary)
	}
	o.mapField("callProviderMetadata", p.CallProviderMetadata)
	o.mapField("resultProviderMetadata", p.ResultProviderMetadata)
	if p.Approval != nil {
		o.field("approval", p.Approval)
	}
	return o.bytes()
}

func (p *ToolUIPart) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type                   string                 `json:"type"`
		Dynamic                *bool                  `json:"dynamic"`
		ToolName               string                 `json:"toolName"`
		ToolCallID             string                 `json:"toolCallId"`
		State                  ToolUIPartState        `json:"state"`
		Title                  string                 `json:"title"`
		ToolMetadata           map[string]interface{} `json:"toolMetadata"`
		ProviderExecuted       *bool                  `json:"providerExecuted"`
		Input                  json.RawMessage        `json:"input"`
		Output                 interface{}            `json:"output"`
		RawInput               json.RawMessage        `json:"rawInput"`
		InputEncoding          string                 `json:"inputEncoding"`
		ErrorText              string                 `json:"errorText"`
		Preliminary            *bool                  `json:"preliminary"`
		CallProviderMetadata   map[string]interface{} `json:"callProviderMetadata"`
		ResultProviderMetadata map[string]interface{} `json:"resultProviderMetadata"`
		Approval               *ToolUIPartApproval    `json:"approval"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = ToolUIPart{
		Type:                   raw.Type,
		ToolName:               raw.ToolName,
		Dynamic:                raw.Dynamic,
		ToolCallID:             raw.ToolCallID,
		State:                  raw.State,
		Title:                  raw.Title,
		ToolMetadata:           raw.ToolMetadata,
		ProviderExecuted:       raw.ProviderExecuted,
		Output:                 raw.Output,
		InputEncoding:          raw.InputEncoding,
		ErrorText:              raw.ErrorText,
		Preliminary:            raw.Preliminary,
		CallProviderMetadata:   raw.CallProviderMetadata,
		ResultProviderMetadata: raw.ResultProviderMetadata,
		Approval:               raw.Approval,
	}
	if raw.RawInput != nil {
		if err := json.Unmarshal(raw.RawInput, &p.RawInput); err != nil {
			return err
		}
		p.rawInputNull = p.RawInput == nil
	}
	if raw.Input != nil {
		if err := json.Unmarshal(raw.Input, &p.Input); err != nil {
			return err
		}
		p.inputNull = p.Input == nil
	} else {
		p.inputAbsent = true
	}
	if p.Type != "dynamic-tool" {
		p.ToolName = ""
		p.Dynamic = nil
	}
	return nil
}

// ---------------------------------------------------------------------------
// Conversion between UIMessage and the map-based UIMessageChunk shape used by
// the UI message stream reducer and callbacks.
// ---------------------------------------------------------------------------

// UIMessageFromChunk converts a map-shaped UI message (as produced by the UI
// message stream callbacks, e.g. `responseMessage`) into a typed UIMessage.
func UIMessageFromChunk(message UIMessageChunk) (UIMessage, error) {
	var out UIMessage
	data, err := jsonstr.Marshal(message)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(data, &out)
	return out, err
}

// UIMessagesFromChunks converts map-shaped UI messages into typed UIMessages.
func UIMessagesFromChunks(messages []UIMessageChunk) ([]UIMessage, error) {
	out := make([]UIMessage, 0, len(messages))
	for i, message := range messages {
		converted, err := UIMessageFromChunk(message)
		if err != nil {
			return nil, fmt.Errorf("messages[%d]: %w", i, err)
		}
		out = append(out, converted)
	}
	return out, nil
}

// ToChunk converts a typed UIMessage into the map-shaped UI message used by
// UIMessageStreamOptions.OriginalMessages.
func (m UIMessage) ToChunk() (UIMessageChunk, error) {
	data, err := jsonstr.Marshal(m)
	if err != nil {
		return nil, err
	}
	var out UIMessageChunk
	err = json.Unmarshal(data, &out)
	return out, err
}

// UIMessagesToChunks converts typed UIMessages into map-shaped UI messages.
func UIMessagesToChunks(messages []UIMessage) ([]UIMessageChunk, error) {
	out := make([]UIMessageChunk, 0, len(messages))
	for _, message := range messages {
		chunk, err := message.ToChunk()
		if err != nil {
			return nil, err
		}
		out = append(out, chunk)
	}
	return out, nil
}
