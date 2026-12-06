package acp

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// Contract (round 119): once a turn's control is released by a cancellation, no
// part BEGINS after Done; parts reach Emit one at a time; Done closes without
// waiting for the Emit in flight (an Emit may cancel and wait for Done, as at
// a774400df); an Emit may call the cancel function, DoDestroy or the channel's
// Close from inside itself. With an Emit in flight the open block is left open.
func TestR119harnessACPReleaseWhileEmitInFlight(t *testing.T) {
	old := stopGrace
	stopGrace = 20 * time.Millisecond // a Destroy inside the Emit waits this long for the bridge: bounded, as before
	t.Cleanup(func() { stopGrace = old })
	for _, reenter := range []string{"none", "cancel", "destroy", "channel-close"} {
		for _, laterFrames := range []int{0, 1, 3} {
			t.Run(fmt.Sprintf("%s/later=%d", reenter, laterFrames), func(t *testing.T) {
				r119acpRelease(t, reenter, laterFrames)
			})
		}
	}
}

func r119acpRelease(t *testing.T, reenter string, laterFrames int) {
	mb := bridgetest.NewMemBridge()
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var log []string
	inFlight := 0
	doneClosed := false
	entered := make(chan struct{})
	gate := make(chan struct{})
	heldReturned := make(chan struct{})
	var once sync.Once
	emit := func(p harness.StreamPart) {
		mu.Lock()
		inFlight++
		if inFlight > 1 {
			log = append(log, "OVERLAP")
		}
		if doneClosed {
			log = append(log, "AFTER-DONE:"+string(p.PartType()))
		}
		log = append(log, string(p.PartType()))
		mu.Unlock()
		defer func() { mu.Lock(); inFlight--; mu.Unlock() }()
		if d, ok := p.(*harness.TextDeltaPart); ok && d.Delta == "hold" {
			once.Do(func() {
				defer close(heldReturned)
				close(entered)
				switch reenter {
				case "cancel":
					cancel()
				case "destroy":
					_ = s.DoDestroy(context.Background())
				case "channel-close":
					ch.Close()
				}
				testwait.Recv(t, gate)
			})
		}
	}
	c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("p"), Emit: emit})
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	mb.OnHostFrame(func(ft string) {
		if ft == "stop" || ft == "destroy" {
			mb.Drop(1000, "bye")
		}
		if ft == "abort" {
			select {
			case <-released:
			default:
				close(released)
			}
		}
	})
	mb.Emit(map[string]any{"type": "text-start", "id": "m"})
	go mb.Emit(map[string]any{"type": "text-delta", "id": "m", "delta": "hold"})
	testwait.Recv(t, entered)
	if reenter == "none" {
		cancel()
	}
	if reenter == "none" || reenter == "cancel" {
		testwait.Recv(t, released) // the abort is out: the release is next, and queues behind the Emit in flight
	}
	for i := 0; i < 50; i++ { // let a release that does not wait for the Emit in flight show itself
		runtime.Gosched()
	}
	for i := 0; i < laterFrames; i++ {
		go mb.Emit(map[string]any{"type": "text-delta", "id": "m", "delta": "later"})
	}
	if reenter == "destroy" || reenter == "channel-close" {
		// the channel's close event waits behind the listener the held Emit runs
		// in (as at a774400df): Done follows the Emit's return
		close(gate)
		testwait.Recv(t, c.Done())
		mu.Lock()
		doneClosed = true
		mu.Unlock()
	} else {
		testwait.Recv(t, c.Done()) // closes while the held Emit is still running
		mu.Lock()
		doneClosed = true
		mu.Unlock()
		close(gate)
	}
	testwait.Recv(t, heldReturned)
	mu.Lock()
	got := fmt.Sprint(log)
	mu.Unlock()
	if !r119acpLogOK(log, laterFrames) {
		t.Errorf("delivery log %s", got)
	}
	_ = s.DoDestroy(context.Background())
}

// r119acpLogOK: start, the held delta, then at most `later` deltas, nothing
// flagged (no overlap, nothing after Done).
func r119acpLogOK(log []string, later int) bool {
	if n := len(log); n > 0 && log[n-1] == "text-end" { // the close path closes the open block once the Emit returned
		log = log[:n-1]
	}
	if len(log) < 2 || log[0] != "text-start" || log[1] != "text-delta" || len(log) > 2+later {
		return false
	}
	for _, m := range log[2:] {
		if m != "text-delta" {
			return false
		}
	}
	return true
}
