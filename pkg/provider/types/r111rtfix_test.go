package types

import (
	"encoding/json"
	"reflect"
	"testing"
)

// r111rtfix CR-5: the approval response writes toolCall as ToolCallContent
// (toolCallId, input); the decoder must read that shape back.
func TestR111rtfixToolApprovalResponseKeepsToolCall(t *testing.T) {
	in := `{"type":"tool-approval-response","approvalId":"a","toolCall":{"type":"tool-call","toolCallId":"tc1","toolName":"n","input":{"x":1}},"approved":true,"providerExecuted":false}`
	var got ToolApprovalResponseContent
	if err := json.Unmarshal([]byte(in), &got); err != nil {
		t.Fatal(err)
	}
	if got.ToolCall.ID != "tc1" || got.ToolCall.ToolName != "n" || !reflect.DeepEqual(got.ToolCall.Arguments, map[string]interface{}{"x": float64(1)}) {
		t.Fatalf("tool call lost: %+v", got.ToolCall)
	}
	if got.ToolCallID != "tc1" || !got.ProviderExecutedSet {
		t.Fatalf("ToolCallID %q ProviderExecutedSet %v", got.ToolCallID, got.ProviderExecutedSet)
	}
	out, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Fatalf("re-marshal differs:\n%s\n%s", out, in)
	}
}

// r111rtfix CR-2 / CR-3: a message with every part kind decodes from its own
// marshaled form and marshals to the same bytes.
func TestR111rtfixMessageRoundTripAllParts(t *testing.T) {
	m := *r111rtfixMessage()
	b1, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var back Message
	if err := json.Unmarshal(b1, &back); err != nil {
		t.Fatalf("decode own output: %v\n%s", err, b1)
	}
	if len(back.Content) != len(m.Content) {
		t.Fatalf("parts %d, want %d", len(back.Content), len(m.Content))
	}
	for i := range m.Content {
		if back.Content[i].ContentType() != m.Content[i].ContentType() {
			t.Errorf("part %d type %s, want %s", i, back.Content[i].ContentType(), m.Content[i].ContentType())
		}
	}
	b2, err := json.Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	if string(b1) != string(b2) {
		t.Fatalf("re-marshal differs:\n%s\n%s", b1, b2)
	}
	var s Message
	if err := json.Unmarshal([]byte(`{"role":"user","content":"plain"}`), &s); err != nil || len(s.Content) != 1 || s.Content[0].(TextContent).Text != "plain" {
		t.Fatalf("string content: %v %+v", err, s)
	}
	if err := json.Unmarshal([]byte(`{"role":"user","content":[{"type":"zzz"}]}`), &s); err == nil {
		t.Fatal("unknown part type accepted")
	}
}

func r111rtfixStable[T any](t *testing.T, name string, in T) {
	t.Helper()
	b1, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("%s: marshal: %v", name, err)
	}
	var out T
	if err := json.Unmarshal(b1, &out); err != nil {
		t.Fatalf("%s: decode own output: %v\n%s", name, err, b1)
	}
	b2, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("%s: re-marshal: %v", name, err)
	}
	if string(b1) != string(b2) {
		t.Fatalf("%s: wire changed on round trip:\n%s\n%s", name, b1, b2)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("%s: value changed on round trip:\n%#v\n%#v", name, in, out)
	}
}

// Every FileData kind in a FileContent, FileContentBlock and ReasoningFile.
func TestR111rtfixFileKindsRoundTrip(t *testing.T) {
	for _, fd := range []FileData{
		{Type: FileDataTypeData, Data: []byte("abc")},
		{Type: FileDataTypeURL, URL: "https://example.com/a.png"},
		{Type: FileDataTypeURL, URL: "https://example.com/a.png", OriginalURL: "HTTPS://Example.com/a.png"},
		{Type: FileDataTypeReference, Reference: ProviderReference{"openai": "file_1"}},
		{Type: FileDataTypeText, Text: "inline"},
	} {
		r111rtfixStable(t, "FileContent/"+string(fd.Type), FileContent{FileData: fd, MediaType: "text/plain", Filename: "a"})
	}
	// Spec-Change: v0.6.0 ruling 54, a FileContent is written as the TS
	// FilePart: the legacy duplicates (Data, MimeType, URL, Text) collapse
	// into FileData and mediaType, so the value read back is the collapsed
	// one and that value is stable.
	legacyIn := FileContent{FileData: FileData{Type: FileDataTypeData, Data: []byte("x")}, Data: []byte("x"), MimeType: "image/png", URL: "https://e.com/x", Text: "t"}
	legacyJSON, err := json.Marshal(legacyIn)
	if err != nil {
		t.Fatal(err)
	}
	var legacyOut FileContent
	if err := json.Unmarshal(legacyJSON, &legacyOut); err != nil {
		t.Fatal(err)
	}
	if want := (FileContent{FileData: FileData{Type: FileDataTypeData, Data: []byte("x")}, MediaType: "image/png"}); !reflect.DeepEqual(legacyOut, want) {
		t.Errorf("FileContent legacy: read back %#v, want %#v", legacyOut, want)
	}
	r111rtfixStable(t, "FileContent legacy", legacyOut)
	r111rtfixStable(t, "FileContentBlock/data", FileContentBlock{FileData: FileData{Type: FileDataTypeData, Data: []byte("abc")}, Data: []byte("abc"), MediaType: "image/png", Filename: "f"})
	r111rtfixStable(t, "FileContentBlock/url", FileContentBlock{FileData: FileData{Type: FileDataTypeURL, URL: "https://e.com/x"}, URL: "https://e.com/x", MediaType: "image/png"})
	r111rtfixStable(t, "FileContentBlock/reference", FileContentBlock{FileData: FileData{Type: FileDataTypeReference, Reference: ProviderReference{"openai": "f1"}}, Reference: "f1", MediaType: "image/png"})
	r111rtfixStable(t, "FileContentBlock/text", FileContentBlock{FileData: FileData{Type: FileDataTypeText, Text: "t"}, Text: "t", MediaType: "text/plain"})
	r111rtfixStable(t, "ImageContentBlock", ImageContentBlock{Data: []byte("img"), MediaType: "image/png", ProviderOptions: map[string]interface{}{"o": "x"}})
}

// Every ToolResultOutput kind, and every block kind inside a content output.
func TestR111rtfixToolResultOutputKindsRoundTrip(t *testing.T) {
	po := map[string]interface{}{"o": "x"}
	for name, o := range map[string]ToolResultOutput{
		"text":            {Type: ToolResultOutputText, Value: "ok", ProviderOptions: po},
		"json":            {Type: ToolResultOutputJSON, Value: map[string]interface{}{"a": []interface{}{1.0, "b"}}},
		"error-text":      {Type: ToolResultOutputErrorText, Value: "bad"},
		"error-json":      {Type: ToolResultOutputErrorJSON, Value: map[string]interface{}{"code": 5.0}},
		"error":           {Type: ToolResultOutputError, Value: "bad"},
		"denied":          {Type: ToolResultOutputExecutionDenied},
		"denied reason":   {Type: ToolResultOutputExecutionDenied, Reason: "no"},
		"denied empty":    {Type: ToolResultOutputExecutionDenied, ReasonSet: true},
		"content":         {Type: ToolResultOutputContent, Content: outputBlocks()},
		"content empty":   {Type: ToolResultOutputContent, Content: []ToolResultContentBlock{}},
		"content text":    {Type: ToolResultOutputContent, Content: []ToolResultContentBlock{TextContentBlock{Text: "t"}}},
		"content custom":  {Type: ToolResultOutputContent, Content: []ToolResultContentBlock{CustomContentBlock{ProviderOptions: po}}},
		"content unknown": {Type: ToolResultOutputContent, Content: []ToolResultContentBlock{RawToolResultContentBlock{Type: "x", Fields: map[string]json.RawMessage{"type": json.RawMessage(`"x"`)}}}},
	} {
		r111rtfixStable(t, name, o)
	}
	// An image block is written as the tagged file shape and read back as a
	// file block: the wire is stable and the bytes survive.
	in := ToolResultOutput{Type: ToolResultOutputContent, Content: []ToolResultContentBlock{ImageContentBlock{Data: []byte("img"), MediaType: "image/png"}}}
	b, _ := json.Marshal(in)
	var out ToolResultOutput
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	fb, ok := out.Content[0].(FileContentBlock)
	if !ok || string(fb.Data) != "img" || fb.MediaType != "image/png" {
		t.Fatalf("image block decoded as %#v", out.Content[0])
	}
}

// r111rtfixMessage holds one content part of every kind.
func r111rtfixMessage() *Message {
	isErr := true
	m := &Message{Role: RoleAssistant, Name: "n", ProviderOptions: map[string]interface{}{"p": map[string]interface{}{"k": "v"}}, Content: []ContentPart{
		TextContent{Text: "hi", ProviderOptions: map[string]interface{}{"o": "x"}},
		ReasoningContent{Text: "r", Signature: "sig"},
		ImageContent{Image: []byte("img"), MimeType: "image/png"},
		FileContent{FileData: FileData{Type: FileDataTypeData, Data: []byte("abc")}, MediaType: "text/plain", Filename: "a.txt"},
		SourceContent{SourceType: "url", ID: "s1", URL: "https://example.com"},
		ReasoningFileContent{MediaType: "image/png", FileData: FileData{Type: FileDataTypeData, Data: []byte("zz")}},
		ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": "b"}},
		ToolCallContent{ToolCallID: "c2", ToolName: "t", Input: "[1,2]"},
		CustomContent{Kind: "k"},
		ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &ToolResultOutput{Type: "text", Value: "ok"}, IsError: &isErr},
		ToolErrorContent{ToolCallID: "c1", ToolName: "t", Error: "boom"},
		ToolApprovalRequestContent{ApprovalID: "a1", ToolCall: ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": "b"}}},
		ToolApprovalResponseContent{ApprovalID: "a1", Approved: true, ToolCall: ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": "b"}}},
	}}
	return m
}
