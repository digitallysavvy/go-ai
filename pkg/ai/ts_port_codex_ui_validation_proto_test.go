package ai

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// Second port of the TS case packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > valid JSON values in metadata > should remove __proto__ keys from JSON values in provider metadata
// (its directive is on TestV060core13UIValidationRemovesNestedProtoKeys, core-13).
func TestTSPortCodexUIValidatePrototypeKey(t *testing.T) {
	messages, err := ValidateUIMessages(t.Context(), ValidateUIMessagesOptions{Messages: json.RawMessage(`[
		{"id":"1","role":"assistant","parts":[{"type":"text","text":"Hello",
		"providerMetadata":{"provider":{"key":[{"__proto__":{"polluted":true},"a":1}]}}}]}
	]`)})
	require.NoError(t, err)
	require.Len(t, messages, 1)
	require.Len(t, messages[0].Parts, 1)
	part, ok := asTextUIPart(messages[0].Parts[0])
	require.True(t, ok)
	metadata, ok := part.ProviderMetadata["provider"].(map[string]interface{})
	require.True(t, ok)
	value, err := json.Marshal(metadata["key"])
	require.NoError(t, err)
	require.JSONEq(t, `[{"a":1}]`, string(value))
}
