package tui

import (
	"context"
	"strings"
	"testing"
)

type r115revrestPanicReader struct{}

func (r115revrestPanicReader) ReadToolApproval(context.Context, AgentTUIToolApprovalRequest, TerminalSessionOptions) (AgentTUIToolApprovalResponse, error) {
	panic("r115 approval input boom")
}

// A renderer whose approval input panics ends the run with an error and no
// answer; it never reports an approval.
func TestR115revrestReadToolApprovalPanicIsAnError(t *testing.T) {
	resp, err := readToolApprovalRecovering(context.Background(), r115revrestPanicReader{}, AgentTUIToolApprovalRequest{}, TerminalSessionOptions{})
	if err == nil || !strings.Contains(err.Error(), "r115 approval input boom") {
		t.Fatalf("err = %v", err)
	}
	if resp != (AgentTUIToolApprovalResponse{}) {
		t.Fatalf("response = %+v, want zero", resp)
	}
}
