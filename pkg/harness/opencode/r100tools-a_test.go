package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
)

// TS doDetach / doSuspendTurn include `sandboxCredentialEnvironment` whenever
// it is not null, so a brokered-but-empty environment is written as `{}`.
func TestR100toolsaEmptySandboxCredentialEnvironmentIsKept(t *testing.T) {
	empty, err := json.Marshal(resumeStateData{SandboxCredentialEnvironment: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(empty), `"sandboxCredentialEnvironment":{}`) {
		t.Fatalf("empty environment dropped: %s", empty)
	}
	absent, err := json.Marshal(resumeStateData{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(absent), "sandboxCredentialEnvironment") {
		t.Fatalf("nil environment written: %s", absent)
	}
}

type r100toolsaNoPortsSandbox struct{ *fakeSandbox }

func (r100toolsaNoPortsSandbox) Ports() []int { return nil }

// TS opencode-harness.test.ts: "throws HarnessCapabilityUnsupportedError when
// the network sandbox session exposes no ports".
// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > throws HarnessCapabilityUnsupportedError when the network sandbox session exposes no ports
func TestR100toolsaDoStartNoPortsIsCapabilityUnsupported(t *testing.T) {
	srv := newServer(t, "tok", func(*bridgetest.Turn, map[string]any) {})
	h, err := CreateOpenCode(Settings{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.DoStart(context.Background(), harness.StartOptions{
		SessionID: "s1", SessionWorkDir: "/vercel/sandbox/opencode-s1",
		SandboxSession: r100toolsaNoPortsSandbox{newFakeSandbox(srv)},
	})
	var capErr *harness.CapabilityUnsupportedError
	if !errors.As(err, &capErr) {
		t.Fatalf("error = %v, want *harness.CapabilityUnsupportedError", err)
	}
}

// TS "throws HarnessCapabilityUnsupportedError when write and edit have
// different filtering states" (it.each allow / deny, with the exact message).
// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > throws HarnessCapabilityUnsupportedError when write and edit have different filtering states
func TestR100toolsaDoStartSplitWriteEditFilteringBothModes(t *testing.T) {
	const want = "OpenCode built-in filtering requires 'write' and 'edit' to either both be active or both be inactive."
	for _, mode := range []harness.BuiltinToolFilteringMode{harness.BuiltinToolFilteringAllow, harness.BuiltinToolFilteringDeny} {
		t.Run(string(mode), func(t *testing.T) {
			srv := newServer(t, "tok", func(*bridgetest.Turn, map[string]any) {})
			h, err := CreateOpenCode(Settings{})
			if err != nil {
				t.Fatal(err)
			}
			_, err = h.DoStart(context.Background(), harness.StartOptions{
				SessionID: "s1", SessionWorkDir: "/tmp/opencode-s1", SandboxSession: newFakeSandbox(srv),
				BuiltinToolFiltering: &harness.BuiltinToolFiltering{Mode: mode, ToolNames: []string{"write"}},
			})
			var capErr *harness.CapabilityUnsupportedError
			if !errors.As(err, &capErr) {
				t.Fatalf("error = %v, want *harness.CapabilityUnsupportedError", err)
			}
			if capErr.Message != want {
				t.Fatalf("message = %q, want %q", capErr.Message, want)
			}
		})
	}
}

// TS "waits for the bridge to accept a steering message": the user-message
// frame carries the text and a messageId, and submitUserMessage resolves only
// after the matching user-message-response arrives. The TS case's trailing
// finish and control.done wait are not asserted here.
// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > waits for the bridge to accept a steering message
func TestR100toolsaSubmitUserMessageWaitsForBridgeAcceptance(t *testing.T) {
	type seen struct{ id, text string }
	got := make(chan seen, 1)
	release := make(chan struct{})
	srv := bridgetest.NewServer(bridgetest.Options{
		PublicKey: bridgeauthkeys.Testing().PublicKey,
		OnUserMessage: func(id, text string) (bool, string) {
			got <- seen{id, text}
			testwait.Recv(t, release)
			return true, ""
		},
	})
	t.Cleanup(srv.Close)
	h, err := CreateOpenCode(Settings{})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{
		SessionID: "s1", SessionWorkDir: "/workspace/project", SandboxSession: newFakeSandbox(srv),
	})
	if err != nil {
		t.Fatalf("DoStart: %v", err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
	control, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
		Prompt: harness.TextPrompt("Weather in Paris?"), Emit: func(harness.StreamPart) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	submitter, ok := control.(harness.UserMessageSubmitter)
	if !ok {
		t.Fatal("control does not implement harness.UserMessageSubmitter")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- submitter.SubmitUserMessage(ctx, "Actually, Paris, Texas.") }()
	select {
	case m := <-got:
		if m.text != "Actually, Paris, Texas." || m.id == "" {
			t.Fatalf("user-message frame = %+v, want the text and a non-empty messageId", m)
		}
	case <-ctx.Done():
		t.Fatal("bridge never received the user-message frame")
	}
	select {
	case err := <-result:
		t.Fatalf("SubmitUserMessage returned %v before the bridge accepted", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatalf("SubmitUserMessage after acceptance: %v", err)
	}
}

type r100toolsaFrames struct {
	mu    sync.Mutex
	types []string
}

func (f *r100toolsaFrames) add(ft string) {
	f.mu.Lock()
	f.types = append(f.types, ft)
	f.mu.Unlock()
}

func (f *r100toolsaFrames) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.types...)
}

func (f *r100toolsaFrames) count(ft string) int {
	n := 0
	for _, x := range f.snapshot() {
		if x == ft {
			n++
		}
	}
	return n
}

func r100toolsaWaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func r100toolsaStart(t *testing.T, resumed bool, frames *r100toolsaFrames, onToolResult func(map[string]any)) (harness.Session, chan *bridgetest.Turn) {
	t.Helper()
	turns := make(chan *bridgetest.Turn, 4)
	srv := bridgetest.NewServer(bridgetest.Options{
		PublicKey:    bridgeauthkeys.Testing().PublicKey,
		OnFrame:      frames.add,
		OnToolResult: onToolResult,
		OnStart:      func(turn *bridgetest.Turn, _ map[string]any) { turns <- turn },
	})
	t.Cleanup(srv.Close)
	h, err := CreateOpenCode(Settings{StartupTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	opts := harness.StartOptions{SessionID: "s1", SessionWorkDir: "/workspace/project", SandboxSession: newFakeSandbox(srv)}
	if resumed {
		resume, err := harness.NewResumeSessionState("opencode", map[string]any{"openCodeSessionId": "oc-1"})
		if err != nil {
			t.Fatal(err)
		}
		opts.ResumeFrom = resume
	}
	sess, err := h.DoStart(context.Background(), opts)
	if err != nil {
		t.Fatalf("DoStart: %v", err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
	return sess, turns
}

func r100toolsaTurn(t *testing.T, turns chan *bridgetest.Turn) *bridgetest.Turn {
	t.Helper()
	select {
	case turn := <-turns:
		return turn
	case <-time.After(3 * time.Second):
		t.Fatal("bridge never received a start frame")
		return nil
	}
}

// TS it.each "continues a turn paused for host input without waiting for it to
// drain": approval and tool-result pauses, fresh and resumed sessions, first
// turn a prompt or a continue. The continuation answers the pause, sends no
// second start, and emits exactly the finish part.
func TestR100toolsaContinuePausedTurnVariants(t *testing.T) {
	cases := []struct {
		pause     string
		resumed   bool
		firstTurn string
	}{
		{"approval", false, "prompt"},
		{"tool-result", false, "prompt"},
		{"approval", true, "prompt"},
		{"approval", true, "continue"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s-resumed=%v-first=%s", tc.pause, tc.resumed, tc.firstTurn), func(t *testing.T) {
			var frames r100toolsaFrames
			results := make(chan map[string]any, 2)
			sess, turns := r100toolsaStart(t, tc.resumed, &frames, func(f map[string]any) { results <- f })
			ctx := context.Background()
			var err error
			pauseSeen := make(chan struct{}, 1)
			firstEmit := func(harness.StreamPart) {
				select {
				case pauseSeen <- struct{}{}:
				default:
				}
			}
			if tc.firstTurn == "prompt" {
				_, err = sess.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Write the working directory to marker.txt."), Emit: firstEmit})
			} else {
				_, err = sess.DoContinueTurn(ctx, harness.ContinueTurnOptions{Emit: firstEmit})
			}
			if err != nil {
				t.Fatal(err)
			}
			turn := r100toolsaTurn(t, turns)
			if tc.pause == "approval" {
				turn.Emit(map[string]any{"type": "tool-approval-request", "approvalId": "per-1", "toolCallId": "call-1"})
			} else {
				turn.Emit(map[string]any{"type": "tool-call", "toolCallId": "call-1", "toolName": "lookup", "input": "{}", "providerExecuted": false})
			}
			// TS emit is synchronous; wait until the paused turn has seen the
			// pause event so it cannot reach the continuation's Emit.
			select {
			case <-pauseSeen:
			case <-time.After(3 * time.Second):
				t.Fatal("paused turn never saw the pause event")
			}

			var mu sync.Mutex
			var continued []harness.StreamPart
			type res struct {
				c   harness.PromptControl
				err error
			}
			got := make(chan res, 1)
			go func() {
				c, err := sess.DoContinueTurn(ctx, harness.ContinueTurnOptions{Emit: func(p harness.StreamPart) {
					mu.Lock()
					continued = append(continued, p)
					mu.Unlock()
				}})
				got <- res{c, err}
			}()
			var control harness.PromptControl
			select {
			case r := <-got:
				if r.err != nil {
					t.Fatal(r.err)
				}
				control = r.c
			case <-time.After(2 * time.Second):
				t.Fatal("DoContinueTurn waited for the paused turn to drain")
			}
			if tc.pause == "approval" {
				err = control.(harness.ToolApprovalSubmitter).SubmitToolApproval(ctx, harness.ToolApprovalSubmission{ApprovalID: "per-1", Approved: true})
			} else {
				err = control.SubmitToolResult(ctx, harness.ToolResultSubmission{ToolCallID: "call-1", Output: map[string]any{"found": true}})
			}
			if err != nil {
				t.Fatal(err)
			}
			turn.Emit(finishPayload())
			select {
			case <-control.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("continued turn never finished")
			}
			if tc.pause == "approval" {
				r100toolsaWaitFor(t, "approval response frame", func() bool { return frames.count("tool-approval-response") == 1 })
			} else {
				select {
				case f := <-results:
					if f["toolCallId"] != "call-1" || !reflect.DeepEqual(f["output"], map[string]any{"found": true}) || f["isError"] != nil {
						t.Fatalf("tool-result frame = %v", f)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("bridge never received the tool-result")
				}
			}
			all := frames.snapshot()
			want := "tool-result"
			if tc.pause == "approval" {
				want = "tool-approval-response"
			}
			if last := all[len(all)-1]; last != want {
				t.Fatalf("last frame = %s, want %s (frames %v)", last, want, all)
			}
			if n := frames.count("start"); n != 1 {
				t.Fatalf("start frames = %d, want 1", n)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(continued) != 1 {
				t.Fatalf("continued events = %+v, want exactly [finish]", continued)
			}
			if _, ok := continued[0].(*harness.FinishPart); !ok {
				t.Fatalf("continued[0] = %T, want *harness.FinishPart", continued[0])
			}
		})
	}
}

// TS "drains an aborted turn ..." sends `{type:'abort'}` and rejects the
// aborted turn with an AbortError; "continues a turn aborted during an approval
// pause only after it drains" holds the continue until the bridge's trailing
// finish (an error while draining does not release it) and emits nothing.
func TestR100toolsaAbortSendsAbortAndContinueWaitsForAbortedDrain(t *testing.T) {
	var frames r100toolsaFrames
	sess, turns := r100toolsaStart(t, false, &frames, nil)
	abortCtx, abort := context.WithCancel(context.Background())
	pausedTurn, err := sess.DoPromptTurn(abortCtx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Write the working directory to marker.txt."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	turn := r100toolsaTurn(t, turns)
	turn.Emit(map[string]any{"type": "tool-approval-request", "approvalId": "per-1", "toolCallId": "call-1"})
	abort()
	select {
	case <-pausedTurn.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("aborted turn never settled")
	}
	if err := pausedTurn.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("aborted turn error = %v, want context.Canceled", err)
	}
	r100toolsaWaitFor(t, "abort frame", func() bool { return frames.count("abort") == 1 })

	var mu sync.Mutex
	var continuedEvents []harness.StreamPart
	continued := make(chan harness.PromptControl, 1)
	go func() {
		c, err := sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: func(p harness.StreamPart) {
			mu.Lock()
			continuedEvents = append(continuedEvents, p)
			mu.Unlock()
		}})
		if err != nil {
			t.Error(err)
		}
		continued <- c
	}()
	turn.Emit(map[string]any{"type": "error", "error": "OpenCode session abort failed"})
	select {
	case <-continued:
		t.Fatal("continue returned before the aborted turn's finish")
	case <-time.After(100 * time.Millisecond):
	}
	turn.Emit(finishPayload())
	select {
	case <-continued:
	case <-time.After(3 * time.Second):
		t.Fatal("continue never returned after the trailing finish")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(continuedEvents) != 0 {
		t.Fatalf("continued events = %+v, want none", continuedEvents)
	}
}

type r100toolsaConn struct {
	mu     sync.Mutex
	sent   [][]byte
	closed chan struct{}
	once   sync.Once
}

func (c *r100toolsaConn) Receive() ([]byte, error) {
	<-c.closed
	return nil, io.EOF
}

func (c *r100toolsaConn) Send(data []byte) error {
	c.mu.Lock()
	c.sent = append(c.sent, append([]byte(nil), data...))
	c.mu.Unlock()
	return nil
}

func (c *r100toolsaConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

// TS "continues a turn paused for host input ...": the last frame sent to the
// bridge is exactly {type, approvalId, approved} for an approval and exactly
// {type, toolCallId, output} for a tool result. bridgetest records only frame
// types, so the bytes are read from the channel's connection.
func TestR100toolsaPausedTurnAnswerFrameBodies(t *testing.T) {
	conn := &r100toolsaConn{closed: make(chan struct{})}
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: func(context.Context) (bridge.Conn, error) { return conn, nil }})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ch.Close)
	c := &promptControl{channel: ch, done: make(chan struct{})}
	if err := c.SubmitToolApproval(context.Background(), harness.ToolApprovalSubmission{ApprovalID: "per-1", Approved: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.SubmitToolResult(context.Background(), harness.ToolResultSubmission{ToolCallID: "call-1", Output: map[string]any{"found": true}}); err != nil {
		t.Fatal(err)
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	var got []map[string]any
	for _, raw := range conn.sent {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if m["type"] == "tool-approval-response" || m["type"] == "tool-result" {
			got = append(got, m)
		}
	}
	want := []map[string]any{
		{"type": "tool-approval-response", "approvalId": "per-1", "approved": true},
		{"type": "tool-result", "toolCallId": "call-1", "output": map[string]any{"found": true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("frames = %v, want %v", got, want)
	}
}
