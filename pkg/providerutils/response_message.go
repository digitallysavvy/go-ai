package providerutils

import (
	"encoding/json"
	"reflect"
	"sort"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// ConvertToResponseMessage converts accumulated assistant content and tool
// calls into a response message suitable for adding to conversation history.
//
// It mirrors the TypeScript SDK's response-message conversion behavior for
// tool calls: invalid raw JSON inputs are sanitized to an empty object, and nil
// tool-call arguments default to an empty JSON object.
func ConvertToResponseMessage(toolCalls []types.ToolCall, content []types.ContentPart) types.Message {
	msg := types.Message{
		Role:    types.RoleAssistant,
		Content: filterResponseContent(content),
	}
	if len(toolCalls) == 0 {
		return msg
	}
	msg.ToolCalls = make([]types.ToolCall, 0, len(toolCalls))
	for _, call := range toolCalls {
		msg.ToolCalls = append(msg.ToolCalls, normalizeResponseToolCall(call))
	}
	return msg
}

// ConvertToResponseMessages returns the assistant response message followed by
// a single tool message when local tool results or approval responses are present.
func ConvertToResponseMessages(toolCalls []types.ToolCall, content []types.ContentPart, toolResults []types.ToolResult) []types.Message {
	messages := make([]types.Message, 0, 2)
	assistantMessage := ConvertToResponseMessage(toolCalls, content)
	if responseMessageHasContent(assistantMessage) {
		messages = append(messages, assistantMessage)
	}
	parts := make([]types.ContentPart, 0, len(toolResults))
	seenToolResultIDs := map[string]bool{}
	for _, part := range content {
		switch p := part.(type) {
		case types.ToolApprovalResponseContent:
			parts = append(parts, responseToolApprovalResponseContent(p))
			if !p.Approved {
				denied := deniedApprovalToolResultContent(p)
				seenToolResultIDs[denied.ToolCallID] = true
				parts = append(parts, denied)
			}
		case *types.ToolApprovalResponseContent:
			if p != nil {
				parts = append(parts, responseToolApprovalResponseContent(*p))
				if !p.Approved {
					denied := deniedApprovalToolResultContent(*p)
					seenToolResultIDs[denied.ToolCallID] = true
					parts = append(parts, denied)
				}
			}
		case types.ToolResultContent:
			if !p.ProviderExecuted {
				seenToolResultIDs[p.ToolCallID] = true
				parts = append(parts, normalizeToolResultContent(p))
			}
		case *types.ToolResultContent:
			if p != nil && !p.ProviderExecuted {
				seenToolResultIDs[p.ToolCallID] = true
				parts = append(parts, normalizeToolResultContent(*p))
			}
		case types.ToolErrorContent:
			if !p.ProviderExecuted {
				seenToolResultIDs[p.ToolCallID] = true
				parts = append(parts, normalizeToolErrorContent(p, false))
			}
		case *types.ToolErrorContent:
			if p != nil && !p.ProviderExecuted {
				seenToolResultIDs[p.ToolCallID] = true
				parts = append(parts, normalizeToolErrorContent(*p, false))
			}
		}
	}
	if len(toolResults) > 0 {
		for _, result := range toolResults {
			// A call awaiting user approval has no result yet: TS carries only
			// the tool-approval-request part (in the assistant message).
			if result.ProviderExecuted || seenToolResultIDs[result.ToolCallID] || result.ApprovalStatus == types.ToolApprovalStatusUserApproval {
				continue
			}
			seenToolResultIDs[result.ToolCallID] = true
			parts = append(parts, toolResultContentFromResult(result))
		}
	}
	if len(parts) > 0 {
		messages = append(messages, types.Message{
			Role:    types.RoleTool,
			Content: sortToolResultContentByToolCallOrder(parts, toolCallOrder(toolCalls, content)),
		})
	}
	return messages
}

// toolCallOrder maps each tool call ID to its position in the assistant
// content (first appearance wins), falling back to the toolCalls list for
// calls absent from content. Mirrors the TS toolCallOrder map in
// toResponseMessages.
func toolCallOrder(toolCalls []types.ToolCall, content []types.ContentPart) map[string]int {
	order := map[string]int{}
	add := func(id string) {
		if _, ok := order[id]; !ok {
			order[id] = len(order)
		}
	}
	for _, part := range content {
		switch p := part.(type) {
		case types.ToolCallContent:
			add(p.ToolCallID)
		case *types.ToolCallContent:
			if p != nil {
				add(p.ToolCallID)
			}
		}
	}
	for _, call := range toolCalls {
		add(call.ID)
	}
	return order
}

// sortToolResultContentByToolCallOrder reorders the tool-result parts of a
// tool message into tool call order (parallel tools resolve in completion
// order). Non-result parts keep their slots; results for unknown calls go
// last, keeping their relative order. Mirrors TS
// sortToolResultContentByToolCallOrder.
func sortToolResultContentByToolCallOrder(parts []types.ContentPart, order map[string]int) []types.ContentPart {
	var slots []int
	var results []types.ToolResultContent
	for i, part := range parts {
		if r, ok := part.(types.ToolResultContent); ok {
			slots = append(slots, i)
			results = append(results, r)
		}
	}
	if len(results) < 2 {
		return parts
	}
	sort.SliceStable(results, func(a, b int) bool {
		ao, aok := order[results[a].ToolCallID]
		bo, bok := order[results[b].ToolCallID]
		switch {
		case !aok && !bok:
			return false
		case !aok:
			return false
		case !bok:
			return true
		}
		return ao < bo
	})
	out := make([]types.ContentPart, len(parts))
	copy(out, parts)
	for i, slot := range slots {
		out[slot] = results[i]
	}
	return out
}

func approvalResponseToolCallID(response types.ToolApprovalResponseContent) string {
	if response.ToolCall.ID != "" {
		return response.ToolCall.ID
	}
	return response.ToolCallID
}

func deniedApprovalToolResultContent(response types.ToolApprovalResponseContent) types.ToolResultContent {
	return types.ToolResultContent{
		ToolCallID: approvalResponseToolCallID(response),
		ToolName:   response.ToolCall.ToolName,
		Output: &types.ToolResultOutput{
			Type:      types.ToolResultOutputExecutionDenied,
			Reason:    response.Reason,
			ReasonSet: response.ReasonSet,
		},
	}
}

func toolResultContentFromResult(result types.ToolResult) types.ToolResultContent {
	part := types.ToolResultContent{
		ToolCallID:       result.ToolCallID,
		ToolName:         result.ToolName,
		Title:            result.Title,
		Input:            result.Input,
		Result:           result.Result,
		ProviderExecuted: result.ProviderExecuted,
		ProviderMetadata: providerMetadataRaw(result.ProviderMetadata),
		ToolMetadata:     result.ToolMetadata,
		Dynamic:          result.Dynamic,
		Preliminary:      result.Preliminary,
	}
	if result.ModelOutput != nil {
		part.Output = result.ModelOutput
		part.Result = nil
	}
	if result.Error != nil {
		return normalizeToolErrorContent(types.ToolErrorContent{
			ToolCallID:       result.ToolCallID,
			ToolName:         result.ToolName,
			Title:            result.Title,
			Input:            result.Input,
			Error:            result.Error.Error(),
			ErrorText:        ToolErrorText(result.Error),
			ProviderExecuted: result.ProviderExecuted,
			ProviderMetadata: providerMetadataRaw(result.ProviderMetadata),
			ToolMetadata:     result.ToolMetadata,
			Dynamic:          result.Dynamic,
		}, false)
	}
	// Only result.Error makes a tool error: a raw value that is a Go error
	// is a tool result whose model output is its JSON value (TS
	// createToolModelOutput: an execute that returns an Error object).
	switch output := result.Result.(type) {
	case types.ToolResultOutput:
		if part.Output == nil {
			part.Output = &output
			part.Result = nil
		}
	case *types.ToolResultOutput:
		if part.Output == nil {
			part.Output = output
			part.Result = nil
		}
	case string:
		if part.Output == nil {
			part.Output = &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: output}
			part.Result = nil
		}
	case nil:
		if part.Output == nil && result.Error == nil {
			part.Output = &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: nil}
			part.Result = nil
		}
	default:
		if part.Output == nil {
			part.Output = &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: toJSONValue(result.Result)}
			part.Result = nil
		}
	}
	return normalizeToolResultContent(part)
}

func normalizeToolResultContent(part types.ToolResultContent) types.ToolResultContent {
	part.ProviderOptions = providerMetadataOptions(part.ProviderMetadata)
	part.ProviderMetadata = nil
	part.Title = ""
	part.Input = nil
	part.ProviderExecuted = false
	part.ToolMetadata = nil
	part.Dynamic = false
	part.Preliminary = false
	if part.Output != nil {
		part.Result = nil
		return part
	}
	switch result := part.Result.(type) {
	case types.ToolResultOutput:
		part.Output = &result
		part.Result = nil
	case *types.ToolResultOutput:
		part.Output = result
		part.Result = nil
	case string:
		part.Output = &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: result}
		part.Result = nil
	default:
		part.Output = &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: toJSONValue(result)}
		part.Result = nil
	}
	return part
}

// ErrorNamer is implemented by errors that correspond to a named TS error
// class. TS getErrorMessage(error) is error.toString(), "<name>: <message>"
// ("Error: boom", "AI_InvalidToolInputError: Invalid input ...").
type ErrorNamer interface {
	ErrorName() string
}

// ToolErrorText returns the text a tool error is shown to the model as, the
// equivalent of TS getErrorMessage(error): "unknown error" for nil, the
// "<name>: <message>" form for errors (name "Error" unless the error is one of
// the SDK's named errors; the name alone for an empty message, the message
// alone for an empty name, as JS Error.prototype.toString).
func ToolErrorText(err error) string {
	if err == nil {
		return "unknown error"
	}
	// An error that stands for a TS string error (getErrorMessage of a
	// string is the string itself).
	if text, ok := err.(interface{ ToolErrorText() string }); ok {
		return text.ToolErrorText()
	}
	name := "Error"
	if named, ok := err.(ErrorNamer); ok {
		name = named.ErrorName()
	}
	// JS Error.prototype.toString: the name alone for an empty message, the
	// message alone for an empty name.
	msg := err.Error()
	switch {
	case msg == "":
		return name
	case name == "":
		return msg
	}
	return name + ": " + msg
}

// normalizeToolErrorContent replays a tool-error part as a tool-result part
// (TS createToolModelOutput): errorMode 'json' (a provider-executed error in
// the assistant message) is toJSONValue(error); errorMode 'text' (a local
// error in the tool message) is getErrorMessage(error), with ErrorText (the
// TS error.toString() of a local failure) taking precedence.
func normalizeToolErrorContent(part types.ToolErrorContent, providerExecuted bool) types.ToolResultContent {
	output := &types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: toolErrorMessage(part)}
	if providerExecuted {
		output = &types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: toJSONValue(part.Error)}
	}
	return types.ToolResultContent{
		ToolCallID:      part.ToolCallID,
		ToolName:        part.ToolName,
		Output:          output,
		ProviderOptions: providerMetadataOptions(part.ProviderMetadata),
	}
}

// toolErrorMessage is TS getErrorMessage(part.error): the ErrorText of a
// local failure when set, otherwise the string itself, "unknown error" for
// nil, error.toString() for an error and the JSON text of anything else.
func toolErrorMessage(part types.ToolErrorContent) string {
	if part.ErrorText != "" {
		return part.ErrorText
	}
	switch e := part.Error.(type) {
	case nil:
		return "unknown error"
	case string:
		return e
	case error:
		return ToolErrorText(e)
	}
	// JSON.stringify: HTML characters stay literal, NaN / +-Inf write null.
	b, err := jsonstr.Marshal(part.Error)
	if err != nil {
		return "unknown error"
	}
	return string(b)
}

func responseMessageHasContent(msg types.Message) bool {
	return len(msg.Content) > 0 || len(msg.ToolCalls) > 0
}

func normalizeResponseToolCall(call types.ToolCall) types.ToolCall {
	// Arguments (which may have been changed by ExperimentalRefineToolInput
	// after the call was parsed) is authoritative when present. RawArguments
	// is only a fallback for calls that were never decoded, so it must never
	// clobber an already-populated Arguments map with the pre-refinement
	// JSON: the persisted tool-call part and the HMAC approval signature both
	// need to agree on the same (refined) input. Mirrors the TS SDK, which
	// has only a single `input` field that carries the refined value.
	call.Arguments = responseToolCallInput(call.Arguments, call.RawArguments, call.Invalid)
	return stripResponseToolCallMetadata(call)
}

// responseToolCallInput is the input a response message replays for a tool
// call. TS `part.invalid && typeof part.input !== 'object' ? {} :
// part.input`: an invalid call's input is the raw text when safeParseJSON
// (secureJsonParse) rejects it, a `__proto__` key included, so it replays as
// {} rather than the provider's decoded arguments. Otherwise the arguments
// win; raw text that was never decoded parses as safeParseJSON does (a
// number beyond the double range reads as +-Inf), {} when it does not parse.
func responseToolCallInput(args map[string]interface{}, raw string, invalid bool) map[string]interface{} {
	if invalid && JSTrim(raw) != "" {
		var value interface{}
		if err := jsonexact.Unmarshal([]byte(raw), &value); err != nil {
			return map[string]interface{}{}
		}
		// A non-object value (a custom tool's text, a number) is not an
		// object; Go arguments cannot hold null or an array either.
		if _, ok := value.(map[string]interface{}); !ok {
			return map[string]interface{}{}
		}
	}
	if args != nil {
		return args
	}
	if raw != "" {
		var parsed map[string]interface{}
		if err := jsonexact.Unmarshal([]byte(raw), &parsed); err != nil || parsed == nil {
			return map[string]interface{}{}
		}
		return parsed
	}
	return map[string]interface{}{}
}

func stripResponseToolCallMetadata(call types.ToolCall) types.ToolCall {
	call.Title = ""
	call.ToolMetadata = nil
	call.Dynamic = false
	call.Invalid = false
	call.Error = nil
	return call
}

func filterResponseContent(content []types.ContentPart) []types.ContentPart {
	if len(content) == 0 {
		return nil
	}
	filtered := make([]types.ContentPart, 0, len(content))
	for _, part := range content {
		switch p := part.(type) {
		case types.TextContent:
			if p.Text == "" && !hasProviderMetadata(p.ProviderMetadata) {
				continue
			}
			filtered = append(filtered, responseTextContent(p))
			continue
		case *types.TextContent:
			if p == nil || (p.Text == "" && !hasProviderMetadata(p.ProviderMetadata)) {
				continue
			}
			filtered = append(filtered, responseTextContent(*p))
			continue
		case types.ReasoningContent:
			filtered = append(filtered, responseReasoningContent(p))
			continue
		case *types.ReasoningContent:
			if p == nil {
				continue
			}
			filtered = append(filtered, responseReasoningContent(*p))
			continue
		case types.FileContent:
			filtered = append(filtered, responseFileContent(p))
			continue
		case *types.FileContent:
			if p == nil {
				continue
			}
			filtered = append(filtered, responseFileContent(*p))
			continue
		case types.GeneratedFileContent:
			filtered = append(filtered, responseGeneratedFileContent(p))
			continue
		case *types.GeneratedFileContent:
			if p == nil {
				continue
			}
			filtered = append(filtered, responseGeneratedFileContent(*p))
			continue
		case types.CustomContent:
			filtered = append(filtered, responseCustomContent(p))
			continue
		case *types.CustomContent:
			if p == nil {
				continue
			}
			filtered = append(filtered, responseCustomContent(*p))
			continue
		case types.ReasoningFileContent:
			filtered = append(filtered, responseReasoningFileContent(p))
			continue
		case *types.ReasoningFileContent:
			if p == nil {
				continue
			}
			filtered = append(filtered, responseReasoningFileContent(*p))
			continue
		case types.ToolCallContent:
			filtered = append(filtered, responseToolCallContent(p))
			continue
		case *types.ToolCallContent:
			if p == nil {
				continue
			}
			filtered = append(filtered, responseToolCallContent(*p))
			continue
		case types.ToolApprovalRequestContent:
			filtered = append(filtered, responseToolApprovalRequestContent(p))
			continue
		case *types.ToolApprovalRequestContent:
			if p == nil {
				continue
			}
			filtered = append(filtered, responseToolApprovalRequestContent(*p))
			continue
		case types.SourceContent, *types.SourceContent:
			continue
		case types.ToolResultContent:
			if !p.ProviderExecuted {
				continue
			}
			filtered = append(filtered, normalizeToolResultContent(p))
			continue
		case *types.ToolResultContent:
			if p == nil || !p.ProviderExecuted {
				continue
			}
			filtered = append(filtered, normalizeToolResultContent(*p))
			continue
		case types.ToolErrorContent:
			if !p.ProviderExecuted {
				continue
			}
			filtered = append(filtered, normalizeToolErrorContent(p, true))
			continue
		case *types.ToolErrorContent:
			if p == nil || !p.ProviderExecuted {
				continue
			}
			filtered = append(filtered, normalizeToolErrorContent(*p, true))
			continue
		case types.ToolApprovalResponseContent, *types.ToolApprovalResponseContent:
			continue
		}
		filtered = append(filtered, part)
	}
	return filtered
}

// hasProviderMetadata reports whether a content part carries provider
// metadata (TS `providerMetadata != null`): absent and the JSON literal null
// count as none, an empty object does not. TS to-response-messages.ts
// (fd7e8a75d7) keeps an empty text part that has metadata, so a Google
// thoughtSignature on an empty text part is replayed.
func hasProviderMetadata(metadata json.RawMessage) bool {
	return len(metadata) > 0 && string(metadata) != "null"
}

func providerMetadataOptions(metadata json.RawMessage) map[string]interface{} {
	if len(metadata) == 0 || string(metadata) == "null" {
		return nil
	}
	// TS passes the providerMetadata object on as is (no parse): a key such
	// as __proto__ stays, and a number beyond the double range is the
	// Infinity JSON.parse read it as (written back as null).
	var options map[string]interface{}
	if err := jsonexact.UnmarshalPlain(metadata, &options); err != nil || len(options) == 0 {
		return nil
	}
	return options
}

// toJSONValue round-trips value through JSON so complex Go tool-result
// values (structs with json tags, time.Time, etc.) are normalized to plain
// JSON values matching what the message actually serializes to, mirroring
// TS createToolModelOutput's toJSONValue (JSON.stringify + JSON.parse;
// undefined/marshal failure -> null). Audit row 6aa7c54 / WG24.
func toJSONValue(value interface{}) interface{} {
	return jsonorder.ToJSONValue(value)
}

func providerMetadataRaw(metadata map[string]interface{}) json.RawMessage {
	if len(metadata) == 0 {
		return nil
	}
	raw, err := jsonstr.Marshal(metadata) // NaN / +-Inf write null (JSON.stringify)
	if err != nil {
		return nil
	}
	return raw
}

// responseTextContent is TS toResponseMessages' text part: {type, text,
// providerOptions: part.providerMetadata}. The citations stay on the content
// part (result.content); a model message text part has none.
func responseTextContent(part types.TextContent) types.TextContent {
	part.ProviderOptions = providerMetadataOptions(part.ProviderMetadata)
	part.ProviderMetadata = nil
	part.Citations = nil
	return part
}

func responseReasoningContent(part types.ReasoningContent) types.ReasoningContent {
	part.ProviderOptions = providerMetadataOptions(part.ProviderMetadata)
	part.ProviderMetadata = nil
	return part
}

func responseFileContent(part types.FileContent) types.FileContent {
	part.ProviderOptions = providerMetadataOptions(part.ProviderMetadata)
	part.ProviderMetadata = nil
	return part
}

func responseGeneratedFileContent(part types.GeneratedFileContent) types.FileContent {
	file := types.FileContent{
		MediaType:        part.MediaType,
		Data:             generatedFileReplayData(part),
		ProviderOptions:  providerMetadataOptions(part.ProviderMetadata),
		ProviderMetadata: nil,
	}
	if len(file.Data) == 0 && part.FileData.Type != "" {
		file.FileData = part.FileData
	}
	return file
}

func responseCustomContent(part types.CustomContent) types.CustomContent {
	part.ProviderOptions = providerMetadataOptions(part.ProviderMetadata)
	part.ProviderMetadata = nil
	return part
}

func responseReasoningFileContent(part types.ReasoningFileContent) types.ReasoningFileContent {
	part.ProviderOptions = providerMetadataOptions(part.ProviderMetadata)
	part.ProviderMetadata = nil
	return part
}

func generatedFileReplayData(part types.GeneratedFileContent) []byte {
	if len(part.Data) > 0 {
		return part.Data
	}
	if len(part.FileData.Data) > 0 {
		return part.FileData.Data
	}
	// A data string stays as the provider gave it (no lenient decode and
	// re-encode): responseGeneratedFileContent keeps FileData.
	return nil
}

func responseToolCallContent(part types.ToolCallContent) types.ToolCallContent {
	part = normalizeResponseToolCallContent(part)
	part.Title = ""
	part.ToolMetadata = nil
	part.Dynamic = false
	part.Invalid = false
	part.Error = nil
	part.ProviderOptions = providerMetadataOptions(part.ProviderMetadata)
	part.ProviderMetadata = nil
	return part
}

func responseToolApprovalRequestContent(part types.ToolApprovalRequestContent) types.ToolApprovalRequestContent {
	toolCallID := part.ToolCallID
	if toolCallID == "" {
		toolCallID = part.ToolCall.ID
	}
	// TS adds inputSchemaInput only when it differs from the approved call
	// input (isDeepEqualData).
	inputSchemaInput := part.InputSchemaInput
	if inputSchemaInput != nil && reflect.DeepEqual(jsonorder.Plain(toJSONValue(inputSchemaInput)), jsonorder.Plain(toJSONValue(part.ToolCall.Arguments))) {
		inputSchemaInput = nil
	}
	return types.ToolApprovalRequestContent{
		ApprovalID:       part.ApprovalID,
		ToolCallID:       toolCallID,
		Reason:           part.Reason,
		ReasonSet:        part.ReasonSet,
		Signature:        part.Signature,
		IsAutomatic:      part.IsAutomatic,
		InputSchemaInput: inputSchemaInput,
	}
}

func responseToolApprovalResponseContent(part types.ToolApprovalResponseContent) types.ToolApprovalResponseContent {
	return types.ToolApprovalResponseContent{
		ApprovalID:       part.ApprovalID,
		Approved:         part.Approved,
		Reason:           part.Reason,
		ReasonSet:        part.ReasonSet,
		ProviderExecuted: part.ProviderExecuted,
		// TS to-response-messages copies part.providerExecuted, an
		// explicit false included.
		ProviderExecutedSet: part.ProviderExecutedSet,
	}
}

func normalizeResponseToolCallContent(part types.ToolCallContent) types.ToolCallContent {
	// See normalizeResponseToolCall: Arguments wins over a reparse of the raw
	// Input string so a refined input is not overwritten by the stale
	// pre-refinement JSON.
	part.Arguments = responseToolCallInput(part.Arguments, part.Input, part.Invalid)
	return part
}
