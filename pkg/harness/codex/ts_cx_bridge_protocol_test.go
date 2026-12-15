package codex_test

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// tsCodexOutboundSamples are the `cases` of codex-bridge-protocol.test.ts
// outboundMessageSchema, as JSON. The codex adapter opens its channels without
// a custom Decode, so bridge.DecodeOutbound is the decoder every codex frame
// goes through.
var tsCodexOutboundSamples = []string{
	`{"type":"stream-start"}`,
	`{"type":"text-start","id":"x"}`,
	`{"type":"text-delta","id":"x","delta":"hi"}`,
	`{"type":"text-end","id":"x"}`,
	`{"type":"reasoning-start","id":"r"}`,
	`{"type":"reasoning-delta","id":"r","delta":"thinking"}`,
	`{"type":"reasoning-end","id":"r"}`,
	`{"type":"tool-call","toolCallId":"t1","toolName":"bash","input":"{\"command\":\"ls\"}","nativeName":"Bash","providerExecuted":true}`,
	`{"type":"tool-result","toolCallId":"t1","toolName":"bash","result":{"exitCode":0,"output":"ok"}}`,
	`{"type":"finish-step","finishReason":{"unified":"stop","raw":"stop"},"usage":{"inputTokens":{"total":0,"noCache":0},"outputTokens":{"total":0,"text":0}}}`,
	`{"type":"finish","finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{"total":0,"noCache":0},"outputTokens":{"total":0,"text":0}}}`,
	`{"type":"file-change","event":"create","path":"notes.md"}`,
	`{"type":"file-change","event":"modify","path":"src/lib.ts"}`,
	`{"type":"file-change","event":"delete","path":"old.txt"}`,
	`{"type":"error","error":"boom"}`,
	`{"type":"raw","rawValue":{"hello":"world"}}`,
}

func TestTSCXBridgeProtocolOutbound(t *testing.T) {
	for _, sample := range tsCodexOutboundSamples {
		var probe struct{ Type string }
		_ = json.Unmarshal([]byte(sample), &probe)
		// TS: packages/harness-codex/src/codex-bridge-protocol.test.ts :: outboundMessageSchema > accepts ${sample.type}
		t.Run("accepts "+probe.Type, func(t *testing.T) {
			if _, _, err := bridge.DecodeOutbound([]byte(sample)); err != nil {
				t.Fatalf("DecodeOutbound(%s): %v", sample, err)
			}
		})
	}
	// TS: packages/harness-codex/src/codex-bridge-protocol.test.ts :: outboundMessageSchema > rejects unknown types
	t.Run("rejects unknown types", func(t *testing.T) {
		if _, _, err := bridge.DecodeOutbound([]byte(`{"type":"mystery","error":1}`)); err == nil {
			t.Fatal("an unknown type was accepted")
		}
	})
}

func TestTSCXBridgeProtocolInboundAndReady(t *testing.T) {
	// TS: packages/harness-codex/src/codex-bridge-protocol.test.ts :: inboundMessageSchema > accepts a tool-result message
	t.Run("accepts a tool-result message", func(t *testing.T) {
		cmd, err := bridge.DecodeInbound([]byte(`{"type":"tool-result","toolCallId":"t1","output":{"ok":true}}`))
		if err != nil {
			t.Fatal(err)
		}
		if r, ok := cmd.(*bridge.ToolResultCommand); !ok || r.ToolCallID != "t1" {
			t.Fatalf("cmd = %#v", cmd)
		}
	})
	// TS: packages/harness-codex/src/codex-bridge-protocol.test.ts :: inboundMessageSchema > accepts a tool-approval-response message
	t.Run("accepts a tool-approval-response message", func(t *testing.T) {
		cmd, err := bridge.DecodeInbound([]byte(`{"type":"tool-approval-response","approvalId":"a1","approved":false,"reason":"not allowed"}`))
		if err != nil {
			t.Fatal(err)
		}
		if r, ok := cmd.(*bridge.ToolApprovalResponseCommand); !ok || r.ApprovalID != "a1" || r.Approved {
			t.Fatalf("cmd = %#v", cmd)
		}
	})
	// TS: packages/harness-codex/src/codex-bridge-protocol.test.ts :: inboundMessageSchema > accepts user-message, abort, stop, and destroy
	t.Run("accepts user-message, abort, stop, and destroy", func(t *testing.T) {
		for _, sample := range []string{
			`{"type":"user-message","messageId":"message-1","text":"hi"}`,
			`{"type":"abort"}`, `{"type":"stop"}`, `{"type":"destroy"}`,
		} {
			if _, err := bridge.DecodeInbound([]byte(sample)); err != nil {
				t.Errorf("DecodeInbound(%s): %v", sample, err)
			}
		}
	})
	// TS: packages/harness-codex/src/codex-bridge-protocol.test.ts :: bridgeReadySchema > accepts the ready handshake
	t.Run("accepts the ready handshake", func(t *testing.T) {
		r, err := bridge.DecodeReady([]byte(`{"type":"bridge-ready","port":12345}`))
		if err != nil || r.Port != 12345 {
			t.Fatalf("ready = %v, %v", r, err)
		}
	})
	// TS: packages/harness-codex/src/codex-bridge-protocol.test.ts :: bridgeReadySchema > rejects a non-ready type
	t.Run("rejects a non-ready type", func(t *testing.T) {
		if _, err := bridge.DecodeReady([]byte(`{"type":"nope","port":12345}`)); err == nil {
			t.Fatal("a non-ready type was accepted")
		}
	})
}
