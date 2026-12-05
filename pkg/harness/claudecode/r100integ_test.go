package claudecode

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

type r100integConn struct {
	mu     sync.Mutex
	sent   [][]byte
	closed chan struct{}
	once   sync.Once
}

func (c *r100integConn) Receive() ([]byte, error) {
	<-c.closed
	return nil, io.EOF
}

func (c *r100integConn) Send(data []byte) error {
	c.mu.Lock()
	c.sent = append(c.sent, append([]byte(nil), data...))
	c.mu.Unlock()
	return nil
}

func (c *r100integConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

// TS sends `reason: input.reason` on the tool-approval-response frame, which
// JSON.stringify keeps for "": a given empty reason (ReasonSet) is in the
// frame, an unset one is not.
func TestR100integApprovalFrameKeepsGivenEmptyReason(t *testing.T) {
	conn := &r100integConn{closed: make(chan struct{})}
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: func(context.Context) (bridge.Conn, error) { return conn, nil }})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ch.Close)
	c := &promptControl{channel: ch}
	for _, a := range []harness.ToolApprovalSubmission{
		{ApprovalID: "a1", Approved: true, Reason: "", ReasonSet: true},
		{ApprovalID: "a2", Approved: false},
		{ApprovalID: "a3", Approved: false, Reason: "no"},
	} {
		if err := c.SubmitToolApproval(context.Background(), a); err != nil {
			t.Fatal(err)
		}
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	var got []map[string]any
	for _, raw := range conn.sent {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if m["type"] == "tool-approval-response" {
			got = append(got, m)
		}
	}
	want := []map[string]any{
		{"type": "tool-approval-response", "approvalId": "a1", "approved": true, "reason": ""},
		{"type": "tool-approval-response", "approvalId": "a2", "approved": false},
		{"type": "tool-approval-response", "approvalId": "a3", "approved": false, "reason": "no"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("frames = %v, want %v", got, want)
	}
}
