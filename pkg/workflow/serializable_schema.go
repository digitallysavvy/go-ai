package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// MarshalSchema converts any JSON-serializable schema into a map.
func MarshalSchema(schema interface{}) (map[string]interface{}, error) {
	return marshalSchema(schema, true)
}

// marshalSchema is MarshalSchema; checkCycle false skips the cycle search (the
// input validator runs on every tool call, and a cyclic schema ends in the
// same error from json.Marshal, only slower).
func marshalSchema(schema interface{}, checkCycle bool) (map[string]interface{}, error) {
	if schema == nil {
		return nil, nil
	}
	// A schema that contains itself costs json.Marshal about 250 ms before its
	// own detector (1000 levels) gives up: find the cycle first and return the
	// error json.Marshal ends with.
	// cycleViaType walks every exported field; encoding/json does not (a
	// `json:"-"` back pointer, a type with its own MarshalJSON). Only a value
	// that cycleguard's encoding/json view finds cyclic is searched for the
	// type to name, so a schema json.Marshal writes is never called a cycle.
	if checkCycle && errwalk.Is(cycleguard.Check(schema), cycleguard.ErrCycle) {
		if via := cycleViaType(reflect.ValueOf(schema), cycleguard.New()); via != "" {
			return nil, &json.UnsupportedValueError{Value: reflect.ValueOf(schema), Str: "encountered a cycle via " + via}
		}
	}
	data, panicked, err := marshalCatching(schema)
	if panicked {
		return nil, fmt.Errorf("schema is not serializable: MarshalJSON or MarshalText panicked at %s", marshalPanicPath(schema, "schema", 0))
	}
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// cycleViaType returns the type of the first map, slice or pointer found to
// contain itself ("" when none is seen): the type json.Marshal names in
// "encountered a cycle via T".
func cycleViaType(rv reflect.Value, path *cycleguard.Path) string {
	if !rv.IsValid() {
		return ""
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return ""
		}
		return cycleViaType(rv.Elem(), path)
	case reflect.Map, reflect.Slice, reflect.Pointer:
		ref, err := path.EnterValue(rv)
		if err != nil {
			if errwalk.Is(err, cycleguard.ErrCycle) {
				return rv.Type().String()
			}
			return ""
		}
		defer path.Leave(ref)
		switch rv.Kind() {
		case reflect.Map:
			it := rv.MapRange()
			for it.Next() {
				if t := cycleViaType(it.Value(), path); t != "" {
					return t
				}
			}
		case reflect.Slice:
			for i := 0; i < rv.Len(); i++ {
				if t := cycleViaType(rv.Index(i), path); t != "" {
					return t
				}
			}
		default:
			return cycleViaType(rv.Elem(), path)
		}
	case reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			if t := cycleViaType(rv.Index(i), path); t != "" {
				return t
			}
		}
	case reflect.Struct:
		for i := 0; i < rv.NumField(); i++ {
			if rv.Type().Field(i).IsExported() {
				if t := cycleViaType(rv.Field(i), path); t != "" {
					return t
				}
			}
		}
	}
	return ""
}

// UnmarshalSchema reconstructs schema as generic JSON value.
func UnmarshalSchema(data map[string]interface{}) (interface{}, error) {
	if data == nil {
		return nil, nil
	}
	raw, err := jsonstr.StdMarshalRecovering(data)
	if err != nil {
		return nil, err
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SerializableToolDef is the JSON-safe representation of a workflow tool.
// Function fields such as Execute, approval predicates, and result mappers are
// intentionally omitted because workflow state must cross process boundaries.
type SerializableToolDef struct {
	Name                    string                   `json:"name"`
	Description             string                   `json:"description,omitempty"`
	Title                   string                   `json:"title,omitempty"`
	Parameters              map[string]interface{}   `json:"parameters,omitempty"`
	InputSchema             map[string]interface{}   `json:"inputSchema,omitempty"`
	Type                    string                   `json:"type,omitempty"`
	ID                      string                   `json:"id,omitempty"`
	Args                    map[string]interface{}   `json:"args,omitempty"`
	Strict                  *bool                    `json:"strict,omitempty"`
	ProviderExecuted        bool                     `json:"providerExecuted,omitempty"`
	IsProviderExecuted      bool                     `json:"isProviderExecuted,omitempty"`
	SupportsDeferredResults bool                     `json:"supportsDeferredResults,omitempty"`
	InputExamples           []types.ToolInputExample `json:"inputExamples,omitzero"`
	ProviderMetadata        map[string]interface{}   `json:"providerMetadata,omitempty"`
	// HasOwnValidator records that the original input schema validates (and
	// possibly normalizes) input with its own runtime validator, not just JSON
	// Schema. ValidateSerializableToolInput defers to that original validator
	// instead of re-validating the lossy JSON Schema copy (TS #22397).
	HasOwnValidator bool `json:"hasOwnValidator,omitempty"`

	// Metadata, ProviderOptions and the HasOnInput* flags mirror the TS
	// SerializableToolDef fields of the same names. Callbacks themselves never
	// cross the boundary; the flags tell the receiver that the original tool
	// has them.
	Metadata        map[string]interface{} `json:"metadata,omitempty"`
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
	HasOnInputStart bool                   `json:"hasOnInputStart,omitempty"`
	HasOnInputDelta bool                   `json:"hasOnInputDelta,omitempty"`
	HasOnInputAvail bool                   `json:"hasOnInputAvailable,omitempty"`

	// parametersHint and inputSchemaHint hold the key order of the schema the
	// definition was made from (or decoded from), which the map fields cannot
	// keep. They survive MarshalJSON/UnmarshalJSON and ResolveSerializableTools,
	// so an MCP tool's schema keeps the server's key order across a durable
	// boundary, like TS (JSON text keeps its order).
	parametersHint  interface{}
	inputSchemaHint interface{}
}

// serializableToolDefJSON has the fields of SerializableToolDef and no methods,
// so MarshalJSON and UnmarshalJSON can reuse the struct's own encoding.
type serializableToolDefJSON SerializableToolDef

// MarshalJSON writes the definition with its schemas in their source key order.
func (d SerializableToolDef) MarshalJSON() ([]byte, error) {
	if d.parametersHint == nil && d.inputSchemaHint == nil {
		return jsonstr.StdMarshal(serializableToolDefJSON(d))
	}
	aux := struct {
		serializableToolDefJSON
		Parameters  json.RawMessage `json:"parameters,omitempty"`
		InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	}{serializableToolDefJSON: serializableToolDefJSON(d)}
	var err error
	if aux.Parameters, err = marshalOrdered(d.Parameters, d.parametersHint); err != nil {
		return nil, err
	}
	if aux.InputSchema, err = marshalOrdered(d.InputSchema, d.inputSchemaHint); err != nil {
		return nil, err
	}
	return jsonstr.StdMarshal(aux)
}

func marshalOrdered(m map[string]interface{}, hint interface{}) (json.RawMessage, error) {
	if m == nil {
		return nil, nil
	}
	if hint == nil {
		return jsonstr.StdMarshalRecovering(m)
	}
	return jsonorder.Hinted{V: m, Hint: hint}.MarshalJSON()
}

// UnmarshalJSON reads the definition and remembers the key order of its
// schemas.
func (d *SerializableToolDef) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, (*serializableToolDefJSON)(d)); err != nil {
		return err
	}
	var raw struct {
		Parameters  json.RawMessage `json:"parameters"`
		InputSchema json.RawMessage `json:"inputSchema"`
	}
	d.parametersHint, d.inputSchemaHint = nil, nil
	if json.Unmarshal(data, &raw) == nil {
		d.parametersHint = parseOrderHint(raw.Parameters)
		d.inputSchemaHint = parseOrderHint(raw.InputSchema)
	}
	return nil
}

func parseOrderHint(raw []byte) interface{} {
	if len(raw) == 0 {
		return nil
	}
	if v, ok := jsonorder.Parse(raw); ok {
		if o, isObj := v.(*jsonorder.Object); isObj {
			return o
		}
	}
	return nil
}

// toolParametersHint is the key order of a tool's Parameters when it carries
// one (jsonorder.Hinted from an MCP server, or an *schema.OrderedSchema).
func toolParametersHint(tool types.Tool) interface{} {
	if schema.IsNoneValue(tool.Parameters) {
		return parseOrderHint(nil)
	}
	if o, ok := tool.ParameterKeyOrder.(*jsonorder.Object); ok && o != nil {
		if _, isMap := tool.Parameters.(map[string]interface{}); isMap {
			return o
		}
	}
	if ordered, ok := schema.OrderedParameters(tool.Parameters); ok {
		// A struct schema: its properties in field order, like the TS zod
		// object's key order.
		if raw, err := ordered.MarshalJSON(); err == nil {
			return parseOrderHint(raw)
		}
	}
	var raw []byte
	switch p := tool.Parameters.(type) {
	case jsonorder.Hinted:
		raw, _ = p.MarshalJSON() //nolint:errcheck // no hint on failure
	case *jsonorder.Hinted:
		if p != nil {
			raw, _ = p.MarshalJSON() //nolint:errcheck // no hint on failure
		}
	case *schema.OrderedSchema:
		if p != nil {
			raw, _ = p.MarshalJSON() //nolint:errcheck // no hint on failure
		}
	}
	return parseOrderHint(raw)
}

// SerializeToolSetOptions configures SerializeToolSetWithOptions (TS
// serializeToolSet's second argument).
type SerializeToolSetOptions struct {
	// ToolsContext holds the per-tool context values keyed by tool name. A
	// tool's DescriptionFunc receives its entry.
	ToolsContext map[string]interface{}
	// ExperimentalSandbox is passed to each tool's DescriptionFunc.
	ExperimentalSandbox interface{}
}

// SerializeToolSet converts tools to a JSON-safe map keyed by tool name. A
// tool's DescriptionFunc is resolved with no tools context and no sandbox;
// use SerializeToolSetWithOptions to supply them.
func SerializeToolSet(tools []types.Tool) (map[string]SerializableToolDef, error) {
	return SerializeToolSetWithOptions(context.Background(), tools, SerializeToolSetOptions{})
}

// SerializeToolSetWithOptions converts tools to a JSON-safe map keyed by tool
// name, resolving each DescriptionFunc with the tool's ToolsContext entry and
// the sandbox, as TS serializeToolSet(tools, {toolsContext,
// experimental_sandbox}) resolves a function description.
func SerializeToolSetWithOptions(ctx context.Context, tools []types.Tool, opts SerializeToolSetOptions) (map[string]SerializableToolDef, error) {
	if len(tools) == 0 {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	out := make(map[string]SerializableToolDef, len(tools))
	for _, tool := range tools {
		params, hasOwnValidator, err := serializeToolParameters(tool.Parameters)
		if err != nil {
			return nil, err
		}
		hint := toolParametersHint(tool)
		description := tool.Description
		if tool.DescriptionFunc != nil {
			var toolContext interface{}
			if opts.ToolsContext != nil {
				toolContext = opts.ToolsContext[tool.Name]
			}
			description = tool.DescriptionFunc(ctx, types.ToolDescriptionOptions{
				Context:             toolContext,
				ExperimentalSandbox: opts.ExperimentalSandbox,
			})
		}
		def := SerializableToolDef{
			Name:                    tool.Name,
			Description:             description,
			Title:                   tool.Title,
			Parameters:              params,
			InputSchema:             params,
			Strict:                  tool.Strict,
			ProviderExecuted:        tool.ProviderExecuted,
			IsProviderExecuted:      tool.ProviderExecuted,
			SupportsDeferredResults: tool.SupportsDeferredResults,
			InputExamples:           tool.InputExamples,
			ProviderMetadata:        tool.ProviderMetadata,
			HasOwnValidator:         hasOwnValidator,
			parametersHint:          hint,
			inputSchemaHint:         hint,
		}
		if tool.ProviderExecuted {
			def.Type = "provider"
		}
		def.Metadata = tool.Metadata
		def.HasOnInputStart = tool.OnInputStart != nil
		def.HasOnInputDelta = tool.OnInputDelta != nil
		def.HasOnInputAvail = tool.OnInputAvailable != nil
		providerOptions, err := MarshalSchema(tool.ProviderOptions)
		if err != nil {
			providerOptions = nil
		}
		def.ProviderOptions = providerOptions
		switch tool.Type {
		case "dynamic":
			def.Type = "dynamic"
		case "provider":
			// Keep the provider tool identity so the receiver can tell it is
			// a provider-defined tool (TS: type, id, args).
			def.Type = "provider"
			def.ID = tool.ProviderID
			def.Args = tool.ProviderArgs
		default:
			// Before ProviderOptions had its own field it travelled in Args.
			def.Args = providerOptions
			if id, ok := providerOptions["id"].(string); ok {
				def.ID = id
			}
			if typ, ok := providerOptions["type"].(string); ok {
				def.Type = typ
			}
		}
		out[tool.Name] = def
	}
	return out, nil
}

// serializeToolParameters converts a tool's Parameters to a JSON Schema map.
// A schema.Schema (or a bare schema.Validator, which the agent loop also
// accepts as a tool schema) contributes its validator's JSON Schema, and
// reports hasOwnValidator when that validator is anything other than a plain
// JSON Schema validator (for example a struct-based validator), as TS sets
// hasOwnValidator when asSchema(inputSchema).validate exists. A schema value
// that is no schema (a typed nil, or a zero value without a validator) is no
// input schema and serializes as TS asSchema(undefined) (noInputSchema).
func serializeToolParameters(parameters interface{}) (map[string]interface{}, bool, error) {
	if schema.IsNoneValue(parameters) {
		return noInputSchema(), false, nil
	}
	switch s := parameters.(type) {
	case *schema.OrderedSchema:
		if s == nil {
			return noInputSchema(), false, nil
		}
		// Plain JSON Schema that only keeps its key order: no own validator.
		params, err := MarshalSchema(s)
		return params, false, err
	case schema.Schema:
		if isNilSchemaValue(s) {
			return noInputSchema(), false, nil
		}
		return serializeValidatorSchema(s.Validator())
	case schema.Validator:
		return serializeValidatorSchema(s)
	}
	params, err := MarshalSchema(parameters)
	return params, false, err
}

// noInputSchema is the schema TS serializes for a tool without an input
// schema (asSchema(undefined)).
func noInputSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}, "additionalProperties": false}
}

// serializeValidatorSchema is serializeToolParameters for a validator.
func serializeValidatorSchema(v schema.Validator) (map[string]interface{}, bool, error) {
	if isNilSchemaValue(v) {
		return noInputSchema(), false, nil
	}
	params, err := MarshalSchema(v.JSONSchema())
	_, plainJSON := v.(*schema.JSONSchemaValidator)
	return params, !plainJSON, err
}

// isNilSchemaValue reports a nil interface or one holding a nil pointer.
func isNilSchemaValue(v interface{}) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

// ResolveSerializableTools reconstructs non-executable tool descriptors from
// serialized definitions. Callers can attach Execute functions by name after
// deserialization.
func ResolveSerializableTools(defs map[string]SerializableToolDef) []types.Tool {
	if len(defs) == 0 {
		return nil
	}
	// A Go map has no order; TS keeps the record's insertion order. Sorting by
	// key gives a stable tool order (it is part of the request, so it keeps
	// prompt caches warm), like orderedTools does for a ToolSet.
	names := make([]string, 0, len(defs))
	for name := range defs {
		names = append(names, name)
	}
	sort.Strings(names)
	tools := make([]types.Tool, 0, len(defs))
	for _, name := range names {
		def := defs[name]
		toolName := def.Name
		if toolName == "" {
			toolName = name
		}
		params := def.Parameters
		hint := def.parametersHint
		if params == nil {
			params = def.InputSchema
			hint = def.inputSchemaHint
		}
		// Parameters stays a plain map (as in v0.5.2); the key order rides
		// in ParameterKeyOrder.
		var parameters interface{} = params
		var keyOrder interface{}
		if hint != nil && params != nil {
			keyOrder = hint
		}
		providerOptions := def.ProviderOptions
		resolved := types.Tool{
			Name:              toolName,
			Description:       def.Description,
			Title:             def.Title,
			Parameters:        parameters,
			ParameterKeyOrder: keyOrder,
			Strict:            def.Strict,
			// TS resolve: only isProviderExecuted makes a tool provider-executed
			// (a client-executed provider tool keeps type "provider"), and
			// supportsDeferredResults is kept only for a provider-executed one.
			ProviderExecuted:        def.ProviderExecuted || def.IsProviderExecuted,
			SupportsDeferredResults: def.SupportsDeferredResults && (def.ProviderExecuted || def.IsProviderExecuted),
			InputExamples:           def.InputExamples,
			ProviderMetadata:        def.ProviderMetadata,
			Metadata:                def.Metadata,
		}
		switch {
		case def.Type == "provider" && def.ID != "":
			resolved.Type = "provider"
			resolved.ProviderID = def.ID
			resolved.ProviderArgs = def.Args
			if providerOptions != nil {
				resolved.ProviderOptions = providerOptions
			}
		case def.Type == "dynamic":
			// TS resolve builds dynamicTool({title, metadata, description,
			// inputExamples, providerOptions, inputSchema}): a resolved
			// dynamic tool keeps its title and metadata but has no strict
			// flag.
			resolved.Type = "dynamic"
			resolved.Strict = nil
			resolved.ProviderOptions = optionsOrArgs(providerOptions, def.Args)
		default:
			resolved.ProviderOptions = optionsOrArgs(providerOptions, def.Args)
		}
		// TS resolve skips validation for every `type: 'provider'` def, with
		// or without an id.
		resolved.ValidateInput = serializableInputValidator(def.Type == "provider", def, toolName)
		tools = append(tools, resolved)
	}
	return tools
}

// serializableInputValidator is the Tool.ValidateInput of a tool rebuilt by
// ResolveSerializableTools (TS resolveSerializableTools,
// serializable-schema.ts:173-215). A function or dynamic tool without its own
// validator gets the Ajv validator: its failure is `new Error(errors
// .map(formatAjvError).join(', '))`, and its success value is the input
// itself (Ajv runs without useDefaults, so schema defaults are not filled and
// a missing required property with a default still fails). A tool with its
// own validator, and every provider tool, gets jsonSchema() without a
// validator, so its input passes unvalidated. Parameters stays the map.
//
// The HasOwnValidator check is deliberately explicit although
// validateSerializableInputWith also returns early for it: it is TS
// createInputSchema's branch, and it keeps this validator from depending on
// that helper's ValidateSerializableToolInput behavior.
func serializableInputValidator(providerTool bool, def SerializableToolDef, toolName string) func(interface{}) (interface{}, error) {
	if providerTool || def.HasOwnValidator {
		return func(input interface{}) (interface{}, error) { return input, nil }
	}
	validated := def
	validated.Name = toolName
	return func(input interface{}) (interface{}, error) {
		// Ajv sees JSON values; a Go caller's input may hold typed slices and
		// maps ([]string, map[string]string), so validate its JSON form. The
		// input itself is returned unchanged.
		view, err := jsonValueOf(input)
		if err != nil {
			return nil, fmt.Errorf("tool %q: %w", toolName, err)
		}
		_, issues, err := validateSerializableInputWith(validated, view, false)
		if err != nil {
			return nil, err
		}
		if issues != "" {
			return nil, errors.New(issues)
		}
		return input, nil
	}
}

// jsonValueOf returns v as the generic JSON value it encodes to (maps,
// []interface{}, float64, ...), or v itself when it does not round-trip. A
// value whose MarshalJSON (or MarshalText) panics is an error naming the path
// of the value instead of a crash.
func jsonValueOf(v interface{}) (out interface{}, err error) {
	b, panicked := marshalRecovering(v)
	if panicked {
		return nil, fmt.Errorf("input is not serializable: MarshalJSON or MarshalText panicked at %s", marshalPanicPath(v, "input", 0))
	}
	if b == nil {
		return v, nil
	}
	if jsonstr.StdUnmarshal(b, &out) != nil {
		return v, nil
	}
	return out, nil
}

// marshalRecovering is json.Marshal that reports a panicking marshaler; b is
// nil when the value does not encode.
func marshalRecovering(v interface{}) (b []byte, panicked bool) {
	b, panicked, err := marshalCatching(v)
	if err != nil {
		return nil, panicked
	}
	return b, panicked
}

// marshalCatching is json.Marshal that turns a panic of a marshaler into
// panicked. The panic http.ErrAbortHandler is how a handler ends its request
// on purpose: it is not a failure of the value and goes on.
func marshalCatching(v interface{}) (b []byte, panicked bool, err error) {
	if f := guard.Call("MarshalJSON", func() { b, err = jsonstr.StdMarshal(v) }); f != nil {
		if f.ValueIs(http.ErrAbortHandler) {
			panic(f.Value)
		}
		return nil, true, nil
	}
	return b, false, err
}

const maxMarshalPanicPathDepth = 64

// marshalPanicPath finds the path of the value whose marshaler panics: the
// deepest map, slice or struct member that still panics when encoded alone.
func marshalPanicPath(v interface{}, path string, depth int) string {
	if depth >= maxMarshalPanicPathDepth {
		return path
	}
	rv := reflect.ValueOf(v)
	for n := 0; rv.IsValid() && (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface) && !rv.IsNil() && n < maxMarshalPanicPathDepth; n++ {
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return path
	}
	try := func(child reflect.Value, name string) (string, bool) {
		if !child.CanInterface() {
			return "", false
		}
		if _, p := marshalRecovering(child.Interface()); p {
			return marshalPanicPath(child.Interface(), name, depth+1), true
		}
		return "", false
	}
	switch rv.Kind() {
	case reflect.Map:
		it := rv.MapRange()
		for it.Next() {
			if p, ok := try(it.Value(), fmt.Sprintf("%s.%v", path, it.Key())); ok {
				return p
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			if p, ok := try(rv.Index(i), fmt.Sprintf("%s[%d]", path, i)); ok {
				return p
			}
		}
	case reflect.Struct:
		for i := 0; i < rv.NumField(); i++ {
			if p, ok := try(rv.Field(i), path+"."+rv.Type().Field(i).Name); ok {
				return p
			}
		}
	}
	return path
}

// ValidateSerializableToolInput validates a tool input against its serialized
// JSON Schema and returns the defaulted value. Defaults declared on the
// schema are applied before validating (matching
// pkg/ai/tool_call_pipeline.go's applyToolCallInputDefaults and the rest of
// the codebase's apply-defaults-before-validate convention): a field missing
// from input but declared with a schema default must not fail validation.
// Like tool_call_pipeline.go's args and validate_ui_messages.go's parsed
// value, the returned value -- not the raw input -- is what a caller should
// go on to pass to the resolved tool's Execute, so the schema's defaults
// actually reach the tool (mirrors TS's validateTypes/safeValidateTypes,
// whose defaulted parse result is always what downstream code consumes).
//
// This differs from the validator ResolveSerializableTools puts on each tool
// (Tool.ValidateInput), which matches TS Ajv (allErrors, strict: false,
// validateFormats: false, no useDefaults): that one validates the input as
// given, without filling defaults, and returns it unchanged. This function
// validates the JSON form of the defaulted input (what encoding/json makes
// of it) with Ajv's keyword semantics and error wording; see the migration
// guide entry #workflow-serializable-input-json-form.
func ValidateSerializableToolInput(def SerializableToolDef, input interface{}) (interface{}, error) {
	value, issues, err := validateSerializableInput(def, input)
	if err != nil {
		return nil, err
	}
	if issues != "" {
		name := def.Name
		if name == "" {
			name = "tool"
		}
		return nil, fmt.Errorf("workflow: invalid input for %s: %s", name, issues)
	}
	return value, nil
}

// validateSerializableInput is ValidateSerializableToolInput without the
// error wrapping: the defaulted value, or the Ajv-worded issues joined with
// ", " (TS resolveSerializableTools: `validateFn.errors.map(formatAjvError)
// .join(', ')`, the message of the Error its jsonSchema validator returns).
// err reports a schema that cannot be normalized.
func validateSerializableInput(def SerializableToolDef, input interface{}) (interface{}, string, error) {
	return validateSerializableInputWith(def, input, true)
}

// validateSerializableInputWith is validateSerializableInput, filling the
// schema's defaults before validating only when applyDefaults is set.
func validateSerializableInputWith(def SerializableToolDef, input interface{}, applyDefaults bool) (interface{}, string, error) {
	if def.HasOwnValidator {
		// The original schema validates after the durable boundary, where it
		// is available; the JSON Schema copy here cannot reproduce it.
		return input, "", nil
	}
	// The input is the caller's own value. One that contains itself is not JSON
	// and never finishes validating (the walk is bounded by depth, not by
	// the value, so a map holding itself twice would take 2^depth steps).
	if err := cycleguard.Check(input); err != nil {
		if errwalk.Is(err, cycleguard.ErrTooDeep) {
			return nil, "data must not be nested more than 10000 levels deep", nil
		}
		return nil, "data must not contain a reference cycle", nil
	}
	params := def.InputSchema
	hint := def.inputSchemaHint
	if params == nil {
		params = def.Parameters
		hint = def.parametersHint
	}
	if params == nil {
		// No schema accepts any JSON value, but a value that cannot be sent
		// is still an issue (round-110 ruling 2), as under every schema.
		// The view also reports a JSON form nested past the depth limit (a
		// marshaler's output the input guard above does not see) or a cycle
		// the defaults would show: the same issues ajvCollect reports.
		if _, _, err := ajvInputView(input); err != nil {
			return nil, ajvViewIssue(err, "data"), nil
		}
		return input, "", nil
	}
	// Formats are annotations here, not assertions, and unknown keywords and
	// formats never reject a schema (TS #22080 validates with Ajv
	// validateFormats: false).
	normalized, err := marshalSchema(params, false) // normalizes []string etc. to JSON shapes
	if err != nil {
		return nil, "", fmt.Errorf("workflow: invalid schema for %s: %w", def.Name, err)
	}
	params = stripSchemaFormats(normalized).(map[string]interface{})
	defaulted := input
	if applyDefaults {
		defaulted = schema.ApplyDefaults(input, schema.NewSimpleJSONSchema(params))
	}
	// The Ajv-ordered walk is the validator: it knows the keywords Ajv does and
	// words the errors like it. A second, generic validator would reject input
	// Ajv accepts (`required` on a null where the type allows null) and word
	// errors differently.
	if details := collectActionableErrors(defaulted, params, hint, "data"); len(details) > 0 {
		return nil, strings.Join(details, ", "), nil
	}
	return defaulted, "", nil
}

// stripSchemaFormats returns a deep copy of a JSON Schema value with string
// "format" keywords removed.
func stripSchemaFormats(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, val := range t {
			if k == "format" {
				if _, isString := val.(string); isString {
					continue
				}
			}
			out[k] = stripSchemaFormats(val)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, val := range t {
			out[i] = stripSchemaFormats(val)
		}
		return out
	default:
		return v
	}
}

// jsonString and jsonEqual do not recover a panicking MarshalJSON: the
// validator calls them through ajvJSONString / ajvJSONEqual, which do, and the
// input itself is checked by jsonValueOf before any of them runs.
func jsonString(v interface{}) string {
	// A value that reaches itself through pointers alone is an error from
	// encoding/json up to Go 1.26; Go 1.27's encoder would not stop on it.
	if err := cycleguard.CheckEncode(v); err != nil {
		return cycleguard.Sprint(v)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return cycleguard.Sprint(v)
	}
	return string(b)
}

func jsonEqual(a, b interface{}) bool {
	return jsonString(a) == jsonString(b)
}

// escapeInstancePathKey escapes a property name for a JSON pointer, as Ajv's
// instancePath does.
// instancePathKeyEscaper is built once: a Replacer per call was half the
// walker's CPU on object-heavy input (cr-r111-wfv CR-2).
var instancePathKeyEscaper = strings.NewReplacer("~", "~0", "/", "~1")

func escapeInstancePathKey(k string) string {
	return instancePathKeyEscaper.Replace(k)
}

func jsonNumber(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func matchesJSONType(v interface{}, name string) bool {
	f, isNum := jsonNumber(v)
	switch name {
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		return isNum
	case "integer":
		return isNum && f == math.Trunc(f) && !math.IsInf(f, 0)
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	case "object":
		_, ok := v.(map[string]interface{})
		return ok
	case "array":
		_, ok := v.([]interface{})
		return ok
	}
	return true
}

// formatJSNumber is JavaScript's Number toString (1e21 prints as 1e+21, 1e-7
// as 1e-7), the text Ajv puts in its limit messages.
func formatJSNumber(f float64) string {
	if b, err := jsonstr.Marshal(f); err == nil {
		return string(b)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// optionsOrArgs returns the tool's provider options, falling back to Args for
// definitions serialized before ProviderOptions had its own field.
func optionsOrArgs(options, args map[string]interface{}) interface{} {
	if options != nil {
		return options
	}
	if args != nil {
		return args
	}
	return nil
}
