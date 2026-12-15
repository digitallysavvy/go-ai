package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTSPortCore13_ValidateUIMessages(t *testing.T) {
	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > dynamic tool parts > should validate a dynamic tool part in output-error state when input key is absent
	t.Run("should validate a dynamic tool part in output-error state when input key is absent", func(t *testing.T) {
		buf := setupLogWarnings(t)
		raw := `[{"id":"1","role":"assistant","parts":[{"type":"dynamic-tool","toolName":"foo","toolCallId":"1","state":"output-error","rawInput":{"foo":"bar"},"errorText":"Tool execution failed"}]}]`
		result, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: json.RawMessage(raw)})
		require.NoError(t, err)
		encoded, err := json.Marshal(result)
		require.NoError(t, err)
		// TS toEqual(messages): the part keeps rawInput and has no input key.
		assert.JSONEq(t, raw, string(encoded))

		// TS: the warning logger is called once with the deprecated rawInput
		// warning (setting and message).
		// (Go also prints its one-time "warning system" banner before the first warning.)
		var warnings []string
		for _, line := range logLines(buf) {
			if strings.Contains(line, "[AISDK_DEP_UI_MESSAGE_RAW_INPUT]") {
				warnings = append(warnings, line)
			}
		}
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], `Deprecated: "rawInput in output-error UI message parts". Use the "input" field instead. The "rawInput" field will be removed in the next major version.`)
	})
}
