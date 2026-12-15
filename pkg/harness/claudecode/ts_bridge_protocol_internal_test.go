package claudecode

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// tsOutboundSamples are the `cases` of claude-code-bridge-protocol.test.ts
// outboundMessageSchema, as JSON.
var tsOutboundSamples = []string{
	`{"type":"stream-start"}`,
	`{"type":"text-start","id":"x"}`,
	`{"type":"text-delta","id":"x","delta":"hi"}`,
	`{"type":"text-end","id":"x"}`,
	`{"type":"reasoning-start","id":"r"}`,
	`{"type":"reasoning-delta","id":"r","delta":"thinking"}`,
	`{"type":"reasoning-end","id":"r"}`,
	`{"type":"tool-input-start","id":"t1","toolName":"bash","providerExecuted":true}`,
	`{"type":"tool-input-delta","id":"t1","delta":"{\"command\":\"ls\"}"}`,
	`{"type":"tool-input-end","id":"t1"}`,
	`{"type":"tool-call","toolCallId":"t1","toolName":"bash","input":"{\"command\":\"ls\"}","nativeName":"Bash","providerExecuted":true}`,
	`{"type":"tool-result","toolCallId":"t1","toolName":"bash","result":{"exitCode":0,"output":"ok"}}`,
	`{"type":"finish-step","finishReason":{"unified":"stop","raw":"stop"},"usage":{"inputTokens":{"total":0,"noCache":0},"outputTokens":{"total":0,"text":0}}}`,
	`{"type":"finish","finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{"total":0,"noCache":0},"outputTokens":{"total":0,"text":0}}}`,
	`{"type":"error","error":"boom"}`,
	`{"type":"raw","rawValue":{"hello":"world"}}`,
	`{"type":"raw","rawValue":{"type":"stream_event","event":{"type":"message_stop"},"usage":{"input_tokens":1,"output_tokens":2}}}`,
}

func tsSampleWithStartID(t *testing.T, sample string, startID any) (map[string]any, []byte) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(sample), &m); err != nil {
		t.Fatal(err)
	}
	m["startId"] = startID
	b, _ := json.Marshal(m)
	return m, b
}

func TestTSCCBridgeProtocolOutbound(t *testing.T) {
	for _, sample := range tsOutboundSamples {
		sample := sample
		var probe struct{ Type string }
		_ = json.Unmarshal([]byte(sample), &probe)
		typ := probe.Type
		// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: outboundMessageSchema > accepts ${sample.type}
		t.Run("accepts "+typ, func(t *testing.T) {
			if _, _, err := decodeOutbound([]byte(sample)); err != nil {
				t.Fatalf("decodeOutbound(%s): %v", sample, err)
			}
		})
		// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: outboundMessageSchema > preserves the turn identifier on ${sample.type}
		t.Run("preserves the turn identifier on "+typ, func(t *testing.T) {
			want, raw := tsSampleWithStartID(t, sample, "turn-1")
			msg, _, err := decodeOutbound(raw)
			if err != nil {
				t.Fatalf("decodeOutbound(%s): %v", raw, err)
			}
			frame, ok := msg.(bridge.StreamPartFrame)
			if !ok || frame.StartID != "turn-1" {
				t.Fatalf("frame = %#v", msg)
			}
			// TS toEqual: the parsed value equals the input, startId included.
			var got map[string]any
			b, err := harness.MarshalStreamPart(frame.Part)
			if err != nil {
				t.Fatal(err)
			}
			_ = json.Unmarshal(b, &got)
			got["startId"] = frame.StartID
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("round trip:\n got %v\nwant %v", got, want)
			}
		})
	}
	// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: outboundMessageSchema > rejects a non-string turn identifier
	t.Run("rejects a non-string turn identifier", func(t *testing.T) {
		if _, _, err := decodeOutbound([]byte(`{"type":"stream-start","startId":7}`)); err == nil {
			t.Fatal("a numeric startId was accepted")
		}
	})
	// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: outboundMessageSchema > rejects unknown types
	t.Run("rejects unknown types", func(t *testing.T) {
		if _, _, err := decodeOutbound([]byte(`{"type":"mystery","error":1}`)); err == nil {
			t.Fatal("an unknown type was accepted")
		}
	})
	// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: outboundMessageSchema > preserves structured Claude Code tool results
	t.Run("preserves structured Claude Code tool results", func(t *testing.T) {
		in := `{"type":"tool-result","toolCallId":"t1","toolName":"TaskCreate","result":{"task":{"id":"1","subject":"probe-task"}}}`
		msg, _, err := decodeOutbound([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		frame, ok := msg.(bridge.StreamPartFrame)
		if !ok {
			t.Fatalf("frame = %#v", msg)
		}
		b, _ := harness.MarshalStreamPart(frame.Part)
		var got, want map[string]any
		_ = json.Unmarshal(b, &got)
		_ = json.Unmarshal([]byte(in), &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %s want %s", b, in)
		}
	})
}

// Cases of inboundMessageSchema / bridgeReadySchema that the shared Go bridge
// decoder implements (tool-result, tool-approval-response, user-message,
// abort, stop, destroy, bridge-ready). The claude-code `start` schema itself
// lives in the in-sandbox bridge JavaScript, which Go embeds and never
// re-implements.
func TestTSCCBridgeProtocolInboundAndReady(t *testing.T) {
	// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > accepts a tool-result message
	t.Run("accepts a tool-result message", func(t *testing.T) {
		cmd, err := bridge.DecodeInbound([]byte(`{"type":"tool-result","toolCallId":"t1","output":{"ok":true}}`))
		if err != nil {
			t.Fatal(err)
		}
		if r, ok := cmd.(*bridge.ToolResultCommand); !ok || r.ToolCallID != "t1" {
			t.Fatalf("cmd = %#v", cmd)
		}
	})
	// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > accepts a tool-approval-response message
	t.Run("accepts a tool-approval-response message", func(t *testing.T) {
		cmd, err := bridge.DecodeInbound([]byte(`{"type":"tool-approval-response","approvalId":"a1","approved":true}`))
		if err != nil {
			t.Fatal(err)
		}
		if r, ok := cmd.(*bridge.ToolApprovalResponseCommand); !ok || r.ApprovalID != "a1" || !r.Approved {
			t.Fatalf("cmd = %#v", cmd)
		}
	})
	// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > accepts user-message, abort, stop, and destroy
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
	// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: bridgeReadySchema > accepts the ready handshake
	t.Run("accepts the ready handshake", func(t *testing.T) {
		r, err := bridge.DecodeReady([]byte(`{"type":"bridge-ready","port":12345}`))
		if err != nil || r.Port != 12345 {
			t.Fatalf("ready = %v, %v", r, err)
		}
	})
	// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: bridgeReadySchema > rejects a non-ready type
	t.Run("rejects a non-ready type", func(t *testing.T) {
		if _, err := bridge.DecodeReady([]byte(`{"type":"nope","port":12345}`)); err == nil {
			t.Fatal("a non-ready type was accepted")
		}
	})
}
