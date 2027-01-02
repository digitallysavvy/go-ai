package ai

import (
	"context"
	"reflect"
	"testing"
)

// Ruling 33: TS validateUIMessages runs every JSON-value field (provider,
// call, result and tool metadata) through normalizeJsonValue, which removes
// own __proto__ keys at any depth and does not validate the removed value.

func v060core13ValidateJSON(t *testing.T, messages string) []UIMessage {
	t.Helper()
	out, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: messages})
	if err != nil {
		t.Fatalf("ValidateUIMessages: %v", err)
	}
	return out
}

func v060core13ToolPart(t *testing.T, out []UIMessage) *ToolUIPart {
	t.Helper()
	switch p := out[0].Parts[0].(type) {
	case *ToolUIPart:
		return p
	case ToolUIPart:
		return &p
	}
	t.Fatalf("part = %T, want a tool part", out[0].Parts[0])
	return nil
}

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > valid JSON values in metadata > should remove __proto__ keys from JSON values in provider metadata
func TestV060core13UIValidationRemovesNestedProtoKeys(t *testing.T) {
	out := v060core13ValidateJSON(t, `[{"id":"1","role":"assistant","parts":[{"type":"text","text":"Hello",
		"providerMetadata":{"provider":{"key":[{"__proto__":{"polluted":true},"a":1}]}}}]}]`)
	var md map[string]interface{}
	switch p := out[0].Parts[0].(type) {
	case *TextUIPart:
		md = p.ProviderMetadata
	case TextUIPart:
		md = p.ProviderMetadata
	default:
		t.Fatalf("part = %T", p)
	}
	want := map[string]interface{}{"provider": map[string]interface{}{"key": []interface{}{map[string]interface{}{"a": float64(1)}}}}
	if !reflect.DeepEqual(md, want) {
		t.Fatalf("providerMetadata = %#v, want %#v", md, want)
	}
}

// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > __proto__ keys > should remove an own __proto__ key
func TestV060core13UIValidationRemovesOwnProtoKey(t *testing.T) {
	out := v060core13ValidateJSON(t, `[{"id":"1","role":"assistant","parts":[{"type":"dynamic-tool","toolName":"t","toolCallId":"c","state":"input-available","input":{},
		"toolMetadata":{"a":1,"__proto__":{"polluted":true},"b":2}}]}]`)
	got := v060core13ToolPart(t, out).ToolMetadata
	if want := map[string]interface{}{"a": float64(1), "b": float64(2)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("toolMetadata = %#v, want %#v", got, want)
	}
}

// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > __proto__ keys > should not validate the value of a removed __proto__ key
func TestV060core13UIValidationIgnoresValueOfRemovedProtoKey(t *testing.T) {
	out := v060core13ValidateJSON(t, `[{"id":"1","role":"assistant","parts":[{"type":"dynamic-tool","toolName":"t","toolCallId":"c","state":"input-available","input":{},
		"toolMetadata":{"a":1,"__proto__":[1e999]},
		"callProviderMetadata":{"p":{"a":1,"__proto__":[1e999]},"__proto__":7}}]}]`)
	part := v060core13ToolPart(t, out)
	if want := map[string]interface{}{"a": float64(1)}; !reflect.DeepEqual(part.ToolMetadata, want) {
		t.Fatalf("toolMetadata = %#v, want %#v", part.ToolMetadata, want)
	}
	if want := map[string]interface{}{"p": map[string]interface{}{"a": float64(1)}}; !reflect.DeepEqual(part.CallProviderMetadata, want) {
		t.Fatalf("callProviderMetadata = %#v, want %#v", part.CallProviderMetadata, want)
	}
}

// Differential check: ordinary metadata and a __proto__ key in a z.unknown()
// field (TS keeps it: JSON.parse makes it an own property and the field is not
// normalized) are unchanged; a Go input value is not changed.
func TestV060core13UIValidationProtoOnlyInJSONValueFields(t *testing.T) {
	input := []interface{}{map[string]interface{}{"id": "1", "role": "assistant", "parts": []interface{}{map[string]interface{}{
		"type": "dynamic-tool", "toolName": "t", "toolCallId": "c", "state": "input-available",
		"input":        map[string]interface{}{"__proto__": "kept"},
		"toolMetadata": map[string]interface{}{"x": []interface{}{map[string]interface{}{"__proto__": 1, "y": "z"}}},
	}}}}
	out, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: input})
	if err != nil {
		t.Fatal(err)
	}
	part := v060core13ToolPart(t, out)
	if want := map[string]interface{}{"x": []interface{}{map[string]interface{}{"y": "z"}}}; !reflect.DeepEqual(part.ToolMetadata, want) {
		t.Fatalf("toolMetadata = %#v, want %#v", part.ToolMetadata, want)
	}
	if want := map[string]interface{}{"__proto__": "kept"}; !reflect.DeepEqual(part.Input, want) {
		t.Fatalf("input = %#v, want %#v", part.Input, want)
	}
	inner := input[0].(map[string]interface{})["parts"].([]interface{})[0].(map[string]interface{})["toolMetadata"].(map[string]interface{})["x"].([]interface{})[0].(map[string]interface{})
	if _, ok := inner["__proto__"]; !ok {
		t.Fatal("the caller's input value was changed")
	}
	plain := v060core13ValidateJSON(t, `[{"id":"1","role":"assistant","parts":[{"type":"text","text":"x","providerMetadata":{"p":{"k":[1,{"a":null}]}}}]}]`)
	if got := plain[0].Parts[0].(*TextUIPart).ProviderMetadata; !reflect.DeepEqual(got, map[string]interface{}{"p": map[string]interface{}{"k": []interface{}{float64(1), map[string]interface{}{"a": nil}}}}) {
		t.Fatalf("ordinary providerMetadata = %#v", got)
	}
}
