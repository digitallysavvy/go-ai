//go:build tsportred

package ai

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func naportNestedMetadataArrays() []interface{} {
	root := make([]interface{}, 20)
	for i := range root {
		value := make([]interface{}, 0)
		for range 100 {
			value = []interface{}{value}
		}
		root[i] = value
	}
	return root
}

func naportValidateMetadataPart(t *testing.T, part UIMessagePart) UIMessagePart {
	t.Helper()
	result, err := ValidateUIMessages(t.Context(), ValidateUIMessagesOptions{Messages: []UIMessage{{
		ID: "1", Role: UIMessageRoleAssistant, Parts: []UIMessagePart{part},
	}}})
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Len(t, result[0].Parts, 1)
	return result[0].Parts[0]
}

func naportMetadataValue(value []interface{}) map[string]interface{} {
	return map[string]interface{}{"provider": map[string]interface{}{"key": value}}
}

func naportAssertMetadataProviderAlias(t *testing.T, metadata map[string]interface{}, want []interface{}) {
	t.Helper()
	providerValue, ok := metadata["provider"].(map[string]interface{})
	require.True(t, ok)
	naportAssertMetadataAlias(t, providerValue["key"], want)
}

func naportAssertMetadataAlias(t *testing.T, value interface{}, want []interface{}) {
	t.Helper()
	got, ok := value.([]interface{})
	require.True(t, ok)
	require.Equal(t, want, got)
	assert.Same(t, &want[0], &got[0], "validation must preserve the backing slice")
}

// TS key: 18f60c865280
// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > valid JSON values in metadata > should not copy JSON values in provider metadata
func TestTSPortCodexNaportUIValidationKeepsProviderMetadataIdentity(t *testing.T) {
	value := naportNestedMetadataArrays()
	part := &TextUIPart{Text: "Hello", ProviderMetadata: naportMetadataValue(value)}
	got := naportValidateMetadataPart(t, part)
	require.Equal(t, part, got)
	naportAssertMetadataProviderAlias(t, got.(*TextUIPart).ProviderMetadata, value)
}

// TS key: 64ae75063219
// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > valid JSON values in metadata > should not copy JSON values in tool part metadata
func TestTSPortCodexNaportUIValidationKeepsToolMetadataIdentity(t *testing.T) {
	callValue := naportNestedMetadataArrays()
	resultValue := naportNestedMetadataArrays()
	toolValue := naportNestedMetadataArrays()
	got := naportValidateMetadataPart(t, &ToolUIPart{
		Type: "tool-foo", ToolCallID: "1", State: ToolStateOutputAvailable,
		Input: map[string]interface{}{}, Output: "result",
		CallProviderMetadata:   naportMetadataValue(callValue),
		ResultProviderMetadata: naportMetadataValue(resultValue),
		ToolMetadata:           map[string]interface{}{"key": toolValue},
	}).(*ToolUIPart)
	naportAssertMetadataProviderAlias(t, got.CallProviderMetadata, callValue)
	naportAssertMetadataProviderAlias(t, got.ResultProviderMetadata, resultValue)
	naportAssertMetadataAlias(t, got.ToolMetadata["key"], toolValue)
}
