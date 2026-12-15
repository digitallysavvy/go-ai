package ai

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TS getIssuePaths(error) lists the path of every Zod issue in the
// TypeValidationError cause. Go reports issues as "path: message" lines after
// "Error message: " (see r100stream3Issues); the TS array path
// [0, 'parts', 1, 'type'] is written "[0].parts[1].type" here. The Zod issue
// code/expected/message JSON is not asserted: Go does not carry Zod issues.

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > parameter validation > should avoid union fan-out for malformed metadata in %j
func TestTSPortCore12_ValidateNoUnionFanOut(t *testing.T) {
	callProviderMetadata := map[string]interface{}{}
	for i := 0; i < 100; i++ {
		callProviderMetadata["key"+strings.Repeat("", 0)+string(rune('0'+i/10))+string(rune('0'+i%10))] = 1
	}
	// TS keys are key0..key99; the exact key names are irrelevant to the case
	// (100 numeric-valued keys), but build them as TS does.
	callProviderMetadata = map[string]interface{}{}
	for i := 0; i < 100; i++ {
		callProviderMetadata["key"+itoa12(i)] = 1
	}
	parts := []map[string]interface{}{
		{},
		{"type": "unknown"},
		{"type": "text"},
		{"type": "dynamic-tool", "toolName": "foo", "toolCallId": "1", "state": "input-available", "input": map[string]interface{}{}},
		{"type": "tool-foo", "toolCallId": "1", "state": "input-available", "input": map[string]interface{}{}},
	}
	for _, part := range parts {
		raw, _ := json.Marshal(part)
		t.Run(string(raw), func(t *testing.T) {
			p := map[string]interface{}{}
			for k, v := range part {
				p[k] = v
			}
			p["callProviderMetadata"] = callProviderMetadata
			result := SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{
				Messages: []interface{}{map[string]interface{}{"id": "1", "role": "user", "parts": []interface{}{p}}},
			})
			require.False(t, result.Success)
			var tve *providererrors.TypeValidationError
			require.True(t, errors.As(result.Error, &tve), "error %T is not a TypeValidationError", result.Error)
			assert.Less(t, len(result.Error.Error()), 40_000)
		})
	}
}

func itoa12(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func TestTSPortCore12_ValidateParameterAndInvalidParts(t *testing.T) {
	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > parameter validation > should preserve the index of the first invalid part
	t.Run("should preserve the index of the first invalid part", func(t *testing.T) {
		issues := r100stream3Issues(t, `[{"id":"1","role":"user","parts":[{"type":"text","text":"hello"},{}]}]`)
		assert.True(t, strings.HasPrefix(issues, "[0].parts[1].type: "), issues)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > parameter validation > should throw InvalidArgumentError when messages parameter is undefined
	t.Run("should throw InvalidArgumentError when messages parameter is undefined", func(t *testing.T) {
		_, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: nil})
		var iae *providererrors.InvalidArgumentError
		require.True(t, errors.As(err, &iae), "error %T", err)
		assert.Contains(t, err.Error(), "Invalid argument for parameter messages: messages parameter must be provided")
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid messages and parts > should report a part with an unknown type
	t.Run("should report a part with an unknown type", func(t *testing.T) {
		issues := r100stream3Issues(t, `[{"id":"1","role":"user","parts":[{"type":"unknown"}]}]`)
		assert.True(t, strings.HasPrefix(issues, "[0].parts[0].type: "), issues)
		assert.Contains(t, issues, `Invalid UI message part type. Expected a known part type (for example "text" or "dynamic-tool") or a type starting with "data-" or "tool-".`)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid messages and parts > should report a tool part with an unknown state
	t.Run("should report a tool part with an unknown state", func(t *testing.T) {
		issues := r100stream3Issues(t, `[{"id":"1","role":"assistant","parts":[{"type":"tool-foo","toolCallId":"1","state":"unknown"}]}]`)
		assert.True(t, strings.HasPrefix(issues, "[0].parts[0].state: "), issues)
		assert.Contains(t, issues, "Invalid discriminator value. Expected 'input-streaming' | 'input-available' | 'approval-requested' | 'approval-responded' | 'output-available' | 'output-error' | 'output-denied'")
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid messages and parts > should stop at the first invalid part
	t.Run("should stop at the first invalid part", func(t *testing.T) {
		issues := r100stream3Issues(t, `[{"id":"1","role":"user","parts":[{"type":"text","text":"valid"},{},{}]}]`)
		assert.True(t, strings.HasPrefix(issues, "[0].parts[1].type: "), issues)
		assert.Equal(t, 1, strings.Count(issues, "\n")+1, issues)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid messages and parts > should not grow the error with the number of invalid parts
	t.Run("should not grow the error with the number of invalid parts", func(t *testing.T) {
		messages := `[{"id":"1","role":"user","parts":` + r100stream3Repeat(2500, `{}`) + `}]`
		issues := r100stream3Issues(t, messages)
		assert.True(t, strings.HasPrefix(issues, "[0].parts[0].type: "), issues)
		assert.Equal(t, 1, strings.Count(issues, "\n")+1)
		_, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: json.RawMessage(messages)})
		require.Error(t, err)
		assert.Less(t, len(err.Error()), len(messages)+1000)
	})
}

// tsPC12JSONMessage builds a one-message input from decoded JSON values.
func tsPC12ValidateMessages(role string, parts ...interface{}) []interface{} {
	return []interface{}{map[string]interface{}{"id": "1", "role": role, "parts": parts}}
}

func tsPC12ValidateIssues(t *testing.T, messages interface{}) (SafeValidateUIMessagesResult, string) {
	t.Helper()
	result := SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: messages})
	require.False(t, result.Success)
	var tve *providererrors.TypeValidationError
	require.True(t, errors.As(result.Error, &tve), "error %T is not a TypeValidationError", result.Error)
	_, issues, _ := strings.Cut(result.Error.Error(), "Error message: ")
	return result, issues
}

// tsPC12ValidateTool validates RawMessage messages against the shared foo tool
// (TS testTool: input {foo: string}, output {result: string}).
func tsPC12ValidateTool(t *testing.T, messages string, agent bool, tools ...types.Tool) ([]UIMessage, error) {
	t.Helper()
	opts := ValidateUIMessagesOptions{Messages: json.RawMessage(messages), Tools: tools}
	if agent {
		return ValidateUIMessagesForAgent(context.Background(), opts)
	}
	return ValidateUIMessages(context.Background(), opts)
}

func TestTSPortCore12_ValidateToolParts(t *testing.T) {
	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should validate tool input when state is approval-requested
	t.Run("should validate tool input when state is approval-requested", func(t *testing.T) {
		_, err := tsPC12ValidateTool(t, `[{"id":"1","role":"assistant","parts":[{"type":"tool-foo","toolCallId":"1","state":"approval-requested","input":{"foo":123},"approval":{"id":"approval-1"}}]}]`, false, testFooTool())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Type validation failed for messages[0].parts[0].input")
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should validate tool input when state is approval-responded
	t.Run("should validate tool input when state is approval-responded", func(t *testing.T) {
		_, err := tsPC12ValidateTool(t, `[{"id":"1","role":"assistant","parts":[{"type":"tool-foo","toolCallId":"1","state":"approval-responded","input":{"foo":123},"approval":{"id":"approval-1","approved":true}}]}]`, false, testFooTool())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Type validation failed for messages[0].parts[0].input")
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should validate tool input when state is output-denied
	t.Run("should validate tool input when state is output-denied", func(t *testing.T) {
		_, err := tsPC12ValidateTool(t, `[{"id":"1","role":"assistant","parts":[{"type":"tool-foo","toolCallId":"1","state":"output-denied","input":{"foo":123},"approval":{"id":"approval-1","approved":false}}]}]`, false, testFooTool())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Type validation failed for messages[0].parts[0].input")
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should throw error when tool input validation fails
	t.Run("should throw error when tool input validation fails", func(t *testing.T) {
		_, err := tsPC12ValidateTool(t, `[{"id":"1","role":"assistant","parts":[{"type":"tool-foo","toolCallId":"1","state":"input-available","input":{"foo":123},"providerExecuted":true}]}]`, false, testFooTool())
		require.Error(t, err)
		// The Zod issue JSON of the TS snapshot is not asserted.
		assert.Contains(t, err.Error(), `Type validation failed for messages[0].parts[0].input (foo, id: "1"): Value: {"foo":123}.`)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should throw error when tool output validation fails
	t.Run("should throw error when tool output validation fails", func(t *testing.T) {
		_, err := tsPC12ValidateTool(t, `[{"id":"1","role":"assistant","parts":[{"type":"tool-foo","toolCallId":"1","state":"output-available","providerExecuted":true,"input":{"foo":"bar"},"output":{"result":123}}]}]`, false, testFooTool())
		require.Error(t, err)
		assert.Contains(t, err.Error(), `Type validation failed for messages[0].parts[0].output (foo, id: "1"): Value: {"result":123}.`)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should validate output when an output-available tool call has empty input
	t.Run("should validate output when an output-available tool call has empty input", func(t *testing.T) {
		noArgument := types.Tool{
			Name:         "noArgument",
			Parameters:   map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
			OutputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"result": map[string]interface{}{"type": "string"}}, "required": []interface{}{"result"}},
		}
		_, err := tsPC12ValidateTool(t, `[{"id":"1","role":"assistant","parts":[{"type":"tool-noArgument","toolCallId":"1","state":"output-available","input":{},"output":{}}]}]`, false, noArgument)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Type validation failed for messages[0].parts[0].output")
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should normalize persisted aborted tool history from issue #18425
	t.Run("should normalize persisted aborted tool history from issue #18425", func(t *testing.T) {
		createArtifact := types.Tool{
			Name: "create_artifact",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"identifier": map[string]interface{}{"type": "string"},
					"type":       map[string]interface{}{"type": "string", "enum": []interface{}{"application/vnd.react", "text/html"}},
					"language":   map[string]interface{}{"type": "string"},
					"code":       map[string]interface{}{"type": "string"},
				},
				"required": []interface{}{"identifier", "type", "language", "code"},
			},
		}
		msgs, err := tsPC12ValidateTool(t, `[
			{"id":"u1","role":"user","parts":[{"type":"text","text":"make me a chart"}]},
			{"id":"a1","role":"assistant","parts":[{"type":"step-start"},{"type":"tool-create_artifact","toolCallId":"toolu_demo_aborted","state":"output-available","input":{},"output":"{\"error\":\"Tool was aborted by the user.\"}"}]},
			{"id":"u2","role":"user","parts":[{"type":"text","text":"are you working?"}]}
		]`, false, createArtifact)
		require.NoError(t, err)
		require.Len(t, msgs, 3)
		part, ok := msgs[1].Parts[1].(*ToolUIPart)
		require.True(t, ok, "part is %T", msgs[1].Parts[1])
		assert.Equal(t, "dynamic-tool", part.Type)
		require.NotNil(t, part.Dynamic)
		assert.False(t, *part.Dynamic)
		assert.Equal(t, "create_artifact", part.ToolName)
		assert.Equal(t, "toolu_demo_aborted", part.ToolCallID)
		assert.Equal(t, ToolStateOutputAvailable, part.State)
		assert.Equal(t, map[string]interface{}{}, part.Input)
		assert.Equal(t, `{"error":"Tool was aborted by the user."}`, part.Output)
		raw, err := json.Marshal(msgs[2])
		require.NoError(t, err)
		assert.JSONEq(t, `{"id":"u2","role":"user","parts":[{"type":"text","text":"are you working?"}]}`, string(raw))
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should represent schema-incompatible output-error input as a dynamic tool part
	t.Run("should represent schema-incompatible output-error input as a dynamic tool part", func(t *testing.T) {
		msgs, err := tsPC12ValidateTool(t, `[{"id":"1","role":"assistant","parts":[{"type":"tool-foo","toolCallId":"1","state":"output-error","input":{"foo":123},"errorText":"AI_InvalidToolInputError","providerExecuted":false}]}]`, false, testFooTool())
		require.NoError(t, err)
		require.Len(t, msgs, 1)
		require.Len(t, msgs[0].Parts, 1)
		part, ok := msgs[0].Parts[0].(*ToolUIPart)
		require.True(t, ok, "part is %T", msgs[0].Parts[0])
		assert.Equal(t, "dynamic-tool", part.Type)
		require.NotNil(t, part.Dynamic)
		assert.False(t, *part.Dynamic)
		assert.Equal(t, "foo", part.ToolName)
		assert.Equal(t, "1", part.ToolCallID)
		assert.Equal(t, ToolStateOutputError, part.State)
		assert.Equal(t, "AI_InvalidToolInputError", part.ErrorText)
		assert.Equal(t, map[string]interface{}{"foo": float64(123)}, part.Input)
		require.NotNil(t, part.ProviderExecuted)
		assert.False(t, *part.ProviderExecuted)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should preserve result provider metadata when state is output-error
	t.Run("should preserve result provider metadata when state is output-error", func(t *testing.T) {
		msgs, err := tsPC12ValidateTool(t, `[{"id":"1","role":"assistant","parts":[{"type":"tool-foo","toolCallId":"1","state":"output-error","input":{"foo":"bar"},"errorText":"Tool execution failed","providerExecuted":true,"resultProviderMetadata":{"testProvider":{"itemId":"result-item"}}}]}]`, false, testFooTool())
		require.NoError(t, err)
		part, ok := msgs[0].Parts[0].(*ToolUIPart)
		require.True(t, ok)
		assert.Equal(t, "tool-foo", part.Type)
		assert.Equal(t, ToolStateOutputError, part.State)
		assert.Equal(t, map[string]interface{}{"testProvider": map[string]interface{}{"itemId": "result-item"}}, part.ResultProviderMetadata)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should represent terminal calls from unavailable agent tools as dynamic tool parts
	t.Run("should represent terminal calls from unavailable agent tools as dynamic tool parts", func(t *testing.T) {
		// TS builds the second part with `input: undefined`: the key is absent in Go.
		msgs, err := tsPC12ValidateTool(t, `[{"id":"1","role":"assistant","parts":[
			{"type":"tool-bar","toolCallId":"1","state":"output-available","input":{},"output":{"result":"success"}},
			{"type":"tool-bar","toolCallId":"2","state":"output-error","errorText":"Tool execution failed"},
			{"type":"tool-bar","toolCallId":"3","state":"output-denied","input":{},"approval":{"id":"approval-1","approved":false}}
		]}]`, true, testFooTool())
		require.NoError(t, err)
		require.Len(t, msgs[0].Parts, 3)
		wantStates := []ToolUIPartState{ToolStateOutputAvailable, ToolStateOutputError, ToolStateOutputDenied}
		for i, raw := range msgs[0].Parts {
			part, ok := raw.(*ToolUIPart)
			require.True(t, ok, "part %d is %T", i, raw)
			assert.Equal(t, "dynamic-tool", part.Type)
			require.NotNil(t, part.Dynamic)
			assert.False(t, *part.Dynamic)
			assert.Equal(t, "bar", part.ToolName)
			assert.Equal(t, string(rune('1'+i)), part.ToolCallID)
			assert.Equal(t, wantStates[i], part.State)
		}
		p0, p1, p2 := msgs[0].Parts[0].(*ToolUIPart), msgs[0].Parts[1].(*ToolUIPart), msgs[0].Parts[2].(*ToolUIPart)
		assert.Equal(t, map[string]interface{}{}, p0.Input)
		assert.Equal(t, map[string]interface{}{"result": "success"}, p0.Output)
		assert.Nil(t, p1.Input)
		assert.Equal(t, "Tool execution failed", p1.ErrorText)
		assert.Equal(t, map[string]interface{}{}, p2.Input)
		require.NotNil(t, p2.Approval)
		assert.Equal(t, "approval-1", p2.Approval.ID)
		require.NotNil(t, p2.Approval.Approved)
		assert.False(t, *p2.Approval.Approved)
	})
}

// TS tool: inputSchema z.object({count: z.string().transform(Number)}). Go has
// no schema transforms; the equivalent is the tool's input refinement
// (ExperimentalRefineToolInput) turning the reconstructed string into a number,
// with Parameters declaring the string input.
func tsPC12CountTool() (types.Tool, map[string]ToolInputRefiner) {
	tool := types.Tool{
		Name: "count",
		Parameters: map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{"count": map[string]interface{}{"type": "string"}},
			"required":   []interface{}{"count"},
		},
	}
	refine := map[string]ToolInputRefiner{
		"count": func(ctx context.Context, opts ToolInputRefinementOptions) (map[string]interface{}, error) {
			s, _ := opts.ToolCall.Arguments["count"].(string)
			n, err := strconv.ParseFloat(s, 64)
			if err != nil {
				n = math.NaN()
			}
			return map[string]interface{}{"count": n}, nil
		},
	}
	return tool, refine
}

func tsPC12CountMessages(state string, input interface{}) []interface{} {
	part := map[string]interface{}{"type": "tool-count", "toolCallId": "1", "state": state, "input": input}
	approval := map[string]interface{}{"id": "approval-1", "inputSchemaInput": map[string]interface{}{"count": "3"}}
	if state != "approval-requested" {
		approval["approved"] = state != "output-denied"
	}
	if state == "output-available" {
		part["output"] = "ok"
	}
	if state == "output-error" {
		part["errorText"] = "failed"
	}
	part["approval"] = approval
	return []interface{}{map[string]interface{}{"id": "1", "role": "assistant", "parts": []interface{}{part}}}
}

var tsPC12ApprovalStates = []string{"approval-requested", "approval-responded", "output-available", "output-denied", "output-error"}

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > transformed approval input in %s state > should preserve input matching the reconstructed schema output
func TestTSPortCore12_ValidateTransformedApprovalInputMatches(t *testing.T) {
	tool, refine := tsPC12CountTool()
	for _, state := range tsPC12ApprovalStates {
		t.Run(state, func(t *testing.T) {
			messages := tsPC12CountMessages(state, map[string]interface{}{"count": 3})
			msgs, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: messages, Tools: []types.Tool{tool}, ExperimentalRefineToolInput: refine})
			require.NoError(t, err)
			part, ok := msgs[0].Parts[0].(*ToolUIPart)
			require.True(t, ok)
			assert.Equal(t, "tool-count", part.Type)
			assert.Equal(t, ToolUIPartState(state), part.State)
			assert.Equal(t, map[string]interface{}{"count": float64(3)}, part.Input)
		})
	}
}

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > transformed approval input in %s state > should not expose mismatched input %j as a validated static tool part
func TestTSPortCore12_ValidateTransformedApprovalInputMismatch(t *testing.T) {
	tool, refine := tsPC12CountTool()
	inputs := []map[string]interface{}{{"count": 4}, {"count": "not-a-number"}}
	for _, state := range tsPC12ApprovalStates {
		for _, input := range inputs {
			raw, _ := json.Marshal(input)
			t.Run(state+" "+string(raw), func(t *testing.T) {
				messages := tsPC12CountMessages(state, input)
				msgs, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: messages, Tools: []types.Tool{tool}, ExperimentalRefineToolInput: refine})
				if state == "output-error" {
					require.NoError(t, err)
					part, ok := msgs[0].Parts[0].(*ToolUIPart)
					require.True(t, ok)
					assert.Equal(t, "dynamic-tool", part.Type)
					assert.Equal(t, "count", part.ToolName)
					wantInput := map[string]interface{}{}
					for k, v := range input {
						if n, isInt := v.(int); isInt {
							v = float64(n)
						}
						wantInput[k] = v
					}
					assert.Equal(t, wantInput, part.Input)
				} else {
					require.Error(t, err)
					assert.Regexp(t, `does not match the output reconstructed`, err.Error())
				}
				// TS also checks the caller's input object is left unchanged.
				assert.Equal(t, input, messages[0].(map[string]interface{})["parts"].([]interface{})[0].(map[string]interface{})["input"])
			})
		}
	}
}

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: safeValidateUIMessages > should return failure result when metadata validation fails
func TestTSPortCore12_SafeValidateMetadataFails(t *testing.T) {
	result := SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{
		Messages: json.RawMessage(`[{"id":"1","role":"user","metadata":{"foo":123},"parts":[{"type":"text","text":"Hello, world!"}]}]`),
		MetadataSchema: schema.NewSimpleJSONSchema(map[string]interface{}{
			"type": "object", "properties": map[string]interface{}{"foo": map[string]interface{}{"type": "string"}}, "required": []interface{}{"foo"},
		}),
	})
	require.False(t, result.Success)
	var tve *providererrors.TypeValidationError
	require.True(t, errors.As(result.Error, &tve), "error %T", result.Error) // TS: error.name AI_TypeValidationError
	assert.Contains(t, result.Error.Error(), "Type validation failed")
}

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: safeValidateUIMessages > should return completed empty input as a dynamic tool part when it no longer matches the tool schema
func TestTSPortCore12_SafeValidateEmptyInputBecomesDynamic(t *testing.T) {
	result := SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{
		Messages: json.RawMessage(`[{"id":"1","role":"assistant","parts":[{"type":"tool-foo","toolCallId":"1","state":"output-available","input":{},"output":{"result":"success"}}]}]`),
		Tools:    []types.Tool{testFooTool()},
	})
	require.True(t, result.Success, "%v", result.Error)
	part, ok := result.Data[0].Parts[0].(*ToolUIPart)
	require.True(t, ok)
	assert.Equal(t, "dynamic-tool", part.Type)
	require.NotNil(t, part.Dynamic)
	assert.False(t, *part.Dynamic)
	assert.Equal(t, "foo", part.ToolName)
	assert.Equal(t, "1", part.ToolCallID)
	assert.Equal(t, ToolStateOutputAvailable, part.State)
	assert.Equal(t, map[string]interface{}{}, part.Input)
	assert.Equal(t, map[string]interface{}{"result": "success"}, part.Output)
}

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > valid JSON values in metadata > should reject tool metadata that is not an object
func TestTSPortCore12_ValidateToolMetadataNotObject(t *testing.T) {
	issues := r100stream3Issues(t, `[{"id":"1","role":"assistant","parts":[{"type":"dynamic-tool","toolName":"foo","toolCallId":"1","state":"input-available","input":{},"toolMetadata":["value"]}]}]`)
	assert.True(t, strings.HasPrefix(issues, "[0].parts[0].toolMetadata: "), issues)
	assert.Equal(t, 1, strings.Count(issues, "\n")+1)
}

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > valid JSON values in metadata > should reject provider metadata that is %s
func TestTSPortCore12_ValidateProviderMetadataRejected(t *testing.T) {
	// TS rows: an array, a provider without an object, an undefined provider.
	// `{ provider: undefined }` has no Go JSON form: the nearest input is a null
	// provider, so the TS undefined-vs-null distinction is not tested.
	for name, providerMetadata := range map[string]string{
		"an array":                     `[]`,
		"a provider without an object": `{"provider":"value"}`,
		"an undefined provider (null)": `{"provider":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			result := SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{
				Messages: json.RawMessage(`[{"id":"1","role":"assistant","parts":[{"type":"text","text":"Hello","providerMetadata":` + providerMetadata + `}]}]`),
			})
			require.False(t, result.Success)
			var tve *providererrors.TypeValidationError
			require.True(t, errors.As(result.Error, &tve), "error %T", result.Error)
			_, issues, _ := strings.Cut(result.Error.Error(), "Error message: ")
			assert.Equal(t, 1, strings.Count(issues, "\n")+1, issues) // TS: exactly one issue
		})
	}
}
