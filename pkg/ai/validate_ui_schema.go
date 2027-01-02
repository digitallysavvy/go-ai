package ai

import (
	"fmt"
	"sort"
	"strings"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Structural validation of UI messages (TS uiMessagesSchema in
// validate-ui-messages.ts). The TS schema is built from zod objects, which
// report every failing field with the path of the failing leaf, and from
// arrays that stop at the first invalid element (arrayUntilFirstInvalidElement)
// and report every issue of that element. This file mirrors both rules with one
// mechanism: a part, citation, approval or message is a list of field specs
// (uiField); uiObjectIssues runs every spec in schema order and collects every
// issue under the leaf path, and uiArrayUntilFirstInvalid stops at the first
// element with issues.

// uiSchemaIssue is one validation issue. path is the leaf path in the
// messages value: "[1].parts[0].citations[0].source.id". An empty path is the
// messages value itself.
type uiSchemaIssue struct {
	path    string
	message string
}

func (i uiSchemaIssue) String() string {
	if i.path == "" {
		return i.message
	}
	return fmt.Sprintf("%s: %s", i.path, i.message)
}

// uiIssues is an ordered issue list.
type uiIssues []uiSchemaIssue

func (l *uiIssues) add(path, msg string) { *l = append(*l, uiSchemaIssue{path: path, message: msg}) }

// merge appends sub with prefix put in front of every issue path.
func (l *uiIssues) merge(prefix string, sub uiIssues) {
	for _, issue := range sub {
		*l = append(*l, uiSchemaIssue{path: uiJoinPath(prefix, issue.path), message: issue.message})
	}
}

func (l uiIssues) String() string {
	lines := make([]string, len(l))
	for i, issue := range l {
		lines[i] = issue.String()
	}
	return strings.Join(lines, "\n")
}

// uiJoinPath appends the relative path rel to prefix: "a" + "b" is "a.b",
// "a" + "[0]" is "a[0]".
func uiJoinPath(prefix, rel string) string {
	switch {
	case prefix == "":
		return rel
	case rel == "":
		return prefix
	case rel[0] == '[':
		return prefix + rel
	}
	return prefix + "." + rel
}

// uiTrailPath joins path segments (object keys and "[i]" indices).
func uiTrailPath(trail []string) string {
	var b strings.Builder
	for _, seg := range trail {
		if b.Len() > 0 && !strings.HasPrefix(seg, "[") {
			b.WriteByte('.')
		}
		b.WriteString(seg)
	}
	return b.String()
}

func validateUIMessagesStructure(raw interface{}) error {
	issues := uiMessagesStructureIssues(raw)
	if len(issues) == 0 {
		return nil
	}
	return providererrors.NewValidationErrorWithContext(raw, issues.String(), fmt.Errorf("%s", issues.String()), &providererrors.ValidationContext{})
}

// uiMessagesStructureIssues validates the whole messages value: a non-empty
// array whose elements are validated in order, stopping at the first invalid
// message.
func uiMessagesStructureIssues(raw interface{}) uiIssues {
	messages, ok := raw.([]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected array, received " + uiReceivedType(raw)}}
	}
	if issues := uiArrayUntilFirstInvalid(messages, uiMessageIssues); len(issues) > 0 {
		return issues
	}
	if len(messages) == 0 {
		return uiIssues{{message: "Messages array must not be empty"}}
	}
	return nil
}

// uiArrayUntilFirstInvalid validates the elements in order and returns the
// issues of the first invalid element, with the element index in their path.
func uiArrayUntilFirstInvalid(elements []interface{}, validate func(element interface{}) uiIssues) uiIssues {
	for i, element := range elements {
		if issues := validate(element); len(issues) > 0 {
			var out uiIssues
			out.merge(fmt.Sprintf("[%d]", i), issues)
			return out
		}
	}
	return nil
}

func uiMessageIssues(raw interface{}) uiIssues {
	message, ok := raw.(map[string]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected object, received " + uiReceivedType(raw)}}
	}
	issues := uiObjectIssues(message, []uiField{
		{key: "id", kind: uiString},
		{key: "role", kind: uiEnum, enum: []string{"system", "user", "assistant"}},
		{key: "metadata", kind: uiOptUnknown},
		{key: "parts", kind: uiCustom, custom: uiPartsIssues},
	})
	if len(issues) == 0 {
		// TS .check(): a message that is not from the assistant needs a part.
		// A check does not run after an issue of the object itself.
		if role, _ := message["role"].(string); role != "assistant" {
			if parts, _ := message["parts"].([]interface{}); len(parts) == 0 {
				issues.add("parts", "Message must contain at least one part")
			}
		}
	}
	return issues
}

func uiPartsIssues(v interface{}, exists bool) uiIssues {
	parts, ok := v.([]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected array, received " + uiReceived(v, exists)}}
	}
	return uiArrayUntilFirstInvalid(parts, uiPartIssues)
}

type uiFieldKind int

const (
	uiString       uiFieldKind = iota // required string
	uiOptString                       // optional string
	uiOptBool                         // optional boolean
	uiEnum                            // required string from enum
	uiOptEnum                         // optional string from enum
	uiUnknown                         // z.unknown(): the key must be present
	uiOptUnknown                      // z.optional(z.unknown())
	uiNever                           // z.optional(z.never()): the key must be absent
	uiProviderMeta                    // optional record of records of JSON values
	uiToolMeta                        // optional record of JSON values
	uiStringMap                       // optional record of strings
	uiOptNonNegInt                    // optional non-negative integer
	uiCustom                          // custom(value, present) issues
)

// uiField is one key of a TS z.object shape.
type uiField struct {
	key    string
	kind   uiFieldKind
	enum   []string
	custom func(v interface{}, exists bool) uiIssues
}

// uiObjectIssues runs every field spec in order and returns all issues.
func uiObjectIssues(obj map[string]interface{}, fields []uiField) uiIssues {
	var issues uiIssues
	for _, f := range fields {
		v, exists := obj[f.key]
		switch f.kind {
		case uiString:
			if _, ok := v.(string); !ok {
				issues.add(f.key, "Invalid input: expected string, received "+uiReceived(v, exists))
			}
		case uiOptString:
			if _, ok := v.(string); exists && !ok {
				issues.add(f.key, "Invalid input: expected string, received "+uiReceived(v, exists))
			}
		case uiOptBool:
			if _, ok := v.(bool); exists && !ok {
				issues.add(f.key, "Invalid input: expected boolean, received "+uiReceived(v, exists))
			}
		case uiEnum, uiOptEnum:
			if !exists && f.kind == uiOptEnum {
				break
			}
			s, _ := v.(string)
			if !uiContains(f.enum, s) || !isString(v) {
				issues.add(f.key, `Invalid option: expected one of "`+strings.Join(f.enum, `"|"`)+`"`)
			}
		case uiUnknown:
			if !exists {
				issues.add(f.key, "Invalid input: expected nonoptional, received undefined")
				break
			}
			issues.merge(f.key, uiNonFiniteIssues(v))
		case uiOptUnknown:
			if exists {
				issues.merge(f.key, uiNonFiniteIssues(v))
			}
		case uiNever:
			if exists {
				issues.add(f.key, "Invalid input: expected never, received "+uiReceivedType(v))
			}
		case uiProviderMeta, uiToolMeta:
			if exists {
				check := uiRecordOfJSONIssues
				if f.kind == uiProviderMeta {
					check = uiProviderMetadataIssues
				}
				fieldIssues, normalized := check(v)
				issues.merge(f.key, fieldIssues)
				if len(fieldIssues) == 0 {
					// The validated messages hold the normalized value (TS
					// jsonValueSchema returns it). obj is part of the tree
					// uiMessagesToJSONValue built, never the caller's value.
					obj[f.key] = normalized
				}
			}
		case uiStringMap:
			if exists {
				issues.merge(f.key, uiStringMapIssues(v))
			}
		case uiOptNonNegInt:
			if exists {
				issues.merge(f.key, uiNonNegIntIssues(v))
			}
		case uiCustom:
			issues.merge(f.key, f.custom(v, exists))
		}
	}
	return issues
}

func isString(v interface{}) bool { _, ok := v.(string); return ok }

func uiContains(set []string, s string) bool {
	for _, e := range set {
		if e == s {
			return true
		}
	}
	return false
}

// uiReceived is zod's "received" word for a value that may be absent.
func uiReceived(v interface{}, exists bool) string {
	if !exists {
		return "undefined"
	}
	return uiReceivedType(v)
}

// uiNonFiniteValue stands for a JSON number that is not a finite float64
// (1e999, which TS reads as Infinity) in the decoded messages. It marshals as
// null, like JSON.stringify writes Infinity.
type uiNonFiniteValue struct{}

func (uiNonFiniteValue) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

// uiNonFiniteIssues reports the first invalid JSON value in v, if any, with
// the path of that value (TS normalizeJsonValue). It is used for every place
// that holds a JSON value: provider and tool metadata (validated by TS) and
// the z.unknown() values (input, output, data, metadata, ...), which TS
// accepts as they are but Go cannot carry as a UIMessage field.
func uiNonFiniteIssues(v interface{}) uiIssues {
	var trail []string
	if uiFindNonFinite(v, &trail, false) {
		return uiIssues{{path: uiTrailPath(trail), message: uiInvalidJSONValueMessage}}
	}
	return nil
}

// uiJSONValueIssues is TS jsonValueSchema (normalizeJsonValue): the first
// invalid JSON value with its path. The value of an own __proto__ key is not
// looked at, because normalizeJsonValue removes the key (uiStripProtoKeys).
func uiJSONValueIssues(v interface{}) uiIssues {
	var trail []string
	if uiFindNonFinite(v, &trail, true) {
		return uiIssues{{path: uiTrailPath(trail), message: uiInvalidJSONValueMessage}}
	}
	return nil
}

// uiStripProtoKeys is the other half of TS normalizeJsonValue: own __proto__
// keys are removed at every depth. Only the objects that hold such a key and
// the arrays and objects that contain them are copied; v itself is never
// changed.
func uiStripProtoKeys(v interface{}) interface{} {
	out, _ := uiStripProto(v)
	return out
}

// uiStripProto returns the stripped value and whether it differs from v.
func uiStripProto(v interface{}) (interface{}, bool) {
	switch x := v.(type) {
	case map[string]interface{}:
		var copied map[string]interface{}
		for k, e := range x {
			var stripped interface{}
			if k != "__proto__" {
				var changed bool
				if stripped, changed = uiStripProto(e); !changed {
					continue
				}
			}
			if copied == nil {
				copied = make(map[string]interface{}, len(x))
				for ck, cv := range x {
					copied[ck] = cv
				}
			}
			if k == "__proto__" {
				delete(copied, k)
			} else {
				copied[k] = stripped
			}
		}
		if copied != nil {
			return copied, true
		}
	case []interface{}:
		var copied []interface{}
		for i, e := range x {
			if stripped, changed := uiStripProto(e); changed {
				if copied == nil {
					copied = append([]interface{}(nil), x...)
				}
				copied[i] = stripped
			}
		}
		if copied != nil {
			return copied, true
		}
	}
	return v, false
}

// uiFindNonFinite walks v in key order. When it finds a non-finite number it
// returns true and leaves the path of that number in trail. With skipProto
// the value of a __proto__ key is not walked (TS normalizeJsonValue).
func uiFindNonFinite(v interface{}, trail *[]string, skipProto bool) bool {
	switch x := v.(type) {
	case uiNonFiniteValue:
		return true
	case map[string]interface{}:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if skipProto && k == "__proto__" {
				continue
			}
			*trail = append(*trail, k)
			if uiFindNonFinite(x[k], trail, skipProto) {
				return true
			}
			*trail = (*trail)[:len(*trail)-1]
		}
	case []interface{}:
		for i, e := range x {
			*trail = append(*trail, fmt.Sprintf("[%d]", i))
			if uiFindNonFinite(e, trail, skipProto) {
				return true
			}
			*trail = (*trail)[:len(*trail)-1]
		}
	}
	return false
}

// uiRecordOfJSONIssues is TS toolMetadataSchema: the JSON value check first
// (one issue, path of the invalid value), then z.record(z.string(), JSON).
// It returns the normalized value (own __proto__ keys removed).
func uiRecordOfJSONIssues(v interface{}) (uiIssues, interface{}) {
	if issues := uiJSONValueIssues(v); len(issues) > 0 {
		return issues, v
	}
	v = uiStripProtoKeys(v)
	if _, ok := v.(map[string]interface{}); !ok {
		return uiIssues{{message: "Invalid input: expected record, received " + uiReceivedType(v)}}, v
	}
	return nil, v
}

// uiProviderMetadataIssues is TS providerMetadataSchema: the JSON value check
// first, then record(string, record(string, JSON)); every provider that is not
// a record is an issue. Go map order is random, TS reports in input order, so
// the providers are reported in key order.
func uiProviderMetadataIssues(v interface{}) (uiIssues, interface{}) {
	if issues := uiJSONValueIssues(v); len(issues) > 0 {
		return issues, v
	}
	v = uiStripProtoKeys(v)
	m, ok := v.(map[string]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected record, received " + uiReceivedType(v)}}, v
	}
	var issues uiIssues
	for _, provider := range uiSortedKeys(m) {
		if _, ok := m[provider].(map[string]interface{}); !ok {
			issues.add(provider, "Invalid input: expected record, received "+uiReceivedType(m[provider]))
		}
	}
	return issues, v
}

// uiStringMapIssues is z.record(z.string(), z.string()).
func uiStringMapIssues(v interface{}) uiIssues {
	m, ok := v.(map[string]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected record, received " + uiReceivedType(v)}}
	}
	var issues uiIssues
	for _, key := range uiSortedKeys(m) {
		if _, ok := m[key].(string); !ok {
			issues.add(key, "Invalid input: expected string, received "+uiReceivedType(m[key]))
		}
	}
	return issues
}

// uiNonNegIntIssues is z.number().check(z.int()).check(z.nonnegative()): both
// checks run, so a negative fraction has two issues.
func uiNonNegIntIssues(v interface{}) uiIssues {
	n, ok := v.(float64)
	if !ok {
		return uiIssues{{message: "Invalid input: expected number, received " + uiReceivedType(v)}}
	}
	var issues uiIssues
	if n != float64(int64(n)) {
		issues.add("", "Invalid input: expected int, received number")
	}
	if n < 0 {
		issues.add("", "Too small: expected number to be >=0")
	}
	return issues
}

func uiSortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// uiReceivedType is zod's "received" word for a decoded JSON value.
func uiReceivedType(v interface{}) string {
	switch v.(type) {
	case nil:
		return "null"
	case []interface{}:
		return "array"
	case map[string]interface{}:
		return "object"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, uiNonFiniteValue:
		return "number"
	}
	return "unknown"
}

// uiInvalidJSONValueMessage is the TS issue for an invalid JSON value in
// provider or tool metadata (11323f9894).
const uiInvalidJSONValueMessage = "Invalid JSON value. Expected null, a string, a finite number, a boolean, an array, or an object."

// uiPartTypeMessage and uiToolStateMessage are the TS selector issue texts
// (validate-ui-messages.ts, 11323f9894).
const (
	uiPartTypeMessage  = `Invalid UI message part type. Expected a known part type (for example "text" or "dynamic-tool") or a type starting with "data-" or "tool-".`
	uiToolStateMessage = `Invalid discriminator value. Expected 'input-streaming' | 'input-available' | 'approval-requested' | 'approval-responded' | 'output-available' | 'output-error' | 'output-denied'`
)

// steeringTypeMessage is the discriminator issue of a steering-message part's
// nested part with a missing or unknown type.
const steeringTypeMessage = "Invalid discriminator value. Expected 'text' | 'file'"

// uiPartIssues validates one part against the schema its type (and, for tool
// parts, its state) selects. A missing or unknown type, or an unknown tool
// state, is the selector's single issue on that key.
func uiPartIssues(raw interface{}) uiIssues {
	part, ok := raw.(map[string]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected object, received " + uiReceivedType(raw)}}
	}
	partType, _ := part["type"].(string)
	switch {
	case strings.HasPrefix(partType, "data-"):
		return uiObjectIssues(part, []uiField{
			{key: "id", kind: uiOptString},
			{key: "data", kind: uiUnknown},
		})
	case strings.HasPrefix(partType, "tool-"):
		return uiToolPartIssues(part, false)
	case partType == "dynamic-tool":
		return uiToolPartIssues(part, true)
	}
	fields, ok := uiStaticPartFields[partType]
	if !ok {
		return uiIssues{{path: "type", message: uiPartTypeMessage}}
	}
	return uiObjectIssues(part, fields)
}

var uiStaticPartFields = map[string][]uiField{
	"text": {
		{key: "text", kind: uiString},
		{key: "citations", kind: uiCustom, custom: uiCitationsIssues},
		{key: "state", kind: uiOptEnum, enum: []string{"streaming", "done"}},
		{key: "providerMetadata", kind: uiProviderMeta},
	},
	"reasoning": {
		{key: "id", kind: uiOptString},
		{key: "text", kind: uiString},
		{key: "state", kind: uiOptEnum, enum: []string{"streaming", "done"}},
		{key: "providerMetadata", kind: uiProviderMeta},
	},
	"custom": {
		{key: "kind", kind: uiString},
		{key: "providerMetadata", kind: uiProviderMeta},
	},
	"source-url": {
		{key: "sourceId", kind: uiString},
		{key: "url", kind: uiString},
		{key: "title", kind: uiOptString},
		{key: "providerMetadata", kind: uiProviderMeta},
	},
	"source-document": {
		{key: "sourceId", kind: uiString},
		{key: "mediaType", kind: uiString},
		{key: "title", kind: uiString},
		{key: "filename", kind: uiOptString},
		{key: "providerMetadata", kind: uiProviderMeta},
	},
	"file": {
		{key: "mediaType", kind: uiString},
		{key: "filename", kind: uiOptString},
		{key: "url", kind: uiString},
		{key: "providerReference", kind: uiStringMap},
		{key: "providerMetadata", kind: uiProviderMeta},
	},
	"reasoning-file": {
		{key: "mediaType", kind: uiString},
		{key: "url", kind: uiString},
		{key: "providerMetadata", kind: uiProviderMeta},
	},
	"steering-message": {
		{key: "id", kind: uiString},
		{key: "parts", kind: uiCustom, custom: uiSteeringPartsIssues},
	},
	"step-start": {},
}

// uiSteeringPartsIssues validates a steering-message part's parts: each a text
// part or a file part (a discriminated union on type).
func uiSteeringPartsIssues(v interface{}, exists bool) uiIssues {
	parts, ok := v.([]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected array, received " + uiReceived(v, exists)}}
	}
	return uiArrayUntilFirstInvalid(parts, func(raw interface{}) uiIssues {
		nested, ok := raw.(map[string]interface{})
		if !ok {
			return uiIssues{{message: "Invalid input: expected object, received " + uiReceivedType(raw)}}
		}
		switch nested["type"] {
		case "text":
			return uiObjectIssues(nested, []uiField{
				{key: "text", kind: uiString},
				{key: "providerMetadata", kind: uiProviderMeta},
			})
		case "file":
			return uiObjectIssues(nested, []uiField{
				{key: "mediaType", kind: uiString},
				{key: "filename", kind: uiOptString},
				{key: "url", kind: uiString},
				{key: "providerReference", kind: uiStringMap},
				{key: "providerMetadata", kind: uiProviderMeta},
			})
		}
		return uiIssues{{path: "type", message: steeringTypeMessage}}
	})
}

// uiCitationsIssues validates a text part's optional citations (TS
// createCitationSchema): the issues of the first invalid citation.
func uiCitationsIssues(v interface{}, exists bool) uiIssues {
	if !exists {
		return nil
	}
	citations, ok := v.([]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected array, received " + uiReceivedType(v)}}
	}
	return uiArrayUntilFirstInvalid(citations, func(raw interface{}) uiIssues {
		citation, ok := raw.(map[string]interface{})
		if !ok {
			return uiIssues{{message: "Invalid input: expected object, received " + uiReceivedType(raw)}}
		}
		return uiObjectIssues(citation, []uiField{
			{key: "source", kind: uiCustom, custom: uiCitationSourceIssues},
			{key: "startIndex", kind: uiOptNonNegInt},
			{key: "endIndex", kind: uiOptNonNegInt},
			{key: "citedText", kind: uiOptString},
		})
	})
}

func uiCitationSourceIssues(v interface{}, exists bool) uiIssues {
	source, ok := v.(map[string]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected object, received " + uiReceived(v, exists)}}
	}
	sourceType := func() uiField {
		return uiField{key: "type", kind: uiCustom, custom: func(v interface{}, _ bool) uiIssues {
			if v != "source" {
				return uiIssues{{message: `Invalid input: expected "source"`}}
			}
			return nil
		}}
	}
	switch source["sourceType"] {
	case "url":
		return uiObjectIssues(source, []uiField{
			sourceType(),
			{key: "id", kind: uiString},
			{key: "url", kind: uiString},
			{key: "title", kind: uiOptString},
			{key: "providerMetadata", kind: uiProviderMeta},
		})
	case "document":
		return uiObjectIssues(source, []uiField{
			sourceType(),
			{key: "id", kind: uiString},
			{key: "mediaType", kind: uiString},
			{key: "title", kind: uiString},
			{key: "filename", kind: uiOptString},
			{key: "providerMetadata", kind: uiProviderMeta},
		})
	}
	return uiIssues{{path: "sourceType", message: `Invalid option: expected one of "url"|"document"`}}
}

var uiToolStates = []string{
	string(ToolStateInputStreaming), string(ToolStateInputAvailable), string(ToolStateApprovalRequested),
	string(ToolStateApprovalResponded), string(ToolStateOutputAvailable), string(ToolStateOutputError), string(ToolStateOutputDenied),
}

// uiToolPartIssues validates a tool-* part or a dynamic-tool part: the state
// selects the schema (a discriminated union on state), then every field of that
// schema is checked in TS key order.
func uiToolPartIssues(part map[string]interface{}, dynamic bool) uiIssues {
	state, _ := part["state"].(string)
	if !uiContains(uiToolStates, state) {
		return uiIssues{{path: "state", message: uiToolStateMessage}}
	}
	var fields []uiField
	if dynamic {
		fields = append(fields,
			uiField{key: "dynamic", kind: uiCustom, custom: func(v interface{}, exists bool) uiIssues {
				// TS z.literal(false).optional(): a present null is rejected too.
				if exists && v != false {
					return uiIssues{{message: "Invalid input: expected false"}}
				}
				return nil
			}},
			uiField{key: "toolName", kind: uiString})
	}
	fields = append(fields,
		uiField{key: "toolCallId", kind: uiString},
		uiField{key: "title", kind: uiOptString},
		uiField{key: "toolMetadata", kind: uiToolMeta})
	pm := uiField{key: "providerExecuted", kind: uiOptBool}
	cpm := uiField{key: "callProviderMetadata", kind: uiProviderMeta}
	rpm := uiField{key: "resultProviderMetadata", kind: uiProviderMeta}
	input := uiField{key: "input", kind: uiUnknown}
	optInput := uiField{key: "input", kind: uiOptUnknown}
	noOutput := uiField{key: "output", kind: uiNever}
	noError := uiField{key: "errorText", kind: uiNever}
	noApproval := uiField{key: "approval", kind: uiNever}
	approval := func(kind string, optional bool) uiField {
		return uiField{key: "approval", kind: uiCustom, custom: func(v interface{}, exists bool) uiIssues {
			return uiApprovalIssues(v, exists, kind, optional)
		}}
	}
	switch ToolUIPartState(state) {
	case ToolStateInputStreaming:
		streaming := []uiField{optInput,
			{key: "rawInput", kind: uiOptString},
			{key: "inputEncoding", kind: uiOptEnum, enum: []string{"json", "text"}}}
		if dynamic {
			fields = append(fields, streaming...)
			fields = append(fields, pm, cpm)
		} else {
			fields = append(fields, pm, cpm)
			fields = append(fields, streaming...)
		}
		fields = append(fields, noOutput, noError, noApproval)
	case ToolStateInputAvailable:
		if dynamic {
			fields = append(fields, input, pm, noOutput, noError, cpm, noApproval)
		} else {
			fields = append(fields, pm, input, noOutput, noError, cpm, noApproval)
		}
	case ToolStateApprovalRequested, ToolStateApprovalResponded:
		kind := "requested"
		if ToolUIPartState(state) == ToolStateApprovalResponded {
			kind = "responded"
		}
		fields = append(fields, input, pm, noOutput, noError, cpm, approval(kind, false))
	case ToolStateOutputAvailable:
		output := uiField{key: "output", kind: uiUnknown}
		if dynamic {
			fields = append(fields, input, pm, output, noError, cpm, rpm, uiField{key: "preliminary", kind: uiOptBool}, approval("granted", true))
		} else {
			fields = append(fields, pm, input, output, noError, cpm, rpm, uiField{key: "preliminary", kind: uiOptBool}, approval("granted", true))
		}
	case ToolStateOutputError:
		rawInput := uiField{key: "rawInput", kind: uiOptUnknown}
		errText := uiField{key: "errorText", kind: uiString}
		if dynamic {
			fields = append(fields, optInput, rawInput, pm, noOutput, errText, cpm, rpm, approval("granted", true))
		} else {
			fields = append(fields, pm, optInput, rawInput, noOutput, errText, cpm, rpm, approval("granted", true))
		}
	case ToolStateOutputDenied:
		if dynamic {
			fields = append(fields, input, pm, noOutput, noError, cpm, approval("denied", false))
		} else {
			fields = append(fields, pm, input, noOutput, noError, cpm, approval("denied", false))
		}
	}
	return uiObjectIssues(part, fields)
}

// uiApprovalIssues validates the approval object of a tool part against the TS
// approval schemas: requested (no approved, no reason), responded (boolean
// approved), granted (approved: true) and denied (approved: false).
func uiApprovalIssues(v interface{}, exists bool, kind string, optional bool) uiIssues {
	if !exists && optional {
		return nil
	}
	approval, ok := v.(map[string]interface{})
	if !ok {
		return uiIssues{{message: "Invalid input: expected object, received " + uiReceived(v, exists)}}
	}
	approved := uiField{key: "approved", kind: uiNever}
	reason := uiField{key: "reason", kind: uiNever}
	if kind != "requested" {
		reason = uiField{key: "reason", kind: uiOptString}
		approved = uiField{key: "approved", kind: uiCustom, custom: func(v interface{}, exists bool) uiIssues {
			b, isBool := v.(bool)
			switch kind {
			case "granted":
				if !isBool || !b {
					return uiIssues{{message: "Invalid input: expected true"}}
				}
			case "denied":
				if !isBool || b {
					return uiIssues{{message: "Invalid input: expected false"}}
				}
			case "responded":
				if !isBool {
					return uiIssues{{message: "Invalid input: expected boolean, received " + uiReceived(v, exists)}}
				}
			default:
				// An approval kind this validator does not know accepts nothing.
				return uiIssues{{message: "Invalid input: unknown approval kind " + kind}}
			}
			return nil
		}}
	}
	return uiObjectIssues(approval, []uiField{
		{key: "id", kind: uiString},
		approved,
		{key: "descriptor", kind: uiOptUnknown},
		{key: "requestReason", kind: uiOptString},
		reason,
		{key: "isAutomatic", kind: uiOptBool},
		{key: "signature", kind: uiOptString},
		{key: "inputSchemaInput", kind: uiOptUnknown},
	})
}
