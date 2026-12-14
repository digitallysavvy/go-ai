package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"math"
	"reflect"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// ValidateUIMessagesOptions configures ValidateUIMessages and
// SafeValidateUIMessages. Mirrors TS ValidateUIMessagesOptions.
type ValidateUIMessagesOptions struct {
	// Messages are the messages to validate. Accepts []UIMessage,
	// []UIMessageChunk, decoded JSON ([]interface{}), json.RawMessage,
	// []byte or string JSON, or any value that marshals to a UI message
	// array. nil means "not provided".
	Messages interface{}

	// MetadataSchema validates each message's metadata. The validated value
	// (with schema defaults applied) replaces the metadata.
	MetadataSchema schema.Schema

	// DataSchemas validate data parts by name (without the `data-` prefix).
	// When set, a data part without a schema is an error. Validated values
	// (with schema defaults applied) replace the part data.
	DataSchemas map[string]schema.Schema

	// Tools validate static tool parts against the current tool input
	// (Parameters) and output (OutputSchema) schemas. A nil slice means no
	// tools were provided (tool parts are not validated); a non-nil empty
	// slice validates against an empty tool set.
	Tools []types.Tool

	// ExperimentalRefineToolInput reconstructs the approved input from an
	// approval's inputSchemaInput before comparing it with the part input.
	ExperimentalRefineToolInput map[string]ToolInputRefiner
}

// SafeValidateUIMessagesResult is the result of SafeValidateUIMessages.
type SafeValidateUIMessagesResult struct {
	Success bool
	Data    []UIMessage
	Error   error
}

// ValidateUIMessages validates a list of UI messages. Metadata, data parts
// and tool parts are only validated when the corresponding schemas / tools
// are provided. Mirrors TS validateUIMessages.
func ValidateUIMessages(ctx context.Context, opts ValidateUIMessagesOptions) ([]UIMessage, error) {
	result := SafeValidateUIMessages(ctx, opts)
	if !result.Success {
		return nil, result.Error
	}
	return result.Data, nil
}

// SafeValidateUIMessages validates like ValidateUIMessages but returns a
// result instead of an error. Mirrors TS safeValidateUIMessages.
func SafeValidateUIMessages(ctx context.Context, opts ValidateUIMessagesOptions) SafeValidateUIMessagesResult {
	return safeValidateUIMessagesInternal(ctx, opts, false)
}

// ValidateUIMessagesForAgent validates like ValidateUIMessages, but terminal
// tool parts whose tools are not registered (for example tools from a
// disconnected MCP server) are converted to dynamic tool parts even when no
// tools are provided. Mirrors TS validateUIMessagesForAgent.
func ValidateUIMessagesForAgent(ctx context.Context, opts ValidateUIMessagesOptions) ([]UIMessage, error) {
	result := safeValidateUIMessagesInternal(ctx, opts, true)
	if !result.Success {
		return nil, result.Error
	}
	return result.Data, nil
}

func safeValidateUIMessagesInternal(ctx context.Context, opts ValidateUIMessagesOptions, convertMissingTerminalToolsToDynamic bool) SafeValidateUIMessagesResult {
	fail := func(err error) SafeValidateUIMessagesResult {
		return SafeValidateUIMessagesResult{Success: false, Error: err}
	}
	if ctx == nil {
		ctx = context.Background()
	}

	raw, err := uiMessagesToJSONValue(opts.Messages)
	if err != nil {
		return fail(err)
	}
	if raw == nil {
		return fail(&providererrors.InvalidArgumentError{
			Field:   "messages",
			Value:   opts.Messages,
			Message: "messages parameter must be provided",
		})
	}
	if err := validateUIMessagesStructure(raw); err != nil {
		return fail(err)
	}
	messages, err := decodeValidatedUIMessages(raw)
	if err != nil {
		return fail(err)
	}

	warnIfUIMessagesHaveDeprecatedRawInput(messages)

	if !schema.IsNone(opts.MetadataSchema) {
		for i := range messages {
			message := &messages[i]
			// TS's validateTypes performs a zod/standard-schema .parse(),
			// which fills .default() values as part of parsing itself -- a
			// field missing a default must not fail validation, and the
			// defaulted value (not the raw one) is what the caller
			// receives. Apply defaults before validating, not after.
			defaulted, err := schema.ApplyDefaultsErr(message.Metadata, opts.MetadataSchema)
			if err == nil {
				err = opts.MetadataSchema.Validator().Validate(defaulted)
			}
			if err != nil {
				return fail(uiValidationError(message.Metadata, err, fmt.Sprintf("messages[%d].metadata", i), "", message.ID))
			}
			message.Metadata = defaulted
		}
	}

	shouldValidateToolParts := opts.Tools != nil || convertMissingTerminalToolsToDynamic
	if opts.DataSchemas == nil && !shouldValidateToolParts {
		return SafeValidateUIMessagesResult{Success: true, Data: messages}
	}

	for msgIdx := range messages {
		message := &messages[msgIdx]
		for partIdx, part := range message.Parts {
			if dataPart, ok := asDataUIPart(part); ok && opts.DataSchemas != nil {
				dataName := dataPart.DataName()
				field := fmt.Sprintf("messages[%d].parts[%d].data", msgIdx, partIdx)
				dataSchema := opts.DataSchemas[dataName]
				if schema.IsNone(dataSchema) {
					return fail(uiValidationError(dataPart.Data, fmt.Errorf("No data schema found for data part %s", dataName), field, dataName, dataPart.ID)) //nolint:staticcheck // matches TS SDK's exact error text
				}
				// Apply defaults before validating (see the metadata
				// handling above for why): a missing field with a default
				// must not fail validation.
				defaultedData, err := schema.ApplyDefaultsErr(dataPart.Data, dataSchema)
				if err == nil {
					err = dataSchema.Validator().Validate(defaultedData)
				}
				if err != nil {
					return fail(uiValidationError(dataPart.Data, err, field, dataName, dataPart.ID))
				}
				dataPart.Data = defaultedData
			}

			if !shouldValidateToolParts || !IsStaticToolUIPart(part) {
				continue
			}
			toolPart, _ := AsToolUIPart(part)
			toolName := GetStaticToolName(toolPart)
			tool := findUITool(opts.Tools, toolName)
			isTerminal := toolPart.State == ToolStateOutputAvailable ||
				toolPart.State == ToolStateOutputError ||
				toolPart.State == ToolStateOutputDenied

			if tool == nil && isTerminal {
				// Persisted terminal history can reference tools that are no
				// longer registered. Normalize those parts so callers do not
				// receive unvalidated values under current static tool types.
				message.Parts[partIdx] = asDynamicToolPart(toolPart)
				continue
			}

			inputField := fmt.Sprintf("messages[%d].parts[%d].input", msgIdx, partIdx)
			if tool == nil {
				return fail(uiValidationError(toolPart.Input, fmt.Errorf("No tool schema found for tool part %s", toolName), inputField, toolName, toolPart.ToolCallID)) //nolint:staticcheck // matches TS SDK's exact error text
			}

			hasInputSchemaInput := toolPart.Approval.hasInputSchemaInput()
			inputToValidate := toolPart.Input
			if hasInputSchemaInput {
				inputToValidate = toolPart.Approval.InputSchemaInput
			}
			convertToDynamic := false

			if toolPart.State != ToolStateInputStreaming &&
				(toolPart.State != ToolStateOutputError || hasInputSchemaInput || toolPart.hasInput()) {
				inputErr := validateUIToolInput(ctx, tool, toolPart, inputToValidate, hasInputSchemaInput, opts.ExperimentalRefineToolInput[toolName], inputField)
				if inputErr != nil {
					// Failed calls and empty terminal inputs must remain
					// loadable, but must not claim to match the current
					// static input type.
					if toolPart.State == ToolStateOutputError ||
						(toolPart.State == ToolStateOutputAvailable && isEmptyJSONObject(toolPart.Input)) {
						convertToDynamic = true
					} else {
						return fail(inputErr)
					}
				}
			}

			if toolPart.State == ToolStateOutputAvailable {
				if validator := schemaValidatorFor(tool.OutputSchema); validator != nil {
					// Apply defaults before validating (see the metadata
					// handling above): a missing field with a default must
					// not fail validation. Mirrors TS, which does not
					// reassign toolPart.output with the defaulted value
					// either (validateTypes's result here is discarded).
					defaultedOutput, err := applyDefaultsForValidator(toolPart.Output, validator)
					if err == nil {
						err = validator.Validate(defaultedOutput)
					}
					if err != nil {
						return fail(uiValidationError(toolPart.Output, err, fmt.Sprintf("messages[%d].parts[%d].output", msgIdx, partIdx), toolName, toolPart.ToolCallID))
					}
				}
			}

			if convertToDynamic {
				message.Parts[partIdx] = asDynamicToolPart(toolPart)
			}
		}
	}

	return SafeValidateUIMessagesResult{Success: true, Data: messages}
}

func validateUIToolInput(ctx context.Context, tool *types.Tool, toolPart *ToolUIPart, value interface{}, hasInputSchemaInput bool, refine ToolInputRefiner, field string) error {
	toolName := GetStaticToolName(toolPart)
	parsed := value
	if tool.ValidateInput != nil {
		// TS safeValidateTypes runs the jsonSchema validate function: the
		// tool's validator replaces the schema check, and its error shows as
		// getErrorMessage(cause) ("Error: <message>").
		validated, err := tool.ValidateInput(value)
		if err != nil {
			return providererrors.NewValidationErrorWithContext(value, providerutils.ToolErrorText(err), err, &providererrors.ValidationContext{
				Field:      field,
				EntityName: toolName,
				EntityID:   toolPart.ToolCallID,
			})
		}
		parsed = validated
	} else if validator := toolInputValidator(tool); validator != nil {
		// Apply defaults before validating (see the metadata handling in
		// SafeValidateUIMessages for why): a missing field with a default
		// must not fail validation, and the defaulted value is what gets
		// parsed on.
		// Audited provider tools strip undeclared keys (TS zod z.object).
		defaulted, err := applyDefaultsForValidator(stripUndeclaredProviderToolInput(tool, value), validator)
		if err == nil {
			err = validator.Validate(defaulted)
		}
		if err != nil {
			return uiValidationError(value, err, field, toolName, toolPart.ToolCallID)
		}
		parsed = defaulted
	}
	if !hasInputSchemaInput {
		return nil
	}

	reconstructed := parsed
	if refine != nil {
		args, err := toArgumentsMap(parsed)
		if err != nil {
			return uiValidationError(value, err, field, toolName, toolPart.ToolCallID)
		}
		refined, err := refine(ctx, ToolInputRefinementOptions{
			ToolCall: types.ToolCall{ID: toolPart.ToolCallID, ToolName: toolName, Arguments: args},
			Tool:     tool,
		})
		if err != nil {
			return uiValidationError(value, err, field, toolName, toolPart.ToolCallID)
		}
		if refined != nil {
			reconstructed = refined
		}
	}
	if !isDeepEqualJSONData(reconstructed, toolPart.Input) {
		return uiValidationError(toolPart.Input, fmt.Errorf("Tool input does not match the output reconstructed from inputSchemaInput."), field, toolName, toolPart.ToolCallID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	return nil
}

func schemaValidatorFor(s interface{}) schema.Validator {
	if schema.IsNoneValue(s) {
		return nil
	}
	switch v := s.(type) {
	case schema.Schema:
		return v.Validator()
	case map[string]interface{}:
		return schema.NewSimpleJSONSchema(v).Validator()
	}
	return nil
}

// applyDefaultsForValidator fills any JSON-Schema "default" values missing
// from value using validator's schema, mirroring the zod/standard-schema
// .parse() step TS's validateTypes performs (see SafeValidateUIMessages's
// metadata handling for the full rationale). It never mutates value. A value
// nested more than 10,000 levels deep (or cyclic) is an error, not a value
// silently left without its defaults.
func applyDefaultsForValidator(value interface{}, validator schema.Validator) (interface{}, error) {
	if validator == nil {
		return value, nil
	}
	return schema.ApplyDefaultsErr(value, schema.NewSimpleJSONSchema(validator.JSONSchema()))
}

func uiValidationError(value interface{}, cause error, field, entityName, entityID string) error {
	return providererrors.NewValidationErrorWithContext(value, cause.Error(), cause, &providererrors.ValidationContext{
		Field:      field,
		EntityName: entityName,
		EntityID:   entityID,
	})
}

func isEmptyJSONObject(value interface{}) bool {
	m, ok := value.(map[string]interface{})
	return ok && len(m) == 0
}

func asDynamicToolPart(part *ToolUIPart) *ToolUIPart {
	dynamic := *part
	dynamic.ToolName = GetStaticToolName(part)
	dynamic.Type = "dynamic-tool"
	return markToolPartAsUnavailable(&dynamic)
}

// uiMessagesToJSONValue converts the caller-supplied messages into decoded
// JSON data. It returns nil when no messages were provided.
func uiMessagesToJSONValue(messages interface{}) (interface{}, error) {
	var data []byte
	switch v := messages.(type) {
	case nil:
		return nil, nil
	case json.RawMessage:
		data = v
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		// TS reports a non-finite number in metadata as one issue
		// (11323f9894). The UIMessage marshalers write such a number as
		// null (JSON.stringify, ruling 4), so look for it in the Go value
		// first.
		if uiValueHasNonFinite(reflect.ValueOf(v), 0, cycleguard.New()) {
			return nil, providererrors.NewValidationErrorWithContext(nil, uiInvalidJSONValueMessage, nil, &providererrors.ValidationContext{})
		}
		if cycleguard.JSONExceeds(v, cycleguard.WorkLimit) {
			return nil, &providererrors.InvalidArgumentError{Field: "messages", Message: "messages are too large once their shared values are expanded"}
		}
		encoded, err := jsonstr.StdMarshalRecovering(v)
		if err != nil {
			// TS reports a non-finite number in metadata as one issue
			// (11323f9894); a Go value cannot reach JSON with one, so the
			// whole value fails with that issue.
			var unsupported *json.UnsupportedValueError
			if errors.As(err, &unsupported) {
				return nil, providererrors.NewValidationErrorWithContext(nil, uiInvalidJSONValueMessage, err, &providererrors.ValidationContext{})
			}
			return nil, &providererrors.InvalidArgumentError{Field: "messages", Message: err.Error(), Cause: err}
		}
		data = encoded
	}
	var out interface{}
	if err := json.Unmarshal(data, &out); err != nil {
		// A JSON number out of float64 range (1e999) is TS Infinity, an
		// invalid JSON value.
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && strings.HasPrefix(typeErr.Value, "number") {
			return nil, providererrors.NewValidationErrorWithContext(nil, uiInvalidJSONValueMessage, err, &providererrors.ValidationContext{})
		}
		return nil, &providererrors.InvalidArgumentError{Field: "messages", Message: err.Error(), Cause: err}
	}
	return out, nil
}

// uiValueHasNonFinite reports whether a NaN or +-Inf float is reachable the
// way encoding/json reaches values (exported struct fields not tagged "-",
// map values, slice and array elements, pointer and interface targets). A
// field tagged "-" is never encoded, so it holds no JSON value. (An
// unexported embedded struct's fields fail json.Marshal below instead.)
// A map, slice or pointer that is already on the current path is not walked
// again (a value that contains itself cannot be JSON: json.Marshal reports it
// as the same invalid-value issue), so a self-referencing value ends the walk
// in linear time instead of 2^depth steps. A field the JSON encoding skips is
// not walked, so a back pointer in such a field is not a cycle here.
func uiValueHasNonFinite(rv reflect.Value, depth int, path *cycleguard.Path) (found bool) {
	if depth > 512 || !rv.IsValid() {
		return false
	}
	// done remembers the containers searched without a hit (the answer does
	// not depend on the path to a container, and a visit deeper than the first
	// one sees no more): a shared DAG is searched once per container.
	done := path.Done()
	if done.CoveredValue(rv, depth) {
		return false
	}
	ref, err := path.EnterValue(rv)
	if err != nil {
		return false
	}
	defer path.Leave(ref)
	defer func() {
		if !found {
			done.AddValue(rv, depth)
		}
	}()
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return math.IsNaN(f) || math.IsInf(f, 0)
	case reflect.Pointer, reflect.Interface:
		return !rv.IsNil() && uiValueHasNonFinite(rv.Elem(), depth+1, path)
	case reflect.Struct:
		t := rv.Type()
		for i := 0; i < rv.NumField(); i++ {
			field := t.Field(i)
			if field.Tag.Get("json") == "-" {
				continue
			}
			if field.IsExported() && uiValueHasNonFinite(rv.Field(i), depth+1, path) {
				return true
			}
		}
	case reflect.Map:
		iter := rv.MapRange()
		for iter.Next() {
			if uiValueHasNonFinite(iter.Value(), depth+1, path) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return false
		}
		for i := 0; i < rv.Len(); i++ {
			if uiValueHasNonFinite(rv.Index(i), depth+1, path) {
				return true
			}
		}
	}
	return false
}

// decodeValidatedUIMessages decodes structurally valid messages and drops
// fields the TS schema does not declare for a part's state (zod strips them).
func decodeValidatedUIMessages(raw interface{}) ([]UIMessage, error) {
	data, err := jsonstr.StdMarshal(raw)
	if err != nil {
		return nil, err
	}
	var messages []UIMessage
	if err := json.Unmarshal(data, &messages); err != nil {
		return nil, err
	}
	for i := range messages {
		for _, part := range messages[i].Parts {
			if steering, ok := asSteeringMessageUIPart(part); ok {
				// TS steering text parts are {type, text, providerMetadata?}
				// (validate-ui-messages.ts 144-164): zod strips state and
				// citations.
				for _, nested := range steering.Parts {
					if text, ok := nested.(*TextUIPart); ok {
						text.State = ""
						text.Citations = nil
					}
				}
				continue
			}
			tool, ok := AsToolUIPart(part)
			if !ok {
				continue
			}
			// TS declares rawInput on input-streaming (the partial input a
			// resumed stream continues from) and output-error parts, and
			// inputEncoding only on input-streaming parts.
			if tool.State != ToolStateOutputError && tool.State != ToolStateInputStreaming {
				tool.RawInput = nil
				tool.rawInputNull = false
			}
			if tool.State != ToolStateInputStreaming {
				tool.InputEncoding = ""
			}
			if tool.State != ToolStateOutputAvailable && tool.State != ToolStateOutputError {
				tool.ResultProviderMetadata = nil
			}
			if tool.State != ToolStateOutputAvailable {
				tool.Preliminary = nil
			}
		}
	}
	return messages, nil
}

// ---------------------------------------------------------------------------
// Structural validation (TS uiMessagesSchema)
// ---------------------------------------------------------------------------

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

func validateUIMessagesStructure(raw interface{}) error {
	issue := uiMessagesStructureIssue(raw)
	if issue == nil {
		return nil
	}
	return providererrors.NewValidationErrorWithContext(raw, issue.String(), fmt.Errorf("%s", issue.message), &providererrors.ValidationContext{})
}

func uiMessagesStructureIssue(raw interface{}) *uiSchemaIssue {
	messages, ok := raw.([]interface{})
	if !ok {
		return &uiSchemaIssue{message: "Invalid input: expected array"}
	}
	if len(messages) == 0 {
		return &uiSchemaIssue{message: "Messages array must not be empty"}
	}
	for i, rawMessage := range messages {
		path := fmt.Sprintf("[%d]", i)
		message, ok := rawMessage.(map[string]interface{})
		if !ok {
			return &uiSchemaIssue{path: path, message: "Invalid input: expected object"}
		}
		if msg := requireString(message, "id"); msg != "" {
			return &uiSchemaIssue{path: path + ".id", message: msg}
		}
		role, _ := message["role"].(string)
		if role != "system" && role != "user" && role != "assistant" {
			return &uiSchemaIssue{path: path + ".role", message: `Invalid option: expected one of "system"|"user"|"assistant"`}
		}
		parts, ok := message["parts"].([]interface{})
		if !ok {
			return &uiSchemaIssue{path: path + ".parts", message: "Invalid input: expected array"}
		}
		for j, rawPart := range parts {
			// TS validates a part only against the schema its type (and,
			// for tool parts, its state) selects (11323f9894): a missing or
			// unknown type, or an unknown tool state, is the selector's
			// issue on that key.
			if key, msg := uiPartSelectorIssue(rawPart); msg != "" {
				return &uiSchemaIssue{path: fmt.Sprintf("%s.parts[%d].%s", path, j, key), message: msg}
			}
			if msg := uiPartIssue(rawPart); msg != "" {
				partPath := fmt.Sprintf("%s.parts[%d]", path, j)
				if fieldPath, fieldMsg, ok := splitUIPathIssue(msg); ok {
					return &uiSchemaIssue{path: partPath + "." + fieldPath, message: fieldMsg}
				}
				return &uiSchemaIssue{path: partPath, message: msg}
			}
		}
		if role != "assistant" && len(parts) == 0 {
			return &uiSchemaIssue{path: path + ".parts", message: "Message must contain at least one part"}
		}
	}
	return nil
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

// uiPartSelectorIssue reports the key and TS issue text when an object part
// has no known type, or a tool / dynamic-tool part no known state.
func uiPartSelectorIssue(raw interface{}) (string, string) {
	part, ok := raw.(map[string]interface{})
	if !ok {
		return "", ""
	}
	partType, _ := part["type"].(string)
	switch partType {
	case "steering-message":
		return steeringSelectorIssue(part)
	case "text", "reasoning", "custom", "source-url", "source-document", "file", "reasoning-file", "step-start":
		return "", ""
	}
	if strings.HasPrefix(partType, "data-") {
		return "", ""
	}
	if partType != "dynamic-tool" && !strings.HasPrefix(partType, "tool-") {
		return "type", uiPartTypeMessage
	}
	state, _ := part["state"].(string)
	switch ToolUIPartState(state) {
	case ToolStateInputStreaming, ToolStateInputAvailable, ToolStateApprovalRequested, ToolStateApprovalResponded,
		ToolStateOutputAvailable, ToolStateOutputError, ToolStateOutputDenied:
		return "", ""
	}
	return "state", uiToolStateMessage
}

// uiPartIssue returns an empty string when the part matches one of the TS
// UI message part schemas.
func uiPartIssue(raw interface{}) string {
	part, ok := raw.(map[string]interface{})
	if !ok {
		return "Invalid input: expected object"
	}
	partType, ok := part["type"].(string)
	if !ok {
		return "Invalid input: expected string for type"
	}
	checks := func(fns ...func() string) string {
		for _, fn := range fns {
			if msg := fn(); msg != "" {
				return msg
			}
		}
		return ""
	}
	str := func(key string) func() string { return func() string { return requireString(part, key) } }
	optStr := func(key string) func() string { return func() string { return optionalString(part, key) } }
	optPM := func(key string) func() string { return func() string { return optionalProviderMetadata(part, key) } }
	optState := func() string {
		if v, exists := part["state"]; exists && v != "streaming" && v != "done" {
			return `Invalid option: expected one of "streaming"|"done" for state`
		}
		return ""
	}

	switch {
	case partType == "text":
		return checks(str("text"), func() string { return citationsIssue(part) }, optState, optPM("providerMetadata"))
	case partType == "reasoning":
		return checks(optStr("id"), str("text"), optState, optPM("providerMetadata"))
	case partType == "custom":
		return checks(str("kind"), optPM("providerMetadata"))
	case partType == "source-url":
		return checks(str("sourceId"), str("url"), optStr("title"), optPM("providerMetadata"))
	case partType == "source-document":
		return checks(str("sourceId"), str("mediaType"), str("title"), optStr("filename"), optPM("providerMetadata"))
	case partType == "file":
		return checks(str("mediaType"), optStr("filename"), str("url"), func() string { return providerReferenceIssue(part) }, optPM("providerMetadata"))
	case partType == "reasoning-file":
		return checks(str("mediaType"), str("url"), optPM("providerMetadata"))
	case partType == "steering-message":
		// TS validate-ui-messages.ts 144-164: an id and text / file parts.
		return checks(str("id"), func() string { return steeringPartsIssue(part) })
	case partType == "step-start":
		return ""
	case strings.HasPrefix(partType, "data-"):
		// TS `data: z.unknown()` is required under zod 4 (owner ruling
		// 2026-11-02, pending decision 1 option b): a data part without a
		// `data` key fails with zod 4.4.3's invalid_type issue
		// ("expected nonoptional, received undefined"); any value, null
		// included, satisfies it.
		return checks(optStr("id"), func() string {
			if _, exists := part["data"]; !exists {
				return "Invalid input: expected nonoptional, received undefined for data"
			}
			return ""
		})
	case partType == "dynamic-tool":
		return checks(str("toolName"), func() string {
			// TS z.literal(false).optional(): a present null is rejected too.
			if v, ok := part["dynamic"]; ok && v != false {
				return "Invalid input: dynamic must be false"
			}
			return ""
		}, func() string { return uiToolPartIssue(part) })
	case strings.HasPrefix(partType, "tool-"):
		return uiToolPartIssue(part)
	}
	return fmt.Sprintf("Invalid input: unsupported part type %q", partType)
}

// steeringPartsIssue checks a steering-message part's parts: each a text part
// (text, optional provider metadata) or a file part (mediaType, optional
// filename, url, optional provider reference and metadata).
func steeringPartsIssue(part map[string]interface{}) string {
	parts, ok := part["parts"].([]interface{})
	if !ok {
		return "Invalid input: expected array for parts"
	}
	for i, raw := range parts {
		nested, ok := raw.(map[string]interface{})
		if !ok {
			return fmt.Sprintf("Invalid input: expected object for parts[%d]", i)
		}
		if issue := steeringNestedPartIssue(nested); issue != "" {
			if _, _, ok := splitUIPathIssue(issue); ok {
				return prefixUIPathIssue(fmt.Sprintf("parts[%d]", i), issue)
			}
			return fmt.Sprintf("parts[%d]: %s", i, issue)
		}
	}
	return ""
}

// steeringNestedPartIssue checks one object of a steering-message part's
// parts against the TS steeringMessagePartSchema (a discriminated union on
// `type`): an unknown or missing type is the discriminator's issue.
func steeringNestedPartIssue(nested map[string]interface{}) string {
	switch nested["type"] {
	case "text":
		return firstIssue(requireString(nested, "text"), optionalProviderMetadata(nested, "providerMetadata"))
	case "file":
		return firstIssue(requireString(nested, "mediaType"), optionalString(nested, "filename"), requireString(nested, "url"),
			providerReferenceIssue(nested), optionalProviderMetadata(nested, "providerMetadata"))
	}
	return steeringTypeMessage
}

// steeringTypeMessage is the discriminator issue of a steering-message part's
// nested part with a missing or unknown type.
const steeringTypeMessage = "Invalid discriminator value. Expected 'text' | 'file'"

// steeringSelectorIssue reports the first invalid nested part of a
// steering-message part when its type is the problem: TS ends the issue path
// at `parts[i].type` (zod's discriminated union selects the schema by the
// `type` key). Earlier problems (the id, a non-array, an invalid element)
// are the checks of uiPartIssue.
func steeringSelectorIssue(part map[string]interface{}) (string, string) {
	if requireString(part, "id") != "" {
		return "", ""
	}
	parts, ok := part["parts"].([]interface{})
	if !ok {
		return "", ""
	}
	for i, raw := range parts {
		nested, ok := raw.(map[string]interface{})
		if !ok {
			return "", ""
		}
		issue := steeringNestedPartIssue(nested)
		if issue == steeringTypeMessage {
			return fmt.Sprintf("parts[%d].type", i), steeringTypeMessage
		}
		if issue != "" {
			return "", ""
		}
	}
	return "", ""
}

// providerReferenceIssue checks an optional record<string, string>
// providerReference.
func providerReferenceIssue(part map[string]interface{}) string {
	v, exists := part["providerReference"]
	if !exists {
		return ""
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return "Invalid input: expected record for providerReference"
	}
	for key, value := range m {
		if _, ok := value.(string); !ok {
			return fmt.Sprintf("Invalid input: expected string for providerReference.%s", key)
		}
	}
	return ""
}

// citationsIssue checks a text part's optional citations against the TS
// citationSchema: a url or document source and optional non-negative integer
// offsets and cited text.
func citationsIssue(part map[string]interface{}) string {
	raw, exists := part["citations"]
	if !exists {
		return ""
	}
	citations, ok := raw.([]interface{})
	if !ok {
		return "Invalid input: expected array for citations"
	}
	for i, rawCitation := range citations {
		prefix := fmt.Sprintf("citations[%d].", i)
		citation, ok := rawCitation.(map[string]interface{})
		if !ok {
			return fmt.Sprintf("Invalid input: expected object for citations[%d]", i)
		}
		source, ok := citation["source"].(map[string]interface{})
		if !ok {
			return "Invalid input: expected object for " + prefix + "source"
		}
		if source["type"] != "source" {
			return `Invalid input: expected "source" for ` + prefix + "source.type"
		}
		var msg string
		switch source["sourceType"] {
		case "url":
			msg = firstIssue(requireString(source, "id"), requireString(source, "url"), optionalString(source, "title"),
				optionalProviderMetadata(source, "providerMetadata"))
		case "document":
			msg = firstIssue(requireString(source, "id"), requireString(source, "mediaType"), requireString(source, "title"),
				optionalString(source, "filename"), optionalProviderMetadata(source, "providerMetadata"))
		default:
			return `Invalid option: expected one of "url"|"document" for ` + prefix + "source.sourceType"
		}
		if msg != "" {
			if _, _, ok := splitUIPathIssue(msg); ok {
				return prefixUIPathIssue(fmt.Sprintf("citations[%d].source", i), msg)
			}
			return strings.Replace(msg, " for ", " for "+prefix+"source.", 1)
		}
		for _, key := range []string{"startIndex", "endIndex"} {
			if v, exists := citation[key]; exists {
				if n, ok := v.(float64); !ok || n != float64(int64(n)) || n < 0 {
					return "Invalid input: expected non-negative integer for " + prefix + key
				}
			}
		}
		if msg := optionalString(citation, "citedText"); msg != "" {
			return strings.Replace(msg, " for ", " for "+prefix, 1)
		}
	}
	return ""
}

func firstIssue(issues ...string) string {
	for _, issue := range issues {
		if issue != "" {
			return issue
		}
	}
	return ""
}

func uiToolPartIssue(part map[string]interface{}) string {
	if msg := requireString(part, "toolCallId"); msg != "" {
		return msg
	}
	for _, check := range []string{
		optionalString(part, "title"),
		optionalJSONRecord(part, "toolMetadata"),
		optionalBool(part, "providerExecuted"),
		optionalProviderMetadata(part, "callProviderMetadata"),
	} {
		if check != "" {
			return check
		}
	}
	state, _ := part["state"].(string)
	never := func(keys ...string) string {
		for _, key := range keys {
			if _, exists := part[key]; exists {
				return fmt.Sprintf("Invalid input: %s must be absent in state %s", key, state)
			}
		}
		return ""
	}
	// required reports a part missing a key the TS zod schema declares
	// non-optional for this state (e.g. `input: z.unknown()`). The key only
	// needs to be present, per zod's own semantics for z.unknown() (any
	// value, including null, satisfies it) — unlike requireString, which
	// also checks the value's type.
	required := func(keys ...string) string {
		for _, key := range keys {
			if _, exists := part[key]; !exists {
				return fmt.Sprintf("Invalid input: %s is required in state %s", key, state)
			}
		}
		return ""
	}
	switch ToolUIPartState(state) {
	case ToolStateInputStreaming:
		if v, exists := part["inputEncoding"]; exists && v != "json" && v != "text" {
			return "Invalid input: inputEncoding must be json or text"
		}
		// TS: rawInput: z.string().optional() in this state only.
		if msg := optionalString(part, "rawInput"); msg != "" {
			return msg
		}
		return never("output", "errorText", "approval")
	case ToolStateInputAvailable:
		if msg := required("input"); msg != "" {
			return msg
		}
		return never("output", "errorText", "approval")
	case ToolStateApprovalRequested:
		if msg := required("input"); msg != "" {
			return msg
		}
		if msg := never("output", "errorText"); msg != "" {
			return msg
		}
		return approvalIssue(part, "requested", false)
	case ToolStateApprovalResponded:
		if msg := required("input"); msg != "" {
			return msg
		}
		if msg := never("output", "errorText"); msg != "" {
			return msg
		}
		return approvalIssue(part, "responded", false)
	case ToolStateOutputAvailable:
		if msg := required("input", "output"); msg != "" {
			return msg
		}
		if msg := never("errorText"); msg != "" {
			return msg
		}
		if msg := optionalProviderMetadata(part, "resultProviderMetadata"); msg != "" {
			return msg
		}
		if msg := optionalBool(part, "preliminary"); msg != "" {
			return msg
		}
		return approvalIssue(part, "granted", true)
	case ToolStateOutputError:
		if msg := never("output"); msg != "" {
			return msg
		}
		if msg := requireString(part, "errorText"); msg != "" {
			return msg
		}
		if msg := optionalProviderMetadata(part, "resultProviderMetadata"); msg != "" {
			return msg
		}
		return approvalIssue(part, "granted", true)
	case ToolStateOutputDenied:
		if msg := required("input"); msg != "" {
			return msg
		}
		if msg := never("output", "errorText"); msg != "" {
			return msg
		}
		return approvalIssue(part, "denied", false)
	}
	return fmt.Sprintf("Invalid input: unsupported tool state %q", state)
}

// approvalIssue validates the approval object against the TS approval
// schemas: requested, responded, granted (approved: true) and denied
// (approved: false).
func approvalIssue(part map[string]interface{}, kind string, optional bool) string {
	raw, exists := part["approval"]
	if !exists {
		if optional {
			return ""
		}
		return "Invalid input: approval is required"
	}
	approval, ok := raw.(map[string]interface{})
	if !ok {
		return "Invalid input: expected object for approval"
	}
	for _, check := range []string{
		requireString(approval, "id"),
		optionalString(approval, "requestReason"),
		optionalBool(approval, "isAutomatic"),
		optionalString(approval, "signature"),
	} {
		if check != "" {
			return "approval." + check
		}
	}
	approved, hasApproved := approval["approved"]
	switch kind {
	case "requested":
		if hasApproved {
			return "Invalid input: approval.approved must be absent"
		}
		if _, exists := approval["reason"]; exists {
			return "Invalid input: approval.reason must be absent"
		}
		return ""
	}
	b, ok := approved.(bool)
	if !hasApproved || !ok {
		return "Invalid input: expected boolean for approval.approved"
	}
	if msg := optionalString(approval, "reason"); msg != "" {
		return "approval." + msg
	}
	if kind == "granted" && !b {
		return "Invalid input: expected approval.approved to be true"
	}
	if kind == "denied" && b {
		return "Invalid input: expected approval.approved to be false"
	}
	return ""
}

func requireString(obj map[string]interface{}, key string) string {
	if _, ok := obj[key].(string); !ok {
		return fmt.Sprintf("Invalid input: expected string for %s", key)
	}
	return ""
}

func optionalString(obj map[string]interface{}, key string) string {
	if v, exists := obj[key]; exists {
		if _, ok := v.(string); !ok {
			return fmt.Sprintf("Invalid input: expected string for %s", key)
		}
	}
	return ""
}

func optionalBool(obj map[string]interface{}, key string) string {
	if v, exists := obj[key]; exists {
		if _, ok := v.(bool); !ok {
			return fmt.Sprintf("Invalid input: expected boolean for %s", key)
		}
	}
	return ""
}

// uiPathSep delimits the field path of an issue that TS reports below the
// part (the path of the zod issue after the part's own path). Issues without
// it are reported on the part, with the field named in the text.
const uiPathSep = "\x00"

func uiPathIssue(path, msg string) string { return uiPathSep + path + uiPathSep + msg }

// splitUIPathIssue returns the field path and text of an issue made by
// uiPathIssue.
func splitUIPathIssue(issue string) (path, msg string, ok bool) {
	rest, found := strings.CutPrefix(issue, uiPathSep)
	if !found {
		return "", "", false
	}
	path, msg, ok = strings.Cut(rest, uiPathSep)
	return path, msg, ok
}

// prefixUIPathIssue puts prefix in front of the field path of a path issue.
func prefixUIPathIssue(prefix, issue string) string {
	path, msg, ok := splitUIPathIssue(issue)
	if !ok {
		return issue
	}
	return uiPathIssue(prefix+"."+path, msg)
}

// uiReceivedType is zod's "received" word for a decoded JSON value.
func uiReceivedType(v interface{}) string {
	switch v.(type) {
	case nil:
		return "null"
	case []interface{}:
		return "array"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64:
		return "number"
	}
	return "unknown"
}

func uiExpectedRecordIssue(path string, v interface{}) string {
	return uiPathIssue(path, "Invalid input: expected record, received "+uiReceivedType(v))
}

func optionalJSONRecord(obj map[string]interface{}, key string) string {
	if v, exists := obj[key]; exists {
		if _, ok := v.(map[string]interface{}); !ok {
			return uiExpectedRecordIssue(key, v)
		}
	}
	return ""
}

// optionalProviderMetadata checks record<string, record<string, JSON>>.
func optionalProviderMetadata(obj map[string]interface{}, key string) string {
	v, exists := obj[key]
	if !exists {
		return ""
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return uiExpectedRecordIssue(key, v)
	}
	// Go map order is random; zod reports the first key in input order, which
	// is unavailable here, so report the smallest key for a stable result.
	providers := make([]string, 0, len(m))
	for provider := range m {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	for _, provider := range providers {
		if _, ok := m[provider].(map[string]interface{}); !ok {
			return uiExpectedRecordIssue(key+"."+provider, m[provider])
		}
	}
	return ""
}

// markToolPartAsUnavailable records that a dynamic-tool part was normalized
// from a static tool part, so model-message conversion never falls back to
// the tool's unfiltered raw output. Mirrors TS markToolPartAsUnavailable.
func markToolPartAsUnavailable(part *ToolUIPart) *ToolUIPart {
	f := false
	part.Dynamic = &f
	return part
}

// isToolPartFromUnavailableTool mirrors TS isToolPartFromUnavailableTool.
func isToolPartFromUnavailableTool(part *ToolUIPart) bool {
	return part.Type == "dynamic-tool" && part.Dynamic != nil && !*part.Dynamic
}
