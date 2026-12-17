package perplexity

import (
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// This file mirrors TS perplexity-language-model-options.ts: the Agent API's
// providerOptions.perplexity schema. It is a wholesale replacement of the
// pre-migration Sonar Chat Completions options (search_recency_filter,
// web_search_options, etc.) -- none of the old option names are aliased in
// the new API.

// perplexityLanguageModelOptions mirrors PerplexityLanguageModelOptions (the
// zod-inferred type of perplexityLanguageModelOptions in TS). It is a "loose
// object": every documented field is validated when present, and unrecognized
// top-level keys are preserved for passthrough (see
// parsePerplexityAgentOptions's extras return value).
type perplexityLanguageModelOptions struct {
	// Instructions are top-level Agent API instructions.
	Instructions *string

	// Tools are native Agent API tools (web_search, fetch_url, people_search,
	// finance_search, sandbox, mcp, connector). AI SDK function tools are
	// supplied separately via the top-level `tools` call option.
	Tools []map[string]interface{}

	// Models is a fallback model list for Agent API routing.
	Models []string

	// MaxSteps is the maximum number of agentic steps. Must be a positive integer.
	MaxSteps *int64

	// MaxToolCalls is the maximum number of native tool calls. Must be a
	// nonnegative integer.
	MaxToolCalls *int64

	// PreviousResponseID continues a conversation from an earlier Agent API response.
	PreviousResponseID *string

	// Store controls whether the response can be retrieved later.
	Store *bool

	// LanguagePreference is the preferred response language (ISO 639-1).
	LanguagePreference *string

	// Reasoning is the Agent API reasoning configuration
	// ({"effort": "minimal"|"low"|"medium"|"high"|"xhigh"}), kept as a loose
	// map so unrecognized nested keys pass through unchanged.
	Reasoning map[string]interface{}

	// Skills is the Agent API skill configuration.
	Skills []map[string]interface{}
}

var perplexityAgentKnownOptionKeys = map[string]bool{
	"instructions":         true,
	"tools":                true,
	"models":               true,
	"max_steps":            true,
	"max_tool_calls":       true,
	"previous_response_id": true,
	"store":                true,
	"language_preference":  true,
	"reasoning":            true,
	"skills":               true,
}

var perplexityAgentReasoningEfforts = map[string]bool{
	"minimal": true, "low": true, "medium": true, "high": true, "xhigh": true,
}

func invalidPerplexityProviderOptions(field, message string) error {
	return &providererrors.InvalidArgumentError{
		Field:   field,
		Message: message,
	}
}

// parsePerplexityAgentOptions parses+validates the resolved
// providerOptions.perplexity map into a typed struct, mirroring TS
// parseProviderOptions with the perplexityLanguageModelOptions zod schema.
// Because the TS schema is a "loose object", the second return value carries
// any top-level keys not modeled by perplexityLanguageModelOptions so they
// can still be forwarded verbatim (e.g. a future Agent API option).
func parsePerplexityAgentOptions(raw map[string]interface{}) (*perplexityLanguageModelOptions, map[string]interface{}, error) {
	if raw == nil {
		return nil, nil, nil
	}
	// Read the options through their JSON form so Go ints and typed slices
	// ([]map[string]interface{} tools, []string models) validate like the
	// JSON values the TS schema sees.
	optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(raw)
	if optsErr1 != nil {
		return nil, nil, optsErr1
	}
	raw = optsChecked1

	// zod .optional() accepts undefined but not null: an explicit null for a
	// modeled option fails validation in TS.
	for key := range perplexityAgentKnownOptionKeys {
		if v, present := raw[key]; present && v == nil {
			return nil, nil, invalidPerplexityProviderOptions(key, "invalid input: expected the option to be omitted or set, received null")
		}
	}

	opts := &perplexityLanguageModelOptions{}
	var err error

	if opts.Instructions, err = perplexityAgentStringPtrField(raw, "instructions"); err != nil {
		return nil, nil, err
	}
	if opts.Tools, err = perplexityAgentObjectArrayField(raw, "tools"); err != nil {
		return nil, nil, err
	}
	for _, tool := range opts.Tools {
		if err := validatePerplexityNativeTool(tool); err != nil {
			return nil, nil, err
		}
	}
	if opts.Models, err = perplexityAgentStringArrayField(raw, "models"); err != nil {
		return nil, nil, err
	}
	if opts.MaxSteps, err = perplexityAgentPositiveIntField(raw, "max_steps"); err != nil {
		return nil, nil, err
	}
	if opts.MaxToolCalls, err = perplexityAgentNonnegativeIntField(raw, "max_tool_calls"); err != nil {
		return nil, nil, err
	}
	if opts.PreviousResponseID, err = perplexityAgentStringPtrField(raw, "previous_response_id"); err != nil {
		return nil, nil, err
	}
	if opts.Store, err = perplexityAgentBoolField(raw, "store"); err != nil {
		return nil, nil, err
	}
	if opts.LanguagePreference, err = perplexityAgentStringPtrField(raw, "language_preference"); err != nil {
		return nil, nil, err
	}
	if opts.Reasoning, err = perplexityAgentReasoningField(raw); err != nil {
		return nil, nil, err
	}
	if opts.Skills, err = perplexityAgentObjectArrayField(raw, "skills"); err != nil {
		return nil, nil, err
	}
	for _, skill := range opts.Skills {
		if err := validatePerplexitySkill(skill); err != nil {
			return nil, nil, err
		}
	}

	var extras map[string]interface{}
	for k, v := range raw {
		if !perplexityAgentKnownOptionKeys[k] {
			if extras == nil {
				extras = map[string]interface{}{}
			}
			extras[k] = v
		}
	}

	return opts, extras, nil
}

func perplexityAgentStringField(raw map[string]interface{}, field string) (string, error) {
	v, ok := raw[field]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", invalidPerplexityProviderOptions(field, cycleguard.Sprintf("must be a string, got %T", v))
	}
	return s, nil
}

// perplexityAgentStringPtrField is perplexityAgentStringField keeping the
// distinction between an absent option and an empty string (TS spreads
// agentOptions, so "" is sent).
func perplexityAgentStringPtrField(raw map[string]interface{}, field string) (*string, error) {
	if v, ok := raw[field]; !ok || v == nil {
		return nil, nil
	}
	s, err := perplexityAgentStringField(raw, field)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func perplexityAgentBoolField(raw map[string]interface{}, field string) (*bool, error) {
	v, ok := raw[field]
	if !ok || v == nil {
		return nil, nil
	}
	b, ok := v.(bool)
	if !ok {
		return nil, invalidPerplexityProviderOptions(field, cycleguard.Sprintf("must be a boolean, got %T", v))
	}
	return &b, nil
}

func perplexityAgentStringArrayField(raw map[string]interface{}, field string) ([]string, error) {
	v, ok := raw[field]
	if !ok || v == nil {
		return nil, nil
	}
	arr, ok := v.([]interface{})
	if !ok {
		return nil, invalidPerplexityProviderOptions(field, cycleguard.Sprintf("must be an array of strings, got %T", v))
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			return nil, invalidPerplexityProviderOptions(field, "must be an array of strings")
		}
		out = append(out, s)
	}
	return out, nil
}

func perplexityAgentObjectArrayField(raw map[string]interface{}, field string) ([]map[string]interface{}, error) {
	v, ok := raw[field]
	if !ok || v == nil {
		return nil, nil
	}
	arr, ok := v.([]interface{})
	if !ok {
		return nil, invalidPerplexityProviderOptions(field, cycleguard.Sprintf("must be an array, got %T", v))
	}
	out := make([]map[string]interface{}, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]interface{})
		if !ok {
			return nil, invalidPerplexityProviderOptions(field, "must be an array of objects")
		}
		out = append(out, m)
	}
	return out, nil
}

func perplexityAgentPositiveIntField(raw map[string]interface{}, field string) (*int64, error) {
	v, ok := raw[field]
	if !ok || v == nil {
		return nil, nil
	}
	// zod v4 .int() accepts only safe integers (|n| <= 2^53-1).
	f, ok := v.(float64)
	if !ok || !providerutils.IsJSSafeInteger(f) || f <= 0 {
		return nil, invalidPerplexityProviderOptions(field, fmt.Sprintf("must be a positive integer, got %s", cycleguard.Sprint(v)))
	}
	n := int64(f)
	return &n, nil
}

func perplexityAgentNonnegativeIntField(raw map[string]interface{}, field string) (*int64, error) {
	v, ok := raw[field]
	if !ok || v == nil {
		return nil, nil
	}
	// zod v4 .int() accepts only safe integers (|n| <= 2^53-1).
	f, ok := v.(float64)
	if !ok || !providerutils.IsJSSafeInteger(f) || f < 0 {
		return nil, invalidPerplexityProviderOptions(field, fmt.Sprintf("must be a nonnegative integer, got %s", cycleguard.Sprint(v)))
	}
	n := int64(f)
	return &n, nil
}

// perplexityAgentReasoningField validates providerOptions.perplexity.reasoning,
// mirroring TS's z.looseObject({ effort: z.enum([...]).optional() }): only
// "effort" is checked, and any other nested key is preserved as-is.
func perplexityAgentReasoningField(raw map[string]interface{}) (map[string]interface{}, error) {
	v, ok := raw["reasoning"]
	if !ok || v == nil {
		return nil, nil
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, invalidPerplexityProviderOptions("reasoning", cycleguard.Sprintf("must be an object, got %T", v))
	}
	if effort, ok := m["effort"]; ok {
		s, ok := effort.(string)
		if !ok || !perplexityAgentReasoningEfforts[s] {
			return nil, invalidPerplexityProviderOptions("reasoning.effort", fmt.Sprintf("invalid value %s", cycleguard.Sprint(effort)))
		}
	}
	return m, nil
}

var perplexityWebSearchRecencyFilters = map[string]bool{
	"hour": true, "day": true, "week": true, "month": true, "year": true,
}

var perplexitySearchContextSizes = map[string]bool{
	"low": true, "medium": true, "high": true,
}

var perplexityKnownNativeToolTypes = map[string]bool{
	"web_search": true, "fetch_url": true, "people_search": true,
	"finance_search": true, "sandbox": true, "mcp": true, "connector": true,
}

// validatePerplexityNativeTool mirrors TS's nativeToolSchema: a closed
// z.union of looseObjects keyed by a literal "type", so an unrecognized type
// fails validation (TS rejects it; so do we). Known types get their field
// types checked; extra keys pass through (looseObject).
func validatePerplexityNativeTool(tool map[string]interface{}) error {
	toolType, _ := tool["type"].(string)
	if toolType == "" {
		return invalidPerplexityProviderOptions("tools", "each tool must have a string \"type\"")
	}
	if !perplexityKnownNativeToolTypes[toolType] {
		return invalidPerplexityProviderOptions("tools", fmt.Sprintf("invalid native tool type %q", toolType))
	}
	if err := validatePerplexityNativeToolFieldTypes(toolType, tool); err != nil {
		return err
	}

	switch toolType {
	case "mcp":
		if err := requirePerplexityStringField(tool, "tools", "mcp.server_label"); err != nil {
			return err
		}
		if err := requirePerplexityStringField(tool, "tools", "mcp.server_url"); err != nil {
			return err
		}
	case "connector":
		if err := requirePerplexityStringField(tool, "tools", "connector.id"); err != nil {
			return err
		}
		if err := requirePerplexityStringField(tool, "tools", "connector.server_label"); err != nil {
			return err
		}
	case "web_search":
		if filters, ok := tool["filters"].(map[string]interface{}); ok {
			if recency, ok := filters["search_recency_filter"]; ok {
				s, ok := recency.(string)
				if !ok || !perplexityWebSearchRecencyFilters[s] {
					return invalidPerplexityProviderOptions("tools", fmt.Sprintf("web_search.filters.search_recency_filter: invalid value %s", cycleguard.Sprint(recency)))
				}
			}
		}
		if size, ok := tool["search_context_size"]; ok {
			s, ok := size.(string)
			if !ok || !perplexitySearchContextSizes[s] {
				return invalidPerplexityProviderOptions("tools", fmt.Sprintf("web_search.search_context_size: invalid value %s", cycleguard.Sprint(size)))
			}
		}
	}
	return nil
}

var perplexityBuiltinSkillNames = map[string]bool{
	"office": true, "office/docx": true, "office/pdf": true,
	"office/pptx": true, "office/xlsx": true,
}

// validatePerplexitySkill mirrors TS's skills union: a "builtin" skill needs
// one of the office skill names; an "inline" skill needs string name,
// description and instructions.
func validatePerplexitySkill(skill map[string]interface{}) error {
	switch skill["type"] {
	case "builtin":
		name, ok := skill["name"].(string)
		if !ok || !perplexityBuiltinSkillNames[name] {
			return invalidPerplexityProviderOptions("skills", fmt.Sprintf("builtin skill name: invalid value %s", cycleguard.Sprint(skill["name"])))
		}
	case "inline":
		for _, key := range []string{"name", "description", "instructions"} {
			if _, ok := skill[key].(string); !ok {
				return invalidPerplexityProviderOptions("skills", fmt.Sprintf("inline skill %s must be a string", key))
			}
		}
	default:
		return invalidPerplexityProviderOptions("skills", fmt.Sprintf("invalid skill type %s", cycleguard.Sprint(skill["type"])))
	}
	return nil
}

func requirePerplexityStringField(tool map[string]interface{}, field, path string) error {
	v, ok := tool[fieldKeyFromPath(path)]
	if !ok {
		return invalidPerplexityProviderOptions(field, fmt.Sprintf("%s is required", path))
	}
	// TS z.string() accepts the empty string.
	if _, ok := v.(string); !ok {
		return invalidPerplexityProviderOptions(field, fmt.Sprintf("%s must be a string", path))
	}
	return nil
}

// fieldKeyFromPath extracts the wire field name from a "type.field" path used
// for error messages (e.g. "mcp.server_label" -> "server_label").
func fieldKeyFromPath(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '.' {
			return path[i+1:]
		}
	}
	return path
}

// toBodyMap serializes the validated agent options (minus Tools, which the
// caller merges separately alongside AI SDK function tools) into a flat map
// of wire keys, ready to be spread into the /v1/agent request body --
// mirrors the TS SDK's `...agentOptions` spread.
func (o *perplexityLanguageModelOptions) toBodyMap() map[string]interface{} {
	if o == nil {
		return nil
	}
	body := map[string]interface{}{}
	if o.Instructions != nil {
		body["instructions"] = *o.Instructions
	}
	if o.Models != nil {
		body["models"] = o.Models
	}
	if o.MaxSteps != nil {
		body["max_steps"] = *o.MaxSteps
	}
	if o.MaxToolCalls != nil {
		body["max_tool_calls"] = *o.MaxToolCalls
	}
	if o.PreviousResponseID != nil {
		body["previous_response_id"] = *o.PreviousResponseID
	}
	if o.Store != nil {
		body["store"] = *o.Store
	}
	if o.LanguagePreference != nil {
		body["language_preference"] = *o.LanguagePreference
	}
	if o.Skills != nil {
		body["skills"] = o.Skills
	}
	return body
}

// validatePerplexityNativeToolFieldTypes checks the optional field types the
// TS zod schemas declare for each native tool type.
func validatePerplexityNativeToolFieldTypes(toolType string, tool map[string]interface{}) error {
	bad := func(path, want string) error {
		return invalidPerplexityProviderOptions("tools", fmt.Sprintf("%s.%s must be %s", toolType, path, want))
	}
	check := func(m map[string]interface{}, key, path, want string, ok func(interface{}) bool) error {
		if v, present := m[key]; present && (v == nil || !ok(v)) {
			return bad(path, want)
		}
		return nil
	}
	isStr := func(v interface{}) bool { _, ok := v.(string); return ok }
	isNum := func(v interface{}) bool { _, ok := v.(float64); return ok }
	isBool := func(v interface{}) bool { _, ok := v.(bool); return ok }
	isPosInt := func(v interface{}) bool { f, ok := v.(float64); return ok && f > 0 && providerutils.IsJSSafeInteger(f) }
	isStrArr := func(v interface{}) bool {
		arr, ok := v.([]interface{})
		if !ok {
			return false
		}
		for _, e := range arr {
			if !isStr(e) {
				return false
			}
		}
		return true
	}
	isStrMap := func(v interface{}) bool {
		m, ok := v.(map[string]interface{})
		if !ok {
			return false
		}
		for _, e := range m {
			if !isStr(e) {
				return false
			}
		}
		return true
	}
	type rule struct {
		key, want string
		ok        func(interface{}) bool
	}
	apply := func(m map[string]interface{}, prefix string, rules []rule) error {
		for _, r := range rules {
			if err := check(m, r.key, prefix+r.key, r.want, r.ok); err != nil {
				return err
			}
		}
		return nil
	}
	switch toolType {
	case "web_search":
		if err := apply(tool, "", []rule{
			{"max_results", "a positive integer", isPosInt},
			{"max_tokens", "a number", isNum},
			{"max_tokens_per_page", "a number", isNum},
		}); err != nil {
			return err
		}
		if v, ok := tool["filters"]; ok {
			f, isMap := v.(map[string]interface{})
			if !isMap {
				return bad("filters", "an object")
			}
			if err := apply(f, "filters.", []rule{
				{"search_domain_filter", "an array of strings", isStrArr},
				{"search_after_date_filter", "a string", isStr},
				{"search_before_date_filter", "a string", isStr},
				{"last_updated_after_filter", "a string", isStr},
				{"last_updated_before_filter", "a string", isStr},
			}); err != nil {
				return err
			}
		}
		if v, ok := tool["user_location"]; ok {
			l, isMap := v.(map[string]interface{})
			if !isMap {
				return bad("user_location", "an object")
			}
			return apply(l, "user_location.", []rule{
				{"latitude", "a number", isNum}, {"longitude", "a number", isNum},
				{"country", "a string", isStr}, {"city", "a string", isStr}, {"region", "a string", isStr},
			})
		}
	case "fetch_url":
		return apply(tool, "", []rule{{"max_urls", "a number", isNum}})
	case "mcp":
		return apply(tool, "", []rule{
			{"allowed_tools", "an array of strings", isStrArr},
			{"authorization", "a string", isStr},
			{"defer_loading", "a boolean", isBool},
			{"headers", "a string map", isStrMap},
		})
	case "connector":
		return apply(tool, "", []rule{
			{"server_description", "a string", isStr},
			{"allowed_tools", "an array of strings", isStrArr},
		})
	}
	return nil
}
