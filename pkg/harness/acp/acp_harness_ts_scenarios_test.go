package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"iter"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Scripted fake-bridge scenario shared by the cold-restore, pending
// continuation and HarnessAgent-level cases of acp-harness.test.ts. TS builds
// one mock SandboxChannel per bridge connection (harnessUtilsMocks.channels[n])
// and drives it with channel.emit(...); Go drives one in-process bridgetest
// server: `script` is called for every `start` frame (n is the 1-based start
// index, the analogue of the channel index) and emits the bridge events, and
// every inbound frame the host sends is recorded in order.
type tsScenario struct {
	t   *testing.T
	srv *bridgetest.Server
	sb  *tsScenarioSandbox

	mu          sync.Mutex
	turn        *bridgetest.Turn // the bridge's handle from the latest start (TS: the channel the test emits on)
	starts      []map[string]any
	toolResults []map[string]any
	approvals   []map[string]any
	frames      []string
	lag         *tsBridgeLag
	nstart      int // start frames the bridge side has read
}

// tsBridgeLag holds the stopped bridge's read of its `stop` frame until the
// host spawned the replacement bridge, and the replacement's first `start`
// until that `stop` was recorded. The host never waits for the bridge to read
// `stop` when the bridge process has already exited (the fake process exits on
// its own), so this is one order a run can take; the gate makes it certain.
type tsBridgeLag struct {
	secondSpawn chan struct{} // closed when the host spawns the second bridge
	stopRead    chan struct{} // closed once the first `stop` was recorded
	spawnOnce   sync.Once
	stopOnce    sync.Once // the first stop frame
	readOnce    sync.Once // closes stopRead
}

// release opens both gates (test cleanup, so a failed run cannot leave a
// bridge read loop held while the server shuts down).
func (l *tsBridgeLag) release() {
	l.spawnOnce.Do(func() { close(l.secondSpawn) })
	l.readOnce.Do(func() { close(l.stopRead) })
}

func newTSBridgeLag() *tsBridgeLag {
	return &tsBridgeLag{secondSpawn: make(chan struct{}), stopRead: make(chan struct{})}
}

// onFrame runs on the bridge connection's read loop before the frame is
// recorded.
func (l *tsBridgeLag) onFrame(sc *tsScenario, ft string) {
	switch ft {
	case "stop":
		first := false
		l.stopOnce.Do(func() { first = true })
		if first {
			<-l.secondSpawn
			sc.mu.Lock()
			sc.frames = append(sc.frames, ft)
			sc.mu.Unlock()
			l.readOnce.Do(func() { close(l.stopRead) })
			return
		}
	case "start":
		sc.mu.Lock()
		sc.nstart++
		n := sc.nstart
		sc.mu.Unlock()
		if n == 2 {
			<-l.stopRead
		}
	}
	sc.mu.Lock()
	sc.frames = append(sc.frames, ft)
	sc.mu.Unlock()
}

// tsScenarioSandbox is the shared fake sandbox that also remembers every
// spawned (fake) bridge process, so a test can count the processes the host
// terminated (TS `kills`).
type tsScenarioSandbox struct {
	*fakeSandbox
	pmu    sync.Mutex
	procs  []*bridgetest.Process
	nwrite int // WriteTextFile calls (TS `writes.length`)
	paths  []string
	nspawn int
	lag    *tsBridgeLag
}

func (s *tsScenarioSandbox) WriteTextFile(ctx context.Context, opts providerutils.SandboxWriteTextFileOptions) error {
	s.pmu.Lock()
	// bridge-meta.json is TS markBridgeStarting, which the TS test mocks away
	// (it never reaches the fake sandbox's `writes`), so it is not counted.
	if !strings.HasSuffix(opts.Path, "/bridge-meta.json") {
		s.nwrite++
		s.paths = append(s.paths, opts.Path)
	}
	s.pmu.Unlock()
	return s.fakeSandbox.WriteTextFile(ctx, opts)
}

func (s *tsScenarioSandbox) writes() int {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	return s.nwrite
}

func (s *tsScenarioSandbox) Spawn(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	p, err := s.fakeSandbox.Spawn(ctx, opts)
	s.pmu.Lock()
	s.nspawn++
	n, lag := s.nspawn, s.lag
	if pr, ok := p.(*bridgetest.Process); ok {
		s.procs = append(s.procs, pr)
	}
	s.pmu.Unlock()
	if n == 2 && lag != nil {
		lag.spawnOnce.Do(func() { close(lag.secondSpawn) })
	}
	return p, err
}

// Restricted returns the wrapper itself: the host spawns the bridge through
// the restricted view, which must be the recording one.
func (s *tsScenarioSandbox) Restricted() providerutils.SandboxSession { return s }

func (s *tsScenarioSandbox) killed() int {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	n := 0
	for _, p := range s.procs {
		if p.Killed() {
			n++
		}
	}
	return n
}

func tsFinishFrame(raw string) map[string]any {
	return map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": raw},
		"totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}}
}

func tsUnknownUsage() map[string]any {
	return map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}
}

func newTSScenario(t *testing.T, script func(n int, turn *bridgetest.Turn, start map[string]any)) *tsScenario {
	t.Helper()
	return newTSScenarioLag(t, script, nil)
}

// newTSScenarioLag is newTSScenario with an optional bridge-side lag gate.
func newTSScenarioLag(t *testing.T, script func(n int, turn *bridgetest.Turn, start map[string]any), lag *tsBridgeLag) *tsScenario {
	t.Helper()
	sc := &tsScenario{t: t, lag: lag}
	sc.srv = bridgetest.NewServer(bridgetest.Options{
		PublicKey: bridgeauthkeys.Testing().PublicKey,
		OnStart: func(turn *bridgetest.Turn, start map[string]any) {
			sc.mu.Lock()
			sc.starts = append(sc.starts, start)
			sc.turn = turn
			n := len(sc.starts)
			sc.mu.Unlock()
			if script != nil {
				script(n, turn, start)
			}
		},
		OnFrame: func(ft string) {
			if lag != nil {
				lag.onFrame(sc, ft)
				return
			}
			sc.mu.Lock()
			sc.frames = append(sc.frames, ft)
			sc.mu.Unlock()
		},
		OnToolResult:   func(f map[string]any) { sc.mu.Lock(); sc.toolResults = append(sc.toolResults, f); sc.mu.Unlock() },
		OnToolApproval: func(f map[string]any) { sc.mu.Lock(); sc.approvals = append(sc.approvals, f); sc.mu.Unlock() },
	})
	t.Cleanup(sc.srv.Close)
	if lag != nil {
		t.Cleanup(lag.release) // runs before srv.Close
	}
	sc.sb = &tsScenarioSandbox{fakeSandbox: newFakeSandbox(sc.srv), lag: lag}
	return sc
}

// emit sends bridge events on the live turn (TS channel.emit).
func (sc *tsScenario) emit(frames ...map[string]any) {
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

func (sc *tsScenario) startFrames() []map[string]any {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return append([]map[string]any(nil), sc.starts...)
}

// bridgeFrames returns the frame types bridge connection i (0-based, in the
// order the fake bridge accepted them) received, once the fake bridge has read
// that connection to its end: the analogue of TS channels[i].sent. A host
// frame is written to its own bridge's connection, but the fake bridge reads
// each connection on its own goroutine, possibly well after the host call
// that wrote it returned, so only a finished connection's record is complete.
func (sc *tsScenario) bridgeFrames(i int) []string {
	sc.t.Helper()
	sc.waitFor(fmt.Sprintf("bridge connection %d to end", i), func() bool {
		c := sc.srv.Conns()
		return len(c) > i && c[i].Closed
	})
	return sc.srv.Conns()[i].Frames
}

// waitBridgeConnsEnded waits (bounded, like TS vi.waitFor) until the fake
// bridge has read every authenticated connection to its end. The fake bridge
// records a host frame on that connection's own read loop, after the host call
// that wrote it may have returned; once a connection ended, every frame the
// host wrote on it is recorded, in order. Call it after the session's
// DoStop/DoDestroy (the bridge closes the connection on stop and destroy).
func waitBridgeConnsEnded(t *testing.T, srv *bridgetest.Server) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		ended := true
		for _, c := range srv.Conns() {
			if c.Authenticated && !c.Closed {
				ended = false
			}
		}
		if ended {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the fake bridge did not read every connection to its end: %+v", srv.Conns())
		}
	}
}

func (sc *tsScenario) frameTypes() []string {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return append([]string(nil), sc.frames...)
}

// waitFor polls cond for up to five seconds (TS vi.waitFor).
func (sc *tsScenario) waitFor(what string, cond func() bool) {
	sc.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	sc.t.Fatalf("timed out waiting for %s", what)
}

func (sc *tsScenario) waitToolResults(n int) []map[string]any {
	sc.t.Helper()
	sc.waitFor("tool-result frames", func() bool { sc.mu.Lock(); defer sc.mu.Unlock(); return len(sc.toolResults) >= n })
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return append([]map[string]any(nil), sc.toolResults...)
}

func (sc *tsScenario) env(i int) map[string]string {
	sc.sb.mu.Lock()
	defer sc.sb.mu.Unlock()
	if i >= len(sc.sb.spawnEnvs) {
		sc.t.Fatalf("spawn %d: only %d spawns", i, len(sc.sb.spawnEnvs))
	}
	return sc.sb.spawnEnvs[i]
}

func tsJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func tsAwait(t *testing.T, c harness.PromptControl) {
	t.Helper()
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not settle")
	}
	if c.Err() != nil {
		t.Fatalf("turn error: %v", c.Err())
	}
}

// coldRestoreScript is the bridge side of a cold restore: the first start
// establishes the native session, a later start (the restore, prompt-free)
// answers with the restoration event (TS emitColdRestoration).
func coldRestoreScript(n int, turn *bridgetest.Turn, start map[string]any) {
	if n == 1 {
		turn.Emit(map[string]any{"type": "bridge-thread", "threadId": "acp-session-1"})
		turn.Emit(tsFinishFrame("end_turn"))
		return
	}
	if rm, _ := start["recoveryMode"].(map[string]any); rm != nil && rm["type"] == "cold-restore" {
		turn.Emit(map[string]any{"type": "bridge-thread", "threadId": "acp-session-1"})
		turn.Emit(map[string]any{"type": "raw", "rawValue": map[string]any{"type": "acp-session-restored", "method": "resume"}})
		turn.Emit(tsFinishFrame("acp-session-restored"))
		return
	}
	turn.Emit(tsFinishFrame("end_turn"))
}

// TestTSACPHarnessScenarios drives the acp-harness.test.ts scenarios that need
// a scripted bridge (cold restore, pending continuations, HarnessAgent-level
// runs) from one table: each row is one TS case, run against its own scenario.
func TestTSACPHarnessScenarios(t *testing.T) {
	for _, row := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > materializes install-command skills relative to the private agent home
		{"install-command skills relative to the private agent home", tsScenarioInstallCommandSkills},
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > persists prompt-free cold state and restores with fresh Gateway credentials before the next turn
		{"prompt-free cold state restores with fresh Gateway credentials", tsScenarioColdStateFreshGatewayCredentials},
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > submits converted output once while preserving raw results and complete response content
		{"converted output is submitted once", tsScenarioConvertedOutputSubmittedOnce},
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > preserves a pending client tool result across cross-process continuation with conversion %s
		{"pending client tool result across cross-process continuation, conversion false and true", func(t *testing.T) {
			for _, conversion := range []bool{false, true} {
				t.Run(fmt.Sprintf("conversion %t", conversion), func(t *testing.T) { tsScenarioPendingClientToolResult(t, conversion) })
			}
		}},
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > preserves a pending native approval across cross-process continuation
		{"pending native approval across cross-process continuation", tsScenarioPendingNativeApproval},
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > executes host tools in the framework and returns only the final generator value
		{"host tools run in the framework, only the final generator value returns", tsScenarioHostToolGenerator},
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > pauses a non-executable tool and continues the same live ACP turn
		{"non-executable tool pauses and continues the same live turn", tsScenarioPauseNonExecutableTool},
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > propagates an unsupported cold restore error and terminates the replacement bridge
		{"unsupported cold restore error terminates the replacement bridge", tsScenarioUnsupportedColdRestore},
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > uses new placeholders after a brokered cold restore changes credential names
		{"new placeholders after a brokered cold restore", tsScenarioNewPlaceholdersAfterColdRestore},
	} {
		t.Run(row.name, row.run)
	}
}

// TestTSACPHarnessScenariosStoppedBridgeReadsStopLate runs the two cold-restore
// scenarios with the stopped bridge reading its `stop` only after the host
// spawned the replacement bridge (CI run 49738001137: "replacement bridge
// frames = [stop start destroy]" and "last frame sent = \"start\", want stop").
// DoStop writes `stop` to the stopped bridge's own connection and returns
// without waiting for the bridge to read it once the bridge process has
// exited, exactly as TS terminateBridge does; the scenarios must therefore read
// each bridge connection's own frames (TS `channel.sent`), not one list merged
// across connections in the order the fake bridge happened to read them.
func TestTSACPHarnessScenariosStoppedBridgeReadsStopLate(t *testing.T) {
	t.Run("unsupported cold restore", func(t *testing.T) { tsScenarioUnsupportedColdRestoreLag(t, newTSBridgeLag()) })
	t.Run("prompt-free cold state", func(t *testing.T) { tsScenarioColdStateFreshGatewayCredentialsLag(t, newTSBridgeLag()) })
}

// Go idiom: the fake sandbox's $HOME is /home/vercel-sandbox (TS: /home/agent),
// so the expected path is the TS path with that home.
func tsScenarioInstallCommandSkills(t *testing.T) {
	sc := newTSScenario(t, func(_ int, turn *bridgetest.Turn, _ map[string]any) { turn.Emit(tsFinishFrame("end_turn")) })
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "cursor-skills-acp"
		s.Source = Source{Type: SourceInstallCommand, Command: "curl https://cursor.com/install -fsS | bash"}
		s.Executable = "agent"
		s.Args = []string{"--disable-auto-update", "acp"}
	}))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-1", SandboxSession: sc.sb, SessionWorkDir: "/workspace/user-project"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.DoDestroy(context.Background()) }()
	ctl, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
		TurnSettings: harness.TurnSettings{Skills: []harness.Skill{{Name: "release-notes", Description: "Prepare release notes.", Content: "Use active voice."}}, Tools: []harness.ToolSpec{}},
		Prompt:       harness.TextPrompt("Draft release notes."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	tsAwait(t, ctl)
	path := "/home/vercel-sandbox/.ai-sdk-harness/.harness-bootstrap/cursor-skills-acp/home/.agents/skills/release-notes/SKILL.md"
	want := "---\nname: release-notes\ndescription: Prepare release notes.\n---\n\nUse active voice."
	sc.sb.mu.Lock()
	got, ok := sc.sb.files[path]
	sc.sb.mu.Unlock()
	if !ok || got != want {
		t.Fatalf("SKILL.md at %s = %q (present %v), want %q", path, got, ok, want)
	}
}

func tsScenarioUnsupportedColdRestore(t *testing.T) { tsScenarioUnsupportedColdRestoreLag(t, nil) }

func tsScenarioUnsupportedColdRestoreLag(t *testing.T, lag *tsBridgeLag) {
	const message = "Cold ACP session restoration requires the agent to advertise sessionCapabilities.resume or loadSession; a fresh unrelated ACP session will not be created."
	sc := newTSScenarioLag(t, func(n int, turn *bridgetest.Turn, _ map[string]any) {
		if n == 1 {
			turn.Emit(map[string]any{"type": "bridge-thread", "threadId": "acp-session-1"})
			turn.Emit(tsFinishFrame("end_turn"))
			return
		}
		turn.Emit(map[string]any{"type": "error", "error": map[string]any{"name": "AI_HarnessBridgeCapabilityUnsupportedError", "message": message}})
	}, lag)
	h, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "unsupported-cold-acp" }))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	first, err := h.DoStart(ctx, harness.StartOptions{SessionID: "session-1", SandboxSession: sc.sb, SessionWorkDir: "/workspace/user-project"})
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := first.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Establish a native session."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	tsAwait(t, ctl)
	resumeFrom, err := first.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}

	_, err = h.DoStart(ctx, harness.StartOptions{SessionID: "session-1", SandboxSession: sc.sb, SessionWorkDir: "/workspace/user-project", ResumeFrom: resumeFrom})
	var unsupported *harness.CapabilityUnsupportedError
	if !errors.As(err, &unsupported) {
		t.Fatalf("DoStart error = %v, want *CapabilityUnsupportedError", err)
	}
	// The replacement bridge received the cold-restore start, then destroy
	// (TS replacementChannel.sent), on its own connection: the second one.
	if f := sc.bridgeFrames(1); !reflect.DeepEqual(f, []string{"start", "destroy"}) {
		t.Fatalf("replacement bridge frames = %v, want [start destroy]", f)
	}
	if n := len(sc.srv.Conns()); n != 2 {
		t.Fatalf("bridge connections = %d, want 2 (one per bridge, no reconnect)", n)
	}
	starts := sc.startFrames()
	if !reflect.DeepEqual(starts[1]["recoveryMode"], map[string]any{"type": "cold-restore", "acpSessionId": "acp-session-1"}) {
		t.Fatalf("recoveryMode = %v", starts[1]["recoveryMode"])
	}
	if k := sc.sb.killed(); k != 2 {
		t.Fatalf("killed bridge processes = %d, want 2", k)
	}
}

func tsScenarioNewPlaceholdersAfterColdRestore(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "old-github-secret")
	t.Setenv("GITLAB_TOKEN", "")
	sc := newTSScenario(t, coldRestoreScript)
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "changing-credentials-acp"
		s.ForwardEnv = []string{}
		s.CredentialEnv = []string{"GITHUB_TOKEN", "GITLAB_TOKEN"}
		s.PermissionModeMapping = tsACPCodexMapping()
		s.CredentialBrokering = func(env, sandboxEnv, _ map[string]string) []harness.RequestTransformation {
			var out []harness.RequestTransformation
			for _, name := range []string{"GITHUB_TOKEN", "GITLAB_TOKEN"} {
				if env[name] == "" || sandboxEnv[name] == "" {
					continue
				}
				out = append(out, bearerTransformation("tokens.example", "", sandboxEnv[name], env[name]))
			}
			return out
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	first, err := h.DoStart(ctx, harness.StartOptions{SessionID: "session-1", SandboxSession: sc.sb, SessionWorkDir: "/workspace/user-project", PermissionMode: harness.PermissionModeAllowEdits})
	if err != nil {
		t.Fatal(err)
	}
	firstPlaceholder := sc.env(0)["GITHUB_TOKEN"]
	if !placeholderRE.MatchString(firstPlaceholder) {
		t.Fatalf("first placeholder = %q", firstPlaceholder)
	}
	ctl, err := first.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Remember this."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	tsAwait(t, ctl)
	resumeFrom, err := first.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		SandboxCredentialEnvironment map[string]string `json:"sandboxCredentialEnvironment"`
	}
	if err := json.Unmarshal(resumeFrom.Data, &data); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(data.SandboxCredentialEnvironment, map[string]string{"GITHUB_TOKEN": firstPlaceholder}) {
		t.Fatalf("sandboxCredentialEnvironment = %v", data.SandboxCredentialEnvironment)
	}

	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITLAB_TOKEN", "new-gitlab-secret")
	resumed, err := h.DoStart(ctx, harness.StartOptions{SessionID: "session-1", SandboxSession: sc.sb, SessionWorkDir: "/workspace/user-project", ResumeFrom: resumeFrom, PermissionMode: harness.PermissionModeAllowEdits})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resumed.DoDestroy(ctx) }()
	env := sc.env(1)
	newPlaceholder := env["GITLAB_TOKEN"]
	if !placeholderRE.MatchString(newPlaceholder) {
		t.Fatalf("new placeholder = %q", newPlaceholder)
	}
	if v, has := env["GITHUB_TOKEN"]; has && v != "" {
		t.Fatalf("GITHUB_TOKEN in the replacement bridge env = %q, want absent", v)
	}
	if strings.Contains(tsJSON(t, env), "new-gitlab-secret") {
		t.Fatal("the replacement bridge env contains the real secret")
	}
	sc.sb.addReqTransMu.Lock()
	calls := append([][]harness.RequestTransformation(nil), sc.sb.addReqTrans...)
	sc.sb.addReqTransMu.Unlock()
	if len(calls) < 2 || !reflect.DeepEqual(calls[1], []harness.RequestTransformation{bearerTransformation("tokens.example", "", newPlaceholder, "new-gitlab-secret")}) {
		t.Fatalf("addRequestTransformations calls = %+v, want the 2nd to be the new placeholder rule", calls)
	}
	next, err := resumed.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var nextData struct {
		SandboxCredentialEnvironment map[string]string `json:"sandboxCredentialEnvironment"`
	}
	if err := json.Unmarshal(next.Data, &nextData); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(nextData.SandboxCredentialEnvironment, map[string]string{"GITLAB_TOKEN": newPlaceholder}) {
		t.Fatalf("sandboxCredentialEnvironment after restore = %v", nextData.SandboxCredentialEnvironment)
	}
}

// Go idiom: client-app version is the package Version (the TS test pins
// 0.0.0-test); $HOME of the fake sandbox is /home/vercel-sandbox (TS /home/agent).
func tsScenarioColdStateFreshGatewayCredentials(t *testing.T) {
	tsScenarioColdStateFreshGatewayCredentialsLag(t, nil)
}

func tsScenarioColdStateFreshGatewayCredentialsLag(t *testing.T, lag *tsBridgeLag) {
	t.Setenv("AI_GATEWAY_API_KEY", "gateway-key-before-stop")
	t.Setenv("AI_GATEWAY_BASE_URL", "https://gateway.example/custom")
	sc := newTSScenarioLag(t, func(n int, turn *bridgetest.Turn, start map[string]any) {
		if n == 3 {
			turn.Emit(map[string]any{"type": "text-start", "id": "answer"})
			turn.Emit(map[string]any{"type": "text-delta", "id": "answer", "delta": "cedar-lantern"})
			turn.Emit(map[string]any{"type": "text-end", "id": "answer"})
			turn.Emit(tsFinishFrame("end_turn"))
			return
		}
		coldRestoreScript(n, turn, start)
	}, lag)
	var prepared int
	var pmu sync.Mutex
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "cold-gateway-acp"
		s.PrepareSandbox = func(context.Context, PrepareSandboxOptions) error { pmu.Lock(); prepared++; pmu.Unlock(); return nil }
		s.Auth = harness.Authentication{Mode: harness.AuthModeAIGateway}
		s.ForwardEnv = []string{}
		s.SessionMeta = map[string]any{"profile": "restored"}
		s.PermissionModeMapping = tsACPCodexMapping()
		s.ProviderAuthentication = &ProviderAuthentication{GatewayEnv: map[string]any{}}
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	skills := []harness.Skill{{Name: "cold-context", Description: "Preserve cold context.", Content: "Use the restored context."}}
	firstSession, err := h.DoStart(ctx, harness.StartOptions{SessionID: "session-1", SandboxSession: sc.sb, SessionWorkDir: "/workspace/user-project", PermissionMode: harness.PermissionModeAllowEdits})
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := firstSession.DoPromptTurn(ctx, harness.PromptTurnOptions{
		TurnSettings: harness.TurnSettings{Skills: skills, Instructions: "Retain facts across native session restoration.",
			Tools: []harness.ToolSpec{{Name: "firstTool", Description: "The first-turn tool.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}}}}}},
		Prompt: harness.TextPrompt("Remember the private phrase cedar-lantern."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	tsAwait(t, ctl)

	stopped, err := firstSession.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	serializedStopped := tsJSON(t, stopped)
	var sdata map[string]any
	if err := json.Unmarshal(stopped.Data, &sdata); err != nil {
		t.Fatal(err)
	}
	cold, _ := sdata["coldSession"].(map[string]any)
	tools, _ := cold["tools"].([]any)
	if sdata["acpSessionId"] != "acp-session-1" || cold["version"] != float64(1) || cold["permissionMode"] != "allow-edits" ||
		len(tools) != 1 || tools[0].(map[string]any)["name"] != "firstTool" || sdata["initialGuidanceApplied"] != true ||
		sdata["skillsDirectory"] != "/home/vercel-sandbox/.agents/skills" {
		t.Fatalf("stopped data = %v", sdata)
	}
	for _, absent := range []string{"bridge", "turnStartConfig"} {
		if _, has := sdata[absent]; has {
			t.Fatalf("stopped data has %q", absent)
		}
	}
	for _, secret := range []string{"Remember the private phrase cedar-lantern.", "gateway-key-before-stop", "clientApp"} {
		if strings.Contains(serializedStopped, secret) {
			t.Fatalf("stopped state contains %q: %s", secret, serializedStopped)
		}
	}
	// TS expects firstChannel.sent.at(-1) to be stop here. The first bridge's
	// connection is checked below, once the fake bridge has read it to its end
	// (it may read stop only after the replacement was spawned).
	writeCount := sc.sb.writes()

	t.Setenv("AI_GATEWAY_API_KEY", "gateway-key-after-stop")
	type started struct {
		sess harness.Session
		err  error
	}
	done := make(chan started, 1)
	go func() {
		s, err := h.DoStart(ctx, harness.StartOptions{SessionID: "session-1", SandboxSession: sc.sb, SessionWorkDir: "/workspace/user-project", ResumeFrom: stopped, PermissionMode: harness.PermissionModeAllowEdits})
		done <- started{s, err}
	}()
	var resumed started
	select {
	case resumed = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cold restore did not finish")
	}
	if resumed.err != nil {
		t.Fatal(resumed.err)
	}
	defer func() { _ = resumed.sess.DoDestroy(ctx) }()
	if f := sc.bridgeFrames(0); len(f) == 0 || f[len(f)-1] != "stop" {
		t.Fatalf("first bridge frames = %v, want the last to be stop", f)
	}
	pmu.Lock()
	if prepared != 2 {
		t.Fatalf("PrepareSandbox calls = %d, want 2", prepared)
	}
	pmu.Unlock()
	restore := sc.startFrames()[1]
	serializedRestore := tsJSON(t, restore)
	rtools, _ := restore["tools"].([]any)
	tsc, _ := restore["turnStartConfig"].(map[string]any)
	if restore["type"] != "start" || len(restore["prompt"].([]any)) != 0 || restore["permissionMode"] != "allow-edits" ||
		len(rtools) != 1 || rtools[0].(map[string]any)["name"] != "firstTool" ||
		tsc == nil || len(tsc["prompt"].([]any)) != 0 ||
		!reflect.DeepEqual(restore["recoveryMode"], map[string]any{"type": "cold-restore", "acpSessionId": "acp-session-1"}) {
		t.Fatalf("restore frame = %s", serializedRestore)
	}
	for _, secret := range []string{"gateway-key-before-stop", "clientApp", "gateway-key-after-stop"} {
		if strings.Contains(serializedRestore, secret) {
			t.Fatalf("restore frame contains %q", secret)
		}
	}
	if _, has := restore["sessionMeta"]; has {
		t.Fatal("restore frame has sessionMeta")
	}
	env := sc.env(1)
	var bridgeConfig map[string]any
	if err := json.Unmarshal([]byte(env[BridgeConfigurationEnv]), &bridgeConfig); err != nil {
		t.Fatal(err)
	}
	pa, _ := bridgeConfig["providerAuthentication"].(map[string]any)
	meta, _ := bridgeConfig["sessionMeta"].(map[string]any)
	if pa["type"] != "ai-gateway" || !reflect.DeepEqual(pa["env"], map[string]any{}) || meta["profile"] != "restored" {
		t.Fatalf("bridge configuration = %v", bridgeConfig)
	}
	if env["AI_SDK_ACP_GATEWAY_API_KEY"] != "gateway-key-after-stop" || env["AI_SDK_ACP_GATEWAY_BASE_URL"] != "https://gateway.example/custom" ||
		env["AI_SDK_ACP_CLIENT_APP_NAME"] != "ai-sdk-harness-acp" || env["AI_SDK_ACP_CLIENT_APP_VERSION"] != Version {
		t.Fatalf("spawn env = %v", env)
	}
	if got := sc.sb.writes(); got != writeCount {
		t.Fatalf("sandbox writes = %d, want %d (no rewrite on restore): %v", got, writeCount, sc.sb.paths)
	}

	var evMu sync.Mutex
	var events []string
	ctl2, err := resumed.sess.DoPromptTurn(ctx, harness.PromptTurnOptions{
		TurnSettings: harness.TurnSettings{Skills: skills, Instructions: "Retain facts across native session restoration.",
			Tools: []harness.ToolSpec{{Name: "secondTool", Description: "A legitimate next-turn catalog change.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}}}}},
		Prompt: harness.TextPrompt("What phrase did I ask you to remember?"),
		Emit:   func(p harness.StreamPart) { evMu.Lock(); events = append(events, p.PartType()); evMu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	tsAwait(t, ctl2)
	next := sc.startFrames()[2]
	ntools, _ := next["tools"].([]any)
	if !reflect.DeepEqual(promptTexts(next), []string{"What phrase did I ask you to remember?"}) || len(ntools) != 1 || ntools[0].(map[string]any)["name"] != "secondTool" {
		t.Fatalf("second turn start = %s", tsJSON(t, next))
	}
	if strings.Contains(tsJSON(t, next), "<session-guidance>") {
		t.Fatal("the second turn start carries prompt guidance")
	}
	evMu.Lock()
	if !reflect.DeepEqual(events, []string{"text-start", "text-delta", "text-end", "finish"}) {
		t.Fatalf("events = %v", events)
	}
	evMu.Unlock()

	restopped, err := resumed.sess.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rdata map[string]any
	if err := json.Unmarshal(restopped.Data, &rdata); err != nil {
		t.Fatal(err)
	}
	rest, _ := rdata["restoration"].(map[string]any)
	rcold, _ := rdata["coldSession"].(map[string]any)
	rctools, _ := rcold["tools"].([]any)
	if rest["method"] != "resume" || len(rctools) != 1 || rctools[0].(map[string]any)["name"] != "secondTool" {
		t.Fatalf("restopped data = %v", rdata)
	}
	if strings.Contains(tsJSON(t, restopped), "gateway-key-after-stop") {
		t.Fatal("restopped state contains the gateway key")
	}
}

// ---- HarnessAgent-level scenarios ------------------------------------------

// tsHostInputStep is the bridge's pause: a tool-calls finish-step with the
// raw reason "host-input" (the bridge waits for the host).
func tsHostInputStep() map[string]any {
	return map[string]any{"type": "finish-step", "finishReason": map[string]any{"unified": "tool-calls", "raw": "host-input"},
		"usage": tsUnknownUsage(), "harnessMetadata": map[string]any{"acp": map[string]any{"inferredStep": true}}}
}

func tsToolsFinish() []map[string]any {
	return []map[string]any{
		{"type": "finish-step", "finishReason": map[string]any{"unified": "tool-calls", "raw": "tool-calls"}, "usage": tsUnknownUsage()},
		tsFinishFrame("end_turn"),
	}
}

func tsNewAgent(t *testing.T, h harness.Harness, perm harness.PermissionMode, tools map[string]types.Tool) *harness.Agent {
	t.Helper()
	a, err := harness.NewAgent(harness.AgentSettings{Harness: h, PermissionMode: perm, UserTools: tools})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func tsNewSession(t *testing.T, a *harness.Agent, sc *tsScenario, opts harness.CreateSessionOptions) *harness.AgentSession {
	t.Helper()
	opts.SandboxSession = sc.sb
	s, err := a.CreateSession(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Destroy(context.Background()) })
	return s
}

// tsCollect reads a stream to its end and returns every chunk.
func tsCollect(t *testing.T, r interface{ FullStream() provider.TextStream }) []provider.StreamChunk {
	t.Helper()
	var out []provider.StreamChunk
	for {
		c, err := r.FullStream().Next()
		if err != nil {
			return out
		}
		out = append(out, *c)
	}
}

func tsContentOutput() *types.ToolResultOutput {
	return &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
		types.TextContentBlock{Text: "marker"},
		types.FileContentBlock{MediaType: "image/png", Data: []byte{1, 2, 3}},
	}}
}

// the wire form of tsContentOutput (TS `output`)
func tsContentOutputWire() map[string]any {
	return map[string]any{"type": "content", "value": []any{
		map[string]any{"type": "text", "text": "marker"},
		map[string]any{"type": "file", "mediaType": "image/png", "data": map[string]any{"type": "data", "data": "AQID"}},
	}}
}

func tsAcpHarness(t *testing.T, mut ...func(*Settings)) harness.Harness {
	t.Helper()
	h, err := CreateACP(testSettings(append([]func(*Settings){func(s *Settings) { s.HarnessID = "codex-acp" }}, mut...)...))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func tsScenarioConvertedOutputSubmittedOnce(t *testing.T) {
	var executes, converts int
	var cmu sync.Mutex
	var sc *tsScenario
	sc = newTSScenario(t, func(_ int, turn *bridgetest.Turn, _ map[string]any) {
		turn.Emit(map[string]any{"type": "stream-start"})
		turn.Emit(map[string]any{"type": "tool-call", "toolCallId": "call", "toolName": "inspect", "input": "{}", "providerExecuted": false})
		sc.waitToolResults(1)
		turn.Emit(map[string]any{"type": "tool-result", "toolCallId": "call", "toolName": "inspect", "result": map[string]any{"status": "ready"}})
		for _, f := range tsToolsFinish() {
			turn.Emit(f)
		}
	})
	a := tsNewAgent(t, tsAcpHarness(t), "", map[string]types.Tool{"inspect": {
		Name: "inspect", Parameters: map[string]any{"type": "object", "properties": map[string]any{}},
		Execute: func(context.Context, map[string]any, types.ToolExecutionOptions) (any, error) {
			cmu.Lock()
			executes++
			cmu.Unlock()
			return map[string]any{"status": "ready"}, nil
		},
		ToModelOutput: func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			cmu.Lock()
			converts++
			cmu.Unlock()
			return tsContentOutput(), nil
		},
	}})
	session := tsNewSession(t, a, sc, harness.CreateSessionOptions{})
	res, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Inspect the image.", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	_ = tsCollect(t, res)
	if err := res.Err(); err != nil {
		t.Fatal(err)
	}
	frame := sc.waitToolResults(1)[0]
	want := map[string]any{"type": "tool-result", "toolCallId": "call", "output": map[string]any{"status": "ready"},
		"toolResult": map[string]any{"type": "tool-result", "toolCallId": "call", "toolName": "inspect", "output": tsContentOutputWire()}}
	if !reflect.DeepEqual(frame, want) {
		t.Fatalf("tool-result frame = %s\nwant %s", tsJSON(t, frame), tsJSON(t, want))
	}
	cmu.Lock()
	if executes != 1 || converts != 1 {
		t.Fatalf("execute calls = %d, toModelOutput calls = %d, want 1 and 1", executes, converts)
	}
	cmu.Unlock()
	if trs := res.ToolResults(); len(trs) != 1 || !reflect.DeepEqual(trs[0].Result, map[string]any{"status": "ready"}) {
		t.Fatalf("toolResults = %+v", trs)
	}
	found := false
	for _, m := range res.ResponseMessages() {
		var j map[string]any
		_ = json.Unmarshal([]byte(tsJSON(t, m)), &j)
		content, _ := j["content"].([]any)
		if j["role"] == "tool" && len(content) == 1 {
			c, _ := content[0].(map[string]any)
			if c["type"] == "tool-result" && c["toolCallId"] == "call" && c["toolName"] == "inspect" && reflect.DeepEqual(c["output"], tsContentOutputWire()) {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("response messages lack the tool message with the converted output: %s", tsJSON(t, res.ResponseMessages()))
	}
}

func tsScenarioPendingClientToolResult(t *testing.T, convert bool) {
	var converts int
	var cmu sync.Mutex
	sc := newTSScenario(t, func(_ int, turn *bridgetest.Turn, _ map[string]any) {
		turn.Emit(map[string]any{"type": "stream-start"})
		turn.Emit(map[string]any{"type": "tool-call", "toolCallId": "client-call", "toolName": "clientTool", "input": `{"key":"answer"}`, "providerExecuted": false})
		turn.Emit(tsHostInputStep())
	})
	clientTool := types.Tool{Name: "clientTool", Description: "Get a value from the client.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}}, "required": []any{"key"}}}
	if convert {
		clientTool.ToModelOutput = func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			cmu.Lock()
			converts++
			cmu.Unlock()
			return tsContentOutput(), nil
		}
	}
	h := tsAcpHarness(t)
	tools := map[string]types.Tool{"clientTool": clientTool}
	firstAgent := tsNewAgent(t, h, "", tools)
	firstSession := tsNewSession(t, firstAgent, sc, harness.CreateSessionOptions{SessionID: "session-1"})
	first, err := firstAgent.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Use the client tool.", HarnessSession: firstSession}})
	if err != nil {
		t.Fatal(err)
	}
	_ = tsCollect(t, first)
	continueFrom, err := firstSession.SuspendTurn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(continueFrom.PendingToolResults, []harness.PendingToolResult{{ToolCallID: "client-call", ToolName: "clientTool", Input: `{"key":"answer"}`}}) {
		t.Fatalf("pendingToolResults = %+v", continueFrom.PendingToolResults)
	}

	secondAgent := tsNewAgent(t, h, "", tools)
	secondSession := tsNewSession(t, secondAgent, sc, harness.CreateSessionOptions{SessionID: "session-1", ContinueFrom: continueFrom})
	output := &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]any{"value": float64(42)}}
	wantOutput, wantWire := any(map[string]any{"value": float64(42)}), any(map[string]any{"type": "json", "value": map[string]any{"value": float64(42)}})
	if convert {
		output, wantOutput, wantWire = tsContentOutput(), tsContentOutputWire(), tsContentOutputWire()
	}
	type contResult struct {
		chunks []provider.StreamChunk
		err    error
	}
	done := make(chan contResult, 1)
	go func() {
		continued, err := secondAgent.ContinueStream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: secondSession}}, nil,
			[]types.ToolResultContent{{ToolCallID: "client-call", ToolName: "clientTool", Output: output}})
		if err != nil {
			done <- contResult{err: err}
			return
		}
		done <- contResult{chunks: tsCollect(t, continued), err: continued.Err()}
	}()
	frame := sc.waitToolResults(1)[0]
	want := map[string]any{"type": "tool-result", "toolCallId": "client-call", "output": wantOutput,
		"toolResult": map[string]any{"type": "tool-result", "toolCallId": "client-call", "toolName": "clientTool", "output": wantWire}}
	if !reflect.DeepEqual(frame, want) {
		t.Fatalf("tool-result frame = %s\nwant %s", tsJSON(t, frame), tsJSON(t, want))
	}
	sc.emit(map[string]any{"type": "tool-result", "toolCallId": "client-call", "toolName": "clientTool", "result": wantOutput, "providerExecuted": false})
	sc.emit(tsToolsFinish()...)
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("continued turn did not finish")
	}
	cmu.Lock()
	defer cmu.Unlock()
	if converts != 0 {
		t.Fatalf("toModelOutput calls = %d, want 0 (the continuation output is already converted)", converts)
	}
}

func tsScenarioPendingNativeApproval(t *testing.T) {
	sc := newTSScenario(t, func(_ int, turn *bridgetest.Turn, _ map[string]any) {
		turn.Emit(map[string]any{"type": "stream-start"})
		turn.Emit(map[string]any{"type": "tool-call", "toolCallId": "native-call", "toolName": "bash", "input": `{"command":"pwd"}`, "providerExecuted": true})
		turn.Emit(map[string]any{"type": "tool-approval-request", "approvalId": "native-approval", "toolCallId": "native-call"})
		turn.Emit(tsHostInputStep())
	})
	bash := harness.BuiltinTool{NativeName: "shell", ToolUseKind: harness.BuiltinToolUseKindBash}
	bash.Name = "bash"
	bash.Description = "Execute a command"
	bash.Parameters = map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}, "required": []any{"command"}}
	h := tsAcpHarness(t, func(s *Settings) {
		s.BuiltinTools = map[string]harness.BuiltinTool{"bash": bash}
		s.PermissionModeMapping = tsACPCodexMapping()
	})
	firstAgent := tsNewAgent(t, h, harness.PermissionModeAllowEdits, nil)
	firstSession := tsNewSession(t, firstAgent, sc, harness.CreateSessionOptions{SessionID: "session-1"})
	first, err := firstAgent.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Run pwd.", HarnessSession: firstSession}})
	if err != nil {
		t.Fatal(err)
	}
	_ = tsCollect(t, first)
	continueFrom, err := firstSession.SuspendTurn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if !reflect.DeepEqual(continueFrom.PendingToolApprovals, []harness.PendingToolApproval{{ApprovalID: "native-approval", ToolCallID: "native-call", ToolName: "bash", Input: `{"command":"pwd"}`, Kind: "builtin", ProviderExecuted: &yes}}) {
		t.Fatalf("pendingToolApprovals = %+v", continueFrom.PendingToolApprovals)
	}
	secondAgent := tsNewAgent(t, h, harness.PermissionModeAllowEdits, nil)
	secondSession := tsNewSession(t, secondAgent, sc, harness.CreateSessionOptions{SessionID: "session-1", ContinueFrom: continueFrom})
	done := make(chan error, 1)
	go func() {
		continued, err := secondAgent.ContinueStream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: secondSession}},
			[]types.ToolApprovalResponseContent{{ApprovalID: "native-approval", Approved: true}}, nil)
		if err != nil {
			done <- err
			return
		}
		_ = tsCollect(t, continued)
		// TS awaits only the collected parts; its tool-result then finish without
		// a finish-step makes result.finish() fail the result with an error part
		// (unclosed step content), which collectStream does not throw. Go reports
		// the same condition from Err(), so Err() is not asserted here.
		done <- nil
	}()
	sc.waitFor("tool-approval-response frame", func() bool { sc.mu.Lock(); defer sc.mu.Unlock(); return len(sc.approvals) >= 1 })
	sc.mu.Lock()
	got := sc.approvals[0]
	sc.mu.Unlock()
	if !reflect.DeepEqual(got, map[string]any{"type": "tool-approval-response", "approvalId": "native-approval", "approved": true}) {
		t.Fatalf("approval frame = %v", got)
	}
	sc.emit(map[string]any{"type": "tool-result", "toolCallId": "native-call", "toolName": "bash", "result": map[string]any{"output": "/workspace/user-project"}, "providerExecuted": true},
		tsFinishFrame("end_turn"))
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("continued turn did not finish")
	}
}

func tsScenarioHostToolGenerator(t *testing.T) {
	var sc *tsScenario
	sc = newTSScenario(t, func(_ int, turn *bridgetest.Turn, _ map[string]any) {
		turn.Emit(map[string]any{"type": "stream-start"})
		turn.Emit(map[string]any{"type": "tool-call", "toolCallId": "weather-call", "toolName": "weather", "input": `{"city":"Lima"}`, "providerExecuted": false})
		sc.waitToolResults(1)
		turn.Emit(map[string]any{"type": "tool-result", "toolCallId": "weather-call", "toolName": "weather", "result": map[string]any{"state": "ready", "celsius": float64(19)}})
		for _, f := range tsToolsFinish() {
			turn.Emit(f)
		}
	})
	a := tsNewAgent(t, tsAcpHarness(t), "", map[string]types.Tool{"weather": {
		Name: "weather", Parameters: map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []any{"city"}},
		Execute: types.StreamingExecutor(func(context.Context, map[string]any, types.ToolExecutionOptions) iter.Seq2[any, error] {
			return func(yield func(any, error) bool) {
				if !yield(map[string]any{"state": "loading"}, nil) {
					return
				}
				yield(map[string]any{"state": "ready", "celsius": float64(19)}, nil)
			}
		}),
	}})
	session := tsNewSession(t, a, sc, harness.CreateSessionOptions{})
	res, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Use weather for Lima.", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	chunks := tsCollect(t, res)
	if err := res.Err(); err != nil {
		t.Fatal(err)
	}
	frames := sc.waitToolResults(1)
	if len(frames) != 1 || !reflect.DeepEqual(frames[0], map[string]any{"type": "tool-result", "toolCallId": "weather-call", "output": map[string]any{"state": "ready", "celsius": float64(19)}}) {
		t.Fatalf("tool-result frames = %s, want exactly the final generator value", tsJSON(t, frames))
	}
	var prelim []any
	for _, c := range chunks {
		if c.Type == provider.ChunkTypeToolResult && c.ToolResult != nil && c.ToolResult.Preliminary {
			prelim = append(prelim, c.ToolResult.Result)
		}
	}
	if !reflect.DeepEqual(prelim, []any{map[string]any{"state": "loading"}, map[string]any{"state": "ready", "celsius": float64(19)}}) {
		t.Fatalf("preliminary results = %s", tsJSON(t, prelim))
	}
	if n := len(res.ToolCalls()); n != 1 {
		t.Fatalf("toolCalls = %d, want 1", n)
	}
}

func tsScenarioPauseNonExecutableTool(t *testing.T) {
	sc := newTSScenario(t, func(_ int, turn *bridgetest.Turn, _ map[string]any) {
		turn.Emit(map[string]any{"type": "stream-start"})
		turn.Emit(map[string]any{"type": "tool-call", "toolCallId": "client-call", "toolName": "clientTool", "input": `{"question":"name"}`, "providerExecuted": false})
		turn.Emit(tsHostInputStep())
	})
	a := tsNewAgent(t, tsAcpHarness(t), "", map[string]types.Tool{"clientTool": {Name: "clientTool",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{"question": map[string]any{"type": "string"}}, "required": []any{"question"}}}})
	session := tsNewSession(t, a, sc, harness.CreateSessionOptions{})
	first, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Use the client tool.", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	_ = tsCollect(t, first)
	if !session.HasUnfinishedTurn() {
		t.Fatal("the paused turn is not unfinished")
	}
	output := &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]any{"answer": "Ada"}}
	done := make(chan error, 1)
	go func() {
		continued, err := a.ContinueStream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session}}, nil,
			[]types.ToolResultContent{{ToolCallID: "client-call", ToolName: "clientTool", Output: output}})
		if err != nil {
			done <- err
			return
		}
		_ = tsCollect(t, continued)
		done <- continued.Err()
	}()
	frame := sc.waitToolResults(1)[0]
	want := map[string]any{"type": "tool-result", "toolCallId": "client-call", "output": map[string]any{"answer": "Ada"},
		"toolResult": map[string]any{"type": "tool-result", "toolCallId": "client-call", "toolName": "clientTool", "output": map[string]any{"type": "json", "value": map[string]any{"answer": "Ada"}}}}
	if !reflect.DeepEqual(frame, want) {
		t.Fatalf("tool-result frame = %s\nwant %s", tsJSON(t, frame), tsJSON(t, want))
	}
	if f := sc.frameTypes(); f[len(f)-1] != "tool-result" {
		t.Fatalf("last frame sent = %q, want tool-result", f[len(f)-1])
	}
	sc.emit(map[string]any{"type": "tool-result", "toolCallId": "client-call", "toolName": "clientTool", "result": map[string]any{"answer": "Ada"}})
	sc.emit(tsToolsFinish()...)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("continued turn did not finish")
	}
	if session.HasUnfinishedTurn() {
		t.Fatal("the session still has an unfinished turn")
	}
}
