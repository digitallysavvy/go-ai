package telemetry

import (
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"reflect"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	toolutil "github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// languageModelToolDefinition is a tool as TS prepareTools hands it to the
// model (LanguageModelV4FunctionTool / LanguageModelV4ProviderTool), in the
// TS key order, for the telemetry attributes that JSON.stringify those
// prepared tools (legacy ai.prompt.tools, GenAI gen_ai.tool.definitions):
// function tools {type, name, inputSchema, description?, inputExamples?,
// providerOptions?, strict?}, provider tools {type, name, id, args}.
func languageModelToolDefinition(t types.Tool) *jsonorder.Object {
	def := jsonorder.New()
	if t.Type == types.ToolTypeProviderDefined {
		def.Set("type", types.ToolTypeProviderDefined)
		def.Set("name", t.Name)
		def.Set("id", t.ProviderID)
		if t.ProviderArgs != nil {
			def.Set("args", redactProviderToolArgs(t.ProviderID, t.ProviderArgs))
		} else {
			def.Set("args", map[string]interface{}{})
		}
		return def
	}
	def.Set("type", "function")
	def.Set("name", t.Name)
	// The schema as the model receives it (TS prepareTools
	// asSchema(inputSchema).jsonSchema): GenerateText and StreamText hand
	// resolved tools already; a direct caller's nil, typed-nil or zero schema
	// becomes the TS empty object schema here too.
	t = toolutil.ResolveToolSchemas([]types.Tool{t})[0]
	inputSchema, ok := toolDefinitionInputSchema(t)
	if !ok {
		// TS asSchema(undefined).jsonSchema, as the model receives it.
		empty := jsonorder.New()
		empty.Set("type", "object")
		empty.Set("properties", jsonorder.New())
		empty.Set("additionalProperties", false)
		inputSchema = empty
	}
	def.Set("inputSchema", inputSchema)
	// TS `description != null`: Go's v0.5.2 string field cannot tell an
	// empty description from an unset one, so "" is omitted (known
	// difference).
	if t.Description != "" {
		def.Set("description", t.Description)
	}
	// TS `inputExamples != null`: a non-nil empty slice is present and
	// written as [].
	if t.InputExamples != nil {
		examples := make([]map[string]interface{}, 0, len(t.InputExamples))
		for _, ex := range t.InputExamples {
			examples = append(examples, map[string]interface{}{"input": ex.Input})
		}
		def.Set("inputExamples", examples)
	}
	if t.ProviderOptions != nil {
		def.Set("providerOptions", t.ProviderOptions)
	}
	if t.Strict != nil {
		def.Set("strict", *t.Strict)
	}
	return def
}

// harnessToolDefinition is a harness tool spec as TS turn telemetry builds
// its languageModelTools: {type: 'function', name, description?,
// inputSchema?}, with no inputSchema for a tool without one.
func harnessToolDefinition(t types.Tool) *jsonorder.Object {
	def := jsonorder.New()
	def.Set("type", "function")
	def.Set("name", t.Name)
	if t.Description != "" {
		def.Set("description", t.Description)
	}
	if inputSchema, ok := toolDefinitionInputSchema(t); ok {
		def.Set("inputSchema", inputSchema)
	}
	return def
}

// isHarnessProvider reports the provider name a harness turn reports
// (`harness:<id>`, TS turn telemetry).
func isHarnessProvider(provider string) bool {
	return strings.HasPrefix(provider, "harness:")
}

// toolDefinitionInputSchema is a tool's JSON Schema as TS
// asSchema(inputSchema).jsonSchema gives it: a schema with a key order (a
// struct schema, an *schema.OrderedSchema, an MCP schema map with its
// ParameterKeyOrder) as an *schema.OrderedSchema that marshals in that order,
// any other schema as its JSON Schema map, other values as given. ok is false
// when the tool has no schema (nil, a typed nil or a schema without a
// validator).
func toolDefinitionInputSchema(t types.Tool) (interface{}, bool) {
	if schema.IsNoneValue(t.Parameters) {
		return nil, false
	}
	if ordered, ok := schema.OrderedToolParameters(t.Parameters, t.ParameterKeyOrder); ok {
		return ordered, true
	}
	if ordered, ok := schema.OrderedParameters(t.Parameters); ok {
		return ordered, true
	}
	switch p := t.Parameters.(type) {
	case nil:
		return nil, false
	case *schema.OrderedSchema:
		return p, p != nil
	case map[string]interface{}:
		return p, p != nil
	case schema.Schema:
		m, ok := schema.ParametersMap(p)
		return m, ok
	case schema.Validator:
		if isNilValue(p) {
			return nil, false
		}
		m := p.JSONSchema()
		return m, m != nil
	}
	if m, ok := schema.ParametersMap(t.Parameters); ok {
		return m, true
	}
	if isNilValue(t.Parameters) {
		return nil, false
	}
	return t.Parameters, true
}

// isNilValue reports a nil interface or one holding a nil pointer, map,
// slice, func, chan or interface.
func isNilValue(v interface{}) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

func copyRecord(m map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// asToolRecord gives v as a JSON object (TS isRecord: non-null, an object,
// not an array). Values that are not a map[string]interface{} (typed maps,
// structs, pointers) are read through their JSON form, so a credential in
// any Go shape is found.
func asToolRecord(v interface{}) (map[string]interface{}, bool) {
	m, ok, _ := asToolRecordChecked(v)
	return m, ok
}

// asToolRecordChecked is asToolRecord that also reports failed: v is a struct,
// map or pointer that could not be read through its JSON form (a marshaler that
// fails or panics, a value that contains itself). A redaction step that cannot
// read a value must not pass it on as it is: the caller replaces it.
func asToolRecordChecked(v interface{}) (rec map[string]interface{}, ok, failed bool) {
	switch m := v.(type) {
	case nil:
		return nil, false, false
	case map[string]interface{}:
		return m, m != nil, false
	case map[string]string:
		if m == nil {
			return nil, false, false
		}
		out := make(map[string]interface{}, len(m))
		for k, s := range m {
			out[k] = s
		}
		return out, true, false
	}
	if isNilValue(v) {
		return nil, false, false
	}
	var out interface{}
	if b, err := jsonstr.StdMarshalOmittingUnsupported(v); err != nil || json.Unmarshal(b, &out) != nil {
		return nil, false, true
	}
	rec, ok = out.(map[string]interface{})
	return rec, ok, false
}

// asToolList gives v as a JSON array (TS Array.isArray).
func asToolList(v interface{}) ([]interface{}, bool) {
	switch l := v.(type) {
	case nil:
		return nil, false
	case []interface{}:
		return l, l != nil
	}
	rv := reflect.ValueOf(v)
	// A list behind pointers or interfaces is a list; an endless chain is not
	// followed.
	for i := 0; (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface) && i < maxBodyIndirections; i++ {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}
	if list, isList, _ := marshalerList(rv); isList {
		return list, true
	}
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	if rv.Kind() == reflect.Slice && rv.IsNil() {
		return nil, false
	}
	out := make([]interface{}, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

// listBeyondIndirections reports whether v is behind more pointers or
// interfaces than asToolList follows (maxBodyIndirections): what is below
// cannot be read, so the caller replaces v.
func listBeyondIndirections(v interface{}) bool {
	rv := reflect.ValueOf(v)
	for i := 0; rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface; i++ {
		if rv.IsNil() {
			return false
		}
		if i >= maxBodyIndirections {
			return true
		}
		rv = rv.Elem()
	}
	// A marshaler (json.RawMessage included) that cannot be read is replaced too.
	_, isMarshaler, failed := marshalerList(rv)
	return isMarshaler && failed
}

var jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()

// marshalerList reads a value that writes its own JSON (json.RawMessage, a
// type with MarshalJSON) as a JSON array. isMarshaler is false for any other
// value; failed is true when the marshaler errors or panics, or its text does
// not decode.
func marshalerList(rv reflect.Value) (list []interface{}, isMarshaler, failed bool) {
	if !rv.IsValid() || !rv.CanInterface() {
		return nil, false, false
	}
	t := rv.Type()
	if !t.Implements(jsonMarshalerType) && (!rv.CanAddr() || !reflect.PointerTo(t).Implements(jsonMarshalerType)) {
		return nil, false, false
	}
	if (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Map) && rv.IsNil() {
		return nil, false, false
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(rv.Interface())
	if err != nil {
		return nil, true, true
	}
	var out interface{}
	if json.Unmarshal(b, &out) != nil {
		return nil, true, true
	}
	list, isList := out.([]interface{})
	return list, isList, false
}
