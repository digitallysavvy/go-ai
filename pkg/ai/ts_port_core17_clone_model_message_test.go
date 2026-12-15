package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS packages/ai/src/prompt/clone-model-message.test.ts, against
// CloneModelMessages (TS cloneModelMessages). Go has no object identity for
// values: "not.toBe" is a different backing array or map; "toBe" of two
// references is the same backing array or map.

func core17ToolResultMessage(output interface{}) []types.Message {
	return []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
		types.ToolResultContent{ToolCallID: "call-1", ToolName: "myTool", Result: output},
	}}}
}

// TS: packages/ai/src/prompt/clone-model-message.test.ts :: cloneModelMessages > clones basic messages deeply
func TestTSPortCore17CloneModelMessageClonesBasicMessagesDeeply(t *testing.T) {
	original := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hello"}}}}
	cloned := CloneModelMessages(original)
	if !reflect.DeepEqual(cloned, original) {
		t.Errorf("cloned = %+v, want %+v", cloned, original)
	}
	if &cloned[0] == &original[0] {
		t.Error("the messages share a backing array")
	}
	if &cloned[0].Content[0] == &original[0].Content[0] {
		t.Error("the content shares a backing array")
	}
}

// TS: packages/ai/src/prompt/clone-model-message.test.ts :: cloneModelMessages > clones Uint8Array and ArrayBuffer instances
func TestTSPortCore17CloneModelMessageClonesBytes(t *testing.T) {
	// Go has one byte-sequence kind ([]byte); TS asserts the Uint8Array case
	// (the ArrayBuffer assertion is not separate in Go).
	uint8s := []byte{1, 2, 3, 4}
	original := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.FileContent{Data: uint8s, MediaType: "application/octet-stream"},
	}}}
	cloned := CloneModelMessages(original)
	got := cloned[0].Content[0].(types.FileContent).Data
	if !reflect.DeepEqual(got, []byte{1, 2, 3, 4}) {
		t.Errorf("data = %v", got)
	}
	if &got[0] == &uint8s[0] {
		t.Error("the copy shares the original's bytes")
	}
}

// TS: packages/ai/src/prompt/clone-model-message.test.ts :: cloneModelMessages > preserves own __proto__ keys without changing the prototype
func TestTSPortCore17CloneModelMessagePreservesProtoKeys(t *testing.T) {
	// JSON.parse('{"__proto__":"value","name":"result"}') is a plain object with
	// an own "__proto__" key; in Go it is a map entry like any other. The
	// prototype assertion (Object.getPrototypeOf) is JS-only and is not made.
	payload := map[string]interface{}{"__proto__": "value", "name": "result"}
	cloned := CloneModelMessages(core17ToolResultMessage(payload))
	out := cloned[0].Content[0].(types.ToolResultContent).Result.(map[string]interface{})
	if v, ok := out["__proto__"]; !ok || v != "value" {
		t.Errorf("__proto__ key = %v, %v", v, ok)
	}
	if out["name"] != "result" {
		t.Errorf("name = %v", out["name"])
	}
}
