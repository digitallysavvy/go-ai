package types

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
)

// UnmarshalJSON reads the message shape MarshalJSON writes: content is an
// array of typed parts (the TS ModelMessage content parts), each decoded into
// the Go part type of its "type" member. A plain string is accepted as content
// too (TS `content: string`) and becomes one TextContent. A JSON null leaves
// the message unchanged, like the default decoder.
func (m *Message) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type plain Message
	var head struct {
		plain
		Content json.RawMessage `json:"content"`
	}
	head.plain = plain(*m)
	if err := json.Unmarshal(data, &head); err != nil {
		return err
	}
	out := Message(head.plain)
	content, err := decodeContentParts(head.Content)
	if err != nil {
		return err
	}
	out.Content = content
	*m = out
	return nil
}

func decodeContentParts(raw json.RawMessage) ([]ContentPart, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		return []ContentPart{TextContent{Text: s}}, nil
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(raw, &elems); err != nil {
		return nil, fmt.Errorf("message content must be a string or an array of parts: %w", err)
	}
	parts := make([]ContentPart, 0, len(elems))
	for i, e := range elems {
		p, err := decodeContentPart(e)
		if err != nil {
			return nil, fmt.Errorf("message content[%d]: %w", i, err)
		}
		parts = append(parts, p)
	}
	return parts, nil
}

// decodeContentPart decodes one content part by its "type" member.
func decodeContentPart(raw json.RawMessage) (ContentPart, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, err
	}
	var part ContentPart
	switch head.Type {
	case "text":
		part = decodePart[TextContent](raw)
	case "reasoning":
		part = decodePart[ReasoningContent](raw)
	case "image":
		part = decodePart[ImageContent](raw)
	case "file":
		part = decodePart[FileContent](raw)
	case "source":
		part = decodePart[SourceContent](raw)
	case "reasoning-file":
		part = decodePart[ReasoningFileContent](raw)
	case "tool-call":
		part = decodePart[ToolCallContent](raw)
	case "custom":
		part = decodePart[CustomContent](raw)
	case "tool-result":
		part = decodePart[ToolResultContent](raw)
	case "tool-error":
		part = decodePart[ToolErrorContent](raw)
	case "tool-approval-request":
		part = decodePart[ToolApprovalRequestContent](raw)
	case "tool-approval-response":
		part = decodePart[ToolApprovalResponseContent](raw)
	default:
		return nil, fmt.Errorf("unknown content part type %q", head.Type)
	}
	if d, ok := part.(decodeFailed); ok {
		return nil, d.err
	}
	return part, nil
}

type decodeFailed struct{ err error }

func (decodeFailed) ContentType() string { return "" }

func decodePart[T ContentPart](raw json.RawMessage) ContentPart {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return decodeFailed{err}
	}
	return v
}

// UnmarshalJSON reads the TS content-part shape MarshalJSON writes: input is
// the parsed tool input (an object is kept as Arguments, any other value as
// its JSON text in Input).
func (t *ToolCallContent) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type plain ToolCallContent
	var w struct {
		plain
		Input json.RawMessage `json:"input"`
	}
	w.plain = plain(*t)
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	out := ToolCallContent(w.plain)
	if len(w.Input) > 0 {
		var parsed interface{}
		if err := jsonexact.Unmarshal(w.Input, &parsed); err != nil {
			return err
		}
		switch v := parsed.(type) {
		case map[string]interface{}:
			out.Arguments = nil
			if len(v) > 0 {
				out.Arguments = v
			}
			out.Input = ""
		case string:
			out.Arguments, out.Input = nil, v
		default:
			out.Arguments, out.Input = nil, string(bytes.TrimSpace(w.Input))
		}
	}
	*t = out
	return nil
}

// UnmarshalJSON reads the tagged file shape MarshalJSON writes
// ({ type: "file", data: { type: "data", data: <base64> }, mediaType }) and
// the older flat form where data is the base64 string itself.
func (i *ImageContentBlock) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil // like the default decoder and every other part decoder here
	}
	var raw struct {
		Data            json.RawMessage        `json:"data"`
		MediaType       string                 `json:"mediaType"`
		ProviderOptions map[string]interface{} `json:"providerOptions"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	out := ImageContentBlock{MediaType: raw.MediaType, ProviderOptions: raw.ProviderOptions}
	switch d := bytes.TrimSpace(raw.Data); {
	case len(d) == 0 || bytes.Equal(d, []byte("null")):
	case d[0] == '{':
		var fd FileData
		if err := json.Unmarshal(d, &fd); err != nil {
			return err
		}
		if fd.Type != FileDataTypeData && fd.Type != "" {
			return fmt.Errorf("image content block data must be inline data, got type %q", fd.Type)
		}
		out.Data = fd.Data
	default:
		if err := json.Unmarshal(d, &out.Data); err != nil {
			return err
		}
	}
	*i = out
	return nil
}
