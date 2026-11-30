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
	isErr := true
	m := Message{Role: RoleAssistant, Name: "n", ProviderOptions: map[string]interface{}{"p": map[string]interface{}{"k": "v"}}, Content: []ContentPart{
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
