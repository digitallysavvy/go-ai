package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A value that contains itself becomes a value of the copy that contains the
// copy (the clone registers the copy of a container before it fills it).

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

// TS: packages/ai/src/prompt/clone-model-message.test.ts :: cloneModelMessages > clones cross-realm byte views, buffers, dates, and shared references
func TestTSPortCore18CloneModelMessageSharedByteViews(t *testing.T) {
	// Sharing half only. TS: data = new Uint8Array([0,1,2,3,4]).subarray(1,4);
	// payload { data, again: data }; copy.data is [1,2,3], copy.again toBe copy.data,
	// copy.data[0] = 99 leaves payload.data[0] at 1. Go has no cross-realm views,
	// ArrayBuffer or Date (the buffer and date assertions are not made); the sub-slice
	// is the byte view, and the two holders are a map entry pair and two typed parts.
	data := []byte{0, 1, 2, 3, 4}[1:4]
	payload := map[string]interface{}{"data": data, "again": data}
	original := core17ToolResultMessage(payload)
	original = append(original, types.Message{Role: types.RoleUser, Content: []types.ContentPart{
		types.FileContent{Data: data, MediaType: "application/octet-stream"},
		types.ImageContent{Image: data, MimeType: "image/png"},
	}})
	cloned := CloneModelMessages(original)
	copyVal := cloned[0].Content[0].(types.ToolResultContent).Result.(map[string]interface{})
	cd, ok := copyVal["data"].([]byte)
	if !ok || !reflect.DeepEqual(cd, []byte{1, 2, 3}) {
		t.Fatalf("copy.data = %v", copyVal["data"])
	}
	again := copyVal["again"].([]byte)
	if &again[0] != &cd[0] {
		t.Error("copy.again is not the same view as copy.data")
	}
	file := cloned[1].Content[0].(types.FileContent).Data
	image := cloned[1].Content[1].(types.ImageContent).Image
	if &file[0] != &image[0] {
		t.Error("two parts that held one byte slice hold two copies")
	}
	if &file[0] == &data[0] || &cd[0] == &data[0] {
		t.Fatal("the copy shares bytes with the source")
	}
	cd[0] = 99
	if data[0] != 1 {
		t.Error("changing the copy changed the source bytes")
	}
	if file[0] != 99 {
		t.Error("the shared copy is not shared inside the copy")
	}
}
