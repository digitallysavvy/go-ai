package types

import (
	"encoding/json"
	"reflect"
	"testing"
)

// legacyToolResultCases are the 8 deprecated TS tool-result content types
// (content-part.ts outputSchema), each in its TS schema shape and key order,
// with the modern "file" item TS mapToolResultOutput converts it to at the
// provider boundary.
var legacyToolResultCases = []struct {
	name, legacy, modern string
}{
	{"file-data", `{"type":"file-data","data":"aGVsbG8=","mediaType":"text/plain","filename":"a.txt","providerOptions":{"test":{"k":"v"}}}`,
		`{"type":"file","data":{"type":"data","data":"aGVsbG8="},"mediaType":"text/plain","filename":"a.txt","providerOptions":{"test":{"k":"v"}}}`},
	{"file-data without filename", `{"type":"file-data","data":"aGVsbG8=","mediaType":"text/plain"}`,
		`{"type":"file","data":{"type":"data","data":"aGVsbG8="},"mediaType":"text/plain"}`},
	{"file-url", `{"type":"file-url","url":"https://example.com/file.pdf","mediaType":"application/pdf"}`,
		`{"type":"file","data":{"type":"url","url":"https://example.com/file.pdf"},"mediaType":"application/pdf"}`},
	{"file-url without mediaType", `{"type":"file-url","url":"https://example.com/file.pdf"}`,
		`{"type":"file","data":{"type":"url","url":"https://example.com/file.pdf"},"mediaType":"application/pdf"}`},
	{"file-url with empty mediaType", `{"type":"file-url","url":"https://example.com/file.pdf","mediaType":""}`,
		`{"type":"file","data":{"type":"url","url":"https://example.com/file.pdf"},"mediaType":""}`},
	// A record encodes in sorted key order (a Go map); TS keeps insertion
	// order, so the input is written sorted for the byte comparison.
	{"file-id record", `{"type":"file-id","fileId":{"anthropic":"file-2","openai":"file-1"}}`,
		`{"type":"file","data":{"type":"reference","reference":{"anthropic":"file-2","openai":"file-1"}},"mediaType":"application"}`},
	{"file-reference", `{"type":"file-reference","providerReference":{"openai":"file-1"},"providerOptions":{"test":{"k":"v"}}}`,
		`{"type":"file","data":{"type":"reference","reference":{"openai":"file-1"}},"mediaType":"application","providerOptions":{"test":{"k":"v"}}}`},
	{"image-data", `{"type":"image-data","data":"cG5n","mediaType":"image/png"}`,
		`{"type":"file","data":{"type":"data","data":"cG5n"},"mediaType":"image/png"}`},
	{"image-url", `{"type":"image-url","url":"https://example.com/image.png"}`,
		`{"type":"file","data":{"type":"url","url":"https://example.com/image.png"},"mediaType":"image"}`},
	{"image-file-id record", `{"type":"image-file-id","fileId":{"openai":"img-1"}}`,
		`{"type":"file","data":{"type":"reference","reference":{"openai":"img-1"}},"mediaType":"image"}`},
	{"image-file-reference", `{"type":"image-file-reference","providerReference":{"google":"img-ref"}}`,
		`{"type":"file","data":{"type":"reference","reference":{"google":"img-ref"}},"mediaType":"image"}`},
}

func legacyDecodeOutput(t *testing.T, item string) ToolResultOutput {
	t.Helper()
	var output ToolResultOutput
	if err := json.Unmarshal([]byte(`{"type":"content","value":[`+item+`]}`), &output); err != nil {
		t.Fatalf("decode %s: %v", item, err)
	}
	return output
}

func legacyJSONEqual(t *testing.T, got []byte, want string) bool {
	t.Helper()
	var g, w interface{}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %s", got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want is not JSON: %s", want)
	}
	return reflect.DeepEqual(g, w)
}

// TestLegacyToolResultContentRoundTrip: a decoded legacy item encodes as the
// item itself (TS keeps it as given), byte for byte in the TS key order, and
// the whole output round-trips.
func TestLegacyToolResultContentRoundTrip(t *testing.T) {
	for _, tc := range legacyToolResultCases {
		t.Run(tc.name, func(t *testing.T) {
			output := legacyDecodeOutput(t, tc.legacy)
			block, ok := output.Content[0].(FileContentBlock)
			if !ok || block.LegacyContentType() == "" {
				t.Fatalf("decoded block = %#v, want a legacy FileContentBlock", output.Content[0])
			}
			got, err := json.Marshal(block)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.legacy {
				t.Fatalf("encoded = %s, want %s", got, tc.legacy)
			}
			whole, err := json.Marshal(output)
			if err != nil {
				t.Fatal(err)
			}
			if want := `{"type":"content","value":[` + tc.legacy + `]}`; string(whole) != want {
				t.Fatalf("output = %s, want %s", whole, want)
			}
			// Decode again: the same block, still legacy.
			again := legacyDecodeOutput(t, string(got))
			if !reflect.DeepEqual(again.Content[0], output.Content[0]) {
				t.Fatalf("second decode = %#v, want %#v", again.Content[0], output.Content[0])
			}
		})
	}
}

// TestLegacyToolResultFileIDString: a string fileId round-trips as a string.
// Its provider form is the reference without a provider (Go keeps the "" key,
// as before; TS fills the provider id at conversion).
func TestLegacyToolResultFileIDString(t *testing.T) {
	for _, item := range []string{`{"type":"file-id","fileId":"file-123"}`, `{"type":"image-file-id","fileId":"img-123"}`} {
		output := legacyDecodeOutput(t, item)
		got, err := json.Marshal(output.Content[0])
		if err != nil || string(got) != item {
			t.Fatalf("encoded = %s (%v), want %s", got, err, item)
		}
	}
}

// TestLegacyToolResultContentProviderForm: WithoutLegacyType and
// ConvertLegacyToolResultContent give the item TS mapToolResultOutput hands to
// the provider, with no deprecation warning left, and leave the input as it
// was.
func TestLegacyToolResultContentProviderForm(t *testing.T) {
	for _, tc := range legacyToolResultCases {
		t.Run(tc.name, func(t *testing.T) {
			output := legacyDecodeOutput(t, tc.legacy)
			messages := []Message{{Role: RoleTool, Content: []ContentPart{
				ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &output},
				&ToolResultContent{ToolCallID: "c2", ToolName: "t", Output: &output},
			}}}
			converted := ConvertLegacyToolResultContent(messages)
			for i, part := range converted[0].Content {
				var out *ToolResultOutput
				switch p := part.(type) {
				case ToolResultContent:
					out = p.Output
				case *ToolResultContent:
					out = p.Output
				}
				block := out.Content[0].(FileContentBlock)
				if block.LegacyContentType() != "" {
					t.Fatalf("part %d still legacy", i)
				}
				if _, ok := block.DeprecationWarning(); ok {
					t.Fatalf("part %d still reports a deprecation", i)
				}
				got, err := json.Marshal(block)
				if err != nil {
					t.Fatal(err)
				}
				if !legacyJSONEqual(t, got, tc.modern) {
					t.Fatalf("part %d provider form = %s, want %s", i, got, tc.modern)
				}
			}
			// The caller's messages keep the legacy item.
			if b := output.Content[0].(FileContentBlock); b.LegacyContentType() == "" {
				t.Fatal("input output was changed")
			}
			if got, _ := json.Marshal(messages[0].Content[1].(*ToolResultContent).Output.Content[0]); string(got) != tc.legacy {
				t.Fatalf("input pointer part changed: %s", got)
			}
		})
	}
}

// TestConvertLegacyToolResultContentOrdinaryInput is the differential case:
// messages without a legacy item are returned unchanged (the same slice), and
// a modern "file" item encodes as before.
func TestConvertLegacyToolResultContentOrdinaryInput(t *testing.T) {
	modern := `{"type":"file","data":{"type":"url","url":"https://example.com/image.png"},"mediaType":"image/png"}`
	output := legacyDecodeOutput(t, modern)
	messages := []Message{
		{Role: RoleUser, Content: []ContentPart{TextContent{Text: "hi"}}},
		{Role: RoleTool, Content: []ContentPart{ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &output}, (*ToolResultContent)(nil)}},
		{Role: RoleTool, Content: []ContentPart{ToolResultContent{ToolCallID: "c2", ToolName: "t", Output: &ToolResultOutput{Type: ToolResultOutputText, Value: "x"}}}},
	}
	converted := ConvertLegacyToolResultContent(messages)
	if &converted[0] != &messages[0] {
		t.Fatal("messages without a legacy item were copied")
	}
	got, err := json.Marshal(output)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"type":"content","value":[` + modern + `]}`; !legacyJSONEqual(t, got, want) {
		t.Fatalf("modern output = %s, want %s", got, want)
	}
	if ConvertLegacyToolResultContent(nil) != nil {
		t.Fatal("nil messages")
	}
}

// TestConvertLegacyToolResultContentMixed: only the legacy items change; the
// others in the same output keep their identity and order.
func TestConvertLegacyToolResultContentMixed(t *testing.T) {
	var output ToolResultOutput
	if err := json.Unmarshal([]byte(`{"type":"content","value":[{"type":"text","text":"a"},{"type":"image-url","url":"https://example.com/i.png"},{"type":"custom","providerOptions":{"p":{"k":1}}}]}`), &output); err != nil {
		t.Fatal(err)
	}
	legacyPtr := output.Content[1].(FileContentBlock)
	output.Content[1] = &legacyPtr
	converted := ConvertLegacyToolResultContent([]Message{{Role: RoleAssistant, Content: []ContentPart{ToolResultContent{ToolCallID: "c", ToolName: "t", Output: &output}}}})
	got, err := json.Marshal(converted[0].Content[0].(ToolResultContent).Output)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"content","value":[{"type":"text","text":"a"},{"type":"file","data":{"type":"url","url":"https://example.com/i.png"},"mediaType":"image"},{"type":"custom","providerOptions":{"p":{"k":1}}}]}`
	if !legacyJSONEqual(t, got, want) {
		t.Fatalf("converted = %s, want %s", got, want)
	}
	if b, _ := json.Marshal(output.Content[1]); string(b) != `{"type":"image-url","url":"https://example.com/i.png"}` {
		t.Fatalf("input changed: %s", b)
	}
}
