package claudecode

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// TS makes the mocked channel's send throw and asserts that doPromptTurn
// rejects with that error, that no timer is left (vi.getTimerCount() === 0, a
// JS fake-timer count) and that every channel listener set is empty. Go: the
// channel treats a failed write as a dropped connection and resends after a
// reconnect, so the send error of the product is the closed channel: the real
// session over a closed channel returns "channel is closed" from DoPromptTurn,
// and afterwards the startup deadline never fires (no abort frame is written
// after more than its 100 ms) and no close handler is left registered. The
// per-type listener sets of the channel are not observable from the package, so
// "every listener set is empty" is not asserted here.
// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > bridge WebSocket startup > cleans up a turn whose initial start cannot be sent
func TestTSCCCleansUpTurnWhoseInitialStartCannotBeSent(t *testing.T) {
	mb := bridgetest.NewMemBridge()
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ch.Close)
	s := newSession(sessionOptions{sessionID: "s1", channel: ch, turnStartTimeout: 100 * time.Millisecond, sandboxHomeDir: "/home/user", sandbox: bridgetest.NewSandbox()})
	ch.Close()
	for deadline := time.Now().Add(2 * time.Second); !ch.IsClosed(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("channel did not close")
		}
	}
	baseline := ch.CloseHandlerCount()
	control, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
		Prompt: harness.TextPrompt("Hello"),
		Emit:   func(harness.StreamPart) {},
	})
	if err == nil || !strings.Contains(err.Error(), "channel is closed") || control != nil {
		t.Fatalf("DoPromptTurn = (%v, %v), want no control and the closed-channel error", control, err)
	}
	time.Sleep(250 * time.Millisecond) // past the 100 ms startup deadline (TS advances 200 ms)
	if n := mb.SentCount("abort"); n != 0 {
		t.Fatalf("%d abort frames written after the failed start, want none (the deadline must be cleared)", n)
	}
	if got := ch.CloseHandlerCount(); got != baseline {
		t.Fatalf("close handlers = %d, want the %d left after the failed start", got, baseline)
	}
}
