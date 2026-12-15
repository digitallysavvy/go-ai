package harness

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of TS normalize-harness-tool-model-output.test.ts. Fixtures: the PNG
// signature bytes and their base64 as in TS. Go idiom: TS accepts the inline
// data as a base64 string, Uint8Array or ArrayBuffer; Go has []byte for all
// three, and a base64 string arrives as FileData.DataString.

var (
	tsNormBytes  = []byte{137, 80, 78, 71}
	tsNormBase64 = "iVBORw=="
)

func tsNormContent(blocks ...types.ToolResultContentBlock) types.ToolResultOutput {
	return types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: blocks}
}

// TS: packages/harness/src/utils/normalize-harness-tool-model-output.test.ts :: normalizeHarnessToolModelOutput > normalizes inline data %s
func TestTSNormalizeHarnessToolModelOutputNormalizesInlineData(t *testing.T) {
	opts := map[string]interface{}{"test": map[string]interface{}{"detail": "high"}}
	for _, tc := range []struct {
		name string
		data types.FileData
	}{
		{"base64 string", types.FileData{Type: types.FileDataTypeData, DataString: tsNormBase64}},
		{"bytes (Uint8Array and ArrayBuffer)", types.FileData{Type: types.FileDataTypeData, Data: tsNormBytes}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := NormalizeToolModelOutput(tsNormContent(
				types.TextContentBlock{Text: "before"},
				types.FileContentBlock{FileData: tc.data, MediaType: "image", ProviderOptions: opts},
				types.TextContentBlock{Text: "after"},
			))
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Content) != 3 {
				t.Fatalf("content = %#v", out.Content)
			}
			f, ok := out.Content[1].(types.FileContentBlock)
			if !ok || f.MediaType != "image/png" || f.FileData.Type != types.FileDataTypeData ||
				!reflect.DeepEqual(f.FileData.Data, tsNormBytes) || !reflect.DeepEqual(f.ProviderOptions, opts) {
				t.Fatalf("file part = %#v", out.Content[1])
			}
			raw, err := json.Marshal(out.Content[1])
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			data, _ := got["data"].(map[string]any)
			if got["type"] != "file" || got["mediaType"] != "image/png" || data["type"] != "data" || data["data"] != tsNormBase64 {
				t.Fatalf("json = %s, want data %q", raw, tsNormBase64)
			}
			if first, _ := out.Content[0].(types.TextContentBlock); first.Text != "before" {
				t.Fatalf("first = %#v", out.Content[0])
			}
			if last, _ := out.Content[2].(types.TextContentBlock); last.Text != "after" {
				t.Fatalf("last = %#v", out.Content[2])
			}
		})
	}
}

// TS: packages/harness/src/utils/normalize-harness-tool-model-output.test.ts :: normalizeHarnessToolModelOutput > normalizes legacy %s
func TestTSNormalizeHarnessToolModelOutputNormalizesLegacy(t *testing.T) {
	for _, typ := range []string{"image-data", "file-data"} {
		t.Run(typ, func(t *testing.T) {
			var out types.ToolResultOutput
			in := `{"type":"content","value":[{"type":"` + typ + `","mediaType":"image/*","data":"` + tsNormBase64 + `"}]}`
			if err := json.Unmarshal([]byte(in), &out); err != nil {
				t.Fatal(err)
			}
			got, err := NormalizeToolModelOutput(out)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Content) != 1 {
				t.Fatalf("content = %#v", got.Content)
			}
			f, ok := got.Content[0].(types.FileContentBlock)
			if !ok || f.MediaType != "image/png" || f.FileData.Type != types.FileDataTypeData || !reflect.DeepEqual(f.FileData.Data, tsNormBytes) || f.ProviderOptions != nil {
				t.Fatalf("part = %#v", got.Content[0])
			}
		})
	}
}

// TS: packages/harness/src/utils/normalize-harness-tool-model-output.test.ts :: normalizeHarnessToolModelOutput > rejects unsupported $type
func TestTSNormalizeHarnessToolModelOutputRejectsUnsupported(t *testing.T) {
	for _, tc := range []struct {
		name string
		part types.ToolResultContentBlock
		json string
	}{
		{name: "image-url", json: `{"type":"image-url","url":"https://example.com/image.png"}`},
		{name: "image-file-id", json: `{"type":"image-file-id","fileId":"image-id"}`},
		{name: "file url", part: types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/image.png"}, MediaType: "image/png"}},
		{name: "file reference", part: types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"test": "image-id"}}, MediaType: "image/png"}},
		{name: "file audio", part: types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, DataString: tsNormBase64}, MediaType: "audio/wav"}},
		{name: "file image with undetectable data", part: types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "AAAA"}, MediaType: "image"}},
		{name: "custom", part: types.CustomContentBlock{ProviderOptions: map[string]interface{}{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := tsNormContent(tc.part)
			if tc.json != "" {
				if err := json.Unmarshal([]byte(`{"type":"content","value":[`+tc.json+`]}`), &out); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := NormalizeToolModelOutput(out); !IsCapabilityUnsupportedError(err) {
				t.Fatalf("err = %v, want a capability-unsupported error", err)
			}
		})
	}
}

// TS: packages/harness/src/utils/normalize-harness-tool-model-output.test.ts :: normalizeHarnessToolModelOutput > does not mutate the callback output
func TestTSNormalizeHarnessToolModelOutputDoesNotMutateCallbackOutput(t *testing.T) {
	part := types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: tsNormBytes}, MediaType: "image"}
	in := tsNormContent(part)
	if _, err := NormalizeToolModelOutput(in); err != nil {
		t.Fatal(err)
	}
	got, ok := in.Content[0].(types.FileContentBlock)
	if !ok || got.MediaType != "image" || got.FileData.Type != types.FileDataTypeData || !reflect.DeepEqual(got.FileData.Data, tsNormBytes) || !reflect.DeepEqual(got, part) {
		t.Fatalf("input mutated: %#v", in.Content[0])
	}
}
