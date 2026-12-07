package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// r100stream3Issues returns the text after "Error message: " of the
// validation error for messages, and fails when validation succeeds.
func r100stream3Issues(t *testing.T, messages string) string {
	t.Helper()
	_, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: json.RawMessage(messages)})
	if err == nil {
		t.Fatalf("validation succeeded for %.80s", messages)
	}
	_, issues, ok := strings.Cut(err.Error(), "Error message: ")
	if !ok {
		t.Fatalf("no issue list in %q", err.Error())
	}
	return issues
}

func r100stream3Repeat(n int, elem string) string {
	return "[" + strings.TrimSuffix(strings.Repeat(elem+",", n), ",") + "]"
}

// TS validate-ui-messages.test.ts 'should stop accumulating structural errors
// across invalid %s': exactly one issue, at the first invalid element. The
// port_stream_test.go twin accepted any message that starts with "Type
// validation failed", so it never checked the path or the issue count.
func TestR100stream3ValidateUIMessagesStructuralErrorsStopAtOneIssue(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, messages, path string }{
		{"parts", `[{"id":"1","role":"user","parts":` + r100stream3Repeat(100, `{}`) + `}]`, "[0].parts[0].type: "},
		{"messages", r100stream3Repeat(100, `{"id":"1","role":"user","parts":[{}]}`), "[0].parts[0].type: "},
		{"steering parts", `[{"id":"1","role":"assistant","parts":[{"type":"steering-message","id":"2","parts":` + r100stream3Repeat(100, `{}`) + `}]}]`, "[0].parts[0].parts[0].type: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			issues := r100stream3Issues(t, tc.messages)
			if !strings.HasPrefix(issues, tc.path) {
				t.Fatalf("issues %.200q, want first issue at %s", issues, tc.path)
			}
			if strings.Contains(issues, "\n") || strings.Contains(issues, "[1].") || strings.Contains(issues, "parts[1]") {
				t.Fatalf("issues %.300q, want exactly one issue", issues)
			}
		})
	}
}

// TS validate-ui-messages.test.ts 'should reject provider metadata that is %s'
// and 'should reject tool metadata that is not an object': one invalid_type
// issue whose path ends at the malformed field (zod: "expected record,
// received <type>").
func TestR100stream3ValidateUIMessagesMetadataIssuePaths(t *testing.T) {
	t.Parallel()
	const rec = ": Invalid input: expected record, received "
	cases := []struct{ name, part, want string }{
		{"array provider metadata", `{"type":"text","text":"Hello","providerMetadata":[]}`, "[0].parts[0].providerMetadata" + rec + "array"},
		{"provider without an object", `{"type":"text","text":"Hello","providerMetadata":{"provider":"value"}}`, "[0].parts[0].providerMetadata.provider" + rec + "string"},
		{"null provider", `{"type":"text","text":"Hello","providerMetadata":{"provider":null}}`, "[0].parts[0].providerMetadata.provider" + rec + "null"},
		{"tool metadata array", `{"type":"dynamic-tool","toolName":"foo","toolCallId":"1","state":"input-available","input":{},"toolMetadata":["value"]}`, "[0].parts[0].toolMetadata" + rec + "array"},
		{"call provider metadata", `{"type":"tool-foo","toolCallId":"1","state":"input-available","input":{},"callProviderMetadata":"x"}`, "[0].parts[0].callProviderMetadata" + rec + "string"},
		{"result provider metadata", `{"type":"tool-foo","toolCallId":"1","state":"output-available","input":{},"output":1,"resultProviderMetadata":{"p":1}}`, "[0].parts[0].resultProviderMetadata.p" + rec + "number"},
		{"file provider metadata", `{"type":"file","mediaType":"a/b","url":"u","providerMetadata":[]}`, "[0].parts[0].providerMetadata" + rec + "array"},
		{"citation source provider metadata", `{"type":"text","text":"x","citations":[{"source":{"type":"source","sourceType":"url","id":"1","url":"u","providerMetadata":{"p":"v"}}}]}`, "[0].parts[0].citations[0].source.providerMetadata.p" + rec + "string"},
		{"steering part provider metadata", `{"type":"steering-message","id":"s","parts":[{"type":"text","text":"a"},{"type":"text","text":"b","providerMetadata":[]}]}`, "[0].parts[0].parts[1].providerMetadata" + rec + "array"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			issues := r100stream3Issues(t, `[{"id":"1","role":"assistant","parts":[`+tc.part+`]}]`)
			if issues != tc.want {
				t.Fatalf("issues %q, want %q", issues, tc.want)
			}
		})
	}
}
