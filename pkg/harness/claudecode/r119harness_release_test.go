package claudecode

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// Contract (round 119): a cancellation that lands while the caller's Emit is
// running does not overlap another Emit; Done closes without waiting for the
// Emit in flight (an Emit may cancel and then wait for Done: it worked at
// a774400df); no part BEGINS after Done; parts queued behind the in-flight one
// are dropped.
func TestR119harnessReleaseClaudecodeWhileEmitInFlight(t *testing.T) {
	for _, reenter := range []bool{false, true} {
		for _, later := range []int{0, 1, 3} {
			t.Run(fmt.Sprintf("reenter=%v/later=%d", reenter, later), func(t *testing.T) {
				mb := bridgetest.NewMemBridge()
				ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
				if err := ch.Open(context.Background(), false); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(ch.Close)
				s := newSession(sessionOptions{sessionID: "s1", channel: ch})
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var mu sync.Mutex
				var log []string
				inFlight, doneClosed := 0, false
				entered, gate, heldReturned := make(chan struct{}), make(chan struct{}), make(chan struct{})
				var once sync.Once
				emit := func(p harness.StreamPart) {
					mu.Lock()
					inFlight++
					if inFlight > 1 {
						log = append(log, "OVERLAP")
					}
					if doneClosed {
						log = append(log, "AFTER-DONE")
					}
					log = append(log, string(p.PartType()))
					mu.Unlock()
					defer func() { mu.Lock(); inFlight--; mu.Unlock() }()
					if d, ok := p.(*harness.TextDeltaPart); ok && d.Delta == "hold" {
						once.Do(func() {
							defer close(heldReturned)
							close(entered)
							if reenter {
								cancel()
							}
							testwait.Recv(t, gate)
						})
					}
				}
				pc := s.wireTurn(ctx, emit, "")
				aborted := make(chan struct{})
				var aOnce sync.Once
				mb.OnHostFrame(func(ft string) {
					if ft == "abort" {
						aOnce.Do(func() { close(aborted) })
					}
				})
				go mb.Emit(map[string]any{"type": "text-delta", "id": "m", "delta": "hold", "seq": 1})
				testwait.Recv(t, entered)
				if !reenter {
					cancel()
				}
				testwait.Recv(t, aborted) // the abort is out: the settle is next and queues behind the Emit in flight
				for i := 0; i < 50; i++ {
					runtime.Gosched()
				}
				for i := 0; i < later; i++ {
					go mb.Emit(map[string]any{"type": "text-delta", "id": "m", "delta": "later", "seq": 2 + i})
				}
				testwait.Recv(t, pc.Done()) // closes while the held Emit is still running
				mu.Lock()
				doneClosed = true
				mu.Unlock()
				close(gate)
				testwait.Recv(t, heldReturned)
				mu.Lock()
				got := append([]string(nil), log...)
				mu.Unlock()
				for _, l := range got {
					if l == "OVERLAP" || l == "AFTER-DONE" {
						t.Errorf("delivery log %v", got)
						break
					}
				}
				if len(got) < 1 || got[0] != "text-delta" {
					t.Errorf("delivery log %v", got)
				}
				// nothing more arrives after Done
				mb.Emit(map[string]any{"type": "text-delta", "id": "m", "delta": "late", "seq": 99})
				mu.Lock()
				after := len(log)
				mu.Unlock()
				if after != len(got) {
					t.Errorf("a part reached Emit after Done: %v", log[len(got):])
				}
			})
		}
	}
}
