package acp

import (
	"testing"
	"testing/synctest"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/stretchr/testify/require"
)

// TS key: 61a65860e401
// TS: packages/harness-acp/src/v1/bridge/stream-translator.test.ts :: createACPStreamTranslator > closes an open content block when the update stream fails
func TestTSPortCodexNaportACPFailedStreamClosesText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		channel, mem, _ := openSessionTestBridge(t)
		session := newSession(sessionParams{harnessID: "test-acp", channel: channel, turnInFlight: true})
		var parts []harness.StreamPart
		control, err := session.wireTurn(t.Context(), func(part harness.StreamPart) { parts = append(parts, part) }, func() error { return nil })
		require.NoError(t, err)

		mem.Emit(map[string]any{"type": "text-start", "id": "acp-text-1"})
		mem.Emit(map[string]any{"type": "text-delta", "id": "acp-text-1", "delta": "Partial"})
		mem.Emit(map[string]any{"type": "error", "error": "ACP update stream failed"})
		synctest.Wait()

		require.True(t, channelClosed(control.Done()))
		require.EqualError(t, control.Err(), "ACP update stream failed")
		require.Equal(t, []harness.StreamPart{
			&harness.TextStartPart{ID: "acp-text-1"},
			&harness.TextDeltaPart{ID: "acp-text-1", Delta: "Partial"},
			&harness.TextEndPart{ID: "acp-text-1"},
			&harness.ErrorPart{Error: control.Err()},
		}, parts)
	})
}
