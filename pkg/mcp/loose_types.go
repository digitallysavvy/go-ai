package mcp

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// decodeTolerant decodes the JSON object data into dst (a pointer to a struct)
// like jsonexact.UnmarshalPlain, except that a member the Go field cannot hold
// (a value of another type, or null) does not fail the decode. The TS schemas
// are loose objects: a key they do not constrain passes through whatever its
// value, but the Go struct declares some of those keys as typed fields (title,
// _meta, metadata, template). The returned map holds those members as decoded
// generic values, for the caller to merge into its Extra map; the typed field
// stays zero.
func decodeTolerant(data []byte, dst interface{}) (map[string]interface{}, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return nil, jsonexact.UnmarshalPlain(data, dst)
	}
	t := reflect.TypeOf(dst)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var bad []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = f.Name
		}
		v, ok := raw[name]
		if !ok {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) ||
			jsonexact.UnmarshalPlain(v, reflect.New(f.Type).Interface()) != nil {
			bad = append(bad, name)
		}
	}
	if len(bad) == 0 {
		return nil, jsonexact.UnmarshalPlain(data, dst)
	}
	moved := make(map[string]interface{}, len(bad))
	for _, name := range bad {
		var val interface{}
		if err := jsonexact.UnmarshalPlain(raw[name], &val); err == nil {
			moved[name] = val
		}
		delete(raw, name)
	}
	clean, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	return moved, jsonexact.UnmarshalPlain(clean, dst)
}

// mergeExtra adds the members of more to extra (allocating it when needed).
func mergeExtra(extra, more map[string]interface{}) map[string]interface{} {
	if len(more) == 0 {
		return extra
	}
	if extra == nil {
		extra = make(map[string]interface{}, len(more))
	}
	for k, v := range more {
		extra[k] = v
	}
	return extra
}

// marshalLooseKeep is marshalLoose that also writes an Extra member named like
// a declared field when the declared field wrote nothing (a member
// decodeTolerant moved out of its typed field).
func marshalLooseKeep(base interface{}, extra map[string]interface{}) ([]byte, error) {
	out, err := marshalLoose(base, extra)
	if err != nil || len(extra) == 0 {
		return out, err
	}
	names := jsonFieldNames(reflect.TypeOf(base))
	var present map[string]json.RawMessage
	if json.Unmarshal(out, &present) != nil {
		return out, nil
	}
	var keys []string
	for k := range extra {
		if _, ok := present[k]; !ok && names[k] {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return out, nil
	}
	sort.Strings(keys)
	var buf bytes.Buffer
	body := bytes.TrimSuffix(out, []byte("}"))
	buf.Write(body)
	needComma := len(bytes.TrimSpace(body)) > 1
	for _, k := range keys {
		kb, _ := jsonstr.Marshal(k) //nolint:errcheck // strings always encode
		vb, err := jsonstr.Marshal(extra[k])
		if err != nil {
			return nil, err
		}
		if needComma {
			buf.WriteByte(',')
		}
		needComma = true
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

type looseMCPResourceAlias MCPResource

// UnmarshalJSON decodes MCPResource and keeps the keys it does not declare in Extra.
//
// TS ResourceSchema.size is z.number(): any finite number is accepted. Size is
// an *int64 (v0.5.2 contract), so a size with a fractional part or outside
// int64 (1.5, 1e21) leaves Size nil instead of failing the whole resources/list;
// the number stays in Extra["size"] and MarshalJSON writes it back.
func (v *MCPResource) UnmarshalJSON(data []byte) error {
	var rawSize json.RawMessage
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		rawSize = raw["size"]
		delete(raw, "size")
	}
	rest := data
	if raw != nil {
		rest, _ = json.Marshal(raw) //nolint:errcheck // a map of raw messages always encodes
	}
	var a looseMCPResourceAlias
	moved, err := decodeTolerant(rest, &a)
	if err != nil {
		return err
	}
	*v = MCPResource(a)
	v.Size = nil
	text := string(bytes.TrimSpace(rawSize))
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		v.Size = &n
	} else if f, err := strconv.ParseFloat(text, 64); err == nil && f == math.Trunc(f) && f >= -(1<<63) && f < 1<<63 {
		// An integer-valued number written as 1e3 or 5.0 has an exact int64 value.
		n := int64(f)
		v.Size = &n
	} else if len(rawSize) > 0 {
		// A size Size cannot hold (1.5, 1e21, null) stays in Extra.
		var val interface{}
		if jsonexact.UnmarshalPlain(rawSize, &val) == nil {
			if moved == nil {
				moved = map[string]interface{}{}
			}
			moved["size"] = val
		}
	}
	v.Extra = mergeExtra(decodeLooseExtra(data, a), moved)
	return nil
}

// MarshalJSON encodes MCPResource followed by its Extra keys.
func (v MCPResource) MarshalJSON() ([]byte, error) {
	return marshalLooseKeep(looseMCPResourceAlias(v), v.Extra)
}

type looseMCPResourceTemplateAlias MCPResourceTemplate

// UnmarshalJSON decodes MCPResourceTemplate and keeps the keys it does not declare in Extra.
func (v *MCPResourceTemplate) UnmarshalJSON(data []byte) error {
	var a looseMCPResourceTemplateAlias
	moved, err := decodeTolerant(data, &a)
	if err != nil {
		return err
	}
	*v = MCPResourceTemplate(a)
	v.Extra = mergeExtra(decodeLooseExtra(data, a), moved)
	return nil
}

// MarshalJSON encodes MCPResourceTemplate followed by its Extra keys.
func (v MCPResourceTemplate) MarshalJSON() ([]byte, error) {
	return marshalLooseKeep(looseMCPResourceTemplateAlias(v), v.Extra)
}

type looseMCPPromptAlias MCPPrompt

// UnmarshalJSON decodes MCPPrompt and keeps the keys it does not declare in Extra.
func (v *MCPPrompt) UnmarshalJSON(data []byte) error {
	var a looseMCPPromptAlias
	moved, err := decodeTolerant(data, &a)
	if err != nil {
		return err
	}
	*v = MCPPrompt(a)
	v.Extra = mergeExtra(decodeLooseExtra(data, a), moved)
	return nil
}

// MarshalJSON encodes MCPPrompt followed by its Extra keys.
func (v MCPPrompt) MarshalJSON() ([]byte, error) {
	return marshalLooseKeep(looseMCPPromptAlias(v), v.Extra)
}

type looseMCPPromptArgumentAlias MCPPromptArgument

// UnmarshalJSON decodes MCPPromptArgument and keeps the keys it does not declare in Extra.
func (v *MCPPromptArgument) UnmarshalJSON(data []byte) error {
	var a looseMCPPromptArgumentAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = MCPPromptArgument(a)
	v.extraJSON = looseExtraRaw(data, a)
	return nil
}

// MarshalJSON encodes MCPPromptArgument followed by its Extra keys.
func (v MCPPromptArgument) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseMCPPromptArgumentAlias(v), v.Extra())
}

type looseServerInfoAlias ServerInfo

// UnmarshalJSON decodes ServerInfo and keeps the keys it does not declare in Extra.
func (v *ServerInfo) UnmarshalJSON(data []byte) error {
	var a looseServerInfoAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = ServerInfo(a)
	v.extraJSON = looseExtraRaw(data, a)
	return nil
}

// MarshalJSON encodes ServerInfo followed by its Extra keys.
func (v ServerInfo) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseServerInfoAlias(v), v.Extra())
}

type looseClientInfoAlias ClientInfo

// UnmarshalJSON decodes ClientInfo and keeps the keys it does not declare in Extra.
func (v *ClientInfo) UnmarshalJSON(data []byte) error {
	var a looseClientInfoAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = ClientInfo(a)
	v.extraJSON = looseExtraRaw(data, a)
	return nil
}

// MarshalJSON encodes ClientInfo followed by its Extra keys.
func (v ClientInfo) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseClientInfoAlias(v), v.Extra())
}

type looseServerCapabilitiesAlias ServerCapabilities

// UnmarshalJSON decodes ServerCapabilities and keeps the keys it does not declare in Extra.
func (v *ServerCapabilities) UnmarshalJSON(data []byte) error {
	var a looseServerCapabilitiesAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = ServerCapabilities(a)
	v.Extra = decodeLooseExtra(data, a)
	return nil
}

// MarshalJSON encodes ServerCapabilities followed by its Extra keys.
func (v ServerCapabilities) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseServerCapabilitiesAlias(v), v.Extra)
}

type looseClientCapabilitiesAlias ClientCapabilities

// UnmarshalJSON decodes ClientCapabilities and keeps the keys it does not declare in Extra.
func (v *ClientCapabilities) UnmarshalJSON(data []byte) error {
	var a looseClientCapabilitiesAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = ClientCapabilities(a)
	v.Extra = decodeLooseExtra(data, a)
	return nil
}

// MarshalJSON encodes ClientCapabilities followed by its Extra keys.
func (v ClientCapabilities) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseClientCapabilitiesAlias(v), v.Extra)
}

type looseEventsCapabilityAlias EventsCapability

// UnmarshalJSON decodes EventsCapability and keeps the keys it does not declare in Extra.
func (v *EventsCapability) UnmarshalJSON(data []byte) error {
	var a looseEventsCapabilityAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = EventsCapability(a)
	v.extraJSON = looseExtraRaw(data, a)
	return nil
}

// MarshalJSON encodes EventsCapability followed by its Extra keys.
func (v EventsCapability) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseEventsCapabilityAlias(v), v.Extra())
}

type looseCompletionsCapabilityAlias CompletionsCapability

// UnmarshalJSON decodes CompletionsCapability and keeps the keys it does not declare in Extra.
func (v *CompletionsCapability) UnmarshalJSON(data []byte) error {
	// The type declares no fields: every key is an extra, and only an
	// object (or null) is accepted.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*v = CompletionsCapability{}
	v.extraJSON = looseExtraRaw(data, CompletionsCapability{})
	return nil
}

// MarshalJSON encodes CompletionsCapability followed by its Extra keys.
func (v CompletionsCapability) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseCompletionsCapabilityAlias(v), v.Extra())
}

type looseSamplingCapabilityAlias SamplingCapability

// UnmarshalJSON decodes SamplingCapability and keeps the keys it does not declare in Extra.
func (v *SamplingCapability) UnmarshalJSON(data []byte) error {
	// The type declares no fields: every key is an extra, and only an
	// object (or null) is accepted.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*v = SamplingCapability{}
	v.extraJSON = looseExtraRaw(data, SamplingCapability{})
	return nil
}

// MarshalJSON encodes SamplingCapability followed by its Extra keys.
func (v SamplingCapability) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseSamplingCapabilityAlias(v), v.Extra())
}

type looseLoggingCapabilityAlias LoggingCapability

// UnmarshalJSON decodes LoggingCapability and keeps the keys it does not declare in Extra.
func (v *LoggingCapability) UnmarshalJSON(data []byte) error {
	// The type declares no fields: every key is an extra, and only an
	// object (or null) is accepted.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*v = LoggingCapability{}
	v.extraJSON = looseExtraRaw(data, LoggingCapability{})
	return nil
}

// MarshalJSON encodes LoggingCapability followed by its Extra keys.
func (v LoggingCapability) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseLoggingCapabilityAlias(v), v.Extra())
}

type loosePromptsCapabilityAlias PromptsCapability

// UnmarshalJSON decodes PromptsCapability and keeps the keys it does not declare in Extra.
func (v *PromptsCapability) UnmarshalJSON(data []byte) error {
	var a loosePromptsCapabilityAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = PromptsCapability(a)
	v.extraJSON = looseExtraRaw(data, a)
	return nil
}

// MarshalJSON encodes PromptsCapability followed by its Extra keys.
func (v PromptsCapability) MarshalJSON() ([]byte, error) {
	return marshalLoose(loosePromptsCapabilityAlias(v), v.Extra())
}

type looseResourcesCapabilityAlias ResourcesCapability

// UnmarshalJSON decodes ResourcesCapability and keeps the keys it does not declare in Extra.
func (v *ResourcesCapability) UnmarshalJSON(data []byte) error {
	var a looseResourcesCapabilityAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = ResourcesCapability(a)
	v.extraJSON = looseExtraRaw(data, a)
	return nil
}

// MarshalJSON encodes ResourcesCapability followed by its Extra keys.
func (v ResourcesCapability) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseResourcesCapabilityAlias(v), v.Extra())
}

type looseToolsCapabilityAlias ToolsCapability

// UnmarshalJSON decodes ToolsCapability and keeps the keys it does not declare in Extra.
func (v *ToolsCapability) UnmarshalJSON(data []byte) error {
	var a looseToolsCapabilityAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = ToolsCapability(a)
	v.extraJSON = looseExtraRaw(data, a)
	return nil
}

// MarshalJSON encodes ToolsCapability followed by its Extra keys.
func (v ToolsCapability) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseToolsCapabilityAlias(v), v.Extra())
}

type looseRootsCapabilityAlias RootsCapability

// UnmarshalJSON decodes RootsCapability and keeps the keys it does not declare in Extra.
func (v *RootsCapability) UnmarshalJSON(data []byte) error {
	var a looseRootsCapabilityAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*v = RootsCapability(a)
	v.extraJSON = looseExtraRaw(data, a)
	return nil
}

// MarshalJSON encodes RootsCapability followed by its Extra keys.
func (v RootsCapability) MarshalJSON() ([]byte, error) {
	return marshalLoose(looseRootsCapabilityAlias(v), v.Extra())
}

// Extra returns the keys MCPPromptArgument does not declare (TS looseObject passthrough).
func (v MCPPromptArgument) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }

// Extra returns the keys ServerInfo does not declare (TS looseObject passthrough).
func (v ServerInfo) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }

// Extra returns the keys ClientInfo does not declare (TS looseObject passthrough).
func (v ClientInfo) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }

// Extra returns the keys EventsCapability does not declare (TS looseObject passthrough).
func (v EventsCapability) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }

// Extra returns the keys CompletionsCapability does not declare (TS looseObject passthrough).
func (v CompletionsCapability) Extra() map[string]interface{} {
	return decodeLooseExtraJSON(v.extraJSON)
}

// Extra returns the keys SamplingCapability does not declare (TS looseObject passthrough).
func (v SamplingCapability) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }

// Extra returns the keys LoggingCapability does not declare (TS looseObject passthrough).
func (v LoggingCapability) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }

// Extra returns the keys PromptsCapability does not declare (TS looseObject passthrough).
func (v PromptsCapability) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }

// Extra returns the keys ResourcesCapability does not declare (TS looseObject passthrough).
func (v ResourcesCapability) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }

// Extra returns the keys ToolsCapability does not declare (TS looseObject passthrough).
func (v ToolsCapability) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }

// Extra returns the keys RootsCapability does not declare (TS looseObject passthrough).
func (v RootsCapability) Extra() map[string]interface{} { return decodeLooseExtraJSON(v.extraJSON) }
