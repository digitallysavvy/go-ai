package providerutils

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// ChatResponseFormatOptions configures ChatResponseFormat.
type ChatResponseFormatOptions struct {
	// StructuredOutputs enables json_schema output when a schema is present.
	// When false, JSON mode falls back to {"type":"json_object"}.
	StructuredOutputs bool

	// StrictJSONSchema is sent as json_schema.strict.
	StrictJSONSchema bool

	// WarnWhenSchemaUnsupported emits the TS "JSON response format schema is
	// only supported with structuredOutputs" warning when a schema is dropped.
	WarnWhenSchemaUnsupported bool
}

// IsJSONResponseFormat reports whether the response format requests JSON
// output (TS responseFormat.type === 'json'). The Go SDK also uses
// "json_schema" and "json_object" for the same intent.
func IsJSONResponseFormat(rf *provider.ResponseFormat) bool {
	if rf == nil {
		return false
	}
	switch rf.Type {
	case "json", "json_schema", "json_object":
		return true
	}
	return false
}

// ChatResponseFormat builds the Chat Completions `response_format` value used
// by OpenAI-compatible providers. It mirrors the TS mapping shared by
// openai-chat, groq, mistral and openai-compatible chat models:
//
//	json + schema + structured outputs → {type: json_schema, json_schema: {schema, strict, name ?? 'response', description}}
//	json otherwise                     → {type: json_object}
//	text / nil                         → nil (omit)
func ChatResponseFormat(rf *provider.ResponseFormat, opts ChatResponseFormatOptions) (map[string]interface{}, []types.Warning) {
	if !IsJSONResponseFormat(rf) {
		return nil, nil
	}
	// An *schema.OrderedSchema stays in source key order (raw JSON).
	schema := ResponseFormatJSONSchemaOrdered(rf.Schema)
	if rf.Type == "json_object" {
		// Explicit JSON-object mode never sends a schema.
		schema = nil
	}

	var warnings []types.Warning
	if schema != nil && !opts.StructuredOutputs && opts.WarnWhenSchemaUnsupported {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "responseFormat",
			Details: "JSON response format schema is only supported with structuredOutputs",
		})
	}

	if schema == nil || !opts.StructuredOutputs {
		return map[string]interface{}{"type": "json_object"}, warnings
	}

	name := rf.Name
	if name == "" {
		name = "response"
	}
	jsonSchema := map[string]interface{}{
		"schema": schema,
		"strict": opts.StrictJSONSchema,
		"name":   name,
	}
	if rf.Description != "" {
		jsonSchema["description"] = rf.Description
	}
	return map[string]interface{}{
		"type":        "json_schema",
		"json_schema": jsonSchema,
	}, warnings
}

// ResponseFormatJSONSchema resolves a ResponseFormat.Schema value (a JSON
// Schema map or a schema.Schema implementation) to a JSON-serializable JSON
// Schema. It returns nil when no schema is set: every value
// schema.IsNoneValue reports as no schema (a typed nil wrapper or map, a zero
// wrapper) is nil here, so callers that test the result against nil build the
// no-schema request.
func ResponseFormatJSONSchema(value interface{}) interface{} {
	type jsonSchemaProvider interface {
		JSONSchema() map[string]interface{}
	}
	if schema.IsNoneValue(value) {
		return nil
	}
	switch s := value.(type) {
	case map[string]interface{}:
		return s
	case *schema.OrderedSchema:
		// A zero OrderedSchema is the empty schema {} (its MarshalJSON and
		// Validate); its JSONSchema map is nil.
		if m := s.JSONSchema(); m != nil {
			return m
		}
		return map[string]interface{}{}
	case jsonSchemaProvider:
		return jsonSchemaOrNil(s.JSONSchema())
	case schema.Schema:
		// schema.Schema implementations expose the JSON Schema via their validator.
		if p, ok := s.Validator().(jsonSchemaProvider); ok {
			return jsonSchemaOrNil(p.JSONSchema())
		}
	}
	return value
}

// jsonSchemaOrNil returns an untyped nil for a nil map, so that a validator
// holding no schema map never comes back as a non-nil interface (which would
// be sent as "schema": null).
func jsonSchemaOrNil(m map[string]interface{}) interface{} {
	if m == nil {
		return nil
	}
	return m
}

// ResponseFormatJSONSchemaOrdered is ResponseFormatJSONSchema for call sites
// that put the schema on the wire as it is: a *schema.OrderedSchema comes back
// as raw JSON text, which keeps its key order (the JS object TS sends keeps
// insertion order); every other value resolves as ResponseFormatJSONSchema.
// Raw JSON is already a valid schema value everywhere a map is.
func ResponseFormatJSONSchemaOrdered(value interface{}) interface{} {
	if ordered, ok := value.(*schema.OrderedSchema); ok && ordered != nil {
		if raw, err := ordered.MarshalJSON(); err == nil {
			return json.RawMessage(raw)
		}
	}
	return ResponseFormatJSONSchema(value)
}

// BoolOption reads a boolean provider option, returning def when absent.
func BoolOption(options map[string]interface{}, key string, def bool) bool {
	if v, ok := options[key].(bool); ok {
		return v
	}
	return def
}

// WithoutTypedNilSchemas returns opts with every schema value that is no
// schema taken out: a value schema.IsNoneValue reports (a typed nil pointer or
// map such as (*schema.JSONSchemaValidator)(nil), or a zero wrapper such as
// &schema.SimpleJSONSchema{}) on ResponseFormat.Schema or on a tool's
// Parameters is no schema, like an absent one, so the request is built exactly as it is for a nil
// field instead of carrying "schema": null. Language models call it first in
// DoGenerate and DoStream. The caller's options are never modified: when
// nothing needs to change opts itself is returned, otherwise a copy.
func WithoutTypedNilSchemas(opts *provider.GenerateOptions) *provider.GenerateOptions {
	if opts == nil {
		return nil
	}
	rfNil := opts.ResponseFormat != nil && opts.ResponseFormat.Schema != nil && schema.IsNoneValue(opts.ResponseFormat.Schema)
	toolNil := false
	for i := range opts.Tools {
		if opts.Tools[i].Parameters != nil && schema.IsNoneValue(opts.Tools[i].Parameters) {
			toolNil = true
			break
		}
	}
	if !rfNil && !toolNil {
		return opts
	}
	out := *opts
	if rfNil {
		rf := *opts.ResponseFormat
		rf.Schema = nil
		out.ResponseFormat = &rf
	}
	if toolNil {
		out.Tools = make([]types.Tool, len(opts.Tools))
		copy(out.Tools, opts.Tools)
		for i := range out.Tools {
			if schema.IsNoneValue(out.Tools[i].Parameters) {
				out.Tools[i].Parameters = nil
			}
		}
	}
	return &out
}

// ToolParametersOrEmptyObject is the schema member of a function tool for the
// providers that send it as given: a tool that takes no arguments leaves
// Parameters nil (or holds no schema, schema.IsNoneValue), and the member must
// then be the empty object schema {"type":"object","properties":{}} (the nil
// form gemini, bedrock, gateway and openai chat already send), never JSON
// null, which no provider API accepts as a schema. Any other value is returned
// unchanged; each call returns a new map.
func ToolParametersOrEmptyObject(parameters interface{}) interface{} {
	if schema.IsNoneValue(parameters) {
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	}
	return parameters
}

// CheckResponseFormatSchema reports a JSON response format whose schema cannot
// be encoded as JSON: a map or slice that contains itself, or a value such as
// a channel or function. Every language model calls it before it builds a
// request, so the call fails with an error and sends nothing, whether the
// provider puts the schema on the wire or only into a prompt instruction.
// An absent schema (nil, typed nil, zero wrapper) and a response format that
// is not JSON have nothing to check. The error names the option
// (responseFormat.schema) and, for a cycle, says "reference cycle".
//
// It also runs CheckToolPartsEncodable on the prompt messages: the same entry
// point, before any request, for a tool call or tool result the converters
// could not encode.
func CheckResponseFormatSchema(opts *provider.GenerateOptions) error {
	return checkResponseFormatSchema(opts, false)
}

// CheckResponseFormatSchemaWithBigIntAndCycles is CheckResponseFormatSchema
// for the language models whose converter encodes tool values with
// StringifyWithBigIntAndCycles (CheckToolPartsEncodableWithBigIntAndCycles).
func CheckResponseFormatSchemaWithBigIntAndCycles(opts *provider.GenerateOptions) error {
	return checkResponseFormatSchema(opts, true)
}

func checkResponseFormatSchema(opts *provider.GenerateOptions, bigIntCycles bool) error {
	if opts == nil {
		return nil
	}
	if err := checkToolPartsEncodable(opts.Prompt.Messages, bigIntCycles); err != nil {
		return err
	}
	if !IsJSONResponseFormat(opts.ResponseFormat) {
		return nil
	}
	resolved := ResponseFormatJSONSchemaOrdered(opts.ResponseFormat.Schema)
	if resolved == nil {
		return nil
	}
	if _, err := jsonstr.Marshal(resolved); err != nil {
		var unsupported *json.UnsupportedValueError
		if errwalk.AsTarget(err, &unsupported) && strings.Contains(unsupported.Str, "cycle") {
			return providererrors.NewArgumentError("responseFormat.schema", "responseFormat.schema must not contain a reference cycle.", err)
		}
		return providererrors.NewArgumentError("responseFormat.schema", fmt.Sprintf("responseFormat.schema cannot be encoded as JSON: %v", err), err)
	}
	return nil
}
