package providerutils

import (
	"encoding/json"
	"math"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// ResolveOpenAICompatibleProviderOptions mirrors the TypeScript
// openai-compatible provider option merge order:
//
//	providerOptions["openai-compatible"] (deprecated)
//	providerOptions["openaiCompatible"]
//	providerOptions[rawProviderName]
//	providerOptions[camelCase(rawProviderName)]
//
// Later entries override earlier entries. Deprecated kebab/snake-case option
// keys are accepted and return warnings instead of being silently ignored.
func ResolveOpenAICompatibleProviderOptions(providerName string, providerOptions map[string]interface{}) (map[string]interface{}, []types.Warning) {
	resolved := map[string]interface{}{}
	if providerOptions == nil {
		return resolved, nil
	}

	var warnings []types.Warning
	mergeProviderOptions(resolved, providerOptions["openai-compatible"])
	if optionPresent(providerOptions["openai-compatible"]) {
		warnings = append(warnings, deprecatedProviderOptionsKeyWarning("openai-compatible", "openaiCompatible"))
	}

	mergeProviderOptions(resolved, providerOptions["openaiCompatible"])
	mergeProviderOptions(resolved, providerOptions[providerName])

	camelProviderName := ToOpenAICompatibleCamelCase(providerName)
	if providerName != camelProviderName {
		if optionPresent(providerOptions[providerName]) {
			warnings = append(warnings, deprecatedProviderOptionsKeyWarning(providerName, camelProviderName))
		}
		mergeProviderOptions(resolved, providerOptions[camelProviderName])
	}

	return resolved, warnings
}

// ToOpenAICompatibleCamelCase matches the TS helper that converts hyphen and
// underscore followed by a lower-case character to camelCase.
func ToOpenAICompatibleCamelCase(value string) string {
	// JS: value.replace(/[_-]([a-z])/g, g => g[1].toUpperCase()). A hyphen or
	// underscore that is not followed by a-z (digit, another separator, end of
	// string) is kept as is.
	var b strings.Builder
	b.Grow(len(value))
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c == '-' || c == '_') && i+1 < len(value) && value[i+1] >= 'a' && value[i+1] <= 'z' {
			b.WriteByte(value[i+1] - ('a' - 'A'))
			i++
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func OpenAICompatibleStringOption(options map[string]interface{}, keys ...string) (string, bool) {
	for _, key := range keys {
		if value, ok := options[key].(string); ok {
			return value, true
		}
	}
	return "", false
}

func OpenAICompatibleBoolOption(options map[string]interface{}, keys ...string) (bool, bool) {
	for _, key := range keys {
		if value, ok := options[key].(bool); ok {
			return value, true
		}
	}
	return false, false
}

func OpenAICompatibleIntOption(options map[string]interface{}, keys ...string) (int, bool) {
	for _, key := range keys {
		switch value := options[key].(type) {
		case int:
			return value, true
		case int8:
			return int(value), true
		case int16:
			return int(value), true
		case int32:
			return int(value), true
		case int64:
			return int(value), true
		case uint:
			return int(value), true
		case uint8:
			return int(value), true
		case uint16:
			return int(value), true
		case uint32:
			return int(value), true
		case uint64:
			return int(value), true
		case float64:
			return int(value), true
		case float32:
			return int(value), true
		}
	}
	return 0, false
}

// OpenAICompatibleReasoningEffortOption reads the reasoningEffort provider
// option like TS openai-compatible (5006d83c4e: `reasoningEffort:
// z.string().nullish()`): a string, or an explicit null (returned as a nil
// value with ok=true, sent as "reasoning_effort": null). The v0.5 spelling
// reasoning-effort is not read (TS strips it; it is spread into the body
// under its own name like any other unknown key). A raw reasoning_effort is not an option: it is a request body passthrough (TS
// 5006d83c4e), sent by ApplyOpenAICompatibleCallSettings and overwritten
// only when the effort resolves.
func OpenAICompatibleReasoningEffortOption(options map[string]interface{}) (interface{}, bool) {
	if v, ok := options["reasoningEffort"]; ok {
		switch v := v.(type) {
		case nil:
			return nil, true
		case string:
			return v, true
		}
	}
	return nil, false
}

// ResolveOpenAICompatibleReasoningEffort ports TS
// OpenAICompatibleChatLanguageModel's reasoning effort (5006d83c4e,
// 61a315e333): the provider option when it is set (an explicit null
// included, returned as a nil value), otherwise the top-level reasoning when
// it is custom, through mapReasoning when one is given (TS
// config.mapReasoning; it may report ok=false to send nothing), else as is.
// ok=false means no reasoning_effort is written.
func ResolveOpenAICompatibleReasoningEffort(options map[string]interface{}, reasoning *types.ReasoningLevel, mapReasoning func(reasoning *types.ReasoningLevel) (string, bool)) (interface{}, bool) {
	if v, ok := OpenAICompatibleReasoningEffortOption(options); ok {
		return v, true
	}
	if !IsCustomReasoning(reasoning) {
		return nil, false
	}
	if mapReasoning != nil {
		effort, ok := mapReasoning(reasoning)
		if !ok {
			return nil, false
		}
		return effort, true
	}
	return string(*reasoning), true
}

// ApplyOpenAICompatibleCommonRequestOptions applies the generic request fields
// that the TS openai-compatible provider maps from provider options. An
// explicit null reasoningEffort is sent as "reasoning_effort": null and wins
// over a reasoning_effort the caller set from the top-level reasoning before
// (TS 5006d83c4e).
func ApplyOpenAICompatibleCommonRequestOptions(body map[string]interface{}, options map[string]interface{}) {
	if reasoningEffort, ok := OpenAICompatibleReasoningEffortOption(options); ok {
		body["reasoning_effort"] = reasoningEffort
	}
	if textVerbosity, ok := OpenAICompatibleStringOption(options, "textVerbosity"); ok {
		body["verbosity"] = textVerbosity
	}
	if user, ok := OpenAICompatibleStringOption(options, "user"); ok {
		body["user"] = user
	}
}

// ApplyOpenAICompatibleCallSettings applies what TS
// OpenAICompatibleChatLanguageModel.getArgs sends beyond the model, messages,
// tools and max_tokens / temperature / top_p / stop: frequency_penalty,
// presence_penalty and seed, an `unsupported` warning for topK, and the
// provider options that are not one of the chat option fields (user,
// reasoningEffort, textVerbosity, strictJsonSchema), which TS spreads straight
// into the request body from providerOptions[name] and providerOptions[camel]
// (so they can override the standardized settings). Keys TS always overwrites
// afterwards (messages, tools, tool_choice) and the extra `exclude` keys a
// provider handles itself are skipped. stream and stream_options are skipped
// only for a streaming body (body["stream"] is true, set by the caller before
// this call): TS doStream writes them after the spread, while doGenerate
// sends a raw stream / stream_options as given. A raw
// reasoning_effort is passed through (null included): TS writes
// reasoning_effort afterwards only when it has a value (5006d83c4e), so
// callers set it after this call only when the effort resolves. A raw
// verbosity is passed through the same way: TS writes verbosity afterwards
// only when textVerbosity is set (add01abd2c).
func ApplyOpenAICompatibleCallSettings(body map[string]interface{}, frequencyPenalty, presencePenalty *float64, seed, topK *int, providerName string, providerOptions map[string]interface{}, exclude ...string) []types.Warning {
	var warnings []types.Warning
	if topK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}
	if frequencyPenalty != nil {
		body["frequency_penalty"] = *frequencyPenalty
	}
	if presencePenalty != nil {
		body["presence_penalty"] = *presencePenalty
	}
	if seed != nil {
		body["seed"] = *seed
	}
	skip := map[string]bool{
		"user": true, "reasoningEffort": true, "textVerbosity": true, "strictJsonSchema": true,
		"messages": true, "tools": true, "tool_choice": true,
	}
	if streaming, _ := body["stream"].(bool); streaming {
		skip["stream"], skip["stream_options"] = true, true
	}
	for _, k := range exclude {
		skip[k] = true
	}
	passthrough := map[string]interface{}{}
	mergeProviderOptions(passthrough, providerOptions[providerName])
	if camel := ToOpenAICompatibleCamelCase(providerName); camel != providerName {
		mergeProviderOptions(passthrough, providerOptions[camel])
	}
	for k, v := range passthrough {
		if !skip[k] {
			body[k] = v
		}
	}
	return warnings
}

// OpenAICompatibleCommonOptionWarnings returns nil. It warned about the v0.5
// spellings reasoning-effort, text-verbosity and text_verbosity, which are
// no longer read (TS strips them from the chat options).
//
// Deprecated: there are no deprecated common option spellings left.
func OpenAICompatibleCommonOptionWarnings(options map[string]interface{}) []types.Warning {
	return nil
}

// DeprecatedOpenAICompatibleOptionWarnings returns a deprecation warning for
// each deprecated option key present, in key order (deterministic, unlike
// map iteration).
func DeprecatedOpenAICompatibleOptionWarnings(options map[string]interface{}, replacements map[string]string) []types.Warning {
	rawNames := make([]string, 0, len(replacements))
	for rawName := range replacements {
		rawNames = append(rawNames, rawName)
	}
	sort.Strings(rawNames)
	var warnings []types.Warning
	for _, rawName := range rawNames {
		if _, ok := options[rawName]; ok {
			warnings = append(warnings, deprecatedProviderOptionKeyWarning(rawName, replacements[rawName]))
		}
	}
	return warnings
}

func mergeProviderOptions(target map[string]interface{}, raw interface{}) {
	options, ok := NormalizeProviderOptionsObject(raw)
	if !ok {
		return
	}
	for key, value := range options {
		target[key] = value
	}
}

func deprecatedProviderOptionsKeyWarning(rawName, camelName string) types.Warning {
	message := "Use '" + camelName + "' instead."
	return types.Warning{
		Type: "deprecated",
		// TS: { type: 'deprecated', setting: "providerOptions key '<raw>'", message }.
		// Feature is kept for callers of v0.5.2, which only set it.
		Setting: "providerOptions key '" + rawName + "'",
		Feature: "providerOptions key '" + rawName + "'",
		Details: message,
		Message: message,
	}
}

func deprecatedProviderOptionKeyWarning(rawName, camelName string) types.Warning {
	message := "Use '" + camelName + "' instead."
	return types.Warning{
		Type:    "deprecated",
		Setting: "provider option key '" + rawName + "'",
		Feature: "provider option key '" + rawName + "'",
		Details: message,
		Message: message,
	}
}

// ResolveOpenAICompatibleMetadataKey mirrors TS resolveProviderOptionsKey:
// the providerMetadata namespace is the camelCase provider name only when the
// caller supplied provider options under that camelCase key, else the raw
// provider name.
func ResolveOpenAICompatibleMetadataKey(rawName string, providerOptions map[string]interface{}) string {
	camel := ToOpenAICompatibleCamelCase(rawName)
	if camel != rawName && optionPresent(providerOptions[camel]) {
		return camel
	}
	return rawName
}

// openAIErrorBody is TS openaiErrorDataSchema / openaiCompatibleErrorDataSchema:
// {error: {message: string, type?: string | null, param?: any,
// code?: string | number | null}}.
type openAIErrorBody struct {
	Error *struct {
		Message *string         `json:"message"`
		Type    json.RawMessage `json:"type"`
		Code    json.RawMessage `json:"code"`
	} `json:"error"`
}

// OpenAICompatibleErrorMessage returns error.message of a body matching
// openaiErrorDataSchema (an empty message included); ok is false for any
// other body, including one TS secureJsonParse rejects.
func OpenAICompatibleErrorMessage(body []byte) (message string, ok bool) {
	var parsed openAIErrorBody
	if securejson.Unmarshal(body, &parsed) != nil || parsed.Error == nil || parsed.Error.Message == nil {
		return "", false
	}
	if !openAIErrorFieldIs(parsed.Error.Type, false) || !openAIErrorFieldIs(parsed.Error.Code, true) {
		return "", false
	}
	return *parsed.Error.Message, true
}

// openAIErrorFieldIs reports a nullish string (or, with number, a nullish
// string or number) JSON value.
func openAIErrorFieldIs(raw json.RawMessage, number bool) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return true
	}
	var v interface{}
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch v.(type) {
	case string:
		return true
	case float64:
		return number
	}
	return false
}

// OpenAICompatibleAPIError is TS createJsonErrorResponseHandler with
// openaiFailedResponseHandler / defaultOpenAICompatibleErrorStructure for an
// HTTP error response: the message is error.message of a matching body, else
// the status text; the status, response headers (lower-case keys), body and
// data come from the HTTP cause. ok is false when err carries no HTTP
// response.
func OpenAICompatibleAPIError(provider string, err error) (*providererrors.ProviderError, bool) {
	var hs providererrors.HTTPStatusDetails
	if !errwalk.AsTarget(err, &hs) {
		return nil, false
	}
	status, headers, body := hs.HTTPStatusDetails()
	if status == 0 {
		return nil, false
	}
	message, ok := OpenAICompatibleErrorMessage([]byte(textdecode.UTF8(body)))
	if !ok {
		// TS response.statusText: the server reason phrase.
		message = providererrors.StatusText(err, status)
	}
	pe := providererrors.NewProviderErrorFromResponse(provider, 0, "", message, err)
	pe.ResponseHeaders = headers
	// TS APICallError.data: the schema output for a matching body, else
	// undefined.
	pe.Data = OpenAICompatibleErrorData([]byte(textdecode.UTF8(body)))
	return pe, true
}

// OpenAICompatibleErrorData is the zod output of openaiErrorDataSchema for a
// body that matches it ({error: {message, type, param, code}} with only the
// present keys; undeclared keys stripped), else nil (TS
// createJsonErrorResponseHandler leaves data undefined).
func OpenAICompatibleErrorData(body []byte) interface{} {
	if _, ok := OpenAICompatibleErrorMessage(body); !ok {
		return nil
	}
	var parsed map[string]interface{}
	if securejson.Unmarshal(body, &parsed) != nil {
		return nil
	}
	return map[string]interface{}{"error": PickSchemaKeys(parsed["error"], "message", "type", "param", "code")}
}

// PickSchemaKeys is the zod output of a (non-strict) object schema for a
// decoded JSON object: only the declared keys that are present, null values
// included. It returns nil when v is not an object.
func PickSchemaKeys(v interface{}, keys ...string) map[string]interface{} {
	obj, ok := v.(map[string]interface{})
	if !ok {
		return nil
	}
	out := map[string]interface{}{}
	for _, k := range keys {
		if val, present := obj[k]; present {
			out[k] = val
		}
	}
	return out
}

// NormalizeProviderOptionsObject returns one provider options namespace value
// (providerOptions[name], a message, part or tool ProviderOptions[name]) as a
// JSON object: a Go-typed literal (map[string]string, a typed option struct or
// pointer, nested []map[string]string, int64 numbers) is read through its JSON
// form, the shape TS options always have, so every map-based reader sees
// map[string]interface{}, []interface{} and float64. ok is false when raw is
// nil or its JSON form is not an object.
func NormalizeProviderOptionsObject(raw interface{}) (map[string]interface{}, bool) {
	if raw == nil {
		return nil, false
	}
	normalized, ok := NormalizeOptionsJSON(map[string]interface{}{"v": raw})["v"].(map[string]interface{})
	if !ok || normalized == nil {
		return nil, false
	}
	return normalized, true
}

// WireInt is a wire number (a finite double, TS z.number()) in a v0.5.2 int
// field: truncated toward zero and clamped to the platform int. A Go
// conversion of a double beyond the int range is implementation-defined
// (MinInt64 on amd64, saturated on arm64, wrapped on 32-bit targets past
// 2^31-1); NaN reads as 0.
func WireInt(f float64) int {
	switch {
	case math.IsNaN(f):
		return 0
	case f >= math.MaxInt:
		return math.MaxInt
	case f <= math.MinInt:
		return math.MinInt
	}
	return int(f)
}

// WireInt64 is WireInt for an int64 field.
func WireInt64(f float64) int64 {
	switch {
	case math.IsNaN(f):
		return 0
	case f >= math.MaxInt64:
		return math.MaxInt64
	case f <= math.MinInt64:
		return math.MinInt64
	}
	return int64(f)
}

// NullBodyStatus reports a fetch null-body status (101, 103, 204, 205,
// 304): the Response has `body === null`, which TS
// createBinaryResponseHandler rejects as "Response body is empty". Any other
// status has a body stream, empty or not.
func NullBodyStatus(status int) bool {
	switch status {
	case 101, 103, 204, 205, 304:
		return true
	}
	return false
}

// optionPresent reports a provider option value that is set: neither an
// untyped nil nor a typed nil pointer, map or slice (absent, like TS
// undefined / null).
func optionPresent(v interface{}) bool {
	return v != nil && !isTypedNil(v)
}
