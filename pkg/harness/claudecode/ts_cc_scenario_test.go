package claudecode_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

// ccScenario is the one scripted fake-bridge fixture the TS case ports of
// claude-code-harness.test.ts, claude-code-instructions.test.ts and
// claude-code-start.integration.test.ts share. TS drives a mocked
// SandboxChannel (channel.emit) or a scripted bridge; Go drives one in-process
// bridgetest server: `script` is called for every `start` frame (n is the
// 1-based start index) and emits the bridge events, and every inbound frame
// the host sends is recorded in order.
type ccScenario struct {
	t       *testing.T
	srv     *bridgetest.Server
	sandbox *recAdderSandbox
	plain   bool
	h       *claudecode.Harness

	mu          sync.Mutex
	turn        *bridgetest.Turn
	starts      []map[string]any
	frames      []string
	toolResults []map[string]any
	approvals   []map[string]any
	userTexts   []string
	userIDs     []string
}

// ccCase is one row of a table: the TS title is the subtest name; the `// TS:`
// directive sits on the line above the row.
type ccCase struct {
	name       string
	settings   claudecode.Settings
	settingsFn func(srv *bridgetest.Server) claudecode.Settings         // settings that need the server's URL (replaces settings)
	server     func(o *bridgetest.Options)                              // adjusts the server options (per-leg scripts, refused connections)
	plain      bool                                                     // the sandbox has no addRequestTransformations
	script     func(n int, turn *bridgetest.Turn, start map[string]any) // nil: finish every turn
	run        func(t *testing.T, sc *ccScenario)
}

func ccFinish(raw string) map[string]any {
	return map[string]any{
		"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": raw},
		"totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}},
	}
}

func newCCScenario(t *testing.T, c ccCase) *ccScenario {
	t.Helper()
	sc := &ccScenario{t: t}
	script := c.script
	if script == nil {
		script = func(_ int, turn *bridgetest.Turn, _ map[string]any) { turn.Emit(ccFinish("stop")) }
	}
	opts := bridgetest.Options{
		PublicKey: claudecode.R91carryTestKeys.PublicKey,
		OnStart: func(turn *bridgetest.Turn, start map[string]any) {
			sc.mu.Lock()
			sc.starts = append(sc.starts, start)
			sc.turn = turn
			n := len(sc.starts)
			sc.mu.Unlock()
			script(n, turn, start)
		},
		OnUserMessage: func(messageID, text string) (bool, string) {
			sc.mu.Lock()
			sc.userIDs = append(sc.userIDs, messageID)
			sc.userTexts = append(sc.userTexts, text)
			sc.mu.Unlock()
			return true, ""
		},
		OnFrame:        func(ft string) { sc.mu.Lock(); sc.frames = append(sc.frames, ft); sc.mu.Unlock() },
		OnToolResult:   func(f map[string]any) { sc.mu.Lock(); sc.toolResults = append(sc.toolResults, f); sc.mu.Unlock() },
		OnToolApproval: func(f map[string]any) { sc.mu.Lock(); sc.approvals = append(sc.approvals, f); sc.mu.Unlock() },
	}
	if c.server != nil {
		c.server(&opts)
	}
	sc.srv = bridgetest.NewServer(opts)
	t.Cleanup(sc.srv.Close)
	sc.sandbox = &recAdderSandbox{recSandbox: newRecSandbox(sc.srv)}
	sc.plain = c.plain
	settings := c.settings
	if c.settingsFn != nil {
		settings = c.settingsFn(sc.srv)
	}
	sc.h = replayHarness(t, settings)
	return sc
}

func runCCCases(t *testing.T, cases []ccCase) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newCCScenario(t, c)) })
	}
}

// start is TS startSession: doStart against the fake network sandbox.
func (sc *ccScenario) start(opts harness.StartOptions) harness.Session {
	sc.t.Helper()
	if opts.SandboxSession == nil {
		opts.SandboxSession = sc.sandbox
		if sc.plain {
			opts.SandboxSession = sc.sandbox.recSandbox
		}
	}
	if opts.SessionID == "" {
		opts.SessionID = "s1"
	}
	if opts.SessionWorkDir == "" {
		opts.SessionWorkDir = "/wd/claude-code-s1"
	}
	sess, err := sc.h.DoStart(context.Background(), opts)
	if err != nil {
		sc.t.Fatalf("DoStart: %v", err)
	}
	sc.t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
	return sess
}

// prompt runs one prompt turn and waits for it to finish.
func (sc *ccScenario) prompt(sess harness.Session, text string, ts harness.TurnSettings) {
	sc.t.Helper()
	c, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{TurnSettings: ts, Prompt: harness.TextPrompt(text), Emit: func(harness.StreamPart) {}})
	if err != nil {
		sc.t.Fatalf("DoPromptTurn(%q): %v", text, err)
	}
	testwait.Recv(sc.t, c.Done())
}

func (sc *ccScenario) startFrames() []map[string]any {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return append([]map[string]any(nil), sc.starts...)
}

func (sc *ccScenario) lastStart() map[string]any {
	sc.t.Helper()
	s := sc.startFrames()
	if len(s) == 0 {
		sc.t.Fatal("no start message was sent")
	}
	return s[len(s)-1]
}

func (sc *ccScenario) frameTypes() []string {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return append([]string(nil), sc.frames...)
}

func (sc *ccScenario) countFrames(ft string) int {
	n := 0
	for _, f := range sc.frameTypes() {
		if f == ft {
			n++
		}
	}
	return n
}

// waitFor polls cond for up to five seconds (TS vi.waitFor).
func (sc *ccScenario) waitFor(what string, cond func() bool) {
	sc.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	sc.t.Fatalf("timed out waiting for %s", what)
}

func (sc *ccScenario) waitStarts(n int) {
	sc.t.Helper()
	sc.waitFor("start frames", func() bool { return len(sc.startFrames()) >= n })
}

// emit sends bridge events on the live turn (TS dispatchChannelEvent).
func (sc *ccScenario) emit(frames ...map[string]any) {
	sc.t.Helper()
	sc.mu.Lock()
	turn := sc.turn
	sc.mu.Unlock()
	if turn == nil {
		sc.t.Fatal("no live bridge turn to emit on")
	}
	for _, f := range frames {
		turn.Emit(f)
	}
}
