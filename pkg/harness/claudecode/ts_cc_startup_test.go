package claudecode_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

func ccSilent(int, *bridgetest.Turn, map[string]any) {}

// ccEvents records emitted stream parts as their wire JSON objects.
type ccEvents struct {
	mu    sync.Mutex
	parts []map[string]any
}

func (e *ccEvents) emit(p harness.StreamPart) {
	b, _ := harness.MarshalStreamPart(p)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	e.mu.Lock()
	e.parts = append(e.parts, m)
	e.mu.Unlock()
}

func (e *ccEvents) snapshot() []map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]map[string]any(nil), e.parts...)
}

// "bridge WebSocket startup" cases of claude-code-harness.test.ts. TS mocks the
// WebSocket and uses fake timers (turnStartTimeoutMs 100); Go uses a bridgetest
// server and a real 100 ms deadline.
func TestTSCCBridgeWebSocketStartup(t *testing.T) {
	timeout := claudecode.Settings{TurnStartTimeout: 100 * time.Millisecond}
	prompt := func(t *testing.T, sc *ccScenario, ctx context.Context, ev *ccEvents) harness.PromptControl {
		t.Helper()
		sess := sc.start(harness.StartOptions{})
		emit := func(harness.StreamPart) {}
		if ev != nil {
			emit = ev.emit
		}
		c, err := sess.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Hello"), Emit: emit})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	cases := []ccCase{
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > bridge WebSocket startup > clears the startup deadline when the caller aborts
		{name: "clears the startup deadline when the caller aborts", settings: timeout, script: ccSilent, run: func(t *testing.T, sc *ccScenario) {
			ctx, cancel := context.WithCancelCause(t.Context())
			c := prompt(t, sc, ctx, nil)
			sc.waitStarts(1)
			cancel(errors.New("cancelled"))
			testwait.Recv(t, c.Done())
			if err := c.Err(); err == nil || !strings.Contains(err.Error(), "cancelled") {
				t.Fatalf("turn error = %v, want cancelled", err)
			}
			time.Sleep(250 * time.Millisecond) // past the 100 ms deadline
			if err := c.Err(); err == nil || !strings.Contains(err.Error(), "cancelled") || strings.Contains(err.Error(), "did not emit") {
				t.Fatalf("turn error after the deadline = %v, want it still cancelled", err)
			}
			// The bridge records the caller's abort on its connection's read
			// loop, which need not have run yet: wait for it, then require
			// that it is the only one.
			sc.waitFor("the caller's abort frame", func() bool { return sc.countFrames("abort") >= 1 })
			if n := sc.countFrames("abort"); n != 1 {
				t.Fatalf("abort frames = %d, want exactly the caller's one", n)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > bridge WebSocket startup > fails a silent turn after the startup deadline
		{name: "fails a silent turn after the startup deadline", settings: timeout, script: ccSilent, run: func(t *testing.T, sc *ccScenario) {
			c := prompt(t, sc, t.Context(), nil)
			testwait.Recv(t, c.Done())
			if err := c.Err(); err == nil || !strings.Contains(err.Error(), "did not emit a turn event within 100ms") {
				t.Fatalf("turn error = %v", err)
			}
			sc.waitFor("the abort frame", func() bool { return sc.countFrames("abort") >= 1 })
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > bridge WebSocket startup > clears the startup deadline on the first bridge event
		{name: "clears the startup deadline on the first bridge event", settings: timeout, script: ccSilent, run: func(t *testing.T, sc *ccScenario) {
			c := prompt(t, sc, t.Context(), nil)
			sc.waitStarts(1)
			sc.emit(map[string]any{"type": "text-delta", "id": "m", "delta": "Hello"})
			time.Sleep(250 * time.Millisecond)
			select {
			case <-c.Done():
				t.Fatalf("the turn ended after the first event: %v", c.Err())
			default:
			}
			if n := sc.countFrames("abort"); n != 0 {
				t.Fatalf("%d abort frames sent", n)
			}
			sc.emit(ccFinish("stop"))
			testwait.Recv(t, c.Done())
			if err := c.Err(); err != nil {
				t.Fatalf("turn error = %v", err)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > bridge WebSocket startup > exposes steering when the bridge advertises acknowledged user messages
		{name: "exposes steering when the bridge advertises acknowledged user messages", run: func(t *testing.T, sc *ccScenario) {
			c := prompt(t, sc, t.Context(), nil)
			if _, ok := c.(harness.UserMessageSubmitter); !ok {
				t.Fatalf("control %T does not implement UserMessageSubmitter", c)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > bridge WebSocket startup > submits compaction without requiring an active acknowledged turn
		{name: "submits compaction without requiring an active acknowledged turn", run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{})
			if err := sess.DoCompact(t.Context(), "keep the error trace"); err != nil {
				t.Fatalf("DoCompact: %v", err)
			}
			sc.waitFor("the user-message frame", func() bool { sc.mu.Lock(); defer sc.mu.Unlock(); return len(sc.userTexts) == 1 })
			sc.mu.Lock()
			defer sc.mu.Unlock()
			if sc.userTexts[0] != "/compact keep the error trace" || sc.userIDs[0] != "" {
				t.Fatalf("user-message text %q messageId %q, want the /compact text and no messageId", sc.userTexts[0], sc.userIDs[0])
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > bridge WebSocket startup > forwards compaction events without blocking turn completion
		{name: "forwards compaction events without blocking turn completion", script: ccSilent, run: func(t *testing.T, sc *ccScenario) {
			ev := &ccEvents{}
			c := prompt(t, sc, t.Context(), ev)
			sc.waitStarts(1)
			sc.emit(map[string]any{"type": "compaction", "trigger": "auto", "summary": "Compacted context"}, ccFinish("stop"))
			testwait.Recv(t, c.Done())
			if err := c.Err(); err != nil {
				t.Fatalf("turn error = %v", err)
			}
			got := ev.snapshot()
			if len(got) != 2 || got[0]["type"] != "compaction" || got[0]["trigger"] != "auto" || got[0]["summary"] != "Compacted context" || got[1]["type"] != "finish" {
				t.Fatalf("events = %v", got)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > bridge WebSocket startup > forwards raw response boundaries without ending the turn
		{name: "forwards raw response boundaries without ending the turn", script: ccSilent, run: func(t *testing.T, sc *ccScenario) {
			ev := &ccEvents{}
			c := prompt(t, sc, t.Context(), ev)
			sc.waitStarts(1)
			mk := func() map[string]any {
				return map[string]any{"type": "raw", "rawValue": map[string]any{
					"type": "stream_event", "event": map[string]any{"type": "message_stop"},
					"usage": map[string]any{"input_tokens": float64(10), "output_tokens": float64(2)},
				}}
			}
			boundary := mk()
			sc.emit(mk()) // Emit stamps a seq onto the frame it is given
			sc.waitFor("the raw part", func() bool { return len(ev.snapshot()) == 1 })
			if got := ev.snapshot(); !reflect.DeepEqual(got, []map[string]any{boundary}) {
				t.Fatalf("events = %v, want just the boundary", got)
			}
			select {
			case <-c.Done():
				t.Fatal("the raw boundary ended the turn")
			default:
			}
			sc.emit(ccFinish("stop"))
			testwait.Recv(t, c.Done())
			if err := c.Err(); err != nil {
				t.Fatalf("turn error = %v", err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newCCScenario(t, c)) })
	}
}
