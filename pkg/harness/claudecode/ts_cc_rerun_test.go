package claudecode_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

// continuation starts a session from an empty continue-turn state and reruns
// the turn (TS doContinueTurn with no pending work).
func (sc *ccScenario) rerun(startOpts harness.StartOptions) map[string]any {
	sc.t.Helper()
	sess := sc.start(startOpts)
	c, err := sess.DoContinueTurn(sc.t.Context(), harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}})
	if err != nil {
		sc.t.Fatalf("DoContinueTurn: %v", err)
	}
	testwait.Recv(sc.t, c.Done())
	return sc.lastStart()
}

// attached detaches a fresh session and attaches a new one to the same bridge,
// then runs one prompt on it (TS: doDetach, doStart({resumeFrom}), doPromptTurn).
func (sc *ccScenario) attachedPrompt(text string) map[string]any {
	sc.t.Helper()
	first := sc.start(harness.StartOptions{})
	resume, err := first.DoDetach(sc.t.Context())
	if err != nil {
		sc.t.Fatal(err)
	}
	attached := sc.start(harness.StartOptions{ResumeFrom: resume})
	sc.prompt(attached, text, harness.TurnSettings{})
	return sc.lastStart()
}

// Rerun-of-a-continued-turn, attach and abort cases of claude-code-harness.test.ts.
func TestTSCCRerunAndAttach(t *testing.T) {
	dirs := claudecode.Settings{AdditionalDirectories: []string{"/vercel/sandbox/shared"}, StrictMCPConfig: ccBool(true), MaxBudgetUSD: ccFloat(0.5)}
	dirsWant := map[string]any{"additionalDirectories": []any{"/vercel/sandbox/shared"}, "strictMcpConfig": true, "maxBudgetUsd": 0.5}
	question := claudecode.Settings{QuestionTimeoutMs: ccInt(600000), ExcludeDynamicSections: ccBool(true)}
	questionWant := map[string]any{"questionTimeoutMs": 600000, "excludeDynamicSections": true}
	merge := func(a map[string]any, extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range a {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	cont := func(t *testing.T) harness.StartOptions {
		return harness.StartOptions{ContinueFrom: ccContinueState(t, map[string]any{})}
	}
	cases := []ccCase{
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends environment configuration and tool hints when rerunning a continued turn
		{name: "sends environment configuration and tool hints when rerunning a continued turn", settings: claudecode.Settings{
			Env: map[string]string{"DEPLOYMENT_ENV": "staging"}, ToolHints: map[string]claudecode.ToolHint{"search": {ReadOnly: ccBool(true)}},
		}, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.rerun(cont(t)), map[string]any{"env": map[string]any{"DEPLOYMENT_ENV": "staging"}, "toolHints": map[string]any{"search": map[string]any{"readOnly": true}}, "continue": true})
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends additional directories, strict MCP config, and the budget limit when rerunning a continued turn
		{name: "sends additional directories, strict MCP config, and the budget limit when rerunning a continued turn", settings: dirs, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.rerun(cont(t)), merge(dirsWant, map[string]any{"continue": true}))
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends additional directories, strict MCP config, and the budget limit after attaching
		{name: "sends additional directories, strict MCP config, and the budget limit after attaching", settings: dirs, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.attachedPrompt("hello again"), dirsWant)
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends the question timeout and excludeDynamicSections to the bridge
		{name: "sends the question timeout and excludeDynamicSections to the bridge", settings: question, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "hello"), questionWant)
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends the question timeout and excludeDynamicSections when rerunning a continued turn
		{name: "sends the question timeout and excludeDynamicSections when rerunning a continued turn", settings: question, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.rerun(cont(t)), merge(questionWant, map[string]any{"continue": true}))
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends the question timeout and excludeDynamicSections after attaching
		{name: "sends the question timeout and excludeDynamicSections after attaching", settings: question, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.attachedPrompt("hello again"), questionWant)
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > does not start a bridge turn when the signal is already aborted
		{name: "does not start a bridge turn when the signal is already aborted", run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{})
			ctx, cancel := context.WithCancelCause(t.Context())
			cancel(errors.New("stopped before start"))
			control, err := sess.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("never runs"), Emit: func(harness.StreamPart) {}})
			if err == nil {
				testwait.Recv(t, control.Done())
				err = control.Err()
			}
			if err == nil || !strings.Contains(err.Error(), "stopped before start") {
				t.Fatalf("turn error = %v, want the caller's abort cause", err)
			}
			time.Sleep(150 * time.Millisecond)
			if n := len(sc.startFrames()); n != 0 {
				t.Fatalf("%d start frames were sent", n)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newCCScenario(t, c)) })
	}
}

func ccInt(i int) *int { return &i }

// TS it.each over [{hostDisconnectTimeoutMs: 60000}, '60000'] and [{}, undefined].
func TestTSCCHostDisconnectTimeout(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings claudecode.Settings
		want     string
	}{
		{"60000", claudecode.Settings{HostDisconnectTimeout: 60 * time.Second}, "60000"},
		{"unset", claudecode.Settings{}, ""},
	} {
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > passes the host disconnect timeout to the bridge (%o)
		t.Run("passes the host disconnect timeout to the bridge ("+tc.name+")", func(t *testing.T) {
			sc := newCCScenario(t, ccCase{settings: tc.settings})
			sc.start(harness.StartOptions{})
			sc.sandbox.mu.Lock()
			defer sc.sandbox.mu.Unlock()
			m := regexp.MustCompile(`--host-disconnect-timeout-ms '?(\d+)'?`).FindStringSubmatch(sc.sandbox.spawns[0])
			got := ""
			if m != nil {
				got = m[1]
			}
			if got != tc.want {
				t.Fatalf("spawn command %q: host disconnect timeout = %q, want %q", sc.sandbox.spawns[0], got, tc.want)
			}
			if _, ok := sc.sandbox.spawnEnvs[0]["BRIDGE_HOST_DISCONNECT_TIMEOUT_MS"]; ok {
				t.Fatal("the timeout is also in the spawn env")
			}
		})
	}
}

// TS it.each(['continueFrom', 'resumeFrom']).
func TestTSCCDeferredApprovalOnRerun(t *testing.T) {
	approval := []harness.PendingToolApproval{{ApprovalID: "call-1", ToolCallID: "call-1", ToolName: "bash", Input: `{"command":"pwd"}`, Kind: "builtin", ProviderExecuted: ccBool(true), NativeName: "Bash"}}
	for _, lifecycle := range []string{"continueFrom", "resumeFrom"} {
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > resumes a deferred approval when rerunning a continued turn (%s)
		t.Run("resumes a deferred approval when rerunning a continued turn ("+lifecycle+")", func(t *testing.T) {
			sc := newCCScenario(t, ccCase{})
			c := ccContinueState(t, map[string]any{})
			c.PendingToolApprovals = approval
			opts := harness.StartOptions{PermissionMode: "allow-reads"}
			if lifecycle == "continueFrom" {
				opts.ContinueFrom = c
			} else {
				rs := ccResumeState(t, map[string]any{})
				rs.ContinueFrom = c
				opts.ResumeFrom = rs
			}
			sess := sc.start(opts)
			control, err := sess.DoContinueTurn(t.Context(), harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			_ = control
			sc.waitStarts(1)
			ccMatchObject(t, sc.lastStart(), map[string]any{"deferredToolUseId": "call-1"})
		})
	}
}
