//go:build tsportred

package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Red (core-17, LOW): CloneModelMessages ends a cycle at the caller's own value
// (cloneApprovalJSON's documented rule), so a copied value that contains itself
// points back into the caller's message, where TS cloneModelMessages points the
// copy at the copy. Changing the copy's cyclic member then changes the caller's
// value. Fix needs a clone that records the copy of a container before it fills
// it (cycleguard has the memo, but only after 65536 visits and not for the
// cycle itself); not done: it would change cloneApprovalJSON, shared with the
// approval and UI paths.

// TS: packages/ai/src/prompt/clone-model-message.test.ts :: cloneModelMessages > handles circular references in message content without crashing
func TestTSPortCore17CloneModelMessageHandlesCircularReferences(t *testing.T) {
	circular := map[string]interface{}{"name": "result"}
	circular["self"] = circular
	cloned := CloneModelMessages(core17ToolResultMessage(circular))
	out := cloned[0].Content[0].(types.ToolResultContent).Result.(map[string]interface{})
	if out["name"] != "result" {
		t.Errorf("name = %v", out["name"])
	}
	self, _ := out["self"].(map[string]interface{})
	// TS: clonedOutput.self toBe clonedOutput, and clonedOutput not toBe the original.
	if reflect.ValueOf(self).Pointer() != reflect.ValueOf(out).Pointer() {
		t.Errorf("the copy's self reference does not point at the copy")
	}
	if reflect.ValueOf(out).Pointer() == reflect.ValueOf(circular).Pointer() {
		t.Errorf("the copy is the original map")
	}
}

// TS: packages/ai/src/prompt/clone-model-message.test.ts :: cloneModelMessages > preserves a reference to the outer message array
func TestTSPortCore17CloneModelMessagePreservesOuterArrayReference(t *testing.T) {
	// TS puts `metadata: { messages: original }` on the message; the nearest Go
	// shape is a map value of a content part that holds the outer slice.
	original := []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "test"}}}}
	meta := map[string]interface{}{"messages": original}
	original[0].ProviderOptions = map[string]interface{}{"metadata": meta}
	cloned := CloneModelMessages(original)
	got := cloned[0].ProviderOptions["metadata"].(map[string]interface{})["messages"].([]types.Message)
	if &got[0] != &cloned[0] {
		t.Errorf("metadata.messages is not the cloned message array")
	}
}
