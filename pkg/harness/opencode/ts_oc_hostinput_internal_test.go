package opencode

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

// ocHIBridge is a bridgetest server that hands out the turn of the first start
// and records every frame type in arrival order plus the decoded tool frames.
type ocHIBridge struct {
	srv       *bridgetest.Server
	turn      chan *bridgetest.Turn
	approvals chan map[string]any
	results   chan map[string]any
	mu        sync.Mutex
	frames    []string
}

func newOCHIBridge(t *testing.T) *ocHIBridge {
	t.Helper()
	b := &ocHIBridge{turn: make(chan *bridgetest.Turn, 4), approvals: make(chan map[string]any, 4), results: make(chan map[string]any, 4)}
	b.srv = bridgetest.NewServer(bridgetest.Options{
		PublicKey:      bridgeauthkeys.Testing().PublicKey,
		OnStart:        func(turn *bridgetest.Turn, _ map[string]any) { b.turn <- turn },
		OnToolApproval: func(f map[string]any) { b.approvals <- f },
		OnToolResult:   func(f map[string]any) { b.results <- f },
		OnFrame: func(ft string) {
			b.mu.Lock()
			b.frames = append(b.frames, ft)
			b.mu.Unlock()
		},
	})
	t.Cleanup(b.srv.Close)
	return b
}

func (b *ocHIBridge) count(frameType string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, f := range b.frames {
		if f == frameType {
			n++
		}
	}
	return n
}

func (b *ocHIBridge) last() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.frames) == 0 {
		return ""
	}
	return b.frames[len(b.frames)-1]
}

type ocHIParts struct {
	mu    sync.Mutex
	types []string
	ch    chan string
}

func newOCHIParts() *ocHIParts { return &ocHIParts{ch: make(chan string, 32)} }

func (p *ocHIParts) emit(part harness.StreamPart) {
	p.mu.Lock()
	p.types = append(p.types, part.PartType())
	p.mu.Unlock()
	select {
	case p.ch <- part.PartType():
	default:
	}
}

func (p *ocHIParts) list() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.types...)
}

func ocHIFinish() map[string]any {
	return map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
		"totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}}
}

// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > continues a turn paused for host input without waiting for it to drain (pause: $pause, resumed: $resumed, first turn: $firstTurn)
func TestTSOCContinuesTurnPausedForHostInputWithoutDraining(t *testing.T) {
	for _, tc := range []struct {
		name, pause string
		resumed     bool
		firstTurn   string
	}{
		{"approval, fresh, first turn prompt", "approval", false, "prompt"},
		{"tool-result, fresh, first turn prompt", "tool-result", false, "prompt"},
		{"approval, resumed, first turn prompt", "approval", true, "prompt"},
		{"approval, resumed, first turn continue", "approval", true, "continue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newOCHIBridge(t)
			opts := harness.StartOptions{SessionID: "s1", SessionWorkDir: "/workspace/project", SandboxSession: newFakeSandbox(b.srv)}
			if tc.resumed {
				resume, err := harness.NewResumeSessionState("opencode", map[string]any{"openCodeSessionId": "oc-1"})
				if err != nil {
					t.Fatal(err)
				}
				opts.ResumeFrom = resume
			}
			sess, err := ocCreate(t, Settings{StartupTimeout: 2 * time.Second}).DoStart(context.Background(), opts)
			if err != nil {
				t.Fatalf("DoStart: %v", err)
			}
			t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })

			first := newOCHIParts()
			if tc.firstTurn == "prompt" {
				_, err = sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Write the working directory to marker.txt."), Emit: first.emit})
			} else {
				_, err = sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: first.emit})
			}
			if err != nil {
				t.Fatal(err)
			}
			turn, _ := testwait.Recv(t, b.turn)
			if tc.pause == "approval" {
				turn.Emit(map[string]any{"type": "tool-approval-request", "approvalId": "per-1", "toolCallId": "call-1"})
			} else {
				turn.Emit(map[string]any{"type": "tool-call", "toolCallId": "call-1", "toolName": "lookup", "input": "{}", "providerExecuted": false})
			}
			// The paused turn has delivered its pause before the continue starts
			// (TS emits synchronously).
			if got, _ := testwait.Recv(t, first.ch); got != map[string]string{"approval": "tool-approval-request", "tool-result": "tool-call"}[tc.pause] {
				t.Fatalf("first turn part = %q", got)
			}

			continued := newOCHIParts()
			type result struct {
				control harness.PromptControl
				err     error
			}
			done := make(chan result, 1)
			go func() {
				c, err := sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: continued.emit})
				done <- result{c, err}
			}()
			var control harness.PromptControl
			select {
			case r := <-done:
				if r.err != nil {
					t.Fatalf("DoContinueTurn: %v", r.err)
				}
				control = r.control
			case <-time.After(2 * time.Second):
				t.Fatal("DoContinueTurn waited for the paused turn to drain")
			}
			var want map[string]any
			if tc.pause == "approval" {
				submitter, ok := control.(harness.ToolApprovalSubmitter)
				if !ok {
					t.Fatal("the control does not accept tool approvals")
				}
				if err := submitter.SubmitToolApproval(context.Background(), harness.ToolApprovalSubmission{ApprovalID: "per-1", Approved: true}); err != nil {
					t.Fatal(err)
				}
				got, _ := testwait.Recv(t, b.approvals)
				want = map[string]any{"type": "tool-approval-response", "approvalId": "per-1", "approved": true}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("approval frame = %#v, want %#v", got, want)
				}
			} else {
				if err := control.SubmitToolResult(context.Background(), harness.ToolResultSubmission{ToolCallID: "call-1", Output: map[string]any{"found": true}}); err != nil {
					t.Fatal(err)
				}
				got, _ := testwait.Recv(t, b.results)
				want = map[string]any{"type": "tool-result", "toolCallId": "call-1", "output": map[string]any{"found": true}}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("tool-result frame = %#v, want %#v", got, want)
				}
			}
			if last := b.last(); last != want["type"] {
				t.Fatalf("last frame sent = %q, want %q", last, want["type"])
			}
			turn.Emit(ocHIFinish())
			testwait.Recv(t, control.Done())
			if n := b.count("start"); n != 1 {
				t.Fatalf("start frames = %d, want 1", n)
			}
			if got := continued.list(); !reflect.DeepEqual(got, []string{"finish"}) {
				t.Fatalf("continued events = %v, want [finish]", got)
			}
		})
	}
}

// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > continues a turn aborted during an approval pause only after it drains
func TestTSOCContinuesTurnAbortedDuringApprovalPauseOnlyAfterDrain(t *testing.T) {
	b := newOCHIBridge(t)
	sess, err := ocCreate(t, Settings{StartupTimeout: 2 * time.Second}).DoStart(context.Background(), harness.StartOptions{SessionID: "s1", SessionWorkDir: "/workspace/project", SandboxSession: newFakeSandbox(b.srv)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	paused := newOCHIParts()
	pausedTurn, err := sess.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Write the working directory to marker.txt."), Emit: paused.emit})
	if err != nil {
		t.Fatal(err)
	}
	turn, _ := testwait.Recv(t, b.turn)
	turn.Emit(map[string]any{"type": "tool-approval-request", "approvalId": "per-1", "toolCallId": "call-1"})
	testwait.Recv(t, paused.ch)
	cancel()
	testwait.Recv(t, pausedTurn.Done())
	if err := pausedTurn.Err(); err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("paused turn err = %v, want the abort (context canceled)", err)
	}

	continued := newOCHIParts()
	type result struct {
		control harness.PromptControl
		err     error
	}
	done := make(chan result, 1)
	go func() {
		c, err := sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: continued.emit})
		done <- result{c, err}
	}()
	turn.Emit(map[string]any{"type": "error", "error": "OpenCode session abort failed"})
	select {
	case <-done:
		t.Fatal("DoContinueTurn returned on the draining error; it must wait for the finish")
	case <-time.After(150 * time.Millisecond):
	}
	turn.Emit(ocHIFinish())
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("DoContinueTurn: %v", r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("DoContinueTurn never returned after the drain finished")
	}
	if got := continued.list(); len(got) != 0 {
		t.Fatalf("continued events = %v, want none", got)
	}
	// The host wrote the abort when the paused turn was cancelled; the fake
	// bridge records it on its connection's read loop, which need not have
	// run yet, so wait for it (bounded) instead of reading the record once.
	r100toolsaWaitFor(t, "the abort frame to reach the bridge", func() bool { return b.count(bridge.TypeAbort) >= 1 })
}
