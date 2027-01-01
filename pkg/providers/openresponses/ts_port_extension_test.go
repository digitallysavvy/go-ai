package openresponses

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tpeEncode(string, map[string]interface{}) (map[string]interface{}, error) {
	return map[string]interface{}{}, nil
}
func tpeDecodeItem(ExtensionItem, string) ([]types.ContentPart, error) { return nil, nil }
func tpeDecodeEvent(ExtensionEvent, map[string]interface{}) ([]*provider.StreamChunk, error) {
	return nil, nil
}

func tpeExtension(mod func(*Extension)) Extension {
	e := Extension{ID: "acme.search", ToolType: "acme:search", ItemTypes: []string{"acme:search_call"}, EncodeTool: tpeEncode, DecodeItem: tpeDecodeItem}
	if mod != nil {
		mod(&e)
	}
	return e
}

func tpeRejects(t *testing.T, want string, exts ...Extension) {
	t.Helper()
	_, err := NewExtensionRegistry(exts)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should index registered extension semantics
func TestTSPortOpenResponsesIndexesRegisteredExtension(t *testing.T) {
	ext := tpeExtension(func(e *Extension) { e.EventTypes = []string{"acme:search_delta"}; e.DecodeEvent = tpeDecodeEvent })
	r, err := NewExtensionRegistry([]Extension{ext})
	if err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]map[string]*Extension{
		"acme.search": r.ByExtensionID, "acme.search (provider tool)": r.ByProviderToolID,
	} {
		_ = name
		if m["acme.search"] == nil || m["acme.search"].ID != "acme.search" {
			t.Fatalf("%s: not indexed", name)
		}
	}
	if r.ByToolType["acme:search"] == nil || r.ByItemType["acme:search_call"] == nil || r.ByEventType["acme:search_delta"] == nil {
		t.Fatalf("registry = %+v", r)
	}
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should index explicitly registered bare extension semantics
func TestTSPortOpenResponsesIndexesBareExtension(t *testing.T) {
	ext := Extension{ID: "acme.search", AllowBareTypes: true, BareToolType: "web_search", BareItemTypes: []string{"web_search_call"},
		BareEventTypes: []string{"response.web_search_call.completed"}, EncodeTool: tpeEncode, DecodeItem: tpeDecodeItem, DecodeEvent: tpeDecodeEvent}
	r, err := NewExtensionRegistry([]Extension{ext})
	if err != nil {
		t.Fatal(err)
	}
	if r.ByProviderToolID["acme.search"] == nil || r.ByToolType["web_search"] == nil || r.ByItemType["web_search_call"] == nil ||
		r.ByEventType["response.web_search_call.completed"] == nil {
		t.Fatalf("registry = %+v", r)
	}
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should register tool, item, and event capabilities independently
func TestTSPortOpenResponsesRegistersCapabilitiesIndependently(t *testing.T) {
	tool := tpeExtension(func(e *Extension) { e.ItemTypes = nil; e.DecodeItem = nil })
	item := Extension{ID: "acme.receipts", ItemTypes: []string{"acme:receipt"}, DecodeItem: tpeDecodeItem}
	event := Extension{ID: "acme.progress", EventTypes: []string{"acme:progress_delta"}, DecodeEvent: tpeDecodeEvent}
	r, err := NewExtensionRegistry([]Extension{tool, item, event})
	if err != nil {
		t.Fatal(err)
	}
	if r.ByProviderToolID["acme.search"] == nil || r.ByItemType["acme:receipt"] == nil || r.ByEventType["acme:progress_delta"] == nil {
		t.Fatalf("registry = %+v", r)
	}
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should reject incomplete capabilities
func TestTSPortOpenResponsesRejectsIncompleteCapabilities(t *testing.T) {
	tpeRejects(t, "must provide toolType and encodeTool together", Extension{ID: "acme.search", ToolType: "acme:search"})
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should reject wire types outside the provider-tool namespace
func TestTSPortOpenResponsesRejectsForeignNamespace(t *testing.T) {
	tpeRejects(t, "Extension wire types must use the acme: namespace.", tpeExtension(func(e *Extension) { e.ToolType = "other:search" }))
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should reject bare wire types in namespaced fields
func TestTSPortOpenResponsesRejectsBareTypeInNamespacedField(t *testing.T) {
	tpeRejects(t, "Extension wire types must use the acme: namespace.", tpeExtension(func(e *Extension) { e.ToolType = "web_search" }))
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should reject namespaced wire types in bare fields
func TestTSPortOpenResponsesRejectsNamespacedTypeInBareField(t *testing.T) {
	tpeRejects(t, "Bare extension wire types must be non-empty and must not contain a colon.",
		Extension{ID: "acme.search", AllowBareTypes: true, BareToolType: "acme:web_search", EncodeTool: tpeEncode})
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should require an explicit bare type opt-in
func TestTSPortOpenResponsesRequiresBareOptIn(t *testing.T) {
	const want = "must set allowBareTypes to true exactly when registering bare types"
	tpeRejects(t, want, Extension{ID: "acme.search", BareToolType: "web_search", EncodeTool: tpeEncode})
	tpeRejects(t, want, Extension{ID: "acme.search", AllowBareTypes: true, ToolType: "acme:search", EncodeTool: tpeEncode})
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should reject core wire types in bare fields
func TestTSPortOpenResponsesRejectsCoreBareTypes(t *testing.T) {
	tpeRejects(t, "cannot register core bareToolType value function",
		Extension{ID: "acme.search", AllowBareTypes: true, BareToolType: "function", EncodeTool: tpeEncode})
	tpeRejects(t, "cannot register core bareItemTypes value function_call",
		Extension{ID: "acme.search", AllowBareTypes: true, BareItemTypes: []string{"function_call"}, DecodeItem: tpeDecodeItem})
	tpeRejects(t, "cannot register core bareEventTypes value response.output_text.delta",
		Extension{ID: "acme.search", AllowBareTypes: true, BareEventTypes: []string{"response.output_text.delta"}, DecodeEvent: tpeDecodeEvent})
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should reject ambiguous tool type registration
func TestTSPortOpenResponsesRejectsAmbiguousToolType(t *testing.T) {
	tpeRejects(t, "cannot provide toolType and bareToolType together",
		tpeExtension(func(e *Extension) { e.AllowBareTypes = true; e.BareToolType = "web_search" }))
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should reject duplicate item registrations
func TestTSPortOpenResponsesRejectsDuplicateItems(t *testing.T) {
	tpeRejects(t, "item type acme:search_call because it is already registered by acme.search",
		tpeExtension(nil), tpeExtension(func(e *Extension) { e.ID = "acme.other_search"; e.ToolType = "acme:other_search" }))
}

// TS: packages/open-responses/src/open-responses-extension.test.ts :: createOpenResponsesExtensionRegistry > should reject duplicate bare registrations
func TestTSPortOpenResponsesRejectsDuplicateBareItems(t *testing.T) {
	tpeRejects(t, "item type web_search_call because it is already registered by acme.search",
		Extension{ID: "acme.search", AllowBareTypes: true, BareItemTypes: []string{"web_search_call"}, DecodeItem: tpeDecodeItem},
		Extension{ID: "other.search", AllowBareTypes: true, BareItemTypes: []string{"web_search_call"}, DecodeItem: tpeDecodeItem})
}
