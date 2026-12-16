package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	retryutil "github.com/digitallysavvy/go-ai/pkg/internal/retry"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/jsonparser"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

const defaultObjectMaxRetries = 2

type RepairTextFunc func(ctx context.Context, text string, parseErr error) (*string, error)

// effectiveRepairText resolves the stable RepairText field over the
// deprecated ExperimentalRepairText alias (audit row 09a52cb).
func effectiveRepairText(stable, experimental RepairTextFunc) RepairTextFunc {
	if stable != nil {
		return stable
	}
	return experimental
}

// objectCallCtx carries call-scoped metadata through the internal mode functions
// so structured callback events can be correlated across OnStepStart/OnStepFinish/OnFinish.
type objectCallCtx struct {
	callID string
}

// extractObjectReasoning pulls the first ReasoningContent text from a
// GenerateResult's Content slice. Returns empty string when none is present.
// Mirrors the TS SDK's extractReasoningContent helper used in generateObject.
func extractObjectReasoning(result *types.GenerateResult) string {
	if result == nil {
		return ""
	}
	var parts []string
	for _, part := range result.Content {
		if rc, ok := part.(types.ReasoningContent); ok {
			parts = append(parts, rc.Text)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	out := parts[0]
	for i := 1; i < len(parts); i++ {
		out += "\n" + parts[i]
	}
	return out
}

// schemaToMap extracts the JSON Schema representation from a schema.Schema.
// Returns nil if the schema is nil.
// schemaToMap extracts a schema.Schema's JSON Schema representation via its
// Validator(), which the schema.Validator interface always guarantees
// (JSONSchema() map[string]interface{}). Go through the validator rather
// than asserting an ad hoc "JSONSchema() ..." method directly on s: some
// Schema implementations (e.g. *schema.SimpleJSONSchema) only expose it on
// the value Validator() returns, so asserting it on s itself silently
// dropped the whole schema (empty {} item schemas for array/enum output
// wrapping) for those implementations.
func schemaToMap(s schema.Schema) map[string]interface{} {
	if s == nil {
		return nil
	}
	v := s.Validator()
	if v == nil {
		return nil
	}
	return v.JSONSchema()
}

// hoistSchemaDefs removes "definitions"/"$defs" from itemSchema (mutating
// it) and returns them as entries to merge into the wrapper root schema, so
// "#/$defs/..."/"#/definitions/..." refs (which resolve against the document
// root) keep working once itemSchema is nested under "items" (audit row
// 72ec74f / WG4: root-level JSON Schema definitions must survive wrapping an
// element schema for array output).
func hoistSchemaDefs(itemSchema map[string]interface{}) map[string]interface{} {
	root := map[string]interface{}{}
	// TS ...(definitions != null && { definitions }): a JSON null is
	// removed from the item schema and not hoisted.
	if definitions, ok := itemSchema["definitions"]; ok {
		if definitions != nil {
			root["definitions"] = definitions
		}
		delete(itemSchema, "definitions")
	}
	if defs, ok := itemSchema["$defs"]; ok {
		if defs != nil {
			root["$defs"] = defs
		}
		delete(itemSchema, "$defs")
	}
	return root
}

// orderedArrayResponseSchema is the array output wrapper (TS
// arrayOutputStrategy.jsonSchema and Output.array responseFormat) of an
// element schema with a key order to keep: an *schema.OrderedSchema or a
// struct schema. It is written in the TS key order ($schema, definitions,
// $defs, type, properties.elements {type, items, minItems, maxItems},
// required, additionalProperties) with the item keys in their source order,
// as the TS object spread keeps them. ok is false for any other schema,
// whose map has no order to keep.
func orderedArrayResponseSchema(element schema.Schema, minItems, maxItems *int) (*schema.OrderedSchema, bool) {
	var raw []byte
	if o, ok := element.(*schema.OrderedSchema); ok {
		if o == nil {
			return nil, false
		}
		raw, _ = o.MarshalJSON()
	} else if o, ok := schema.OrderedParameters(element); ok {
		raw, _ = o.MarshalJSON()
	}
	if raw == nil {
		return nil, false
	}
	v, _ := jsonorder.Parse(raw)
	item, ok := v.(*jsonorder.Object)
	if !ok {
		return nil, false
	}
	definitions, _ := item.Get("definitions")
	defs, _ := item.Get("$defs")
	item.Delete("$schema")
	item.Delete("definitions")
	item.Delete("$defs")
	elements := jsonorder.New()
	elements.Set("type", "array")
	elements.Set("items", item)
	if minItems != nil {
		elements.Set("minItems", *minItems)
	}
	if maxItems != nil {
		elements.Set("maxItems", *maxItems)
	}
	properties := jsonorder.New()
	properties.Set("elements", elements)
	root := jsonorder.New()
	root.Set("$schema", "http://json-schema.org/draft-07/schema#")
	if definitions != nil {
		root.Set("definitions", definitions)
	}
	if defs != nil {
		root.Set("$defs", defs)
	}
	root.Set("type", "object")
	root.Set("properties", properties)
	root.Set("required", []interface{}{"elements"})
	root.Set("additionalProperties", false)
	out, err := root.MarshalJSON()
	if err != nil {
		return nil, false
	}
	wrapped, err := schema.NewOrderedSchema(out)
	return wrapped, err == nil
}

// cloneSchemaMap deep-copies a JSON schema map. A map or slice that contains
// itself becomes a map or slice of the copy that contains the copy, and a value
// nested past cycleguard.MaxDepth is kept as the caller's own value at that
// depth, so the copy ends instead of recursing forever.
func cloneSchemaMap(in map[string]interface{}) map[string]interface{} {
	return cloneSchemaMapPath(in, newCloneCtx())
}

func cloneSchemaMapPath(in map[string]interface{}, c *cloneCtx) map[string]interface{} {
	if in == nil {
		return nil
	}
	if done, ok := cycleguard.CopyOf(c.Copies(), in); ok {
		return done
	}
	ref, err := c.Enter(in)
	if err != nil {
		if own, ok := cycleCopy(c, in, err); ok {
			return own
		}
		return in
	}
	defer c.Leave(ref)
	out := make(map[string]interface{}, len(in))
	c.push(ref, out)
	defer c.pop()
	for key, value := range in {
		out[key] = cloneSchemaValue(value, c)
	}
	cycleguard.RecordCopy(c.Copies(), in, out)
	return out
}

func cloneSchemaValue(value interface{}, c *cloneCtx) interface{} {
	switch v := value.(type) {
	case map[string]interface{}:
		return cloneSchemaMapPath(v, c)
	case []interface{}:
		if done, ok := cycleguard.CopyOf(c.Copies(), v); ok {
			return done
		}
		ref, err := c.Enter(value) // value already boxes v: no second box
		if err != nil {
			if own, ok := cycleCopy(c, v, err); ok {
				return own
			}
			return v
		}
		defer c.Leave(ref)
		out := make([]interface{}, len(v))
		// boxed once: the copy under construction and the result are one box
		var boxed interface{} = out
		c.push(ref, boxed)
		defer c.pop()
		for i, item := range v {
			out[i] = cloneSchemaValue(item, c)
		}
		cycleguard.RecordCopy(c.Copies(), v, out)
		return boxed
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out
	default:
		return v
	}
}

func doGenerateWithRetry(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries int) (*types.GenerateResult, error) {
	result, err := doGenerateWithRetryRaw(ctx, model, opts, maxRetries)
	if err == nil && result == nil {
		// TS reads the model response right after doGenerate, so a model
		// that resolves without a result fails the call instead of crashing
		// it.
		return nil, fmt.Errorf("language model %s/%s returned no result", model.Provider(), model.ModelID())
	}
	normalizeGenerateResultText(result)
	if result != nil {
		result.Usage = completeUsageTotal(result.Usage)
	}
	return result, err
}

func doGenerateWithRetryRaw(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries int) (*types.GenerateResult, error) {
	if maxRetries <= 0 {
		return model.DoGenerate(ctx, opts)
	}

	var result *types.GenerateResult
	err := retryutil.Do(ctx, retryutil.Config{
		MaxRetries:   maxRetries,
		InitialDelay: 2 * time.Second,
		Multiplier:   2,
		Jitter:       false,
		ShouldRetry:  isGatewayCallRetryable,
	}, func(retryCtx context.Context) error {
		var err error
		result, err = model.DoGenerate(retryCtx, opts)
		return err
	})
	return result, err
}

// doStreamWithRetry opens the model stream; StreamObject reports a nil
// stream as "stream is nil" (v0.5.2 text).
func doStreamWithRetry(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries int) (provider.TextStream, error) {
	if maxRetries <= 0 {
		return model.DoStream(ctx, opts)
	}

	var stream provider.TextStream
	err := retryutil.Do(ctx, retryutil.Config{
		MaxRetries:   maxRetries,
		InitialDelay: 2 * time.Second,
		Multiplier:   2,
		Jitter:       false,
		ShouldRetry:  isGatewayCallRetryable,
	}, func(retryCtx context.Context) error {
		var err error
		stream, err = model.DoStream(retryCtx, opts)
		return err
	})
	return stream, err
}

// normalizeObjectMaxRetries mirrors TS prepareRetries: nil selects the
// default of 2, 0 disables retries, and a negative value is rejected.
func normalizeObjectMaxRetries(maxRetries *int) (int, error) {
	if err := validateMaxRetries(maxRetries); err != nil {
		return 0, err
	}
	if maxRetries == nil {
		return defaultObjectMaxRetries, nil
	}
	return *maxRetries, nil
}

func responseMetadataFromGenerateResult(model provider.LanguageModel, result *types.GenerateResult) *types.ResponseMetadata {
	return responseMetadataFromGenerateResultWithID(model, result, newObjectID)
}

func responseMetadataFromGenerateResultWithID(model provider.LanguageModel, result *types.GenerateResult, generateID IDGenerator) *types.ResponseMetadata {
	if result == nil {
		return nil
	}
	meta := result.ResponseMetadata
	if meta != nil && meta.ID != "" && !meta.Timestamp.IsZero() && meta.ModelID != "" && (meta.Headers != nil || result.ResponseHeaders == nil) {
		return meta
	}
	if generateID == nil {
		generateID = newTextID
	}
	// TS responseData: each field the provider left out gets its default
	// (id ?? generateId(), timestamp ?? new Date(), modelId ?? model.modelId).
	// The provider's struct is copied, not modified.
	filled := types.ResponseMetadata{Headers: result.ResponseHeaders}
	if meta != nil {
		filled = *meta
	}
	if filled.ID == "" {
		filled.ID = generateID()
	}
	if filled.Timestamp.IsZero() {
		filled.Timestamp = time.Now()
	}
	if filled.ModelID == "" {
		filled.ModelID = model.ModelID()
	}
	if filled.Headers == nil {
		// TS response.headers: a provider that reports its HTTP headers
		// only in ResponseHeaders (e.g. gmicloud, zai) still has them on
		// the step and result response.
		filled.Headers = result.ResponseHeaders
	}
	result.ResponseMetadata = &filled
	return result.ResponseMetadata
}

func generateStepResponseFromGenerateResult(model provider.LanguageModel, result *types.GenerateResult) GenerateStepResponse {
	return generateStepResponseFromGenerateResultWithID(model, result, newObjectID)
}

func generateStepResponseFromGenerateResultWithID(model provider.LanguageModel, result *types.GenerateResult, generateID IDGenerator) GenerateStepResponse {
	meta := responseMetadataFromGenerateResultWithID(model, result, generateID)
	if meta == nil {
		return GenerateStepResponse{Body: result.RawResponse}
	}
	return GenerateStepResponse{
		ID:        meta.ID,
		Timestamp: meta.Timestamp,
		ModelID:   meta.ModelID,
		Headers:   meta.Headers,
		Body:      result.RawResponse,
	}
}

func newNoObjectGeneratedError(message string, cause error, text string, model provider.LanguageModel, result *types.GenerateResult) error {
	if result == nil {
		return &NoObjectGeneratedError{
			Message: message,
			Cause:   cause,
			Text:    text,
		}
	}
	usage := result.Usage
	return &NoObjectGeneratedError{
		Message:      message,
		Cause:        cause,
		Text:         text,
		Response:     responseMetadataFromGenerateResult(model, result),
		Usage:        &usage,
		FinishReason: result.FinishReason,
	}
}

func parseObjectResult(result *types.GenerateResult, mode ObjectOutputMode, s schema.Schema, enumValues []string, model provider.LanguageModel) (interface{}, []interface{}, string, error) {
	if result == nil {
		return nil, nil, "", newNoObjectGeneratedError("No object generated.", nil, "", model, nil)
	}
	if result.Text == "" {
		// TS safeParseJSON('') fails with a JSONParseError.
		return nil, nil, "", newNoObjectGeneratedError("No object generated: could not parse the response.", providererrors.NewJSONParseError("", io.ErrUnexpectedEOF), "", model, result)
	}
	obj, arr, enumValue, err := parseStreamFinal(mode, s, enumValues, result.Text)
	if err != nil {
		message := "No object generated: response did not match schema."
		var syntaxErr *json.SyntaxError
		var unmarshalTypeErr *json.UnmarshalTypeError
		switch {
		case errwalk.AsTarget(err, &syntaxErr), errwalk.AsTarget(err, &unmarshalTypeErr), errwalk.Is(err, io.ErrUnexpectedEOF), errwalk.Is(err, securejson.ErrForbiddenPrototype):
			message = "No object generated: could not parse the response."
			// TS: the cause (and the error repairText gets) is a
			// JSONParseError; the parser error stays reachable through
			// Unwrap.
			err = singleJSONParseError(result.Text, err)
		}
		return nil, nil, "", newNoObjectGeneratedError(message, err, result.Text, model, result)
	}
	return obj, arr, enumValue, nil
}

func attemptRepair(
	ctx context.Context,
	repair RepairTextFunc,
	text string,
	parseErr error,
) (*string, error) {
	if repair == nil {
		return nil, nil
	}
	cause := parseErr
	var noObjErr *NoObjectGeneratedError
	if errwalk.AsTarget(parseErr, &noObjErr) {
		// TS only repairs a JSONParseError / TypeValidationError cause; a
		// NoObjectGeneratedError without one (the model returned no text
		// part at all) is rethrown as is.
		if noObjErr.Cause == nil {
			return nil, nil
		}
		cause = noObjErr.Cause
	}
	return repair(ctx, text, cause)
}

// objectOutputJSONSchema is TS outputStrategy.jsonSchema(), the schema the
// onStart event and the telemetry ai.schema attribute carry: the schema for
// object output, the wrapper the model is asked for in array and enum
// output, and none for no-schema output.
func objectOutputJSONSchema(mode ObjectOutputMode, s schema.Schema, enumValues []string) map[string]interface{} {
	switch mode {
	case ObjectModeArray, ObjectModeEnum:
		format, err := buildStreamObjectResponseFormat(StreamObjectOptions{OutputMode: mode, Schema: s, EnumValues: enumValues})
		if err != nil {
			return nil
		}
		switch wrapped := format.Schema.(type) {
		case map[string]interface{}:
			return wrapped
		case *schema.OrderedSchema:
			return cloneSchemaMap(wrapped.JSONSchema())
		}
		return nil
	case ObjectModeNoSchema:
		return nil
	}
	return schemaToMap(s)
}

func buildStreamObjectResponseFormat(opts StreamObjectOptions) (*provider.ResponseFormat, error) {
	switch opts.OutputMode {
	case ObjectModeObject:
		return &provider.ResponseFormat{
			Type:        "json",
			Schema:      objectResponseSchema(opts.Schema),
			Name:        opts.SchemaName,
			Description: opts.SchemaDescription,
		}, nil
	case ObjectModeArray:
		itemSchemaMap := cloneSchemaMap(schemaToMap(opts.Schema))
		if itemSchemaMap == nil {
			itemSchemaMap = map[string]interface{}{}
		}
		delete(itemSchemaMap, "$schema")
		rootDefs := hoistSchemaDefs(itemSchemaMap)
		wrapped := map[string]interface{}{
			"$schema": "http://json-schema.org/draft-07/schema#",
			"type":    "object",
			"properties": map[string]interface{}{
				"elements": map[string]interface{}{
					"type":  "array",
					"items": itemSchemaMap,
				},
			},
			"required":             []string{"elements"},
			"additionalProperties": false,
		}
		for k, v := range rootDefs {
			wrapped[k] = v
		}
		var wire interface{} = wrapped
		if ordered, ok := orderedArrayResponseSchema(opts.Schema, nil, nil); ok {
			wire = ordered
		}
		return &provider.ResponseFormat{
			Type:        "json",
			Schema:      wire,
			Name:        opts.SchemaName,
			Description: opts.SchemaDescription,
		}, nil
	case ObjectModeEnum:
		enumVals := make([]interface{}, len(opts.EnumValues))
		for i, v := range opts.EnumValues {
			enumVals[i] = v
		}
		return &provider.ResponseFormat{
			Type: "json",
			Schema: map[string]interface{}{
				"$schema": "http://json-schema.org/draft-07/schema#",
				"type":    "object",
				"properties": map[string]interface{}{
					"result": map[string]interface{}{
						"type": "string",
						"enum": enumVals,
					},
				},
				"required":             []string{"result"},
				"additionalProperties": false,
			},
		}, nil
	case ObjectModeNoSchema:
		return &provider.ResponseFormat{Type: "json"}, nil
	default:
		return nil, fmt.Errorf("invalid output mode: %s", opts.OutputMode)
	}
}

func parseStreamPartial(mode ObjectOutputMode, s schema.Schema, enumValues []string, parseResult jsonparser.ParseResult) (interface{}, bool) {
	// TS parsePartialJson: a parsed JSON null is a value (only
	// failed-parse is undefined), so a partial null is published.
	if parseResult.State != jsonparser.ParseStateSuccessful && parseResult.State != jsonparser.ParseStateRepaired {
		return nil, false
	}

	switch mode {
	case ObjectModeObject, ObjectModeNoSchema:
		return parseResult.Value, true
	case ObjectModeArray:
		wrapper, ok := parseResult.Value.(map[string]interface{})
		if !ok {
			return nil, false
		}
		rawElements, ok := wrapper["elements"]
		if !ok {
			return nil, false
		}
		arr, ok := rawElements.([]interface{})
		if !ok {
			return nil, false
		}
		limit := len(arr)
		if parseResult.State == jsonparser.ParseStateRepaired && limit > 0 {
			limit--
		}
		resultArray := make([]interface{}, 0, limit)
		if s == nil {
			resultArray = append(resultArray, arr[:limit]...)
			return resultArray, true
		}
		for _, element := range arr[:limit] {
			element = schema.ApplyDefaults(element, s)
			if err := s.Validator().Validate(element); err != nil {
				return nil, false
			}
			resultArray = append(resultArray, sfStripUnknown(s, element))
		}
		return resultArray, true
	case ObjectModeEnum:
		wrapper, ok := parseResult.Value.(map[string]interface{})
		if !ok {
			return nil, false
		}
		rawResult, ok := wrapper["result"]
		if !ok {
			return nil, false
		}
		selected, ok := rawResult.(string)
		if !ok {
			return nil, false
		}
		if selected == "" {
			return nil, false
		}
		var matches []string
		for _, enumVal := range enumValues {
			if strings.HasPrefix(enumVal, selected) {
				matches = append(matches, enumVal)
			}
		}
		if len(matches) == 0 {
			return nil, false
		}
		if len(matches) == 1 {
			return matches[0], true
		}
		return selected, true
	default:
		return nil, false
	}
}

// objectTypeValidationError builds the TS TypeValidationError carried as the
// cause of NoObjectGeneratedError when the parsed value does not satisfy the
// output strategy.
func objectTypeValidationError(value interface{}, message string, cause error) error {
	if cause == nil {
		cause = errors.New(message)
	}
	return providererrors.NewValidationErrorWithContext(value, message, cause, &providererrors.ValidationContext{})
}

func parseStreamFinal(mode ObjectOutputMode, s schema.Schema, enumValues []string, text string) (interface{}, []interface{}, string, error) {
	if text == "" {
		return nil, nil, "", nil
	}

	switch mode {
	case ObjectModeObject:
		var obj interface{}
		if err := securejson.Unmarshal([]byte(text), &obj); err != nil {
			return nil, nil, "", err
		}
		obj = schema.ApplyDefaults(obj, s)
		if err := s.Validator().Validate(obj); err != nil {
			return nil, nil, "", objectTypeValidationError(obj, err.Error(), err)
		}
		// zod's parse returns the value without undeclared keys.
		return sfStripUnknown(s, obj), nil, "", nil
	case ObjectModeArray:
		var root interface{}
		if err := securejson.Unmarshal([]byte(text), &root); err != nil {
			return nil, nil, "", err
		}
		// Mirrors TS arrayOutputStrategy.validateFinalResult: the value must
		// be an object holding an `elements` array.
		wrapper, _ := root.(map[string]interface{})
		arr, ok := wrapper["elements"].([]interface{})
		if !ok {
			return nil, nil, "", objectTypeValidationError(root, "value must be an object that contains an array of elements", nil)
		}
		resultArray := make([]interface{}, len(arr))
		for i, element := range arr {
			element = schema.ApplyDefaults(element, s)
			if err := s.Validator().Validate(element); err != nil {
				return nil, nil, "", objectTypeValidationError(element, err.Error(), err)
			}
			resultArray[i] = sfStripUnknown(s, element)
		}
		return resultArray, resultArray, "", nil
	case ObjectModeEnum:
		var root interface{}
		if err := securejson.Unmarshal([]byte(text), &root); err != nil {
			return nil, nil, "", err
		}
		// Mirrors TS enumOutputStrategy.validateFinalResult.
		wrapper, _ := root.(map[string]interface{})
		selected, ok := wrapper["result"].(string)
		if !ok {
			return nil, nil, "", objectTypeValidationError(root, `value must be an object that contains a string in the "result" property.`, nil)
		}
		for _, enumVal := range enumValues {
			if selected == enumVal {
				return selected, nil, selected, nil
			}
		}
		return nil, nil, "", objectTypeValidationError(root, "value must be a string in the enum", nil)
	case ObjectModeNoSchema:
		var obj interface{}
		if err := securejson.Unmarshal([]byte(text), &obj); err != nil {
			return nil, nil, "", err
		}
		return obj, nil, "", nil
	default:
		return nil, nil, "", fmt.Errorf("invalid output mode: %s", mode)
	}
}

// ObjectOutputMode defines the output mode for structured generation
type ObjectOutputMode string

const (
	// ObjectModeObject returns a single object (default)
	ObjectModeObject ObjectOutputMode = "object"

	// ObjectModeArray returns an array of objects (streaming)
	ObjectModeArray ObjectOutputMode = "array"

	// ObjectModeEnum forces selection from enum values
	ObjectModeEnum ObjectOutputMode = "enum"

	// ObjectModeNoSchema returns raw JSON without validation
	ObjectModeNoSchema ObjectOutputMode = "no-schema"
)

// prepareObjectPrompt builds the prompt for an object call, downloads remote
// files the model cannot read by URL (the same download and SupportedURLs
// handling as GenerateText, TS convertToLanguageModelPrompt) and rejects tool
// calls without results.
func prepareObjectPrompt(ctx context.Context, promptText string, messages []types.Message, system string, allowSystem bool, model provider.LanguageModel, download DownloadFunction) (types.Prompt, error) {
	if err := promptutils.ValidatePromptInput(promptText, messages); err != nil {
		return types.Prompt{}, err
	}
	// TS convertToLanguageModelPrompt logs deprecated "image" parts.
	logPromptDeprecations(promptDeprecationWarnings(messages))
	prompt, err := normalizeModelPrompt(ctx, buildPrompt(promptText, messages, system), allowSystem, effectiveDownload(download), supportedURLChecker(model))
	if err != nil {
		return types.Prompt{}, err
	}
	if err := validateStepToolResults(prompt.Messages, nil); err != nil {
		return types.Prompt{}, err
	}
	return prompt, nil
}

// GenerateObjectOptions contains options for structured object generation
type GenerateObjectOptions struct {
	// Model to use for generation
	Model provider.LanguageModel

	// Prompt can be a simple string or a list of messages
	Prompt   string
	Messages []types.Message
	System   string

	// Instructions is a TypeScript-compatible alias for System.
	// When set, Instructions takes precedence over System.
	Instructions *string

	// AllowSystemMessages permits system-role messages in Messages. Defaults
	// to false, as in TS (allowSystemInMessages): use System or Instructions
	// for system instructions.
	AllowSystemMessages bool

	// AllowSystemInMessages is a TypeScript-compatible alias for
	// AllowSystemMessages. Either field enables system-role messages.
	AllowSystemInMessages bool

	// ExperimentalDownload downloads remote file URLs the model cannot read
	// directly (per its SupportedURLs). Defaults to DefaultDownload, as in
	// GenerateText. Mirrors TS experimental_download.
	ExperimentalDownload DownloadFunction

	// Schema for the output object (not required for no-schema mode)
	Schema schema.Schema

	// Output mode - object, array, enum, or no-schema
	OutputMode ObjectOutputMode

	// Enum values (required for enum mode)
	EnumValues []string

	// Generation parameters
	Temperature      *float64
	MaxTokens        *int
	TopP             *float64
	TopK             *int
	FrequencyPenalty *float64
	PresencePenalty  *float64
	Seed             *int
	// MaxRetries controls transient provider call retries (HTTP 408, 409, 429
	// and 5xx, or errors a provider marks retryable). nil uses the TypeScript
	// SDK default of 2 retries with exponential backoff starting at 2s; set to
	// 0 to disable.
	MaxRetries *int

	// RepairText repairs invalid JSON or schema-invalid object output.
	// Return nil when the output cannot be repaired. Takes precedence over
	// ExperimentalRepairText when both are set (audit row 09a52cb).
	RepairText RepairTextFunc

	// ExperimentalRepairText repairs invalid JSON or schema-invalid object output.
	// Return nil when the output cannot be repaired.
	//
	// Deprecated: use RepairText.
	ExperimentalRepairText RepairTextFunc

	// Additional HTTP headers sent with the request.
	Headers map[string]string

	// Additional provider-specific options.
	ProviderOptions map[string]interface{}

	// SchemaName is an optional name for the output schema.
	SchemaName string

	// SchemaDescription is an optional description for the output schema.
	SchemaDescription string

	// Telemetry configures observability for this operation.
	// When both Telemetry and ExperimentalTelemetry are set, Telemetry wins.
	Telemetry *TelemetrySettings

	// Telemetry configuration for observability.
	//
	// Deprecated: use Telemetry.
	ExperimentalTelemetry *TelemetrySettings

	// ========================================================================
	// Structured Event Callbacks.
	// These callbacks receive typed event structs and are panic-safe.
	// They fire in addition to (not instead of) the legacy OnFinish callback.
	// ========================================================================

	// OnStart is called once before any LLM call is made.
	OnStart func(ctx context.Context, e ObjectOnStartEvent)

	// ExperimentalOnStart is a deprecated alias for OnStart.
	//
	// Deprecated: use OnStart.
	ExperimentalOnStart func(ctx context.Context, e ObjectOnStartEvent)

	// OnStepStart is called just before the provider is called.
	OnStepStart func(ctx context.Context, e ObjectOnStepStartEvent)

	// ExperimentalOnStepStart is a deprecated alias for OnStepStart.
	//
	// Deprecated: use OnStepStart.
	ExperimentalOnStepStart func(ctx context.Context, e ObjectOnStepStartEvent)

	// OnStepEnd is called after the provider returns, before JSON parsing.
	OnStepEnd func(ctx context.Context, e ObjectOnStepFinishEvent)

	// OnStepFinish is called after the provider returns, before JSON parsing.
	//
	// Deprecated: use OnStepEnd.
	OnStepFinish func(ctx context.Context, e ObjectOnStepFinishEvent)

	// OnEnd is called when the operation completes with a typed event.
	// For GenerateObject, the event Error field is always nil.
	OnEnd func(ctx context.Context, e ObjectOnFinishEvent)

	// OnFinishEvent is a deprecated alias for OnEnd.
	//
	// Deprecated: use OnEnd.
	OnFinishEvent func(ctx context.Context, e ObjectOnFinishEvent)

	// Legacy callback — kept for backward compatibility.
	// Prefer OnEnd for structured access.
	OnFinish func(ctx context.Context, result *GenerateObjectResult, userContext interface{})

	// ExperimentalContext allows passing custom context through generation lifecycle
	ExperimentalContext interface{}
}

// resolveObjectOnStart returns onStart if set, else its deprecated alias
// experimentalOnStart.
func resolveObjectOnStart(onStart, experimentalOnStart func(context.Context, ObjectOnStartEvent)) func(context.Context, ObjectOnStartEvent) {
	if onStart != nil {
		return onStart
	}
	return experimentalOnStart
}

// resolveObjectOnStepStart returns onStepStart if set, else its deprecated
// alias experimentalOnStepStart.
func resolveObjectOnStepStart(onStepStart, experimentalOnStepStart func(context.Context, ObjectOnStepStartEvent)) func(context.Context, ObjectOnStepStartEvent) {
	if onStepStart != nil {
		return onStepStart
	}
	return experimentalOnStepStart
}

// resolveObjectOnEnd returns onEnd if set, else its deprecated alias
// onFinishEvent.
func resolveObjectOnEnd(onEnd, onFinishEvent func(context.Context, ObjectOnFinishEvent)) func(context.Context, ObjectOnFinishEvent) {
	if onEnd != nil {
		return onEnd
	}
	return onFinishEvent
}

func resolveObjectOnStepEnd(onStepEnd, onStepFinish func(context.Context, ObjectOnStepFinishEvent)) func(context.Context, ObjectOnStepFinishEvent) {
	if onStepEnd != nil {
		return onStepEnd
	}
	return onStepFinish
}

// GenerateObjectResult contains the result of object generation
type GenerateObjectResult struct {
	// The generated object (unmarshaled JSON)
	Object interface{} `json:"object,omitempty"`

	// For array mode: array of objects
	Array []interface{} `json:"array,omitempty"`

	// For enum mode: selected enum value
	EnumValue string `json:"enumValue,omitempty"`

	// Raw JSON text
	Text string `json:"text,omitempty"`

	// Finish reason
	FinishReason types.FinishReason `json:"finishReason"`

	// Token usage information
	Usage types.Usage `json:"usage"`

	// Warnings from the provider
	Warnings []types.Warning `json:"warnings,omitempty"`

	// Reasoning text generated by the model (if any).
	// Mirrors GenerateObjectResult.reasoning in the TS SDK.
	Reasoning string `json:"reasoning,omitempty"`

	// Request holds raw request metadata (e.g. body sent to the provider).
	// Mirrors GenerateObjectResult.request in the TS SDK.
	Request GenerateStepRequest `json:"request"`

	// Response holds raw response metadata (e.g. body received from the provider).
	// Mirrors GenerateObjectResult.response in the TS SDK.
	Response GenerateStepResponse `json:"response"`

	// ProviderMetadata holds provider-specific metadata.
	// Mirrors GenerateObjectResult.providerMetadata in the TS SDK.
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`

	// streamParts is the full stream StreamObject recorded (FullStream);
	// outputMode is the call's output mode.
	streamParts []ObjectStreamPart
	outputMode  ObjectOutputMode
}

// GenerateObject performs structured object generation.
// The output is a JSON object that conforms to the provided schema.
// Supports multiple output modes: object, array, enum, no-schema.
//
// Deprecated: Use GenerateText with ObjectOutput[T](), ArrayOutput[T](),
// ChoiceOutput(), or JSONOutput() instead. The Output option provides
// type-safe structured generation without a separate function call.
func GenerateObject(ctx context.Context, opts GenerateObjectOptions) (*GenerateObjectResult, error) {
	LogWarnings(LogWarningsOptions{Warnings: []types.Warning{{
		Type:    "deprecated",
		Setting: "generateObject",
		Message: "Use generateText with an output setting instead.",
	}}})
	// Validate options
	if opts.Model == nil {
		return nil, fmt.Errorf("model is required")
	}
	// A typed nil or empty schema wrapper is no schema.
	opts.Schema = schemaOrNil(opts.Schema)
	opts.ExperimentalTelemetry = effectiveTelemetrySettings(opts.Telemetry, opts.ExperimentalTelemetry)
	// The object callback events published on the diagnostic channel are
	// filtered by these settings (TS 8da48db187).
	ctx = withCallbackTelemetry(ctx, opts.ExperimentalTelemetry)
	// TS: system is `instructions ?? system` everywhere.
	opts.System = effectiveSystem(opts.System, opts.Instructions)

	// Set default output mode
	if opts.OutputMode == "" {
		opts.OutputMode = ObjectModeObject
	}
	// Validate mode-specific requirements (TS validateObjectGenerationInput),
	// before maxRetries as TS calls prepareRetries after it.
	if err := validateObjectGenerationInput(opts.OutputMode, opts.Schema != nil, opts.Schema, opts.SchemaName, opts.SchemaDescription, opts.EnumValues); err != nil {
		return nil, err
	}
	maxRetries, maxRetryErr := normalizeObjectMaxRetries(opts.MaxRetries)
	if maxRetryErr != nil {
		return nil, maxRetryErr
	}
	opts.MaxRetries = &maxRetries
	// TS prepareLanguageModelCallOptions(settings) follows prepareRetries.
	if err := validateMaxOutputTokens(opts.MaxTokens); err != nil {
		return nil, err
	}

	// TS generate-object.ts tags every call's headers with `ai/${VERSION}`
	// (`headersWithUserAgent = withUserAgentSuffix(headers ?? {}, ai/${VERSION})`)
	// before building the onStart event, so the tagged value is what
	// reaches both the model call and the onStart/onStepStart callbacks.
	opts.Headers = version.WithUserAgentSuffix(opts.Headers, version.UserAgent())

	// Generate a call ID for correlating all callback events for this call:
	// TS generateObject's generateId, createIdGenerator({prefix: 'aiobj',
	// size: 24}) (generate-object.ts:46,351).
	callID := newObjectID()

	// Extract telemetry info for callback events.

	// Build telemetry bool helpers

	// Fire ExperimentalOnStart before any LLM call.
	Notify(ctx, ObjectOnStartEvent{
		CallID:            callID,
		OperationID:       "ai.generateObject",
		Provider:          opts.Model.Provider(),
		ModelID:           opts.Model.ModelID(),
		System:            opts.System,
		Prompt:            opts.Prompt,
		Messages:          opts.Messages,
		MaxOutputTokens:   opts.MaxTokens,
		Temperature:       opts.Temperature,
		TopP:              opts.TopP,
		TopK:              opts.TopK,
		FrequencyPenalty:  opts.FrequencyPenalty,
		PresencePenalty:   opts.PresencePenalty,
		Seed:              opts.Seed,
		MaxRetries:        *opts.MaxRetries,
		Headers:           opts.Headers,
		ProviderOptions:   opts.ProviderOptions,
		Output:            opts.OutputMode,
		Schema:            objectOutputJSONSchema(opts.OutputMode, opts.Schema, opts.EnumValues),
		SchemaName:        opts.SchemaName,
		SchemaDescription: opts.SchemaDescription,
	}, resolveObjectOnStart(opts.OnStart, opts.ExperimentalOnStart))

	// Route telemetry through the shared Fire* dispatch instead of creating
	// an OTel span directly in core (G4/5d0f18e): with no integration
	// registered this is a no-op, and with one registered it creates exactly
	// one "ai.generateObject" span instead of a duplicate.
	telObjectRecordInputs := opts.ExperimentalTelemetry.ShouldRecordInputs()
	objectMaxRetries := *opts.MaxRetries
	startEvent := telemetry.TelemetryStartEvent{
		CallID:           callID,
		OperationType:    "ai.generateObject",
		ModelProvider:    opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		Settings:         opts.ExperimentalTelemetry,
		Prompt:           telemetryInputValue(opts.ExperimentalTelemetry, opts.Prompt),
		Headers:          opts.Headers,
		MaxOutputTokens:  opts.MaxTokens,
		Temperature:      opts.Temperature,
		TopP:             opts.TopP,
		TopK:             opts.TopK,
		PresencePenalty:  opts.PresencePenalty,
		FrequencyPenalty: opts.FrequencyPenalty,
		Seed:             opts.Seed,
		MaxRetries:       &objectMaxRetries,
		SettingsOutput:   string(opts.OutputMode),
		// TS ai.schema.name/description are plain values; only ai.schema
		// is an input.
		SchemaName:        opts.SchemaName,
		SchemaDescription: opts.SchemaDescription,
	}
	if telObjectRecordInputs {
		startEvent.System = opts.System
		startEvent.Messages = opts.Messages
		startEvent.Schema = objectOutputJSONSchema(opts.OutputMode, opts.Schema, opts.EnumValues)
	}
	ctx = telemetry.FireOnStart(ctx, startEvent)

	callCtx := objectCallCtx{
		callID: callID,
	}

	// Handle different modes
	var result *GenerateObjectResult
	var err error
	switch opts.OutputMode {
	case ObjectModeObject:
		result, err = generateObjectMode(ctx, opts, callCtx)
	case ObjectModeArray:
		result, err = generateArrayMode(ctx, opts, callCtx)
	case ObjectModeEnum:
		result, err = generateEnumMode(ctx, opts, callCtx)
	case ObjectModeNoSchema:
		result, err = generateNoSchemaMode(ctx, opts, callCtx)
	default:
		return nil, fmt.Errorf("unsupported output mode: %s", opts.OutputMode)
	}

	if err != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: err})
		return result, wrapGatewayError(err)
	}
	if result != nil {
		result.outputMode = opts.OutputMode
		telemetry.FireOnEnd(ctx, telemetry.TelemetryFinishEvent{
			CallID:           callID,
			OperationType:    "ai.generateObject",
			Settings:         opts.ExperimentalTelemetry,
			ModelProvider:    opts.Model.Provider(),
			ModelID:          opts.Model.ModelID(),
			FinishReason:     string(result.FinishReason),
			Text:             result.Text,
			Object:           objectResultValue(opts.OutputMode, result),
			ProviderMetadata: result.ProviderMetadata,
			// The whole usage, as StreamObject: TS onObjectOperationEnd also
			// records ai.usage.reasoningTokens and ai.usage.cachedInputTokens.
			Usage: telemetryUsageFromUsage(result.Usage),
		})
	}

	return result, err
}

// objectResultValue returns the TS-equivalent "event.object" value for
// onObjectOperationEnd (legacy-open-telemetry.ts): the parsed object for
// object/no-schema mode, the array for array mode, or the enum string for
// enum mode.
func objectResultValue(mode ObjectOutputMode, r *GenerateObjectResult) interface{} {
	if r == nil {
		return nil
	}
	switch mode {
	case ObjectModeArray:
		return r.Array
	case ObjectModeEnum:
		return r.EnumValue
	default:
		return r.Object
	}
}

// generateObjectMode handles standard object generation
func generateObjectMode(ctx context.Context, opts GenerateObjectOptions, cc objectCallCtx) (*GenerateObjectResult, error) {
	prompt, err := prepareObjectPrompt(ctx, opts.Prompt, opts.Messages, opts.System, allowSystemMessages(opts.AllowSystemMessages, opts.AllowSystemInMessages), opts.Model, opts.ExperimentalDownload)
	if err != nil {
		return nil, err
	}

	genOpts := &provider.GenerateOptions{
		Prompt:           prompt,
		Temperature:      opts.Temperature,
		MaxTokens:        opts.MaxTokens,
		TopP:             opts.TopP,
		TopK:             opts.TopK,
		FrequencyPenalty: opts.FrequencyPenalty,
		PresencePenalty:  opts.PresencePenalty,
		Seed:             opts.Seed,
		Headers:          opts.Headers,
		ProviderOptions:  opts.ProviderOptions,
		ResponseFormat: &provider.ResponseFormat{
			Type:        "json",
			Schema:      objectResponseSchema(opts.Schema),
			Name:        opts.SchemaName,
			Description: opts.SchemaDescription,
		},
		Telemetry: opts.ExperimentalTelemetry,
	}

	// Fire ExperimentalOnStepStart before calling the provider.
	Notify(ctx, ObjectOnStepStartEvent{
		CallID:          cc.callID,
		StepNumber:      0,
		Provider:        opts.Model.Provider(),
		ModelID:         opts.Model.ModelID(),
		ProviderOptions: opts.ProviderOptions,
		Headers:         opts.Headers,
		PromptMessages:  &genOpts.Prompt,
	}, resolveObjectOnStepStart(opts.OnStepStart, opts.ExperimentalOnStepStart))

	// Fire step-start/language-model-call-start telemetry (H3 item 1):
	// GenerateObject previously fired no step/model-call spans at all.
	telStep := fireObjectStepStart(ctx, "ai.generateObject", cc.callID, opts.Model, genOpts, opts.ExperimentalTelemetry)

	genResult, err := doGenerateWithRetry(telStep.modelCallCtx, opts.Model, genOpts, *opts.MaxRetries)
	if err != nil {
		// Close the step span (and, for the GenAI integration, the nested
		// "chat" span) opened by fireObjectStepStart above — otherwise they
		// leak, since no fireObjectStepEnd/fireObjectLanguageModelCallEnd will
		// ever run for this step (H4 item 2).
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, err)
		// TS generateObject rethrows the model error unwrapped (the retry utility
		// builds the RetryError around it).
		return nil, err
	}

	// A response without any text fails before the step-end event, as in TS
	// generateObject (extractTextContent(content) === undefined).
	if noResponseErr := generateObjectNoResponseError(genResult, opts.Model); noResponseErr != nil {
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, noResponseErr)
		return nil, noResponseErr
	}

	// Log model warnings once per model call (TS generate-object.ts
	// logWarnings, called right after the model call and before the
	// step-finish event is built).
	logModelWarnings(genResult.Warnings, opts.Model.Provider(), opts.Model.ModelID())

	reasoning := extractObjectReasoning(genResult)

	reqMeta := generateStepRequestOf(types.StepRequest{Body: genResult.RawRequest, URL: urlnorm.RequestOrigin(genResult.RequestURL)})
	resMeta := generateStepResponseFromGenerateResult(opts.Model, genResult)

	// Fire OnStepFinish after provider returns, BEFORE JSON parsing.
	Notify(ctx, ObjectOnStepFinishEvent{
		CallID:           cc.callID,
		StepNumber:       0,
		Provider:         opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		ObjectText:       genResult.Text,
		Reasoning:        reasoning,
		Warnings:         genResult.Warnings,
		Request:          reqMeta,
		Response:         resMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}, resolveObjectOnStepEnd(opts.OnStepEnd, opts.OnStepFinish))
	// The telemetry step end follows the user callback (TS
	// notify([onStepEnd, telemetry.onObjectStepEnd])).
	fireObjectLanguageModelCallEnd(telStep, opts.Model, opts.ExperimentalTelemetry, genResult.FinishReason, genResult.Usage, generateResultContentParts(genResult), resMeta.ID, genResult.ProviderMetadata, reqMeta.URL)
	fireObjectStepEnd(telStep, "ai.generateObject", opts.ExperimentalTelemetry, genResult.FinishReason, genResult.Usage, genResult.Text, resMeta.ID, resMeta.ModelID, resMeta.Timestamp, genResult.ProviderMetadata, time.Time{})

	obj, _, _, err := parseGenerateObjectResult(structuredParseResult(genResult), ObjectModeObject, opts.Schema, nil, opts.Model)
	repairTextFn := effectiveRepairText(opts.RepairText, opts.ExperimentalRepairText)
	if err != nil && repairTextFn != nil {
		repairedText, repairErr := attemptRepair(ctx, repairTextFn, structuredParseText(genResult), err)
		if repairErr != nil {
			return nil, repairErr
		}
		if repairedText != nil && *repairedText != structuredParseText(genResult) {
			repairedResult := *genResult
			repairedResult.Text = *repairedText
			obj, _, _, err = parseObjectResult(&repairedResult, ObjectModeObject, opts.Schema, nil, opts.Model)
		}
	}
	if err != nil {
		return nil, err
	}

	result := &GenerateObjectResult{
		Object:           obj,
		Text:             genResult.Text,
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		Warnings:         genResult.Warnings,
		Reasoning:        reasoning,
		Request:          reqMeta,
		Response:         resMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}

	// Fire OnFinishEvent after successful parse.
	Notify(ctx, ObjectOnFinishEvent{
		CallID:           cc.callID,
		Object:           obj,
		Error:            nil,
		Reasoning:        reasoning,
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		Warnings:         genResult.Warnings,
		Request:          reqMeta,
		Response:         resMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}, resolveObjectOnEnd(opts.OnEnd, opts.OnFinishEvent))

	if opts.OnFinish != nil {
		_ = guard.Call("callback", func() { opts.OnFinish(ctx, result, opts.ExperimentalContext) })
	}

	return result, nil
}

// generateArrayMode handles array generation
func generateArrayMode(ctx context.Context, opts GenerateObjectOptions, cc objectCallCtx) (*GenerateObjectResult, error) {
	prompt, err := prepareObjectPrompt(ctx, opts.Prompt, opts.Messages, opts.System, allowSystemMessages(opts.AllowSystemMessages, opts.AllowSystemInMessages), opts.Model, opts.ExperimentalDownload)
	if err != nil {
		return nil, err
	}

	// Build the wrapped array schema matching TS SDK's arrayOutputStrategy.jsonSchema():
	// { type: 'object', properties: { elements: { type: 'array', items: itemSchema } }, required: ['elements'] }
	// This wrapper is required because most LLMs cannot generate a top-level JSON array directly.
	itemSchemaMap := cloneSchemaMap(schemaToMap(opts.Schema))
	if itemSchemaMap == nil {
		itemSchemaMap = map[string]interface{}{}
	}
	// Remove $schema from item schema (mirrors TS: const { $schema, ...itemSchema } = ...)
	delete(itemSchemaMap, "$schema")
	// Hoist definitions/$defs to the wrapper root: see hoistSchemaDefs (audit
	// row 72ec74f / WG4).
	rootDefs := hoistSchemaDefs(itemSchemaMap)
	wrappedArraySchema := map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#",
		"type":    "object",
		"properties": map[string]interface{}{
			"elements": map[string]interface{}{
				"type":  "array",
				"items": itemSchemaMap,
			},
		},
		"required":             []string{"elements"},
		"additionalProperties": false,
	}
	for k, v := range rootDefs {
		wrappedArraySchema[k] = v
	}
	var wireArraySchema interface{} = wrappedArraySchema
	if ordered, ok := orderedArrayResponseSchema(opts.Schema, nil, nil); ok {
		wireArraySchema = ordered
	}

	genOpts := &provider.GenerateOptions{
		Prompt:           prompt,
		Temperature:      opts.Temperature,
		MaxTokens:        opts.MaxTokens,
		TopP:             opts.TopP,
		TopK:             opts.TopK,
		FrequencyPenalty: opts.FrequencyPenalty,
		PresencePenalty:  opts.PresencePenalty,
		Seed:             opts.Seed,
		Headers:          opts.Headers,
		ProviderOptions:  opts.ProviderOptions,
		ResponseFormat: &provider.ResponseFormat{
			Type:        "json",
			Schema:      wireArraySchema,
			Name:        opts.SchemaName,
			Description: opts.SchemaDescription,
		},
		Telemetry: opts.ExperimentalTelemetry,
	}

	Notify(ctx, ObjectOnStepStartEvent{
		CallID:          cc.callID,
		StepNumber:      0,
		Provider:        opts.Model.Provider(),
		ModelID:         opts.Model.ModelID(),
		ProviderOptions: opts.ProviderOptions,
		Headers:         opts.Headers,
		PromptMessages:  &genOpts.Prompt,
	}, resolveObjectOnStepStart(opts.OnStepStart, opts.ExperimentalOnStepStart))

	telStep := fireObjectStepStart(ctx, "ai.generateObject", cc.callID, opts.Model, genOpts, opts.ExperimentalTelemetry)

	genResult, err := doGenerateWithRetry(telStep.modelCallCtx, opts.Model, genOpts, *opts.MaxRetries)
	if err != nil {
		// Close the step span (and, for the GenAI integration, the nested
		// "chat" span) opened by fireObjectStepStart above — otherwise they
		// leak, since no fireObjectStepEnd/fireObjectLanguageModelCallEnd will
		// ever run for this step (H4 item 2).
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, err)
		// TS generateObject rethrows the model error unwrapped (the retry utility
		// builds the RetryError around it).
		return nil, err
	}

	// A response without any text fails before the step-end event, as in TS
	// generateObject (extractTextContent(content) === undefined).
	if noResponseErr := generateObjectNoResponseError(genResult, opts.Model); noResponseErr != nil {
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, noResponseErr)
		return nil, noResponseErr
	}

	// Log model warnings once per model call (TS generate-object.ts
	// logWarnings, called right after the model call and before the
	// step-finish event is built).
	logModelWarnings(genResult.Warnings, opts.Model.Provider(), opts.Model.ModelID())

	arrayReasoning := extractObjectReasoning(genResult)

	arrReqMeta := generateStepRequestOf(types.StepRequest{Body: genResult.RawRequest, URL: urlnorm.RequestOrigin(genResult.RequestURL)})
	arrResMeta := generateStepResponseFromGenerateResult(opts.Model, genResult)

	Notify(ctx, ObjectOnStepFinishEvent{
		CallID:           cc.callID,
		StepNumber:       0,
		Provider:         opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		ObjectText:       genResult.Text,
		Reasoning:        arrayReasoning,
		Warnings:         genResult.Warnings,
		Request:          arrReqMeta,
		Response:         arrResMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}, resolveObjectOnStepEnd(opts.OnStepEnd, opts.OnStepFinish))
	// The telemetry step end follows the user callback (TS
	// notify([onStepEnd, telemetry.onObjectStepEnd])).
	fireObjectLanguageModelCallEnd(telStep, opts.Model, opts.ExperimentalTelemetry, genResult.FinishReason, genResult.Usage, generateResultContentParts(genResult), arrResMeta.ID, genResult.ProviderMetadata, arrReqMeta.URL)
	fireObjectStepEnd(telStep, "ai.generateObject", opts.ExperimentalTelemetry, genResult.FinishReason, genResult.Usage, genResult.Text, arrResMeta.ID, arrResMeta.ModelID, arrResMeta.Timestamp, genResult.ProviderMetadata, time.Time{})

	_, arr, _, err := parseGenerateObjectResult(structuredParseResult(genResult), ObjectModeArray, opts.Schema, nil, opts.Model)
	repairTextFn := effectiveRepairText(opts.RepairText, opts.ExperimentalRepairText)
	if err != nil && repairTextFn != nil {
		repairedText, repairErr := attemptRepair(ctx, repairTextFn, structuredParseText(genResult), err)
		if repairErr != nil {
			return nil, repairErr
		}
		if repairedText != nil && *repairedText != structuredParseText(genResult) {
			repairedResult := *genResult
			repairedResult.Text = *repairedText
			_, arr, _, err = parseObjectResult(&repairedResult, ObjectModeArray, opts.Schema, nil, opts.Model)
		}
	}
	if err != nil {
		return nil, err
	}

	result := &GenerateObjectResult{
		Array:            arr,
		Text:             genResult.Text,
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		Warnings:         genResult.Warnings,
		Reasoning:        arrayReasoning,
		Request:          arrReqMeta,
		Response:         arrResMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}

	Notify(ctx, ObjectOnFinishEvent{
		CallID:           cc.callID,
		Object:           arr,
		Error:            nil,
		Reasoning:        arrayReasoning,
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		Warnings:         genResult.Warnings,
		Request:          arrReqMeta,
		Response:         arrResMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}, resolveObjectOnEnd(opts.OnEnd, opts.OnFinishEvent))

	if opts.OnFinish != nil {
		_ = guard.Call("callback", func() { opts.OnFinish(ctx, result, opts.ExperimentalContext) })
	}

	return result, nil
}

// generateEnumMode handles enum selection.
// Mirrors the TS SDK's enumOutputStrategy.jsonSchema(): wraps enum values in an object
// { type: 'object', properties: { result: { type: 'string', enum: [...] } }, required: ['result'] }
// because most LLMs cannot generate a top-level enum value directly.
// The model outputs { "result": "value" } and we extract value.result.
func generateEnumMode(ctx context.Context, opts GenerateObjectOptions, cc objectCallCtx) (*GenerateObjectResult, error) {
	prompt, err := prepareObjectPrompt(ctx, opts.Prompt, opts.Messages, opts.System, allowSystemMessages(opts.AllowSystemMessages, opts.AllowSystemInMessages), opts.Model, opts.ExperimentalDownload)
	if err != nil {
		return nil, err
	}

	// Build the wrapped enum schema matching TS SDK's enumOutputStrategy.jsonSchema().
	enumVals := make([]interface{}, len(opts.EnumValues))
	for i, v := range opts.EnumValues {
		enumVals[i] = v
	}
	wrappedEnumSchema := map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#",
		"type":    "object",
		"properties": map[string]interface{}{
			"result": map[string]interface{}{
				"type": "string",
				"enum": enumVals,
			},
		},
		"required":             []string{"result"},
		"additionalProperties": false,
	}

	genOpts := &provider.GenerateOptions{
		Prompt:           prompt,
		Temperature:      opts.Temperature,
		MaxTokens:        opts.MaxTokens,
		TopP:             opts.TopP,
		TopK:             opts.TopK,
		FrequencyPenalty: opts.FrequencyPenalty,
		PresencePenalty:  opts.PresencePenalty,
		Seed:             opts.Seed,
		Headers:          opts.Headers,
		ProviderOptions:  opts.ProviderOptions,
		ResponseFormat: &provider.ResponseFormat{
			Type:   "json",
			Schema: wrappedEnumSchema,
		},
		Telemetry: opts.ExperimentalTelemetry,
	}

	Notify(ctx, ObjectOnStepStartEvent{
		CallID:          cc.callID,
		StepNumber:      0,
		Provider:        opts.Model.Provider(),
		ModelID:         opts.Model.ModelID(),
		ProviderOptions: opts.ProviderOptions,
		Headers:         opts.Headers,
		PromptMessages:  &genOpts.Prompt,
	}, resolveObjectOnStepStart(opts.OnStepStart, opts.ExperimentalOnStepStart))

	telStep := fireObjectStepStart(ctx, "ai.generateObject", cc.callID, opts.Model, genOpts, opts.ExperimentalTelemetry)

	genResult, err := doGenerateWithRetry(telStep.modelCallCtx, opts.Model, genOpts, *opts.MaxRetries)
	if err != nil {
		// Close the step span (and, for the GenAI integration, the nested
		// "chat" span) opened by fireObjectStepStart above — otherwise they
		// leak, since no fireObjectStepEnd/fireObjectLanguageModelCallEnd will
		// ever run for this step (H4 item 2).
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, err)
		// TS generateObject rethrows the model error unwrapped (the retry utility
		// builds the RetryError around it).
		return nil, err
	}

	// A response without any text fails before the step-end event, as in TS
	// generateObject (extractTextContent(content) === undefined).
	if noResponseErr := generateObjectNoResponseError(genResult, opts.Model); noResponseErr != nil {
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, noResponseErr)
		return nil, noResponseErr
	}

	// Log model warnings once per model call (TS generate-object.ts
	// logWarnings, called right after the model call and before the
	// step-finish event is built).
	logModelWarnings(genResult.Warnings, opts.Model.Provider(), opts.Model.ModelID())

	enumReasoning := extractObjectReasoning(genResult)

	enumReqMeta := generateStepRequestOf(types.StepRequest{Body: genResult.RawRequest, URL: urlnorm.RequestOrigin(genResult.RequestURL)})
	enumResMeta := generateStepResponseFromGenerateResult(opts.Model, genResult)

	Notify(ctx, ObjectOnStepFinishEvent{
		CallID:           cc.callID,
		StepNumber:       0,
		Provider:         opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		ObjectText:       genResult.Text,
		Reasoning:        enumReasoning,
		Warnings:         genResult.Warnings,
		Request:          enumReqMeta,
		Response:         enumResMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}, resolveObjectOnStepEnd(opts.OnStepEnd, opts.OnStepFinish))
	// The telemetry step end follows the user callback (TS
	// notify([onStepEnd, telemetry.onObjectStepEnd])).
	fireObjectLanguageModelCallEnd(telStep, opts.Model, opts.ExperimentalTelemetry, genResult.FinishReason, genResult.Usage, generateResultContentParts(genResult), enumResMeta.ID, genResult.ProviderMetadata, enumReqMeta.URL)
	fireObjectStepEnd(telStep, "ai.generateObject", opts.ExperimentalTelemetry, genResult.FinishReason, genResult.Usage, genResult.Text, enumResMeta.ID, enumResMeta.ModelID, enumResMeta.Timestamp, genResult.ProviderMetadata, time.Time{})

	_, _, selectedValue, err := parseGenerateObjectResult(structuredParseResult(genResult), ObjectModeEnum, nil, opts.EnumValues, opts.Model)
	repairTextFn := effectiveRepairText(opts.RepairText, opts.ExperimentalRepairText)
	if err != nil && repairTextFn != nil {
		repairedText, repairErr := attemptRepair(ctx, repairTextFn, structuredParseText(genResult), err)
		if repairErr != nil {
			return nil, repairErr
		}
		if repairedText != nil && *repairedText != structuredParseText(genResult) {
			repairedResult := *genResult
			repairedResult.Text = *repairedText
			_, _, selectedValue, err = parseObjectResult(&repairedResult, ObjectModeEnum, nil, opts.EnumValues, opts.Model)
		}
	}
	if err != nil {
		return nil, err
	}

	result := &GenerateObjectResult{
		EnumValue:        selectedValue,
		Text:             genResult.Text,
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		Warnings:         genResult.Warnings,
		Reasoning:        enumReasoning,
		Request:          enumReqMeta,
		Response:         enumResMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}

	Notify(ctx, ObjectOnFinishEvent{
		CallID:           cc.callID,
		Object:           selectedValue,
		Error:            nil,
		Reasoning:        enumReasoning,
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		Warnings:         genResult.Warnings,
		Request:          enumReqMeta,
		Response:         enumResMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}, resolveObjectOnEnd(opts.OnEnd, opts.OnFinishEvent))

	if opts.OnFinish != nil {
		_ = guard.Call("callback", func() { opts.OnFinish(ctx, result, opts.ExperimentalContext) })
	}

	return result, nil
}

// enumSchemaWrapper wraps a plain map[string]interface{} so it satisfies
// the schema.Schema interface required by provider.ResponseFormat.Schema.
// Used by generateEnumMode to pass the { "enum": [...] } JSON schema.
type enumSchemaWrapper struct {
	m map[string]interface{}
}

func (e enumSchemaWrapper) JSONSchema() map[string]interface{} { return e.m }
func (e enumSchemaWrapper) Validator() schema.Validator        { return noopValidator{jsonSchema: e.m} }

type noopValidator struct {
	jsonSchema map[string]interface{}
}

func (n noopValidator) Validate(_ interface{}) error       { return nil }
func (n noopValidator) JSONSchema() map[string]interface{} { return n.jsonSchema }

// generateNoSchemaMode handles raw JSON generation without validation
func generateNoSchemaMode(ctx context.Context, opts GenerateObjectOptions, cc objectCallCtx) (*GenerateObjectResult, error) {
	prompt, err := prepareObjectPrompt(ctx, opts.Prompt, opts.Messages, opts.System, allowSystemMessages(opts.AllowSystemMessages, opts.AllowSystemInMessages), opts.Model, opts.ExperimentalDownload)
	if err != nil {
		return nil, err
	}

	genOpts := &provider.GenerateOptions{
		Prompt:           prompt,
		Temperature:      opts.Temperature,
		MaxTokens:        opts.MaxTokens,
		TopP:             opts.TopP,
		TopK:             opts.TopK,
		FrequencyPenalty: opts.FrequencyPenalty,
		PresencePenalty:  opts.PresencePenalty,
		Seed:             opts.Seed,
		Headers:          opts.Headers,
		ProviderOptions:  opts.ProviderOptions,
		ResponseFormat: &provider.ResponseFormat{
			Type: "json",
		},
		Telemetry: opts.ExperimentalTelemetry,
	}

	Notify(ctx, ObjectOnStepStartEvent{
		CallID:          cc.callID,
		StepNumber:      0,
		Provider:        opts.Model.Provider(),
		ModelID:         opts.Model.ModelID(),
		ProviderOptions: opts.ProviderOptions,
		Headers:         opts.Headers,
		PromptMessages:  &genOpts.Prompt,
	}, resolveObjectOnStepStart(opts.OnStepStart, opts.ExperimentalOnStepStart))

	telStep := fireObjectStepStart(ctx, "ai.generateObject", cc.callID, opts.Model, genOpts, opts.ExperimentalTelemetry)

	genResult, err := doGenerateWithRetry(telStep.modelCallCtx, opts.Model, genOpts, *opts.MaxRetries)
	if err != nil {
		// Close the step span (and, for the GenAI integration, the nested
		// "chat" span) opened by fireObjectStepStart above — otherwise they
		// leak, since no fireObjectStepEnd/fireObjectLanguageModelCallEnd will
		// ever run for this step (H4 item 2).
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, err)
		// TS generateObject rethrows the model error unwrapped (the retry utility
		// builds the RetryError around it).
		return nil, err
	}

	// A response without any text fails before the step-end event, as in TS
	// generateObject (extractTextContent(content) === undefined).
	if noResponseErr := generateObjectNoResponseError(genResult, opts.Model); noResponseErr != nil {
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, noResponseErr)
		return nil, noResponseErr
	}

	// Log model warnings once per model call (TS generate-object.ts
	// logWarnings, called right after the model call and before the
	// step-finish event is built).
	logModelWarnings(genResult.Warnings, opts.Model.Provider(), opts.Model.ModelID())

	noSchemaReasoning := extractObjectReasoning(genResult)

	nsReqMeta := generateStepRequestOf(types.StepRequest{Body: genResult.RawRequest, URL: urlnorm.RequestOrigin(genResult.RequestURL)})
	nsResMeta := generateStepResponseFromGenerateResult(opts.Model, genResult)

	Notify(ctx, ObjectOnStepFinishEvent{
		CallID:           cc.callID,
		StepNumber:       0,
		Provider:         opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		ObjectText:       genResult.Text,
		Reasoning:        noSchemaReasoning,
		Warnings:         genResult.Warnings,
		Request:          nsReqMeta,
		Response:         nsResMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}, resolveObjectOnStepEnd(opts.OnStepEnd, opts.OnStepFinish))
	// The telemetry step end follows the user callback (TS
	// notify([onStepEnd, telemetry.onObjectStepEnd])).
	fireObjectLanguageModelCallEnd(telStep, opts.Model, opts.ExperimentalTelemetry, genResult.FinishReason, genResult.Usage, generateResultContentParts(genResult), nsResMeta.ID, genResult.ProviderMetadata, nsReqMeta.URL)
	fireObjectStepEnd(telStep, "ai.generateObject", opts.ExperimentalTelemetry, genResult.FinishReason, genResult.Usage, genResult.Text, nsResMeta.ID, nsResMeta.ModelID, nsResMeta.Timestamp, genResult.ProviderMetadata, time.Time{})

	obj, _, _, err := parseGenerateObjectResult(structuredParseResult(genResult), ObjectModeNoSchema, nil, nil, opts.Model)
	repairTextFn := effectiveRepairText(opts.RepairText, opts.ExperimentalRepairText)
	if err != nil && repairTextFn != nil {
		repairedText, repairErr := attemptRepair(ctx, repairTextFn, structuredParseText(genResult), err)
		if repairErr != nil {
			return nil, repairErr
		}
		if repairedText != nil && *repairedText != structuredParseText(genResult) {
			repairedResult := *genResult
			repairedResult.Text = *repairedText
			obj, _, _, err = parseObjectResult(&repairedResult, ObjectModeNoSchema, nil, nil, opts.Model)
		}
	}
	if err != nil {
		return nil, err
	}

	result := &GenerateObjectResult{
		Object:           obj,
		Text:             genResult.Text,
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		Warnings:         genResult.Warnings,
		Reasoning:        noSchemaReasoning,
		Request:          nsReqMeta,
		Response:         nsResMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}

	Notify(ctx, ObjectOnFinishEvent{
		CallID:           cc.callID,
		Object:           obj,
		Error:            nil,
		Reasoning:        noSchemaReasoning,
		FinishReason:     genResult.FinishReason,
		Usage:            genResult.Usage,
		Warnings:         genResult.Warnings,
		Request:          nsReqMeta,
		Response:         nsResMeta,
		ProviderMetadata: genResult.ProviderMetadata,
	}, resolveObjectOnEnd(opts.OnEnd, opts.OnFinishEvent))

	if opts.OnFinish != nil {
		_ = guard.Call("callback", func() { opts.OnFinish(ctx, result, opts.ExperimentalContext) })
	}

	return result, nil
}

// GenerateObjectInto is a convenience function that unmarshals the result into a provided struct
func GenerateObjectInto(ctx context.Context, opts GenerateObjectOptions, target interface{}) error {
	result, err := GenerateObject(ctx, opts)
	if err != nil {
		return err
	}

	// Unmarshal into target
	jsonBytes, err := jsonstr.Marshal(result.Object)
	if err != nil {
		return fmt.Errorf("failed to marshal result: %w", err)
	}

	if err := jsonstr.StdUnmarshal(jsonBytes, target); err != nil {
		return fmt.Errorf("failed to unmarshal into target: %w", err)
	}

	return nil
}

// StreamObjectOptions contains options for streaming object generation
type StreamObjectOptions struct {
	// Model to use for generation
	Model provider.LanguageModel

	// Prompt can be a simple string or a list of messages
	Prompt   string
	Messages []types.Message
	System   string

	// Instructions is a TypeScript-compatible alias for System.
	// When set, Instructions takes precedence over System.
	Instructions *string

	// AllowSystemMessages permits system-role messages in Messages. Defaults
	// to false, as in TS (allowSystemInMessages): use System or Instructions
	// for system instructions.
	AllowSystemMessages bool

	// AllowSystemInMessages is a TypeScript-compatible alias for
	// AllowSystemMessages. Either field enables system-role messages.
	AllowSystemInMessages bool

	// ExperimentalDownload downloads remote file URLs the model cannot read
	// directly (per its SupportedURLs). Defaults to DefaultDownload, as in
	// GenerateText. Mirrors TS experimental_download.
	ExperimentalDownload DownloadFunction

	// Schema for the output object
	Schema schema.Schema

	// Output mode - object, array, enum, or no-schema
	OutputMode ObjectOutputMode

	// Enum values (required for enum mode)
	EnumValues []string

	// Generation parameters
	Temperature      *float64
	MaxTokens        *int
	TopP             *float64
	TopK             *int
	FrequencyPenalty *float64
	PresencePenalty  *float64
	Seed             *int
	// MaxRetries controls transient provider call retries (HTTP 408, 409, 429
	// and 5xx, or errors a provider marks retryable). nil uses the TypeScript
	// SDK default of 2 retries with exponential backoff starting at 2s; set to
	// 0 to disable.
	MaxRetries *int

	// RepairText repairs invalid JSON or schema-invalid object output.
	// Return nil when the output cannot be repaired. Takes precedence over
	// ExperimentalRepairText when both are set (audit row 09a52cb).
	RepairText RepairTextFunc

	// ExperimentalRepairText repairs invalid JSON or schema-invalid object output.
	// Return nil when the output cannot be repaired.
	//
	// Deprecated: use RepairText.
	ExperimentalRepairText RepairTextFunc

	// Additional HTTP headers sent with the request.
	Headers map[string]string

	// Additional provider-specific options.
	ProviderOptions map[string]interface{}

	// SchemaName is an optional name for the output schema.
	SchemaName string

	// SchemaDescription is an optional description for the output schema.
	SchemaDescription string

	// Telemetry configures observability for this operation.
	// When both Telemetry and ExperimentalTelemetry are set, Telemetry wins.
	Telemetry *TelemetrySettings

	// Telemetry configuration for observability.
	//
	// Deprecated: use Telemetry.
	ExperimentalTelemetry *TelemetrySettings

	// ========================================================================
	// Structured Event Callbacks.
	// These callbacks receive typed event structs and are panic-safe.
	// ========================================================================

	// OnStart is called once before any LLM call is made.
	OnStart func(ctx context.Context, e ObjectOnStartEvent)

	// ExperimentalOnStart is a deprecated alias for OnStart.
	//
	// Deprecated: use OnStart.
	ExperimentalOnStart func(ctx context.Context, e ObjectOnStartEvent)

	// OnStepStart is called just before the provider is called.
	OnStepStart func(ctx context.Context, e ObjectOnStepStartEvent)

	// ExperimentalOnStepStart is a deprecated alias for OnStepStart.
	//
	// Deprecated: use OnStepStart.
	ExperimentalOnStepStart func(ctx context.Context, e ObjectOnStepStartEvent)

	// OnStepEnd is called after the stream ends and its final JSON has been
	// parsed (and repaired), before OnEnd, as TS stream-object.ts parses in
	// the finish part handler and notifies onStepEnd in its flush handler.
	OnStepEnd func(ctx context.Context, e ObjectOnStepFinishEvent)

	// OnStepFinish is a deprecated alias for OnStepEnd.
	//
	// Deprecated: use OnStepEnd.
	OnStepFinish func(ctx context.Context, e ObjectOnStepFinishEvent)

	// OnEnd is called when the operation completes.
	// For StreamObject, the event Error field may be set if parsing failed.
	OnEnd func(ctx context.Context, e ObjectOnFinishEvent)

	// OnFinishEvent is a deprecated alias for OnEnd.
	//
	// Deprecated: use OnEnd.
	OnFinishEvent func(ctx context.Context, e ObjectOnFinishEvent)

	// OnError is called when the stream itself encounters an error.
	// This is separate from parse/validation errors reported via OnFinishEvent.
	OnError func(ctx context.Context, err error)

	// OnStreamPart receives each part of the object stream as it happens (TS
	// result.fullStream): an "object" part with the new partial object and a
	// "text-delta" part with its text, an "error" part, and the "finish"
	// part. The same parts are on the result (FullStream, TextStream,
	// ElementStream) once StreamObject returns. Panic-safe.
	OnStreamPart func(part ObjectStreamPart)

	// Legacy callbacks — kept for backward compatibility.
	OnChunk  func(partialObject interface{})
	OnFinish func(ctx context.Context, result *GenerateObjectResult, userContext interface{})

	// ExperimentalContext allows passing custom context through generation lifecycle
	ExperimentalContext interface{}
}

// streamObjectPrepError notifies OnError of a failure before the model
// call (prompt preparation, a failed download, the response format): TS
// streamObject's catch enqueues an error part after telemetry onError, and
// its event processor notifies onError with wrapGatewayError(error)
// (stream-object.ts:532-541, 948-960).
func streamObjectPrepError(ctx context.Context, opts StreamObjectOptions, err error) {
	if opts.OnError == nil {
		return
	}
	wrapped := wrapGatewayError(err)
	_ = guard.Call("callback", func() { opts.OnError(ctx, wrapped) })
}

// StreamObject performs streaming object generation.
// As JSON is streamed, partial objects are parsed and validated.
//
// Deprecated: Use StreamText with ObjectOutput[T]() or ArrayOutput[T]()
// instead. The Output option provides type-safe structured streaming with
// PartialOutput() for incremental results.
func StreamObject(ctx context.Context, opts StreamObjectOptions) (*GenerateObjectResult, error) {
	LogWarnings(LogWarningsOptions{Warnings: []types.Warning{{
		Type:    "deprecated",
		Setting: "streamObject",
		Message: "Use streamText with an output setting instead.",
	}}})
	// Validate options
	if opts.Model == nil {
		return nil, fmt.Errorf("model is required")
	}
	// A typed nil or empty schema wrapper is no schema.
	opts.Schema = schemaOrNil(opts.Schema)
	opts.ExperimentalTelemetry = effectiveTelemetrySettings(opts.Telemetry, opts.ExperimentalTelemetry)
	// The object callback events published on the diagnostic channel are
	// filtered by these settings (TS 8da48db187).
	ctx = withCallbackTelemetry(ctx, opts.ExperimentalTelemetry)
	// TS: system is `instructions ?? system` everywhere.
	opts.System = effectiveSystem(opts.System, opts.Instructions)
	if opts.OutputMode == "" {
		opts.OutputMode = ObjectModeObject
	}
	// TS streamObject validates the output settings before its result's
	// constructor calls prepareRetries.
	if err := validateObjectGenerationInput(opts.OutputMode, opts.Schema != nil, opts.Schema, opts.SchemaName, opts.SchemaDescription, opts.EnumValues); err != nil {
		return nil, err
	}
	maxRetries, maxRetryErr := normalizeObjectMaxRetries(opts.MaxRetries)
	if maxRetryErr != nil {
		return nil, maxRetryErr
	}
	opts.MaxRetries = &maxRetries
	// TS prepareLanguageModelCallOptions(settings) follows prepareRetries.
	if err := validateMaxOutputTokens(opts.MaxTokens); err != nil {
		return nil, err
	}

	// Generate call ID and extract telemetry info for callback events.
	// TS streamObject's callId comes from its generateId,
	// createIdGenerator({prefix: 'aiobj', size: 24}) (stream-object.ts:70,570).
	callID := newObjectID()

	// Fire ExperimentalOnStart before any LLM call.
	Notify(ctx, ObjectOnStartEvent{
		CallID:            callID,
		OperationID:       "ai.streamObject",
		Provider:          opts.Model.Provider(),
		ModelID:           opts.Model.ModelID(),
		System:            opts.System,
		Prompt:            opts.Prompt,
		Messages:          opts.Messages,
		MaxOutputTokens:   opts.MaxTokens,
		Temperature:       opts.Temperature,
		TopP:              opts.TopP,
		TopK:              opts.TopK,
		FrequencyPenalty:  opts.FrequencyPenalty,
		PresencePenalty:   opts.PresencePenalty,
		Seed:              opts.Seed,
		MaxRetries:        *opts.MaxRetries,
		Headers:           opts.Headers,
		ProviderOptions:   opts.ProviderOptions,
		Output:            opts.OutputMode,
		Schema:            objectOutputJSONSchema(opts.OutputMode, opts.Schema, opts.EnumValues),
		SchemaName:        opts.SchemaName,
		SchemaDescription: opts.SchemaDescription,
	}, resolveObjectOnStart(opts.OnStart, opts.ExperimentalOnStart))

	// Route telemetry through the shared Fire* dispatch (H3 item 1):
	// StreamObject previously fired no telemetry spans whatsoever, unlike
	// GenerateObject/GenerateText/StreamText.
	streamObjectRecordInputs := opts.ExperimentalTelemetry.ShouldRecordInputs()
	streamObjectMaxRetries := *opts.MaxRetries
	startEvent := telemetry.TelemetryStartEvent{
		CallID:           callID,
		OperationType:    "ai.streamObject",
		ModelProvider:    opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		Settings:         opts.ExperimentalTelemetry,
		Prompt:           telemetryInputValue(opts.ExperimentalTelemetry, opts.Prompt),
		Headers:          opts.Headers,
		MaxOutputTokens:  opts.MaxTokens,
		Temperature:      opts.Temperature,
		TopP:             opts.TopP,
		TopK:             opts.TopK,
		PresencePenalty:  opts.PresencePenalty,
		FrequencyPenalty: opts.FrequencyPenalty,
		Seed:             opts.Seed,
		MaxRetries:       &streamObjectMaxRetries,
		SettingsOutput:   string(opts.OutputMode),
		// TS ai.schema.name/description are plain values; only ai.schema
		// is an input.
		SchemaName:        opts.SchemaName,
		SchemaDescription: opts.SchemaDescription,
	}
	if streamObjectRecordInputs {
		startEvent.System = opts.System
		startEvent.Messages = opts.Messages
		startEvent.Schema = objectOutputJSONSchema(opts.OutputMode, opts.Schema, opts.EnumValues)
	}
	ctx = telemetry.FireOnStart(ctx, startEvent)

	// Build prompt
	// A failure from here on still closes the root span opened by FireOnStart
	// (TS stream-object.ts reports pipeline errors, including prompt
	// standardization, through telemetry onError).
	prompt, err := prepareObjectPrompt(ctx, opts.Prompt, opts.Messages, opts.System, allowSystemMessages(opts.AllowSystemMessages, opts.AllowSystemInMessages), opts.Model, opts.ExperimentalDownload)
	if err != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: err})
		streamObjectPrepError(ctx, opts, err)
		return nil, err
	}

	// Create streaming generation options
	genOpts := &provider.GenerateOptions{
		Prompt:           prompt,
		Temperature:      opts.Temperature,
		MaxTokens:        opts.MaxTokens,
		TopP:             opts.TopP,
		TopK:             opts.TopK,
		FrequencyPenalty: opts.FrequencyPenalty,
		PresencePenalty:  opts.PresencePenalty,
		Seed:             opts.Seed,
		Headers:          opts.Headers,
		ProviderOptions:  opts.ProviderOptions,
		ResponseFormat:   nil,
		Telemetry:        opts.ExperimentalTelemetry,
	}
	responseFormat, err := buildStreamObjectResponseFormat(opts)
	if err != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: err})
		streamObjectPrepError(ctx, opts, err)
		return nil, err
	}
	genOpts.ResponseFormat = responseFormat

	// Fire ExperimentalOnStepStart before calling the provider.
	Notify(ctx, ObjectOnStepStartEvent{
		CallID:          callID,
		StepNumber:      0,
		Provider:        opts.Model.Provider(),
		ModelID:         opts.Model.ModelID(),
		ProviderOptions: opts.ProviderOptions,
		Headers:         opts.Headers,
		PromptMessages:  &genOpts.Prompt,
	}, resolveObjectOnStepStart(opts.OnStepStart, opts.ExperimentalOnStepStart))

	telStep := fireObjectStepStart(ctx, "ai.streamObject", callID, opts.Model, genOpts, opts.ExperimentalTelemetry)

	stream, err := doStreamWithRetry(telStep.modelCallCtx, opts.Model, genOpts, *opts.MaxRetries)
	if err != nil || stream == nil {
		if err == nil {
			err = errors.New("stream is nil")
		}
		err = wrapGatewayError(err)
		if opts.OnError != nil {
			_ = guard.Call("callback", func() { opts.OnError(ctx, err) })
		}
		// Close the step span (and, for the GenAI integration, the nested
		// "chat" span) opened by fireObjectStepStart above before the root
		// FireOnError call below, which only closes the root span (H4 item 2).
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, err)
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: err})
		// TS streamObject surfaces the model error as is (no "stream error: "
		// message prefix).
		return nil, err
	}
	defer stream.Close() //nolint:errcheck

	// Accumulate text and track partial objects
	var accumulatedText string
	var accumulatedReasoning string
	var lastObject interface{}
	havePartial := false
	// The full stream (TS result.fullStream): parts are recorded on the
	// result and sent to OnStreamPart as they happen. pendingDelta is the
	// text since the last published partial (TS textDelta).
	var streamParts []ObjectStreamPart
	pendingDelta := ""
	emitPart := func(part ObjectStreamPart) {
		streamParts = append(streamParts, part)
		if opts.OnStreamPart != nil {
			_ = guard.Call("callback", func() { opts.OnStreamPart(part) })
		}
	}
	publishPartial := func(partial interface{}, textDelta string) {
		emitPart(ObjectStreamPart{Type: ObjectStreamPartObject, Object: partial})
		emitPart(ObjectStreamPart{Type: ObjectStreamPartTextDelta, TextDelta: textDelta})
		pendingDelta = ""
	}
	var usage types.Usage
	var finishReason types.FinishReason
	var streamWarnings []types.Warning
	var streamProviderMetadata map[string]interface{}
	var streamErr error // captures a non-EOF stream error for deferred callback firing
	// rawStreamErr is set when streamErr came from stream.Next itself rather
	// than from a provider error part (TS: a rejected stream rather than an
	// 'error' chunk).
	rawStreamErr := false
	// sawFinish records a finish part (TS logs the warnings in its finish
	// handler).
	sawFinish := false

	// Response metadata fields updated by ChunkTypeResponseMetadata chunks.
	streamResMeta := GenerateStepResponse{
		ID:        newObjectID(),
		Timestamp: time.Now(),
		ModelID:   opts.Model.ModelID(),
	}

	// firstChunkAt records when the first (non-stream-start) chunk arrived,
	// mirroring TS stream-object.ts's `isFirstChunk`/`msToFirstChunk`
	// tracking in the TransformStream transform() — used by
	// fireObjectStepEnd to populate Performance.TimeToFirstOutputMs for the
	// legacy onObjectStepEnd "ai.stream.firstChunk" span event.
	var firstChunkAt time.Time

	// Array output scans each new text delta once (TS 91a67c2f56
	// createArrayStreamParser); nil after a fallback to reparsing.
	var arrayParser *objectArrayStreamParser
	if opts.OutputMode == ObjectModeArray {
		arrayParser = newObjectArrayStreamParser(opts.Schema)
	}

	// Process stream chunks. A provider error part does not end the stream
	// (TS stream-object.ts records the first one as the terminal error and
	// keeps reading). A non-EOF error from the stream itself is recorded and
	// ends the loop; OnStepFinish / OnFinishEvent still fire with whatever was
	// accumulated.
	for {
		chunk, chunkErr := stream.Next()
		if chunkErr != nil {
			if chunkErr == io.EOF || causeChainIs(chunkErr, io.ErrClosedPipe) {
				break
			}
			chunkErr = wrapGatewayError(chunkErr)
			if opts.OnError != nil {
				_ = guard.Call("callback", func() { opts.OnError(ctx, chunkErr) })
			}
			if streamErr == nil {
				streamErr = chunkErr
				rawStreamErr = true
			}
			break
		}

		// Collect any warnings from any chunk.
		if len(chunk.Warnings) > 0 {
			streamWarnings = append(streamWarnings, chunk.Warnings...)
		}

		// Record the first chunk's arrival time, mirroring TS's isFirstChunk
		// flag (stream-object.ts 703-706): only the parts TS's first
		// transformer forwards (text-delta, response-metadata, finish, error;
		// 'stream-start' returns before the flag) start the clock.
		if firstChunkAt.IsZero() && streamObjectTimedChunk(chunk.Type) {
			firstChunkAt = time.Now()
		}

		// Handle different chunk types
		switch chunk.Type {
		case provider.ChunkTypeText:
			// Accumulate text
			accumulatedText += chunk.Text
			pendingDelta += chunk.Text

			if arrayParser != nil {
				if r := arrayParser.next(chunk.Text); !r.fallback {
					if r.changed {
						lastObject = r.partial
						havePartial = true
						if opts.OnChunk != nil {
							_ = guard.Call("callback", func() { opts.OnChunk(lastObject) })
						}
						publishPartial(lastObject, r.textDelta)
					}
					break
				}
				arrayParser = nil
			}

			// Try to parse partial JSON
			parseResult := parsePartialJSON(accumulatedText)

			// If we successfully parsed something and it's different from last
			// TS isDeepEqualData(latestObject, partial): no partial yet
			// (undefined) differs from every value, null included.
			if partial, ok := parseStreamPartial(opts.OutputMode, opts.Schema, opts.EnumValues, parseResult); ok && (!havePartial || !deepEqual(partial, lastObject)) {
				textDelta := pendingDelta
				if opts.OutputMode == ObjectModeArray {
					published := 0
					if prev, isArray := lastObject.([]interface{}); havePartial && isArray {
						published = len(prev)
					}
					elements, _ := partial.([]interface{})
					textDelta = arrayTextDelta(!havePartial, published, elements, parseResult.State == jsonparser.ParseStateSuccessful)
				}
				lastObject = partial
				havePartial = true
				if opts.OnChunk != nil {
					_ = guard.Call("callback", func() { opts.OnChunk(lastObject) })
				}
				publishPartial(lastObject, textDelta)
			}

		case provider.ChunkTypeReasoning:
			// Accumulate reasoning/thinking content.
			// Mirrors TS SDK's extractReasoningContent used in generateObject.
			accumulatedReasoning += chunk.Reasoning

		case provider.ChunkTypeUsage:
			// The latest usage wins (TS: usage comes from the finish part,
			// never summed; StreamText assigns the same way).
			if chunk.Usage != nil {
				usage = completeUsageTotal(*chunk.Usage)
			}

		case provider.ChunkTypeFinish:
			sawFinish = true
			// The call's provider metadata is the finish part's (TS
			// stream-object.ts `providerMetadata = chunk.providerMetadata`
			// in 'finish', as StreamText's step metadata); metadata on
			// other chunks belongs to their parts.
			streamProviderMetadata = nil
			if len(chunk.ProviderMetadata) > 0 {
				var pm map[string]interface{}
				// TS keeps the finish part's object as is (no re-parse), so a
				// __proto__ key survives: plain decode.
				if jsonErr := jsonexact.UnmarshalPlain(chunk.ProviderMetadata, &pm); jsonErr == nil {
					streamProviderMetadata = pm
				}
			}
			// After an error part the finish reason stays "error" (TS
			// `terminalError === undefined ? chunk.finishReason.unified :
			// 'error'`); the finish part's usage is kept either way.
			if streamErr == nil {
				finishReason = chunk.FinishReason
			}
			if chunk.Usage != nil {
				usage = completeUsageTotal(*chunk.Usage)
			}
			// TS: the text since the last partial, then the finish part.
			if pendingDelta != "" {
				emitPart(ObjectStreamPart{Type: ObjectStreamPartTextDelta, TextDelta: pendingDelta})
				pendingDelta = ""
			}
			emitPart(ObjectStreamPart{Type: ObjectStreamPartFinish, FinishReason: finishReason, Usage: usage, Response: streamResMeta, ProviderMetadata: streamProviderMetadata})

		case provider.ChunkTypeError:
			// The first provider error part is the call's terminal error and
			// sets finishReason "error"; every error part reaches onError.
			// Reading continues (TS stream-object.ts, b181020): later text
			// still updates the partial object and a later finish part still
			// supplies usage and provider metadata.
			chunkErr := wrapGatewayError(streamChunkError(chunk))
			if opts.OnError != nil {
				_ = guard.Call("callback", func() { opts.OnError(ctx, chunkErr) })
			}
			if streamErr == nil {
				streamErr = chunkErr
				finishReason = types.FinishReasonError
			}
			emitPart(ObjectStreamPart{Type: ObjectStreamPartError, Error: chunkErr})

		case provider.ChunkTypeResponseMetadata:
			if chunk.ResponseMetadata != nil {
				if chunk.ResponseMetadata.Headers != nil {
					streamResMeta.Headers = chunk.ResponseMetadata.Headers
				}
				if chunk.ResponseMetadata.ID != "" {
					streamResMeta.ID = chunk.ResponseMetadata.ID
				}
				if !chunk.ResponseMetadata.Timestamp.IsZero() {
					streamResMeta.Timestamp = chunk.ResponseMetadata.Timestamp
				}
				if chunk.ResponseMetadata.ModelID != "" {
					streamResMeta.ModelID = chunk.ResponseMetadata.ModelID
				}
			}
		}
	}

	// TS doStream returns response.headers beside the stream: a stream that
	// exposes them (ResponseHeaders) supplies the headers when no
	// response-metadata part carried any (cr-r87e-stream-to-gen 2).
	if streamResMeta.Headers == nil {
		streamResMeta.Headers = streamResponseHeaders(stream)
	}

	// Apply default finish reason, mirroring TS SDK's `finishReason ?? 'other'` in the flush handler.
	// If the stream ended without a finish chunk (e.g. stream error, provider omitted it),
	// default to 'other' rather than leaving the zero-value empty string.
	if finishReason == "" {
		finishReason = types.FinishReasonOther
	}

	// Log model warnings once per model call. TS stream-object.ts logs them
	// in the finish part's handler (after an error part too), so a stream
	// that fails without a finish part logs nothing. A stream that ends
	// cleanly without one is still parsed here (known difference), so its
	// warnings are logged as for a finished stream.
	if sawFinish || streamErr == nil {
		logModelWarnings(streamWarnings, opts.Model.Provider(), opts.Model.ModelID())
	}

	// TS stream-object.ts resolves request from doStream() {request}
	// (sanitized: body as reported, url reduced to its origin).
	streamReqMeta := generateStepRequestOf(types.StepRequest{Body: streamRequestBody(stream), URL: urlnorm.RequestOrigin(streamRequestURL(stream))})

	// Fire language-model-call-end/step-end telemetry unconditionally, like
	// the callback events above — TS's TransformStream flush handler always
	// runs, whether the stream ended cleanly or with a content error (H3
	// item 1).
	//
	// Content is the accumulated text (+ reasoning, if any) rather than nil:
	// GenAI's OnLanguageModelCallEnd builds gen_ai.output.messages from it
	// (formatOutputMessages), matching TS's flush handler, which always
	// passes the accumulated text/reasoning to its language-model-call-end
	// event regardless of streaming.
	var streamCallEndContent []types.ContentPart
	if accumulatedText != "" {
		streamCallEndContent = append(streamCallEndContent, types.TextContent{Text: accumulatedText})
	}
	if accumulatedReasoning != "" {
		streamCallEndContent = append(streamCallEndContent, types.ReasoningContent{Text: accumulatedReasoning})
	}
	// fireStepEnd sends the step end: the user OnStepEnd first, then the
	// language-model-call-end/step-end telemetry, as TS flush's
	// notify([onStepFinish, telemetry.onObjectStepEnd]). TS's flush handler
	// always runs, whether the stream ended cleanly or with a content error
	// (H3 item 1). TS SDK passes reasoning: undefined here (the streaming
	// object path does not extract reasoning).
	fireStepEnd := func() {
		Notify(ctx, ObjectOnStepFinishEvent{
			CallID:           callID,
			StepNumber:       0,
			Provider:         opts.Model.Provider(),
			ModelID:          opts.Model.ModelID(),
			FinishReason:     finishReason,
			Usage:            usage,
			ObjectText:       accumulatedText,
			MsToFirstChunk:   msSinceStart(telStep.start, firstChunkAt),
			Reasoning:        "", // TS SDK always passes reasoning: undefined in streaming callbacks
			Warnings:         streamWarnings,
			Request:          streamReqMeta,
			Response:         streamResMeta,
			ProviderMetadata: streamProviderMetadata,
		}, resolveObjectOnStepEnd(opts.OnStepEnd, opts.OnStepFinish))
		fireObjectLanguageModelCallEnd(telStep, opts.Model, opts.ExperimentalTelemetry, finishReason, usage, streamCallEndContent, streamResMeta.ID, streamProviderMetadata, streamReqMeta.URL)
		fireObjectStepEnd(telStep, "ai.streamObject", opts.ExperimentalTelemetry, finishReason, usage, accumulatedText, streamResMeta.ID, streamResMeta.ModelID, streamResMeta.Timestamp, streamProviderMetadata, firstChunkAt)
	}

	// A stream that itself failed (Next returned an error) ends like TS's
	// rejected source stream: onError only (above). TS's flush handler never
	// runs, so there is no onStepFinish and no onFinish. Go still closes the
	// step and root spans with the error (known difference "StreamObject is
	// not lazy").
	if streamErr != nil && rawStreamErr {
		fireObjectStepError(telStep, opts.ExperimentalTelemetry, streamErr)
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: streamErr})
		return nil, streamErr
	}

	// An error part ends through TS's flush handler: OnStepFinish and
	// OnFinishEvent with the error, then the telemetry onEnd.
	if streamErr != nil {
		fireStepEnd()
		Notify(ctx, ObjectOnFinishEvent{
			CallID:           callID,
			Object:           nil,
			Error:            streamErr,
			Reasoning:        "", // TS SDK always passes reasoning: undefined in streaming callbacks
			FinishReason:     finishReason,
			Usage:            usage,
			Warnings:         streamWarnings,
			Request:          streamReqMeta,
			Response:         streamResMeta,
			ProviderMetadata: streamProviderMetadata,
		}, resolveObjectOnEnd(opts.OnEnd, opts.OnFinishEvent))
		// TS sends an error part's outcome through the flush handler's onEnd
		// (finishReason "error"), not onError.
		fireStreamObjectTelemetryEnd(ctx, opts, callID, finishReason, accumulatedText, nil, streamProviderMetadata, usage)
		// TS streamObject surfaces the stream error as is (no message prefix).
		return nil, streamErr
	}

	// Parse the final JSON (and repair it) before the step end: TS
	// stream-object.ts parses in the finish part's handler, and its flush
	// handler sends onStepFinish and onFinish afterwards.
	var finalObject interface{}
	var finalArray []interface{}
	var finalEnum string
	streamResult := &types.GenerateResult{
		Text:         accumulatedText,
		FinishReason: finishReason,
		Usage:        usage,
		ResponseMetadata: &types.ResponseMetadata{
			ID:        streamResMeta.ID,
			Timestamp: streamResMeta.Timestamp,
			ModelID:   streamResMeta.ModelID,
			Headers:   streamResMeta.Headers,
		},
	}
	parsedObject, parsedArray, parsedEnum, parseErr := parseObjectResult(streamResult, opts.OutputMode, opts.Schema, opts.EnumValues, opts.Model)
	repairTextFn := effectiveRepairText(opts.RepairText, opts.ExperimentalRepairText)
	if parseErr != nil && repairTextFn != nil {
		repairedText, repairErr := attemptRepair(ctx, repairTextFn, accumulatedText, parseErr)
		if repairErr != nil {
			parseErr = repairErr
		} else if repairedText != nil && *repairedText != accumulatedText {
			repairedResult := *streamResult
			repairedResult.Text = *repairedText
			parsedObject, parsedArray, parsedEnum, parseErr = parseObjectResult(&repairedResult, opts.OutputMode, opts.Schema, opts.EnumValues, opts.Model)
		}
	}
	fireStepEnd()
	if parseErr != nil {
		// Parse failure: fire OnFinishEvent with error and nil object.
		Notify(ctx, ObjectOnFinishEvent{
			CallID:           callID,
			Object:           nil,
			Error:            parseErr,
			Reasoning:        "", // TS SDK always passes reasoning: undefined in streaming callbacks
			FinishReason:     finishReason,
			Usage:            usage,
			Warnings:         streamWarnings,
			Request:          streamReqMeta,
			Response:         streamResMeta,
			ProviderMetadata: streamProviderMetadata,
		}, resolveObjectOnEnd(opts.OnEnd, opts.OnFinishEvent))
		// TS reports a final parse or validation failure through the flush
		// handler's onEnd (object undefined), not onError.
		fireStreamObjectTelemetryEnd(ctx, opts, callID, finishReason, accumulatedText, nil, streamProviderMetadata, usage)
		return nil, parseErr
	}
	finalObject = parsedObject
	finalArray = parsedArray
	finalEnum = parsedEnum

	// Build result. Reasoning is accumulated for convenience but note that TS SDK does
	// not expose reasoning in the streaming object path (onStepFinish/onFinish receive undefined).
	result := &GenerateObjectResult{
		Object:           finalObject,
		Array:            finalArray,
		EnumValue:        finalEnum,
		Text:             accumulatedText,
		Reasoning:        accumulatedReasoning,
		FinishReason:     finishReason,
		Usage:            usage,
		Warnings:         streamWarnings,
		Request:          streamReqMeta,
		Response:         streamResMeta,
		ProviderMetadata: streamProviderMetadata,
		streamParts:      streamParts,
		outputMode:       opts.OutputMode,
	}

	// Fire OnFinishEvent after successful parse.
	Notify(ctx, ObjectOnFinishEvent{
		CallID:           callID,
		Object:           finalObject,
		Error:            nil,
		Reasoning:        "", // TS SDK always passes reasoning: undefined in streaming callbacks
		FinishReason:     finishReason,
		Usage:            usage,
		Warnings:         streamWarnings,
		Request:          streamReqMeta,
		Response:         streamResMeta,
		ProviderMetadata: streamProviderMetadata,
	}, resolveObjectOnEnd(opts.OnEnd, opts.OnFinishEvent))
	fireStreamObjectTelemetryEnd(ctx, opts, callID, finishReason, accumulatedText, objectResultValue(opts.OutputMode, result), streamProviderMetadata, usage)

	// Call legacy OnFinish if provided
	if opts.OnFinish != nil {
		_ = guard.Call("callback", func() { opts.OnFinish(ctx, result, opts.ExperimentalContext) })
	}

	return result, nil
}

// streamObjectTimedChunk reports whether a part of the model stream starts
// StreamObject's first-chunk clock: TS stream-object.ts forwards only
// text-delta, response-metadata, finish, error and stream-start parts to the
// transform that sets msToFirstChunk, and stream-start returns before it.
func streamObjectTimedChunk(t provider.ChunkType) bool {
	switch t {
	case provider.ChunkTypeText, provider.ChunkTypeResponseMetadata, provider.ChunkTypeFinish, provider.ChunkTypeError:
		return true
	}
	return false
}

// msSinceStart is the whole milliseconds from start to at, or nil when at is
// zero (TS msToFirstChunk undefined when no chunk arrived).
func msSinceStart(start, at time.Time) *int64 {
	if at.IsZero() {
		return nil
	}
	ms := at.Sub(start).Milliseconds()
	return &ms
}

// fireStreamObjectTelemetryEnd ends a StreamObject call's telemetry the way
// TS stream-object.ts's flush handler does (telemetryDispatcher.onEnd), with a
// nil object when the call failed.
func fireStreamObjectTelemetryEnd(ctx context.Context, opts StreamObjectOptions, callID string, finishReason types.FinishReason, text string, object interface{}, providerMetadata map[string]interface{}, usage types.Usage) {
	telemetry.FireOnEnd(ctx, telemetry.TelemetryFinishEvent{
		CallID:           callID,
		OperationType:    "ai.streamObject",
		Settings:         opts.ExperimentalTelemetry,
		ModelProvider:    opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		FinishReason:     string(finishReason),
		Text:             text,
		Object:           object,
		ProviderMetadata: providerMetadata,
		Usage:            telemetryUsageFromUsage(usage),
	})
}

// parsePartialJSON wraps the jsonparser.ParsePartialJSON function
func parsePartialJSON(text string) jsonparser.ParseResult {
	return jsonparser.ParsePartialJSON(text)
}

// deepEqual performs a deep equality check on two JSON values
// This is used to prevent emitting duplicate partial objects during streaming
func deepEqual(a, b interface{}) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	return reflect.DeepEqual(a, b)
}

// validateObjectGenerationInput mirrors TS validateObjectGenerationInput: the
// same checks, parameter names and messages, reported as InvalidArgumentError.
//
// schemaValue is the schema the caller passed (TS reports it as the error's
// value); hasSchema tells whether one was given.
func validateObjectGenerationInput(mode ObjectOutputMode, hasSchema bool, schemaValue interface{}, schemaName, schemaDescription string, enumValues []string) error {
	invalid := func(field, message string) error {
		return &providererrors.InvalidArgumentError{Field: field, Message: message}
	}
	// TS passes the rejected argument as the error's value.
	invalidValue := func(field string, value interface{}, message string) error {
		return &providererrors.InvalidArgumentError{Field: field, Message: message, Value: value}
	}
	switch mode {
	case ObjectModeObject:
		if !hasSchema {
			return invalid("schema", "Schema is required for object output.")
		}
		if len(enumValues) != 0 {
			return invalidValue("enumValues", enumValues, "Enum values are not supported for object output.")
		}
	case ObjectModeArray:
		if !hasSchema {
			return invalid("schema", "Element schema is required for array output.")
		}
		if len(enumValues) != 0 {
			return invalidValue("enumValues", enumValues, "Enum values are not supported for array output.")
		}
	case ObjectModeEnum:
		if hasSchema {
			return invalidValue("schema", schemaValue, "Schema is not supported for enum output.")
		}
		if schemaDescription != "" {
			return invalidValue("schemaDescription", schemaDescription, "Schema description is not supported for enum output.")
		}
		if schemaName != "" {
			return invalidValue("schemaName", schemaName, "Schema name is not supported for enum output.")
		}
		if len(enumValues) == 0 {
			return invalid("enumValues", "Enum values are required for enum output.")
		}
	case ObjectModeNoSchema:
		if hasSchema {
			return invalidValue("schema", schemaValue, "Schema is not supported for no-schema output.")
		}
		if schemaDescription != "" {
			return invalidValue("schemaDescription", schemaDescription, "Schema description is not supported for no-schema output.")
		}
		if schemaName != "" {
			return invalidValue("schemaName", schemaName, "Schema name is not supported for no-schema output.")
		}
		if len(enumValues) != 0 {
			return invalidValue("enumValues", enumValues, "Enum values are not supported for no-schema output.")
		}
	default:
		return invalid("output", "Invalid output type.")
	}
	return nil
}

// structuredParseText returns the text a non-streaming response is parsed
// from: the provider's StructuredOutputText when set, otherwise Text (TS
// generateObject `generateResult.structuredOutputText ?? text`).
func structuredParseText(result *types.GenerateResult) string {
	if result != nil && result.StructuredOutputText != nil {
		return *result.StructuredOutputText
	}
	if result == nil {
		return ""
	}
	return result.Text
}

// structuredParseResult returns result, or a shallow copy whose Text is the
// structured output text when the provider supplied one. The original result
// (and the text exposed to callers) is never modified.
func structuredParseResult(result *types.GenerateResult) *types.GenerateResult {
	if result == nil || result.StructuredOutputText == nil {
		return result
	}
	parsed := *result
	parsed.Text = *result.StructuredOutputText
	return &parsed
}

// parseGenerateObjectResult is parseObjectResult for a non-streaming model
// response: a response with no text at all fails as in TS generateObject
// (extractTextContent(content) === undefined) before any parsing.
func parseGenerateObjectResult(result *types.GenerateResult, mode ObjectOutputMode, s schema.Schema, enumValues []string, model provider.LanguageModel) (interface{}, []interface{}, string, error) {
	if result != nil && result.Text == "" && !hasTextContentPart(result.Content) {
		return nil, nil, "", newNoObjectGeneratedError("No object generated: the model did not return a response.", nil, "", model, result)
	}
	return parseObjectResult(result, mode, s, enumValues, model)
}

// generateObjectNoResponseError returns the NoObjectGeneratedError for a
// response with no text part, or nil.
func generateObjectNoResponseError(result *types.GenerateResult, model provider.LanguageModel) error {
	if result != nil && result.Text == "" && !hasTextContentPart(result.Content) {
		return newNoObjectGeneratedError("No object generated: the model did not return a response.", nil, "", model, result)
	}
	return nil
}

// hasTextContentPart reports whether parts holds any text part, empty or not.
func hasTextContentPart(parts []types.ContentPart) bool {
	for _, part := range parts {
		switch p := part.(type) {
		case types.TextContent:
			return true
		case *types.TextContent:
			if p != nil {
				return true
			}
		}
	}
	return false
}

// objectResponseSchema is the value of ResponseFormat.Schema for object
// output: the JSON Schema map (TS passes the JSON schema, not a schema
// object). An *schema.OrderedSchema is kept so a provider that marshals it
// writes the keys in their source order.
func objectResponseSchema(s schema.Schema) interface{} {
	if o, ok := s.(*schema.OrderedSchema); ok {
		return o
	}
	if o, ok := schema.OrderedParameters(s); ok {
		// A struct schema: its fields in declaration order, as the TS zod
		// object keeps its keys.
		return o
	}
	if m := schemaToMap(s); m != nil {
		return m
	}
	return s
}
