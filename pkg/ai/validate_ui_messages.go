package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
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
			// Defaults are applied before validating (see validateUIDataValue).
			defaulted, err := validateUIDataValue(opts.MetadataSchema, message.Metadata, fmt.Sprintf("messages[%d].metadata", i), "", message.ID)
			if err != nil {
				return fail(err)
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
				defaultedData, err := validateUIDataValue(dataSchema, dataPart.Data, field, dataName, dataPart.ID)
				if err != nil {
					return fail(err)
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
					outputField := fmt.Sprintf("messages[%d].parts[%d].output", msgIdx, partIdx)
					defaultedOutput, err := applyDefaultsForValidator(toolPart.Output, validator)
					if err != nil {
						return fail(uiValidationError(toolPart.Output, err, outputField, toolName, toolPart.ToolCallID))
					}
					if verr := validator.Validate(defaultedOutput); verr != nil {
						return fail(uiValidationError(toolPart.Output, verr, outputField, toolName, toolPart.ToolCallID))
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

// validateUIDataValue validates one data part value against its schema and
// returns the value with schema defaults applied. It is the one validation
// routine for data parts: ValidateUIMessages (DataSchemas) and the UI message
// stream reader (ReadUIMessagesOptions.DataSchemas) both call it. Defaults are
// applied before validating, so a missing field with a default does not fail
// validation: TS's validateTypes performs a zod/standard-schema .parse(),
// which fills .default() values as part of parsing, and the defaulted value is
// what the caller receives. It is also the routine for message metadata
// (ValidateUIMessages MetadataSchema, ReadUIMessagesOptions.MessageMetadataSchema). The error
// is a type validation error carrying field, entity name and entity id.
func validateUIDataValue(dataSchema schema.Schema, data interface{}, field, entityName, entityID string) (interface{}, error) {
	defaulted, err := schema.ApplyDefaultsErr(data, dataSchema)
	if err != nil {
		return nil, uiValidationError(data, err, field, entityName, entityID)
	}
	if verr := dataSchema.Validator().Validate(defaulted); verr != nil {
		return nil, uiValidationError(data, verr, field, entityName, entityID)
	}
	return defaulted, nil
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
// JSON data. It returns nil when no messages were provided. A JSON number that
// is not a finite float64 (1e999, TS Infinity) becomes a uiNonFiniteValue, so
// the structure validation reports it with its path where TS validates the
// value, and ignores it inside an unknown property.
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
		var trail []string
		if uiNonFinitePath(reflect.ValueOf(v), 0, cycleguard.New(), &trail) {
			if cycleguard.JSONExceeds(v, cycleguard.WorkLimit) {
				return nil, &providererrors.InvalidArgumentError{Field: "messages", Message: "messages are too large once their shared values are expanded"}
			}
			// Values made of maps and slices become a tree that holds the
			// number as a uiNonFiniteValue. A struct on the way has its own
			// encoding: the number is reported at the path of its JSON field
			// and fails the validation wherever it is.
			if tree, ok := uiSentinelTree(reflect.ValueOf(v), 0, cycleguard.New()); ok {
				return tree, nil
			}
			issue := uiSchemaIssue{path: uiTrailPath(trail), message: uiInvalidJSONValueMessage}
			return nil, providererrors.NewValidationErrorWithContext(nil, issue.String(), nil, &providererrors.ValidationContext{})
		}
		if cycleguard.JSONExceeds(v, cycleguard.WorkLimit) {
			return nil, &providererrors.InvalidArgumentError{Field: "messages", Message: "messages are too large once their shared values are expanded"}
		}
		encoded, err := jsonstr.StdMarshalRecovering(v)
		if err != nil {
			// A Go value cannot reach JSON with a non-finite number: the
			// whole value fails with that issue.
			var unsupported *json.UnsupportedValueError
			if errwalk.AsTarget(err, &unsupported) {
				// A value that contains itself is reported at the path of
				// the back reference, like TS normalizeJsonValue.
				var cyclePath []string
				if uiInvalidJSONPath(reflect.ValueOf(v), 0, cycleguard.New(), &cyclePath, true) && len(cyclePath) > 0 {
					issue := uiSchemaIssue{path: uiTrailPath(cyclePath), message: uiInvalidJSONValueMessage}
					return nil, providererrors.NewValidationErrorWithContext(nil, issue.String(), err, &providererrors.ValidationContext{})
				}
				return nil, providererrors.NewValidationErrorWithContext(nil, uiInvalidJSONValueMessage, err, &providererrors.ValidationContext{})
			}
			return nil, &providererrors.InvalidArgumentError{Field: "messages", Message: err.Error(), Cause: err}
		}
		data = encoded
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out interface{}
	if err := dec.Decode(&out); err != nil {
		return nil, &providererrors.InvalidArgumentError{Field: "messages", Message: err.Error(), Cause: err}
	}
	if _, err := dec.Token(); err != io.EOF {
		syntax := errors.New("invalid character after top-level value")
		if err != nil {
			syntax = err
		}
		return nil, &providererrors.InvalidArgumentError{Field: "messages", Message: syntax.Error(), Cause: syntax}
	}
	return uiNumbersToFloat(out), nil
}

// uiNumbersToFloat replaces every json.Number of a decoded tree with a
// float64, or with a uiNonFiniteValue when the number is out of float64 range.
func uiNumbersToFloat(v interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil {
			// Only a range error is possible for a number the JSON decoder
			// accepted (+-Inf); any other failure is not a finite number
			// either, so it is reported as an invalid value instead of 0.
			return uiNonFiniteValue{}
		}
		return f
	case map[string]interface{}:
		for k, e := range x {
			x[k] = uiNumbersToFloat(e)
		}
	case []interface{}:
		for i, e := range x {
			x[i] = uiNumbersToFloat(e)
		}
	}
	return v
}

// uiSentinelTree converts a Go value made of maps with string keys, slices,
// pointers, interfaces and scalars into decoded-JSON form, with a
// uiNonFiniteValue for a NaN or infinite float. It reports false for a value
// with another kind on the way (a struct, a byte slice, a cycle).
func uiSentinelTree(rv reflect.Value, depth int, path *cycleguard.Path) (interface{}, bool) {
	if depth > 512 || !rv.IsValid() {
		return nil, false
	}
	switch rv.Kind() {
	case reflect.Interface, reflect.Pointer:
		if rv.IsNil() {
			return nil, true
		}
		ref, err := path.EnterValue(rv)
		if err != nil {
			return nil, false
		}
		defer path.Leave(ref)
		return uiSentinelTree(rv.Elem(), depth+1, path)
	case reflect.Map:
		if rv.IsNil() {
			return nil, true
		}
		if rv.Type().Key().Kind() != reflect.String {
			return nil, false
		}
		ref, err := path.EnterValue(rv)
		if err != nil {
			return nil, false
		}
		defer path.Leave(ref)
		out := make(map[string]interface{}, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			e, ok := uiSentinelTree(iter.Value(), depth+1, path)
			if !ok {
				return nil, false
			}
			out[iter.Key().String()] = e
		}
		return out, true
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil, true
		}
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return nil, false
		}
		if rv.Kind() == reflect.Slice {
			ref, err := path.EnterValue(rv)
			if err != nil {
				return nil, false
			}
			defer path.Leave(ref)
		}
		out := make([]interface{}, rv.Len())
		for i := range out {
			e, ok := uiSentinelTree(rv.Index(i), depth+1, path)
			if !ok {
				return nil, false
			}
			out[i] = e
		}
		return out, true
	case reflect.String:
		if rv.Type() == reflect.TypeOf(json.Number("")) {
			f, err := strconv.ParseFloat(rv.String(), 64)
			if err != nil && math.IsInf(f, 0) {
				return uiNonFiniteValue{}, true
			}
			return f, err == nil
		}
		return rv.String(), true
	case reflect.Bool:
		return rv.Bool(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return uiNonFiniteValue{}, true
		}
		return f, true
	}
	return nil, false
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
// When it reports true, trail holds the JSON path of the number (struct
// fields by their json tag name, map keys in key order).
func uiValueHasNonFinite(rv reflect.Value, depth int, path *cycleguard.Path) bool {
	var trail []string
	return uiNonFinitePath(rv, depth, path, &trail)
}

// uiNonFinitePath is uiValueHasNonFinite with the path of the number in trail.
func uiNonFinitePath(rv reflect.Value, depth int, path *cycleguard.Path, trail *[]string) (found bool) {
	return uiInvalidJSONPath(rv, depth, path, trail, false)
}

// uiInvalidJSONPath is uiNonFinitePath that, with cycles set, also stops at a
// container that contains itself: trail then ends at the path of the back
// reference (TS normalizeJsonValue reports [list, 0, self] for an object whose
// list holds an object that holds the object again).
func uiInvalidJSONPath(rv reflect.Value, depth int, path *cycleguard.Path, trail *[]string, cycles bool) (found bool) {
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
		return cycles && errwalk.Is(err, cycleguard.ErrCycle)
	}
	defer path.Leave(ref)
	defer func() {
		if !found {
			done.AddValue(rv, depth)
		}
	}()
	// visit searches one child under the path segment seg ("" adds none). A
	// nil tr (inside a value with its own JSON encoding) adds no segment.
	visit := func(child reflect.Value, seg string, tr *[]string) bool {
		if seg != "" && tr != nil {
			*tr = append(*tr, seg)
		}
		if uiInvalidJSONPath(child, depth+1, path, tr, cycles) {
			return true
		}
		if seg != "" && tr != nil {
			*tr = (*tr)[:len(*tr)-1]
		}
		return false
	}
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return math.IsNaN(f) || math.IsInf(f, 0)
	case reflect.Pointer, reflect.Interface:
		return !rv.IsNil() && visit(rv.Elem(), "", trail)
	case reflect.Struct:
		t := rv.Type()
		// A struct with its own JSON encoding has field names the tags do not
		// give: the path ends at the struct. UIMessage is the exception, its
		// fields are known.
		tr := trail
		names := map[string]string(nil)
		if t == reflect.TypeOf(UIMessage{}) {
			names = map[string]string{"ID": "id", "Role": "role", "Metadata": "metadata", "Parts": "parts"}
		} else if uiHasOwnJSONEncoding(t) {
			tr = nil
		}
		for i := 0; i < rv.NumField(); i++ {
			field := t.Field(i)
			tag := field.Tag.Get("json")
			if tag == "-" || !field.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(tag, ",")
			if names != nil {
				name = names[field.Name]
			}
			if field.Anonymous && name == "" {
				if visit(rv.Field(i), "", tr) {
					return true
				}
				continue
			}
			if name == "" {
				name = field.Name
			}
			if visit(rv.Field(i), name, tr) {
				return true
			}
		}
	case reflect.Map:
		if rv.Type().Key().Kind() == reflect.String {
			keys := rv.MapKeys()
			sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
			for _, key := range keys {
				if visit(rv.MapIndex(key), key.String(), trail) {
					return true
				}
			}
			break
		}
		iter := rv.MapRange()
		for iter.Next() {
			if visit(iter.Value(), "", trail) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return false
		}
		for i := 0; i < rv.Len(); i++ {
			if visit(rv.Index(i), fmt.Sprintf("[%d]", i), trail) {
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

func requireString(obj map[string]interface{}, key string) string {
	if _, ok := obj[key].(string); !ok {
		return fmt.Sprintf("Invalid input: expected string for %s", key)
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

var jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()

// uiHasOwnJSONEncoding reports whether a struct type writes its own JSON.
func uiHasOwnJSONEncoding(t reflect.Type) bool {
	return t.Implements(jsonMarshalerType) || reflect.PointerTo(t).Implements(jsonMarshalerType)
}
