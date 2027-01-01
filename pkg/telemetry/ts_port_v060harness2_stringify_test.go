package telemetry

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var stringifyPNG = []byte{0x89, 0x50, 0x4e, 0x47, 0xff, 0xff}

// sameJSON compares two JSON texts by value. The TS tests spell the keys of a
// file part in the order of their own inputs; Go serialises the order TS's
// prompt conversion produces (type, mediaType, filename, data,
// providerOptions), so key order is not compared.
func sameJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w interface{}
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("got is not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func stringifyMessages(t *testing.T, msgs []types.Message) string {
	t.Helper()
	got, ok := legacyPromptMessagesJSON("", nil, msgs)
	if !ok {
		t.Fatal("no prompt")
	}
	return got
}

// TS: packages/otel/src/stringify-for-telemetry.test.ts :: stringifyForTelemetry > should stringify a prompt with text parts
func TestTSPortStringifyTextParts(t *testing.T) {
	got, ok := legacyPromptMessagesJSON("", []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "You are a helpful assistant."}}}},
		[]types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello!"}}}})
	if !ok {
		t.Fatal("no prompt")
	}
	if want := `[{"role":"system","content":"You are a helpful assistant."},{"role":"user","content":[{"type":"text","text":"Hello!"}]}]`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TS: packages/otel/src/stringify-for-telemetry.test.ts :: stringifyForTelemetry > should convert Uint8Array images to base64 strings
func TestTSPortStringifyBytesToBase64(t *testing.T) {
	got := stringifyMessages(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{internalDataFile(nil)}}})
	sameJSON(t, got, `[{"role":"user","content":[{"type":"file","data":"iVBOR///","mediaType":"image/png"}]}]`)
}

// TS: packages/otel/src/stringify-for-telemetry.test.ts :: stringifyForTelemetry > should preserve the file name and provider options
func TestTSPortStringifyKeepsFilenameAndProviderOptions(t *testing.T) {
	file := internalDataFile(func(f *types.FileContent) {
		f.Filename = "image.png"
		f.ProviderOptions = map[string]interface{}{"anthropic": map[string]interface{}{"key": "value"}}
	})
	got := stringifyMessages(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{file}}})
	sameJSON(t, got, `[{"role":"user","content":[{"type":"file","filename":"image.png","data":"iVBOR///","mediaType":"image/png","providerOptions":{"anthropic":{"key":"value"}}}]}]`)
}

// TS: packages/otel/src/stringify-for-telemetry.test.ts :: stringifyForTelemetry > should keep URL images as is
func TestTSPortStringifyKeepsURLImages(t *testing.T) {
	got := stringifyMessages(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "Check this image:"}, internalURLFile("https://example.com/image.jpg", "image/jpeg")}}})
	sameJSON(t, got, `[{"role":"user","content":[{"type":"text","text":"Check this image:"},{"type":"file","data":"https://example.com/image.jpg","mediaType":"image/jpeg"}]}]`)
}

// TS: packages/otel/src/stringify-for-telemetry.test.ts :: stringifyForTelemetry > should handle a mixed prompt with various content types
func TestTSPortStringifyMixedPrompt(t *testing.T) {
	got, ok := legacyPromptMessagesJSON("", []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "You are a helpful assistant."}}}},
		[]types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{internalDataFile(nil), internalURLFile("https://example.com/image.jpg", "image/jpeg")}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "I see the images!"}}},
		})
	if !ok {
		t.Fatal("no prompt")
	}
	sameJSON(t, got, `[{"role":"system","content":"You are a helpful assistant."},{"role":"user","content":[{"type":"file","data":"iVBOR///","mediaType":"image/png"},{"type":"file","data":"https://example.com/image.jpg","mediaType":"image/jpeg"}]},{"role":"assistant","content":[{"type":"text","text":"I see the images!"}]}]`)
}

func internalDataFile(extra func(*types.FileContent)) types.FileContent {
	f := types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, Data: stringifyPNG}, Data: stringifyPNG, MediaType: "image/png", MimeType: "image/png"}
	if extra != nil {
		extra(&f)
	}
	return f
}

func internalURLFile(url, mediaType string) types.FileContent {
	return types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}, URL: url, MediaType: mediaType, MimeType: mediaType}
}
