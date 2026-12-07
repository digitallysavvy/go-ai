package types

import (
	"encoding/json"
	"testing"
)

// An unencodable ToolCall.ProviderMetadata used to be dropped from the
// encoded approval part; encoding it now reports the error.
func TestR116crprovToolCallProviderMetadataUnencodable(t *testing.T) {
	self := map[string]interface{}{}
	self["self"] = self
	call := ToolCall{ID: "c", ToolName: "f", ProviderMetadata: map[string]interface{}{"p": self}}
	if _, err := json.Marshal(ToolApprovalRequestContent{ApprovalID: "a", ToolCall: call}); err == nil {
		t.Error("request: want an encoding error")
	}
	if _, err := json.Marshal(ToolApprovalResponseContent{ApprovalID: "a", ToolCall: call}); err == nil {
		t.Error("response: want an encoding error")
	}
}
