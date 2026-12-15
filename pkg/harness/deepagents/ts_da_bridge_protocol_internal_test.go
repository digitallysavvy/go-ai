package deepagents

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// The deepagents bridge speaks the shared harness-v1 wire protocol, so the TS
// deepagents schemas are the shared bridge decoders here (bridge.DecodeInbound
// and bridge.DecodeOutbound).
func TestTSDABridgeProtocol(t *testing.T) {
	// TS: packages/harness-deepagents/src/deepagents-bridge-protocol.test.ts :: deepagents bridge protocol > accepts the shared inbound commands
	t.Run("accepts the shared inbound commands", func(t *testing.T) {
		for _, msg := range []string{
			`{"type":"tool-result","toolCallId":"t1","output":{"ok":true}}`,
			`{"type":"user-message","messageId":"message-1","text":"more"}`,
			`{"type":"abort"}`,
			`{"type":"destroy"}`,
			`{"type":"resume","lastSeenEventId":3}`,
			`{"type":"stop"}`,
		} {
			if _, err := bridge.DecodeInbound([]byte(msg)); err != nil {
				t.Errorf("DecodeInbound(%s) = %v", msg, err)
			}
		}
	})

	cases := []struct {
		name  string
		frame map[string]any
	}{
		{"stream-start", map[string]any{"type": "stream-start", "modelId": "claude-sonnet-4"}},
		{"text-start", map[string]any{"type": "text-start", "id": "text-1"}},
		{"text-delta", map[string]any{"type": "text-delta", "id": "text-1", "delta": "hi"}},
		{"text-end", map[string]any{"type": "text-end", "id": "text-1"}},
		{"reasoning-delta", map[string]any{"type": "reasoning-delta", "id": "r-1", "delta": "..."}},
		{"tool-call", map[string]any{"type": "tool-call", "toolCallId": "c1", "toolName": "bash", "input": `{"command":"ls"}`, "providerExecuted": true, "nativeName": "shell"}},
		{"tool-result", map[string]any{"type": "tool-result", "toolCallId": "c1", "toolName": "bash", "result": map[string]any{"stdout": "ok"}, "isError": false}},
		{"finish-step", map[string]any{"type": "finish-step", "finishReason": map[string]any{"unified": "stop"}, "usage": map[string]any{"inputTokens": map[string]any{"total": 1}, "outputTokens": map[string]any{"total": 2}}}},
		{"finish", map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop"}, "totalUsage": map[string]any{"inputTokens": map[string]any{"total": 1}, "outputTokens": map[string]any{"total": 2}}}},
		{"error", map[string]any{"type": "error", "error": map[string]any{"message": "boom"}}},
	}
	// TS: packages/harness-deepagents/src/deepagents-bridge-protocol.test.ts :: deepagents bridge protocol > outbound stream-part shapes emitted by the bridge > validates ${name}
	t.Run("validates each outbound stream-part shape", func(t *testing.T) {
		for _, c := range cases {
			b, _ := json.Marshal(c.frame)
			if _, _, err := bridge.DecodeOutbound(b); err != nil {
				t.Errorf("%s: DecodeOutbound(%s) = %v", c.name, b, err)
			}
		}
	})
	// Go idiom: zod strips seq from the parsed object; Go returns it as a separate cursor and the frame value carries no seq.
	// TS: packages/harness-deepagents/src/deepagents-bridge-protocol.test.ts :: deepagents bridge protocol > outbound stream-part shapes emitted by the bridge > tolerates an extra seq field (stripped by validation)
	t.Run("tolerates an extra seq field", func(t *testing.T) {
		msg, seq, err := bridge.DecodeOutbound([]byte(`{"seq":7,"type":"text-delta","id":"text-1","delta":"hi"}`))
		if err != nil || seq == nil || *seq != 7 {
			t.Fatalf("seq = %v, err %v", seq, err)
		}
		f, ok := msg.(bridge.StreamPartFrame)
		d, isDelta := f.Part.(*harness.TextDeltaPart)
		if !ok || !isDelta || d.ID != "text-1" || d.Delta != "hi" {
			t.Fatalf("msg = %#v", msg)
		}
		b, _ := json.Marshal(f.Part)
		var back map[string]any
		_ = json.Unmarshal(b, &back)
		if _, has := back["seq"]; has {
			t.Fatalf("decoded part carries seq: %s", b)
		}
	})
}
