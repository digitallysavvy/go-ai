package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ports of the remaining processUIMessageStream cases. Each feeds the TS case's
// chunk list through the product's UI message state (the code behind
// ReadUIMessages, via the tsPC12 helpers) and asserts the TS expectation on the
// write() snapshots or the final message. TS `undefined` fields are absent keys.

func tsPC13Parts(final interface{}) []map[string]interface{} {
	var parts []map[string]interface{}
	for _, p := range final.(map[string]interface{})["parts"].([]interface{}) {
		parts = append(parts, p.(map[string]interface{}))
	}
	return parts
}

func tsPC13ToolPart(msg interface{}, pred func(map[string]interface{}) bool) map[string]interface{} {
	for _, p := range tsPC13Parts(msg) {
		if pred(p) {
			return p
		}
	}
	return nil
}

func tsPC13ByCall(id string) func(map[string]interface{}) bool {
	return func(p map[string]interface{}) bool { return p["toolCallId"] == id }
}

func tsPC13IsTool(p map[string]interface{}) bool {
	typ, _ := p["type"].(string)
	return typ == "dynamic-tool" || strings.HasPrefix(typ, "tool-")
}

func TestTSPortCore13_ProcessUIMessageStream(t *testing.T) {
	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > errors > should call the onError function with the correct arguments
	t.Run("processUIMessageStream > errors > should call the onError function with the correct arguments", func(t *testing.T) {
		_, _, errs := tsPC12Run(t, "msg-123", "", `[{"type":"error","errorText":"test error"}]`)
		require.Len(t, errs, 1)
		assert.EqualError(t, errs[0], "test error")
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > reasoning > should preserve reasoning part ids
	t.Run("processUIMessageStream > reasoning > should preserve reasoning part ids", func(t *testing.T) {
		_, final, errs := tsPC12Run(t, "msg-123", "", `[
 {"type":"start","messageId":"msg-123"},{"type":"start-step"},
 {"type":"reasoning-start","id":"reasoning-1"},
 {"type":"reasoning-delta","id":"reasoning-1","delta":"I will open the conversation"},
 {"type":"reasoning-delta","id":"reasoning-1","delta":" with witty banter. ","providerMetadata":{"testProvider":{"signature":"1234567890"}}},
 {"type":"reasoning-end","id":"reasoning-1"},
 {"type":"reasoning-start","id":"reasoning-2"},
 {"type":"reasoning-delta","id":"reasoning-2","delta":"redacted-data","providerMetadata":{"testProvider":{"isRedacted":true}}},
 {"type":"reasoning-end","id":"reasoning-2"},
 {"type":"reasoning-start","id":"reasoning-3"},
 {"type":"reasoning-delta","id":"reasoning-3","delta":"Once the user has relaxed,"},
 {"type":"reasoning-delta","id":"reasoning-3","delta":" I will pry for valuable information.","providerMetadata":{"testProvider":{"signature":"abc123"}}},
 {"type":"reasoning-end","id":"reasoning-3"},
 {"type":"text-start","id":"text-1"},{"type":"text-delta","id":"text-1","delta":"Hi there!"},{"type":"text-end","id":"text-1"},
 {"type":"finish-step"},{"type":"finish"}]`)
		require.Empty(t, errs)
		var ids []interface{}
		for _, p := range tsPC13Parts(final) {
			if p["type"] == "reasoning" {
				ids = append(ids, p["id"])
			}
		}
		assert.Equal(t, []interface{}{"reasoning-1", "reasoning-2", "reasoning-3"}, ids)
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider-executed dynamic tools > should preserve tool metadata on dynamic tool parts
	t.Run("processUIMessageStream > provider-executed dynamic tools > should preserve tool metadata on dynamic tool parts", func(t *testing.T) {
		_, final, errs := tsPC12Run(t, "msg-123", "", `[
 {"type":"start","messageId":"msg-123"},{"type":"start-step"},
 {"type":"tool-input-available","toolCallId":"tool-call-1","toolName":"tool-name","input":{"query":"test"},"dynamic":true,"toolMetadata":{"clientName":"MyMCPClient"}},
 {"type":"tool-output-available","toolCallId":"tool-call-1","output":{"result":"provider-result"},"dynamic":true},
 {"type":"finish-step"},{"type":"finish"}]`)
		require.Empty(t, errs)
		part := tsPC13ToolPart(final, tsPC13ByCall("tool-call-1"))
		assert.Equal(t, map[string]interface{}{
			"input":        map[string]interface{}{"query": "test"},
			"output":       map[string]interface{}{"result": "provider-result"},
			"state":        "output-available",
			"toolCallId":   "tool-call-1",
			"toolMetadata": map[string]interface{}{"clientName": "MyMCPClient"},
			"toolName":     "tool-name",
			"type":         "dynamic-tool",
		}, part)
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > should apply output chunk tool metadata to static and dynamic tool parts
	t.Run("processUIMessageStream > should apply output chunk tool metadata to static and dynamic tool parts", func(t *testing.T) {
		_, final, errs := tsPC12Run(t, "msg-123", "", `[
 {"type":"start","messageId":"msg-123"},{"type":"start-step"},
 {"type":"tool-input-available","toolCallId":"dynamic-success","toolName":"tool-name","input":{"query":"test"},"dynamic":true},
 {"type":"tool-output-available","toolCallId":"dynamic-success","output":{"result":"provider-result"},"dynamic":true,"toolMetadata":{"phase":"dynamic-output-available"}},
 {"type":"tool-input-available","toolCallId":"dynamic-error","toolName":"tool-name","input":{"query":"test"},"dynamic":true,"toolMetadata":{"phase":"dynamic-input"}},
 {"type":"tool-output-error","toolCallId":"dynamic-error","errorText":"error-text","dynamic":true,"toolMetadata":{"phase":"dynamic-output-error"}},
 {"type":"tool-input-available","toolCallId":"static-success","toolName":"tool-name","input":{"query":"test"}},
 {"type":"tool-output-available","toolCallId":"static-success","output":{"result":"provider-result"},"toolMetadata":{"phase":"static-output-available"}},
 {"type":"tool-input-available","toolCallId":"static-error","toolName":"tool-name","input":{"query":"test"},"toolMetadata":{"phase":"static-input"}},
 {"type":"tool-output-error","toolCallId":"static-error","errorText":"error-text","toolMetadata":{"phase":"static-output-error"}},
 {"type":"finish-step"},{"type":"finish"}]`)
		require.Empty(t, errs)
		var got []interface{}
		for _, p := range tsPC13Parts(final) {
			if tsPC13IsTool(p) {
				got = append(got, map[string]interface{}{"toolCallId": p["toolCallId"], "state": p["state"], "toolMetadata": p["toolMetadata"]})
			}
		}
		assert.Equal(t, []interface{}{
			map[string]interface{}{"toolCallId": "dynamic-success", "state": "output-available", "toolMetadata": map[string]interface{}{"phase": "dynamic-output-available"}},
			map[string]interface{}{"toolCallId": "dynamic-error", "state": "output-error", "toolMetadata": map[string]interface{}{"phase": "dynamic-output-error"}},
			map[string]interface{}{"toolCallId": "static-success", "state": "output-available", "toolMetadata": map[string]interface{}{"phase": "static-output-available"}},
			map[string]interface{}{"toolCallId": "static-error", "state": "output-error", "toolMetadata": map[string]interface{}{"phase": "static-output-error"}},
		}, got)
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider metadata during input-streaming > should propagate providerMetadata during input-streaming state
	t.Run("processUIMessageStream > provider metadata during input-streaming > should propagate providerMetadata during input-streaming state", func(t *testing.T) {
		writes, _, errs := tsPC12Run(t, "msg-123", "", `[
 {"type":"start","messageId":"msg-123"},{"type":"start-step"},
 {"type":"tool-input-start","toolCallId":"tool-call-id","toolName":"tool-name","providerMetadata":{"testProvider":{"someKey":"someValue"}}},
 {"type":"tool-input-delta","toolCallId":"tool-call-id","inputTextDelta":"{\"query\":"},
 {"type":"tool-input-delta","toolCallId":"tool-call-id","inputTextDelta":"\"test\"}"},
 {"type":"tool-input-available","toolCallId":"tool-call-id","toolName":"tool-name","input":{"query":"test"}},
 {"type":"finish-step"},{"type":"finish"}]`)
		require.Empty(t, errs)
		var update interface{}
		for _, w := range writes {
			if p := tsPC13ToolPart(w, tsPC13ByCall("tool-call-id")); p != nil && p["state"] == "input-streaming" {
				update = w
				break
			}
		}
		require.NotNil(t, update, "a write during input-streaming")
		part := tsPC13ToolPart(update, tsPC13ByCall("tool-call-id"))
		assert.Equal(t, map[string]interface{}{"testProvider": map[string]interface{}{"someKey": "someValue"}}, part["callProviderMetadata"])
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > dynamic tool errors after input streaming > clears raw input on $name
	t.Run("processUIMessageStream > dynamic tool errors after input streaming > clears raw input on $name", func(t *testing.T) {
		for name, terminal := range map[string]string{
			"tool input error":  `{"type":"tool-input-error","toolCallId":"call-1","toolName":"cityAttractions","input":{"cities":["San Francisco"]},"errorText":"Invalid input for tool cityAttractions","dynamic":true}`,
			"tool output error": `{"type":"tool-output-error","toolCallId":"call-1","errorText":"Tool execution failed","dynamic":true}`,
		} {
			t.Run(name, func(t *testing.T) {
				buf := setupLogWarnings(t)
				_, final, errs := tsPC12Run(t, "msg-123", "", `[
 {"type":"start"},{"type":"start-step"},
 {"type":"tool-input-start","toolCallId":"call-1","toolName":"cityAttractions","dynamic":true},
 {"type":"tool-input-delta","toolCallId":"call-1","inputTextDelta":"{ \"cities\": [\"San Francisco\"] }"},
 `+terminal+`,
 {"type":"finish-step"},{"type":"finish"}]`)
				require.Empty(t, errs)
				part := tsPC13ToolPart(final, tsPC13ByCall("call-1"))
				require.NotNil(t, part)
				assert.Equal(t, "dynamic-tool", part["type"])
				assert.Equal(t, "output-error", part["state"])
				assert.NotContains(t, part, "rawInput")

				_, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: []interface{}{final}})
				require.NoError(t, err)
				assert.Empty(t, buf.String(), "no deprecation warning")
			})
		}
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool input error with dynamic flag mismatch > should produce exactly one tool part (no duplicate)
	t.Run("processUIMessageStream > tool input error with dynamic flag mismatch > should produce exactly one tool part (no duplicate)", func(t *testing.T) {
		_, final, errs := tsPC12Run(t, "msg-123", "", `[
 {"type":"start"},{"type":"start-step"},
 {"toolCallId":"call-1","toolName":"nonExistentTool","type":"tool-input-start"},
 {"inputTextDelta":"{ \"foo\": \"bar\" }","toolCallId":"call-1","type":"tool-input-delta"},
 {"errorText":"Model tried to call unavailable tool 'nonExistentTool'.","input":"{ \"foo\": \"bar\" }","toolCallId":"call-1","toolName":"nonExistentTool","type":"tool-input-error","dynamic":true},
 {"errorText":"Model tried to call unavailable tool 'nonExistentTool'.","toolCallId":"call-1","type":"tool-output-error"},
 {"type":"finish-step"},{"type":"finish"}]`)
		require.Empty(t, errs)
		var calls []map[string]interface{}
		for _, p := range tsPC13Parts(final) {
			if p["toolCallId"] == "call-1" {
				calls = append(calls, p)
			}
		}
		assert.Len(t, calls, 1)
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool title support > static tool with title > should include title in tool invocation parts
	t.Run("processUIMessageStream > tool title support > static tool with title > should include title in tool invocation parts", func(t *testing.T) {
		_, final, errs := tsPC12Run(t, "msg-123", "", tsPC13StaticTitleChunks)
		require.Empty(t, errs)
		part := tsPC13ToolPart(final, func(p map[string]interface{}) bool { return p["type"] == "tool-weatherTool" })
		require.NotNil(t, part)
		assert.Equal(t, "Weather Information", part["title"])
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool title support > static tool with title > should preserve title through all states
	t.Run("processUIMessageStream > tool title support > static tool with title > should preserve title through all states", func(t *testing.T) {
		writes, _, errs := tsPC12Run(t, "msg-123", "", tsPC13StaticTitleChunks)
		require.Empty(t, errs)
		for _, state := range []string{"input-streaming", "input-available", "output-available"} {
			var part map[string]interface{}
			for _, w := range writes {
				p := tsPC13ToolPart(w, func(p map[string]interface{}) bool { return p["type"] == "tool-weatherTool" })
				if p != nil && p["state"] == state {
					part = p
					break
				}
			}
			require.NotNil(t, part, "a write in state %s", state)
			assert.Equal(t, "Weather Information", part["title"], state)
		}
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool title support > dynamic tool with title > should include title in dynamic tool invocation
	t.Run("processUIMessageStream > tool title support > dynamic tool with title > should include title in dynamic tool invocation", func(t *testing.T) {
		_, final, errs := tsPC12Run(t, "msg-456", "", tsPC13DynamicTitleChunks)
		require.Empty(t, errs)
		part := tsPC13ToolPart(final, func(p map[string]interface{}) bool { return p["type"] == "dynamic-tool" })
		require.NotNil(t, part)
		assert.Equal(t, "Calculator", part["title"])
		assert.Equal(t, "calculate", part["toolName"])
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool title support > dynamic tool with title > should maintain title through dynamic tool states
	t.Run("processUIMessageStream > tool title support > dynamic tool with title > should maintain title through dynamic tool states", func(t *testing.T) {
		_, final, errs := tsPC12Run(t, "msg-456", "", tsPC13DynamicTitleChunks)
		require.Empty(t, errs)
		part := tsPC13ToolPart(final, func(p map[string]interface{}) bool { return p["type"] == "dynamic-tool" })
		require.NotNil(t, part)
		assert.Equal(t, "output-available", part["state"])
		assert.Equal(t, "Calculator", part["title"])
		assert.Equal(t, map[string]interface{}{"a": float64(5), "b": float64(3)}, part["input"])
		assert.Equal(t, map[string]interface{}{"result": float64(8)}, part["output"])
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool approval response with signature > preserves request details separately from the response reason
	t.Run("processUIMessageStream > tool approval response with signature > preserves request details separately from the response reason", func(t *testing.T) {
		_, final, errs := tsPC12Run(t, "msg-123", "", `[
 {"type":"start"},{"type":"start-step"},
 {"input":{"value":"value"},"toolCallId":"call-1","toolName":"tool1","type":"tool-input-available"},
 {"approvalId":"id-1","toolCallId":"call-1","type":"tool-approval-request","reason":"requires operator review","signature":"test-sig"},
 {"approvalId":"id-1","approved":true,"reason":"approved by operator","type":"tool-approval-response"},
 {"type":"finish-step"},{"type":"finish"}]`)
		require.Empty(t, errs)
		part := tsPC13ToolPart(final, func(p map[string]interface{}) bool { return p["type"] == "tool-tool1" })
		require.NotNil(t, part)
		assert.Equal(t, "approval-responded", part["state"])
		assert.Equal(t, map[string]interface{}{
			"id": "id-1", "approved": true, "requestReason": "requires operator review", "reason": "approved by operator", "signature": "test-sig",
		}, part["approval"])
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > preserves approval descriptors through request and response states
	t.Run("processUIMessageStream > preserves approval descriptors through request and response states", func(t *testing.T) {
		writes, _, errs := tsPC12Run(t, "msg-123", "", `[
 {"input":{"userId":"user-123"},"toolCallId":"call-1","toolName":"deleteAccount","type":"tool-input-available"},
 {"approvalDescriptor":{"action":"deleteAccount","permissions":["account:delete"],"risk":"high"},"approvalId":"approval-1","toolCallId":"call-1","type":"tool-approval-request"},
 {"approvalId":"approval-1","approved":true,"type":"tool-approval-response"}]`)
		require.Empty(t, errs)
		descriptor := map[string]interface{}{"action": "deleteAccount", "permissions": []interface{}{"account:delete"}, "risk": "high"}
		assert.Equal(t, []interface{}{
			map[string]interface{}{"id": "approval-1", "descriptor": descriptor},
			map[string]interface{}{"id": "approval-1", "approved": true, "descriptor": descriptor},
		}, tsPC13Approvals(writes))
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > preserves an approval descriptor restored from a persisted message
	t.Run("processUIMessageStream > preserves an approval descriptor restored from a persisted message", func(t *testing.T) {
		writes, _, errs := tsPC12Run(t, "msg-123", `{"role":"assistant","id":"msg-123","parts":[{"type":"tool-deleteAccount","toolCallId":"call-1","state":"approval-requested","input":{"userId":"user-123"},"approval":{"id":"approval-1","descriptor":{"action":"deleteAccount","permissions":["account:delete"],"risk":"high"}}}]}`,
			`[{"approvalId":"approval-1","approved":true,"type":"tool-approval-response"}]`)
		require.Empty(t, errs)
		descriptor := map[string]interface{}{"action": "deleteAccount", "permissions": []interface{}{"account:delete"}, "risk": "high"}
		assert.Equal(t, []interface{}{
			map[string]interface{}{"id": "approval-1", "approved": true, "descriptor": descriptor},
		}, tsPC13Approvals(writes))
	})

	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > tool approval request without signature > should not include signature in the approval object
	t.Run("processUIMessageStream > tool approval request without signature > should not include signature in the approval object", func(t *testing.T) {
		_, final, errs := tsPC12Run(t, "msg-123", "", `[
 {"type":"start"},{"type":"start-step"},
 {"input":{"value":"value"},"toolCallId":"call-1","toolName":"tool1","type":"tool-input-available"},
 {"approvalId":"id-1","toolCallId":"call-1","type":"tool-approval-request"},
 {"type":"finish-step"},{"type":"finish"}]`)
		require.Empty(t, errs)
		part := tsPC13ToolPart(final, func(p map[string]interface{}) bool { return p["type"] == "tool-tool1" })
		require.NotNil(t, part)
		assert.Equal(t, "approval-requested", part["state"])
		assert.Equal(t, map[string]interface{}{"id": "id-1"}, part["approval"])
		assert.NotContains(t, part["approval"], "signature")
	})
}

// tsPC13Approvals is the TS
// writeCalls.map(call => call.message.parts.find(isToolUIPart)?.approval).filter(a => a != null).
func tsPC13Approvals(writes []interface{}) []interface{} {
	var out []interface{}
	for _, w := range writes {
		if p := tsPC13ToolPart(w, tsPC13IsTool); p != nil && p["approval"] != nil {
			out = append(out, p["approval"])
		}
	}
	return out
}

const tsPC13StaticTitleChunks = `[
 {"type":"start","messageId":"msg-123"},{"type":"start-step"},
 {"type":"tool-input-start","toolCallId":"tool-call-0","toolName":"weatherTool","title":"Weather Information"},
 {"type":"tool-input-delta","toolCallId":"tool-call-0","inputTextDelta":"{\"location\":\"Paris\"}"},
 {"type":"tool-input-available","toolCallId":"tool-call-0","toolName":"weatherTool","input":{"location":"Paris"},"title":"Weather Information"},
 {"type":"tool-output-available","toolCallId":"tool-call-0","output":"Sunny, 22°C"},
 {"type":"finish-step"},{"type":"finish"}]`

const tsPC13DynamicTitleChunks = `[
 {"type":"start","messageId":"msg-456"},{"type":"start-step"},
 {"type":"tool-input-start","toolCallId":"tool-call-1","toolName":"calculate","dynamic":true,"title":"Calculator"},
 {"type":"tool-input-delta","toolCallId":"tool-call-1","inputTextDelta":"{\"a\":5,\"b\":3}"},
 {"type":"tool-input-available","toolCallId":"tool-call-1","toolName":"calculate","input":{"a":5,"b":3},"dynamic":true,"title":"Calculator"},
 {"type":"tool-output-available","toolCallId":"tool-call-1","output":{"result":8},"dynamic":true},
 {"type":"finish-step"},{"type":"finish"}]`
