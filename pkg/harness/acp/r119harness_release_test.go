package acp

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// Contract (round 119): once a turn's control is released by a cancellation, no
// part reaches the caller's Emit; parts reach Emit one at a time and in order
// (the block-closing part of the release comes after the part that was in
// flight); Done closes only after the last Emit returned; an Emit may call the
// cancel function, DoDestroy or the channel's Close from inside itself.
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
				close(entered)
				switch reenter {
				case "cancel":
					cancel()
				case "destroy":
					_ = s.DoDestroy(context.Background())
				case "channel-close":
					ch.Close()
				}
				<-gate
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
	<-entered
	if reenter == "none" {
		cancel()
	}
	if reenter == "none" || reenter == "cancel" {
		<-released // the abort is out: the release is next, and queues behind the Emit in flight
	}
	for i := 0; i < 50; i++ { // let a release that does not wait for the Emit in flight show itself
		runtime.Gosched()
	}
	for i := 0; i < laterFrames; i++ {
		go mb.Emit(map[string]any{"type": "text-delta", "id": "m", "delta": "later"})
	}
	close(gate)
	<-c.Done()
	mu.Lock()
	doneClosed = true
	got := fmt.Sprint(log)
	n := inFlight
	mu.Unlock()
	if n != 0 {
		t.Errorf("Done closed while %d Emit(s) were in flight", n)
	}
	if !r119acpLogOK(log, laterFrames) {
		t.Errorf("delivery log %s", got)
	}
	_ = s.DoDestroy(context.Background())
}

// r119acpLogOK: start, the held delta, then any number (<= later) of later
// deltas that were queued before the release, then exactly one block end;
// nothing else, nothing after the block end.
func r119acpLogOK(log []string, later int) bool {
	if len(log) < 3 || log[0] != "text-start" || log[1] != "text-delta" || log[len(log)-1] != "text-end" {
		return false
	}
	mid := log[2 : len(log)-1]
	if len(mid) > later {
		return false
	}
	for _, m := range mid {
		if m != "text-delta" {
			return false
		}
	}
	return true
}
