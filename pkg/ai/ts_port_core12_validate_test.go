package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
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
