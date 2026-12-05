package acp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

func TestR116ACPUnknownPermissionModeIsRefused(t *testing.T) {
	for _, mode := range []harness.PermissionMode{"bogus", "deny", "ALLOW-ALL", " allow-all"} {
		started := make(chan struct{}, 1)
		srv := newServer(t, "tok", func(turn *bridgetest.Turn, start map[string]any) {
			started <- struct{}{}
			turn.Emit(finishFrame())
		})
		h, err := CreateACP(testSettings())
		if err != nil {
			t.Fatal(err)
		}
		sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "s1", SessionWorkDir: "/w", SandboxSession: newFakeSandbox(srv), PermissionMode: mode})
		if err == nil {
			_ = sess.DoDestroy(context.Background())
			t.Fatalf("mode %q: session started", mode)
		}
		select {
		case <-started:
			t.Fatalf("mode %q: a start frame was sent", mode)
		default:
		}
	}
}

// A bridge that is alive but never answers an abort: the cancelled call is
// released at once; the next prompt waits for the owed finish, the bridge's
// exit, a grace or its own ctx; Destroy always unblocks it.
func TestR116ACPAbortAgainstSilentBridge(t *testing.T) {
	finish := map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
		"totalUsage": map[string]any{"inputTokens": map[string]any{"total": 1}, "outputTokens": map[string]any{"total": 1}}}
	cases := []struct {
		name string
		// what happens while the next prompt waits; returns whether the next
		// prompt is expected to start a turn (a start frame) at all
		act       func(t *testing.T, mb *bridgetest.MemBridge, s *session, next <-chan error)
		wantStart bool
	}{
		{"late-finish", func(t *testing.T, mb *bridgetest.MemBridge, s *session, next <-chan error) {
			mb.Emit(finish)
		}, true},
		{"grace-expires", func(t *testing.T, mb *bridgetest.MemBridge, s *session, next <-chan error) {}, true},
		{"bridge-exit", func(t *testing.T, mb *bridgetest.MemBridge, s *session, next <-chan error) {
			mb.RefuseConnections(errors.New("bridge gone"))
			mb.Drop(1006, "gone")
		}, false},
		{"destroy", func(t *testing.T, mb *bridgetest.MemBridge, s *session, next <-chan error) {
			_ = s.DoDestroy(context.Background())
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			old := abortedTurnGrace
			abortedTurnGrace = 700 * time.Millisecond
			if tc.name != "grace-expires" {
				abortedTurnGrace = 30 * time.Second // the other exits must not need the grace
			}
			t.Cleanup(func() { abortedTurnGrace = old })
			mb := bridgetest.NewMemBridge()
			mb.OnHostFrame(func(ft string) {
				if ft == "stop" || ft == "destroy" {
					mb.Drop(1000, "bye") // the ACP bridge closes the socket after stop / destroy
				}
			})
			mb.OnHostFrame(func(ft string) {
				if ft == "stop" || ft == "destroy" {
					mb.Drop(1000, "bye") // the ACP bridge closes the socket after stop / destroy
				}
			})
			ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
			if err := ch.Open(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
			t.Cleanup(func() { _ = s.DoDestroy(context.Background()) })

			ctx, cancel := context.WithCancel(context.Background())
			c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			mb.WaitSent("start", 1, 3*time.Second)
			cancel()
			select {
			case <-c.Done():
				if c.Err() == nil {
					t.Fatal("released without the cancellation error")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancelled call not released while the bridge is silent")
			}
			if !mb.WaitSent("abort", 1, 3*time.Second) {
				t.Fatal("no abort frame")
			}
			next := make(chan error, 1)
			go func() {
				_, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("again"), Emit: func(harness.StreamPart) {}})
				next <- err
			}()
			select {
			case err := <-next:
				t.Fatalf("next prompt did not wait for the owed finish: %v", err)
			case <-time.After(200 * time.Millisecond):
			}
			tc.act(t, mb, s, next)
			select {
			case <-next:
			case <-time.After(5 * time.Second):
				t.Fatal("next prompt still blocked")
			}
			if got := mb.SentCount("start") == 2; got != tc.wantStart {
				t.Fatalf("second start frame sent = %v, want %v", got, tc.wantStart)
			}
		})
	}
}

func TestR116ACPWaitingPromptHonoursItsContext(t *testing.T) {
	mb := bridgetest.NewMemBridge()
	mb.OnHostFrame(func(ft string) {
		if ft == "stop" || ft == "destroy" {
			mb.Drop(1000, "bye") // the ACP bridge closes the socket after stop / destroy
		}
	})
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
	t.Cleanup(func() { _ = s.DoDestroy(context.Background()) })
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}}); err != nil {
		t.Fatal(err)
	}
	mb.WaitSent("start", 1, 3*time.Second)
	cancel()
	mb.WaitSent("abort", 1, 3*time.Second)
	nctx, ncancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer ncancel()
	if _, err := s.DoPromptTurn(nctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("again")}); err == nil {
		t.Fatal("prompt behind an unanswered abort returned no error after its ctx ended")
	}
}
