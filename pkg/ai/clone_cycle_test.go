package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A clone never points back into the caller's value: a container of the source
// that contains itself becomes a container of the copy that contains the copy.
// Each case builds the cyclic source, copies it with the routine under test and
// checks (1) the copy's own reference is the copy, (2) the copy is not the
// source, (3) changing the copy through the cycle leaves the source untouched,
// (4) changing the source leaves the copy untouched.

func ptrOf(v interface{}) uintptr { return reflect.ValueOf(v).Pointer() }

func TestCloneCyclicNeverPointsIntoTheCaller(t *testing.T) {
	t.Run("approval map self", func(t *testing.T) {
		src := map[string]interface{}{"name": "x"}
		src["self"] = src
		cp := cloneApprovalJSON(src).(map[string]interface{})
		checkCycleMap(t, src, cp, func(m map[string]interface{}) map[string]interface{} { return m["self"].(map[string]interface{}) })
	})
	t.Run("approval two maps", func(t *testing.T) {
		a := map[string]interface{}{"name": "a"}
		b := map[string]interface{}{"name": "b", "back": a}
		a["next"] = b
		cp := cloneApprovalJSON(a).(map[string]interface{})
		back := cp["next"].(map[string]interface{})["back"].(map[string]interface{})
		if ptrOf(back) != ptrOf(cp) {
			t.Error("a -> b -> a: the copy's back reference is not the copy of a")
		}
		if ptrOf(cp) == ptrOf(a) || ptrOf(cp["next"]) == ptrOf(b) {
			t.Error("the copy shares a map with the source")
		}
	})
	t.Run("approval slice self", func(t *testing.T) {
		src := make([]interface{}, 2)
		src[0], src[1] = "x", src
		cp := cloneApprovalJSON(src).([]interface{})
		inner := cp[1].([]interface{})
		if ptrOf(inner) != ptrOf(cp) || ptrOf(cp) == ptrOf(src) {
			t.Error("the slice's self reference is not the copy (or the copy is the source)")
		}
		inner[0] = "changed"
		if src[0] != "x" {
			t.Error("changing the copy through its self reference changed the source")
		}
	})
	t.Run("approval typed map self", func(t *testing.T) {
		src := map[string]interface{}{}
		typed := map[string]map[string]interface{}{"m": src}
		src["typed"] = typed
		cp := cloneApprovalJSON(typed).(map[string]map[string]interface{})
		if back := cp["m"]["typed"].(map[string]map[string]interface{}); ptrOf(back) != ptrOf(cp) || ptrOf(cp["m"]) == ptrOf(src) {
			t.Error("typed map cycle: the copy points into the source")
		}
	})
	t.Run("ui value self", func(t *testing.T) {
		src := map[string]interface{}{"name": "x"}
		src["self"] = src
		cp := cloneUIValue(src).(UIMessageChunk)
		self := cp["self"].(UIMessageChunk)
		if ptrOf(self) != ptrOf(cp) || ptrOf(cp) == ptrOf(src) {
			t.Error("UI value: self reference is not the copy")
		}
		self["name"] = "changed"
		if src["name"] != "x" {
			t.Error("UI value: changing the copy changed the source")
		}
	})
	t.Run("ui chunk list self", func(t *testing.T) {
		list := make([]interface{}, 1)
		chunk := UIMessageChunk{"type": "data-x", "list": list}
		list[0] = chunk
		cp := cloneUIMessageChunk(chunk)
		if inner := cp["list"].([]interface{})[0].(UIMessageChunk); ptrOf(inner) != ptrOf(cp) || ptrOf(cp) == ptrOf(chunk) {
			t.Error("UI chunk: the list's reference to the chunk is not the copy")
		}
	})
	t.Run("schema map self", func(t *testing.T) {
		src := map[string]interface{}{"type": "object"}
		src["items"] = []interface{}{src}
		cp := cloneSchemaMap(src)
		if inner := cp["items"].([]interface{})[0].(map[string]interface{}); ptrOf(inner) != ptrOf(cp) || ptrOf(cp) == ptrOf(src) {
			t.Error("schema: the cycle member is not the copy")
		}
	})
}

func checkCycleMap(t *testing.T, src, cp map[string]interface{}, self func(map[string]interface{}) map[string]interface{}) {
	t.Helper()
	if ptrOf(self(cp)) != ptrOf(cp) {
		t.Error("the copy's self reference does not point at the copy")
	}
	if ptrOf(cp) == ptrOf(src) {
		t.Error("the copy is the source map")
	}
	self(cp)["name"] = "changed"
	if src["name"] != "x" {
		t.Error("changing the copy through its self reference changed the source")
	}
	src["name"] = "src-changed"
	if cp["name"] != "changed" {
		t.Error("changing the source changed the copy")
	}
}

// Paths that hand the caller messages: a message holding a map that holds a
// slice of messages (the outer array), a typed pointer cycle, and a content
// part cycle through a map. The copy has no reference into the original.
func TestCloneModelMessagesCyclicShapes(t *testing.T) {
	t.Run("message in metadata is copied, not kept", func(t *testing.T) {
		inner := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "x"}}, ProviderOptions: map[string]interface{}{"k": "v"}}}
		outer := []types.Message{{Role: types.RoleAssistant, ProviderOptions: map[string]interface{}{"history": inner}}}
		cp := CloneModelMessages(outer)
		got := cp[0].ProviderOptions["history"].([]types.Message)
		if &got[0] == &inner[0] || ptrOf(got[0].ProviderOptions) == ptrOf(inner[0].ProviderOptions) {
			t.Error("a message held in a provider options map is the caller's")
		}
		got[0].ProviderOptions["k"] = "changed"
		if inner[0].ProviderOptions["k"] != "v" {
			t.Error("changing the copy changed the caller's nested message")
		}
	})
	t.Run("map cycle in a tool result, copy edit stays in the copy", func(t *testing.T) {
		circular := map[string]interface{}{"name": "result"}
		circular["self"] = circular
		cp := CloneModelMessages(core17ToolResultMessage(circular))
		out := cp[0].Content[0].(types.ToolResultContent).Result.(map[string]interface{})
		out["self"].(map[string]interface{})["name"] = "changed"
		if circular["name"] != "result" {
			t.Error("changing the copy through its self reference changed the caller's map")
		}
		if out["name"] != "changed" {
			t.Error("the copy's self reference is not the copy")
		}
	})
}
