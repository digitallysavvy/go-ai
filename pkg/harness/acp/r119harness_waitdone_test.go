package acp

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// Differential (round 119, also run against a774400df): an Emit that cancels
// the turn and then waits for the control's Done must not deadlock (the wait is
// a failure net only).
func TestR119harnessEmitCancelsThenWaitsForDoneacpACP(t *testing.T) {
	mb := bridgetest.NewMemBridge()
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ch.Close)
	s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctlCh := make(chan harness.PromptControl, 1)
	result := make(chan string, 1)
	emit := func(p harness.StreamPart) {
		if _, ok := p.(*harness.TextDeltaPart); !ok {
			return
		}
		cancel()
		pc, _ := testwait.Recv(t, ctlCh)
		select {
		case <-pc.Done():
			result <- "ok"
		case <-time.After(5 * time.Second):
			result <- "DEADLOCK: Done did not close while the Emit waited for it"
		}
	}
	pc, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("p"), Emit: emit})
	if err != nil {
		t.Fatal(err)
	}
	ctlCh <- pc
	mb.OnHostFrame(func(ft string) {
		if ft == "stop" || ft == "destroy" {
			mb.Drop(1000, "bye")
		}
	})
	go mb.Emit(map[string]any{"type": "text-delta", "id": "m", "delta": "x", "seq": 1})
	if got := <-result; got != "ok" {
		t.Fatal(got)
	}
}
