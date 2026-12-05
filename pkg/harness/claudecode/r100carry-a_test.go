package claudecode_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
)

// v0.5.2 lifecycle state carries a legacy token instead of a private key. TS
// rejects it ("bridge.privateKey is required"); the bridge it names can still
// hold the port, so a direct DoStart stops it by the recorded pid and then
// rejects, never spawning a replacement.
func TestR100carryaTokenCoordinatesStopRecordedBridgeBeforeRespawn(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: claudecode.R91carryTestKeys.PublicKey})
	t.Cleanup(srv.Close)
	ts := newTestSandbox(srv)
	wireSpawn(ts)
	sandbox := &portcarryharKillSandbox{testSandbox: ts, spawnsAt: map[string]int{}}

	h, err := claudecode.New(claudecode.Settings{StartupTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	resume, err := harness.NewResumeSessionState(claudecode.HarnessID, map[string]any{
		"bridge": map[string]any{"port": 4319, "token": "legacy", "lastSeenEventId": 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{
		SessionID: "s1", SandboxSession: sandbox, SessionWorkDir: "/workdir", ResumeFrom: resume,
	})
	if err == nil {
		_ = sess.DoDestroy(context.Background())
		t.Fatal("DoStart accepted token coordinates, want bridge.privateKey is required")
	}
	if !strings.Contains(err.Error(), "bridge.privateKey is required") {
		t.Fatalf("DoStart error = %v", err)
	}

	sandbox.mu.Lock()
	defer sandbox.mu.Unlock()
	if ts.SpawnCount() != 0 {
		t.Fatalf("a rejected state spawned a bridge (SpawnCount %d)", ts.SpawnCount())
	}
	var kill string
	for _, c := range sandbox.cmds {
		if strings.HasPrefix(c, "kill -TERM") {
			kill = c
		}
	}
	if kill != "kill -TERM 4242 4243" {
		t.Fatalf("kill command = %q (commands %q)", kill, sandbox.cmds)
	}
}

// TS 'stops the recorded bridge before respawning when attaching from
// %s fails' runs for continueFrom and resumeFrom; the older Go twin covers
// resumeFrom only. A failed attach from a continued turn stops the bridge
// with TERM only (never KILL, the processes exit on TERM) before the respawn.
func TestR100carryaFailedAttachFromContinueFromStopsRecordedBridge(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: claudecode.R91carryTestKeys.PublicKey})
	t.Cleanup(srv.Close)
	ts := newTestSandbox(srv)
	wireSpawn(ts)
	sandbox := &portcarryharKillSandbox{testSandbox: ts, spawnsAt: map[string]int{}}

	h, err := claudecode.New(claudecode.Settings{StartupTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	other := bridge.CreateBridgeAuthKeyPair()
	cont, err := harness.NewContinueTurnState(claudecode.HarnessID, map[string]any{
		"bridge": map[string]any{"port": 4319, "privateKey": other.PrivateKey, "lastSeenEventId": 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{
		SessionID: "s1", SandboxSession: sandbox, SessionWorkDir: "/workdir", ContinueFrom: cont,
	})
	if err != nil {
		t.Fatalf("DoStart: %v", err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })

	sandbox.mu.Lock()
	defer sandbox.mu.Unlock()
	var kill string
	for _, c := range sandbox.cmds {
		if strings.HasPrefix(c, "kill -KILL") {
			t.Fatalf("unexpected %q: the processes exit on TERM", c)
		}
		if strings.HasPrefix(c, "kill -TERM") {
			kill = c
		}
	}
	if kill != "kill -TERM 4242 4243" {
		t.Fatalf("kill command = %q (commands %q)", kill, sandbox.cmds)
	}
	if n := sandbox.spawnsAt[kill]; n != 0 {
		t.Fatalf("the bridge was stopped after %d spawn(s); it must be stopped before the respawn", n)
	}
	if ts.SpawnCount() != 1 {
		t.Fatalf("SpawnCount = %d, want 1", ts.SpawnCount())
	}
}

// TS 31120c50b0 'persists the init session id when detaching after a terminal
// error without finish' and 'persists the init session id when suspending an
// unfinished turn': the init event's id survives a terminal error and a
// suspension, and the next turn after a resume asks for exactly that
// conversation (`resumeSessionId` on the start frame).
func TestR100carryaInitSessionIDSurvivesErrorDetachAndSuspend(t *testing.T) {
	type outcome struct {
		name string
		emit func(turn *bridgetest.Turn)
		end  func(sess harness.Session) (json.RawMessage, error)
	}
	for _, tc := range []outcome{
		{
			name: "error then detach",
			emit: func(turn *bridgetest.Turn) {
				turn.Emit(map[string]any{"type": "raw", "rawValue": map[string]any{"type": "system", "subtype": "init", "sessionId": "claude-session-error"}})
				turn.Emit(map[string]any{"type": "error", "error": "boom"})
			},
			end: func(sess harness.Session) (json.RawMessage, error) {
				resume, err := sess.DoDetach(context.Background())
				if err != nil {
					return nil, err
				}
				return resume.Data, nil
			},
		},
		{
			name: "unfinished then suspend",
			emit: func(turn *bridgetest.Turn) {
				turn.Emit(map[string]any{"type": "raw", "rawValue": map[string]any{"type": "system", "subtype": "init", "sessionId": "claude-session-suspended"}})
			},
			end: func(sess harness.Session) (json.RawMessage, error) {
				cont, err := sess.DoSuspendTurn(context.Background())
				if err != nil {
					return nil, err
				}
				return cont.Data, nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var starts []map[string]any
			srv := bridgetest.NewServer(bridgetest.Options{PublicKey: claudecode.R91carryTestKeys.PublicKey, OnStart: func(turn *bridgetest.Turn, start map[string]any) {
				mu.Lock()
				starts = append(starts, start)
				first := len(starts) == 1
				mu.Unlock()
				if first {
					tc.emit(turn)
				}
			}})
			t.Cleanup(srv.Close)
			sandbox := newTestSandbox(srv)
			wireSpawn(sandbox)
			h, err := claudecode.New(claudecode.Settings{StartupTimeout: 2 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "s1", SandboxSession: sandbox, SessionWorkDir: "/workdir"})
			if err != nil {
				t.Fatal(err)
			}
			sawRaw := make(chan struct{}, 1)
			control, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
				Prompt: harness.TextPrompt("hi"),
				Emit: func(p harness.StreamPart) {
					if _, ok := p.(*harness.RawPart); ok {
						select {
						case sawRaw <- struct{}{}:
						default:
						}
					}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-sawRaw:
			case <-time.After(3 * time.Second):
				t.Fatal("no raw event")
			}
			if tc.name == "error then detach" {
				select {
				case <-control.Done():
				case <-time.After(3 * time.Second):
					t.Fatal("the turn did not settle on the error")
				}
				if err := control.Err(); err == nil || !strings.Contains(err.Error(), "boom") {
					t.Fatalf("turn error = %v, want boom", err)
				}
			}
			data, err := tc.end(sess)
			if err != nil {
				t.Fatal(err)
			}
			var state struct {
				ClaudeSessionID string `json:"claudeSessionId"`
			}
			if err := json.Unmarshal(data, &state); err != nil {
				t.Fatal(err)
			}
			want := "claude-session-error"
			if tc.name != "error then detach" {
				want = "claude-session-suspended"
			}
			if state.ClaudeSessionID != want {
				t.Fatalf("claudeSessionId = %q, want %q", state.ClaudeSessionID, want)
			}
			if tc.name != "error then detach" {
				return
			}
			// Resume and prompt: the start frame asks for the exact conversation.
			resume, err := harness.NewResumeSessionState(claudecode.HarnessID, json.RawMessage(data))
			if err != nil {
				t.Fatal(err)
			}
			resumed, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "s1", SandboxSession: sandbox, SessionWorkDir: "/workdir", ResumeFrom: resume})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = resumed.DoDestroy(context.Background()) })
			if _, err := resumed.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Resume the exact conversation.")}); err != nil {
				t.Fatal(err)
			}
			waitUntil := time.Now().Add(3 * time.Second)
			for {
				mu.Lock()
				n := len(starts)
				var last map[string]any
				if n > 0 {
					last = starts[n-1]
				}
				mu.Unlock()
				if n >= 2 {
					if last["resumeSessionId"] != "claude-session-error" {
						t.Fatalf("start = %v, want resumeSessionId claude-session-error", last)
					}
					return
				}
				if time.Now().After(waitUntil) {
					t.Fatal("the resumed turn sent no start")
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}
