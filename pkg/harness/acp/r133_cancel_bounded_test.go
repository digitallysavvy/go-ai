package acp

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// Documented difference from TS (bounded cancel): TS keeps control.done
// pending until the bridge's terminal sequence arrives (unbounded against a
// silent bridge). Go releases the caller at once with the abort cause after
// the abort frame, keeps the session-level state, and bounds a later prompt
// by abortedTurnGrace. Consequence: the bridge's final finish-step / finish
// events (and the usage and stop reason they carry) are not delivered to the
// cancelled caller.
func TestR133ACPCancelIsBounded(t *testing.T) {
	finish := map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "other", "raw": "cancelled"},
		"totalUsage":      map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}},
		"harnessMetadata": map[string]any{"acp": map[string]any{"stopReason": "cancelled"}}}
	for _, tc := range []struct {
		name      string
		grace     time.Duration
		bridgeEnd bool // the bridge sends bridge-thread + finish after the release
	}{
		{"late-finish-clears-flag", 30 * time.Second, true},
		{"grace-bounds-later-prompt", 500 * time.Millisecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := abortedTurnGrace
			abortedTurnGrace = tc.grace
			t.Cleanup(func() { abortedTurnGrace = old })
			mb := bridgetest.NewMemBridge()
			mb.OnHostFrame(func(ft string) {
				if ft == "stop" || ft == "destroy" {
					mb.Drop(1000, "bye")
				}
			})
			ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
			if err := ch.Open(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
			t.Cleanup(func() { _ = s.DoDestroy(context.Background()) })

			var evMu sync.Mutex
			var events []string
			cause := errors.New("cancel active turn")
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Start, then cancel"), Emit: func(p harness.StreamPart) {
				evMu.Lock()
				events = append(events, p.PartType())
				evMu.Unlock()
			}})
			if err != nil {
				t.Fatal(err)
			}
			if !mb.WaitSent("start", 1, 3*time.Second) {
				t.Fatal("no start frame")
			}
			cancel(cause)
			select {
			case <-c.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("caller not released after the abort (silent bridge)")
			}
			if c.Err() != cause { //nolint:errorlint // the abort cause itself, as TS rejects with the abort reason
				t.Fatalf("Err = %v, want the abort cause", c.Err())
			}
			if !mb.WaitSent("abort", 1, 3*time.Second) {
				t.Fatal("no abort frame")
			}
			s.mu.Lock()
			inFlight, draining := s.turnInFlight, ch.TurnDrain().Pending()
			s.mu.Unlock()
			if !inFlight || !draining {
				t.Fatalf("after release: turnInFlight=%v drain pending=%v, want both true (finish still owed)", inFlight, draining)
			}

			if tc.bridgeEnd {
				mb.Emit(map[string]any{"type": "bridge-thread", "threadId": "acp-resume-after-cancel"})
				mb.Emit(finish)
				deadline := time.Now().Add(3 * time.Second)
				for {
					s.mu.Lock()
					cleared := !s.turnInFlight && !ch.TurnDrain().Pending()
					id := s.latestACPSessionID
					s.mu.Unlock()
					if cleared {
						if id != "acp-resume-after-cancel" {
							t.Fatalf("resume id = %q, want the id reported after the cancel", id)
						}
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("in-flight flag not cleared by the bridge's finish")
					}
					time.Sleep(5 * time.Millisecond)
				}
				evMu.Lock()
				for _, e := range events {
					if e == "finish" || e == "finish-step" {
						t.Fatalf("terminal event %q reached the released caller: %v", e, events)
					}
				}
				evMu.Unlock()
				return
			}

			// Silent bridge: the later prompt waits up to the grace, then starts.
			began := time.Now()
			next := make(chan error, 1)
			go func() {
				_, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("again"), Emit: func(harness.StreamPart) {}})
				next <- err
			}()
			select {
			case err := <-next:
				t.Fatalf("later prompt did not wait for the grace: %v", err)
			case <-time.After(tc.grace / 2):
			}
			select {
			case err := <-next:
				if err != nil {
					t.Fatalf("later prompt after the grace: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("later prompt still blocked after the grace")
			}
			if el := time.Since(began); el < tc.grace*9/10 {
				t.Fatalf("later prompt started after %v, before the grace %v", el, tc.grace)
			}
			if mb.SentCount("start") != 2 {
				t.Fatalf("start frames = %d, want 2", mb.SentCount("start"))
			}
		})
	}
}
