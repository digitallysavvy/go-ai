package bridge

import (
	"testing"
)

// TS `reason: input.reason` keeps "" on the tool-approval-response frame; the
// decoder marks a present empty reason as given.
func TestR100integToolApprovalResponseCommandEmptyReason(t *testing.T) {
	for _, tc := range []struct {
		cmd  ToolApprovalResponseCommand
		want string
	}{
		{ToolApprovalResponseCommand{ApprovalID: "a", Approved: true, ReasonSet: true}, `{"type":"tool-approval-response","approvalId":"a","approved":true,"reason":""}`},
		{ToolApprovalResponseCommand{ApprovalID: "a", Approved: true}, `{"type":"tool-approval-response","approvalId":"a","approved":true}`},
		{ToolApprovalResponseCommand{ApprovalID: "a", Reason: "no"}, `{"type":"tool-approval-response","approvalId":"a","approved":false,"reason":"no"}`},
	} {
		b, err := MarshalInbound(tc.cmd)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != tc.want {
			t.Fatalf("frame = %s, want %s", b, tc.want)
		}
		got, err := DecodeInbound(b)
		if err != nil {
			t.Fatal(err)
		}
		if *got.(*ToolApprovalResponseCommand) != tc.cmd {
			t.Fatalf("decoded = %+v, want %+v", got, tc.cmd)
		}
	}
}
