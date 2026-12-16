package google

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// Ports of packages/google/src/convert-to-google-messages.test.ts cases that
// no Go test cites. The converter is prompt.ConvertToGoogleMessages; the tests
// live in the google package because the providerutils tree is not part of
// this area. Parts are compared as JSON (Go maps marshal with sorted keys; TS
// toEqual ignores key order).

func convPartsJSON(t *testing.T, msgs []types.Message, opts prompt.GoogleMessagesOptions) (string, []map[string]interface{}) {
	t.Helper()
	out, err := prompt.ConvertToGoogleMessages(msgs, opts)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(out.Contents)
	return string(b), out.Contents
}

// TS: packages/google/src/convert-to-google-messages.test.ts :: thought signatures > preserves standalone empty text and reasoning signatures from %s
func TestTSPortConvertGoogleMessagesEmptySignatures(t *testing.T) {
	for _, ns := range []string{"google", "vertex", "googleVertex"} {
		t.Run(ns, func(t *testing.T) {
			got, _ := convPartsJSON(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.TextContent{Text: "", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"thoughtSignature": "text-signature"}}},
				types.ReasoningContent{Text: "", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"thoughtSignature": "reasoning-signature"}}},
			}}}, prompt.GoogleMessagesOptions{ProviderOptionsNames: []string{"googleVertex", "vertex"}})
			want := `[{"parts":[{"text":"","thoughtSignature":"text-signature"},{"text":"","thought":true,"thoughtSignature":"reasoning-signature"}],"role":"model"}]`
			if !jsonEqStr(t, got, want) {
				t.Fatalf("contents = %s", got)
			}
		})
	}
}

func jsonEqStr(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y interface{}
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		t.Fatalf("bad JSON: %s / %s", a, b)
	}
	return jsonEq(x, y)
}

func videoURLMessage(ns string, meta interface{}) []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{
		FileData:  types.FileData{Type: types.FileDataTypeURL, URL: "https://storage.googleapis.com/bucket/video.mp4"},
		MediaType: "video/mp4", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"videoMetadata": meta}},
	}}}}
}

// TS: packages/google/src/convert-to-google-messages.test.ts :: user messages > videoMetadata > should resolve $namespace metadata with $providerOptionsNames
func TestTSPortConvertGoogleMessagesVideoMetadataNamespaces(t *testing.T) {
	for _, tc := range []struct {
		names []string
		ns    string
	}{
		{[]string{"google"}, "google"},
		{[]string{"googleVertex", "vertex"}, "googleVertex"},
		{[]string{"googleVertex", "vertex"}, "vertex"},
		{[]string{"googleVertex", "vertex"}, "google"},
		{[]string{"google"}, "googleVertex"},
		{[]string{"google"}, "vertex"},
	} {
		t.Run(strings.Join(tc.names, "+")+"/"+tc.ns, func(t *testing.T) {
			got, _ := convPartsJSON(t, videoURLMessage(tc.ns, map[string]interface{}{"fps": 2}), prompt.GoogleMessagesOptions{ProviderOptionsNames: tc.names})
			want := `[{"role":"user","parts":[{"fileData":{"mimeType":"video/mp4","fileUri":"https://storage.googleapis.com/bucket/video.mp4"},"videoMetadata":{"fps":2}}]}]`
			if !jsonEqStr(t, got, want) {
				t.Fatalf("contents = %s", got)
			}
		})
	}
}

// TS: packages/google/src/convert-to-google-messages.test.ts :: user messages > videoMetadata > should prefer the configured namespace $providerOptionsNames
func TestTSPortConvertGoogleMessagesVideoMetadataPreference(t *testing.T) {
	for _, tc := range []struct {
		names []string
		fps   int
	}{{[]string{"google"}, 1}, {[]string{"googleVertex", "vertex"}, 2}, {[]string{"vertex"}, 3}} {
		t.Run(strings.Join(tc.names, "+"), func(t *testing.T) {
			msgs := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{
				FileData:  types.FileData{Type: types.FileDataTypeURL, URL: "https://storage.googleapis.com/bucket/video.mp4"},
				MediaType: "video/mp4", ProviderOptions: map[string]interface{}{
					"google":       map[string]interface{}{"videoMetadata": map[string]interface{}{"fps": 1}},
					"googleVertex": map[string]interface{}{"videoMetadata": map[string]interface{}{"fps": 2}},
					"vertex":       map[string]interface{}{"videoMetadata": map[string]interface{}{"fps": 3}},
				}}}}}
			got, contents := convPartsJSON(t, msgs, prompt.GoogleMessagesOptions{ProviderOptionsNames: tc.names})
			part := contents[0]["parts"].([]map[string]interface{})[0]
			b, _ := json.Marshal(part)
			want, _ := json.Marshal(map[string]interface{}{
				"fileData":      map[string]interface{}{"mimeType": "video/mp4", "fileUri": "https://storage.googleapis.com/bucket/video.mp4"},
				"videoMetadata": map[string]interface{}{"fps": tc.fps}})
			if string(b) != string(want) {
				t.Fatalf("part = %s (contents %s), want %s", b, got, want)
			}
		})
	}
}

// TS passes undefined, {} and { google: { videoMetadata: null } }; a nil map is Go's undefined.
// TS: packages/google/src/convert-to-google-messages.test.ts :: user messages > videoMetadata > should omit videoMetadata when it is not provided (%j)
func TestTSPortConvertGoogleMessagesOmitsAbsentVideoMetadata(t *testing.T) {
	for name, po := range map[string]map[string]interface{}{
		"undefined": nil,
		"empty":     {},
		"null":      {"google": map[string]interface{}{"videoMetadata": nil}},
	} {
		t.Run(name, func(t *testing.T) {
			got, _ := convPartsJSON(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{
				Data: []byte{0, 1, 2, 3}, MediaType: "video/mp4", ProviderOptions: po}}}}, prompt.GoogleMessagesOptions{})
			want := `[{"role":"user","parts":[{"inlineData":{"mimeType":"video/mp4","data":"AAECAw=="}}]}]`
			if !jsonEqStr(t, got, want) {
				t.Fatalf("contents = %s", got)
			}
		})
	}
}

// TS: packages/google/src/convert-to-google-messages.test.ts :: tool messages > should preserve the status of tool output $output
func TestTSPortConvertGoogleMessagesToolOutputStatus(t *testing.T) {
	for _, tc := range []struct {
		name     string
		output   *types.ToolResultOutput
		response string
	}{
		{"text", &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "deployed"}, `{"content":"deployed"}`},
		{"json", &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"version": "1.0"}}, `{"content":{"version":"1.0"}}`},
		{"error-text", &types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: "migration failed"}, `{"error":"migration failed"}`},
		{"error-json", &types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: map[string]interface{}{"code": "E_MIGRATION"}}, `{"error":{"code":"E_MIGRATION"}}`},
		{"error-json $ref", &types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: map[string]interface{}{"$ref": "#/$defs/Error"}}, `{"error":"{\"$ref\":\"#/$defs/Error\"}"}`},
		{"execution-denied reason", &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "User declined.", ReasonSet: true}, `{"error":"User declined."}`},
		{"execution-denied", &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied}, `{"error":"Tool call execution denied."}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := convPartsJSON(t, []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
				types.ToolResultContent{ToolName: "deploy", ToolCallID: "call-deploy", Output: tc.output}}}}, prompt.GoogleMessagesOptions{IncludeFunctionCallIDs: true})
			var resp map[string]interface{}
			_ = json.Unmarshal([]byte(tc.response), &resp)
			resp["name"] = "deploy"
			wantB, _ := json.Marshal([]map[string]interface{}{{"role": "user", "parts": []interface{}{
				map[string]interface{}{"functionResponse": map[string]interface{}{"id": "call-deploy", "name": "deploy", "response": resp}}}}})
			if !jsonEqStr(t, got, string(wantB)) {
				t.Fatalf("contents = %s, want %s", got, wantB)
			}
		})
	}
}

// TS: packages/google/src/convert-to-google-messages.test.ts :: tool messages > should serialize JSON Schema references in function response content
func TestTSPortConvertGoogleMessagesSerializesJSONSchemaReferences(t *testing.T) {
	toolResult := map[string]interface{}{"tools": []interface{}{map[string]interface{}{
		"name": "find_records",
		"inputSchema": map[string]interface{}{
			"$defs": map[string]interface{}{"Node": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"child": map[string]interface{}{"$ref": "#/$defs/Node"}}}},
			"$ref":  "#/$defs/Node",
		}}}}
	_, contents := convPartsJSON(t, []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
		types.ToolResultContent{ToolName: "get_schema", ToolCallID: "testCallId", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: toolResult}}}}},
		prompt.GoogleMessagesOptions{IncludeFunctionCallIDs: true})
	fr := contents[0]["parts"].([]map[string]interface{})[0]["functionResponse"].(map[string]interface{})
	resp := fr["response"].(map[string]interface{})
	// TS content: JSON.stringify(toolResult) (a string, because it holds a $ref).
	content, ok := resp["content"].(string)
	if fr["id"] != "testCallId" || fr["name"] != "get_schema" || resp["name"] != "get_schema" || !ok {
		t.Fatalf("functionResponse = %v", fr)
	}
	if !jsonEqStr(t, content, tsJSON(toolResult)) {
		t.Fatalf("content = %s", content)
	}
}

func tsJSON(v interface{}) string { b, _ := json.Marshal(v); return string(b) }

// TS: packages/google/src/convert-to-google-messages.test.ts :: tool messages > issue #16072: should not serialize PDF file tool results as text on the non-Gemini-3 path
func TestTSPortConvertGoogleMessagesPDFToolResultNotText(t *testing.T) {
	_, contents := convPartsJSON(t, []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
		ToolName: "catalogSearch", ToolCallID: "testCallId",
		Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
			types.TextContentBlock{Text: "metadata"},
			types.FileContentBlock{Data: []byte("%PDF-1.4\n"), MediaType: "application/pdf"},
		}}}}}}, prompt.GoogleMessagesOptions{SupportsFunctionResponseParts: false, IncludeFunctionCallIDs: true})
	const b64 = "JVBERi0xLjQK" // base64 of "%PDF-1.4\n"
	found := false
	for _, c := range contents {
		for _, p := range c["parts"].([]map[string]interface{}) {
			if text, ok := p["text"].(string); ok && strings.Contains(text, b64) {
				t.Errorf("a text part carries the PDF base64: %q", text)
			}
			if in, ok := p["inlineData"].(map[string]interface{}); ok && in["mimeType"] == "application/pdf" && in["data"] == b64 {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("no inlineData part for the PDF in %s", tsJSON(contents))
	}
	// TS asserts the inlineData part is in contents[0].parts.
	var inFirst bool
	for _, p := range contents[0]["parts"].([]map[string]interface{}) {
		if in, ok := p["inlineData"].(map[string]interface{}); ok && in["data"] == b64 {
			inFirst = true
		}
	}
	if !inFirst {
		t.Fatalf("inlineData part not in contents[0].parts: %s", tsJSON(contents))
	}
}

// TS passes the raw tool input string as `input`; Go carries it in ToolCallContent.Input.
// TS: packages/google/src/convert-to-google-messages.test.ts :: retains malformed input or parsed null without throwing: %s
func TestTSPortConvertGoogleMessagesRetainsMalformedInput(t *testing.T) {
	for _, input := range []string{`{"city":`, "null"} {
		t.Run(input, func(t *testing.T) {
			_, contents := convPartsJSON(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "call1", ToolName: "weather", Input: input}}}}, prompt.GoogleMessagesOptions{IncludeFunctionCallIDs: true})
			fc := contents[0]["parts"].([]map[string]interface{})[0]["functionCall"].(map[string]interface{})
			args, present := fc["args"]
			if input == "null" {
				if !present || args != nil {
					t.Fatalf("args = %#v (present %v), want null", args, present)
				}
			} else if args != input {
				t.Fatalf("args = %#v, want the raw string %q", args, input)
			}
		})
	}
}
