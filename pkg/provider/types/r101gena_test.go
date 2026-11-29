package types

import (
	"encoding/json"
	"testing"
)

// The wire form of an approval request carries `"reason": ""` and
// `"inputSchemaInput": null` (TS keeps both own properties); decoding it
// restores the presence flags so the part marshals back to the same JSON, and
// a JSON null leaves the part as it was.
func TestR101genaToolApprovalRequestUnmarshalRestoresPresenceFlags(t *testing.T) {
	for _, tc := range []struct {
		name          string
		in            string
		wantReasonSet bool
		wantSchemaSet bool
	}{
		{"both given", `{"type":"tool-approval-request","approvalId":"a","toolCallId":"c","reason":"","inputSchemaInput":null}`, true, true},
		{"reason null", `{"type":"tool-approval-request","approvalId":"a","toolCallId":"c","reason":null}`, false, false},
		{"absent", `{"type":"tool-approval-request","approvalId":"a","toolCallId":"c"}`, false, false},
		{"values", `{"type":"tool-approval-request","approvalId":"a","toolCallId":"c","reason":"why","inputSchemaInput":{"x":1}}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var part ToolApprovalRequestContent
			if err := json.Unmarshal([]byte(tc.in), &part); err != nil {
				t.Fatal(err)
			}
			if part.ReasonSet != tc.wantReasonSet || part.InputSchemaInputSet != tc.wantSchemaSet {
				t.Fatalf("ReasonSet=%v InputSchemaInputSet=%v, want %v %v", part.ReasonSet, part.InputSchemaInputSet, tc.wantReasonSet, tc.wantSchemaSet)
			}
			out, err := json.Marshal(part)
			if err != nil {
				t.Fatal(err)
			}
			var in, back map[string]interface{}
			_ = json.Unmarshal([]byte(tc.in), &in)
			_ = json.Unmarshal(out, &back)
			for _, key := range []string{"reason", "inputSchemaInput"} {
				_, wantKey := in[key]
				_, gotKey := back[key]
				if in[key] == nil && key == "reason" {
					wantKey = false
				}
				if wantKey != gotKey {
					t.Fatalf("key %q: wire %s, remarshaled %s", key, tc.in, out)
				}
			}
		})
	}

	part := ToolApprovalRequestContent{ApprovalID: "keep", Reason: "r"}
	if err := json.Unmarshal([]byte("null"), &part); err != nil || part.ApprovalID != "keep" || part.Reason != "r" {
		t.Fatalf("null reset the part: %+v %v", part, err)
	}
	if err := json.Unmarshal([]byte(`{"toolCallId":"c"}`), &part); err != nil || part.ApprovalID != "keep" || part.ToolCallID != "c" {
		t.Fatalf("a field the JSON omits was reset: %+v %v", part, err)
	}
}
