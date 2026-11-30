package providerutils

import (
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"reflect"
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
// Schema. It returns nil when no schema is set.
func ResponseFormatJSONSchema(value interface{}) interface{} {
	type jsonSchemaProvider interface {
		JSONSchema() map[string]interface{}
	}
	switch s := value.(type) {
	case nil:
		return nil
	case map[string]interface{}:
		return s
	case jsonSchemaProvider:
		if rv := reflect.ValueOf(s); rv.Kind() == reflect.Pointer && rv.IsNil() {
			// A typed nil pointer is no schema; its methods must not be called.
			return nil
		}
		return s.JSONSchema()
	case schema.Schema:
		// schema.Schema implementations expose the JSON Schema via their validator.
		if p, ok := s.Validator().(jsonSchemaProvider); ok {
			return p.JSONSchema()
		}
	}
	return value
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

// WithoutTypedNilSchemas returns opts with every typed nil schema value taken
// out: a typed nil pointer or map on ResponseFormat.Schema (for example
// (*schema.JSONSchemaValidator)(nil)) or on a tool's Parameters is no schema,
// like an absent one, so the request is built exactly as it is for a nil
// field instead of carrying "schema": null. Language models call it first in
// DoGenerate and DoStream. The caller's options are never modified: when
// nothing needs to change opts itself is returned, otherwise a copy.
func WithoutTypedNilSchemas(opts *provider.GenerateOptions) *provider.GenerateOptions {
	if opts == nil {
		return nil
	}
	rfNil := opts.ResponseFormat != nil && isTypedNil(opts.ResponseFormat.Schema)
	toolNil := false
	for i := range opts.Tools {
		if isTypedNil(opts.Tools[i].Parameters) {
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
			if isTypedNil(out.Tools[i].Parameters) {
				out.Tools[i].Parameters = nil
			}
		}
	}
	return &out
}
