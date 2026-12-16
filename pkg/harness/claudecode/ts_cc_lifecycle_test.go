package claudecode_test

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

// ccInitFrame is the raw `system/init` event that carries the Claude session id.
func ccInitFrame(startID any, sessionID string) map[string]any {
	return map[string]any{"type": "raw", "startId": startID, "rawValue": map[string]any{"type": "system", "subtype": "init", "sessionId": sessionID}}
}

func ccResumeData(t *testing.T, rs *harness.ResumeSessionState) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rs.Data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Lifecycle (detach / attach / suspend) cases of claude-code-harness.test.ts.
func TestTSCCLifecycle(t *testing.T) {
	cases := []ccCase{
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > keeps the bridge private key on the host and reuses it when attaching
		{name: "keeps the bridge private key on the host and reuses it when attaching",
			settings: claudecode.Settings{Reconnect: bridge.ReconnectOptions{MaxElapsed: 120 * time.Second, InitialDelay: 100 * time.Millisecond, MaxDelay: 5 * time.Second}, KeepAlive: 100 * time.Millisecond},
			run: func(t *testing.T, sc *ccScenario) {
				want := bridge.ReconnectOptions{MaxElapsed: 120 * time.Second, InitialDelay: 100 * time.Millisecond, MaxDelay: 5 * time.Second}
				sess := sc.start(harness.StartOptions{})
				resume, err := sess.DoDetach(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				data := ccResumeData(t, resume)
				br, _ := data["bridge"].(map[string]any)
				privateKey, _ := br["privateKey"].(string)
				if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(privateKey) {
					t.Fatalf("resume.data = %s", resume.Data)
				}
				if _, ok := br["token"]; ok {
					t.Fatalf("resume.data has bridge.token: %s", resume.Data)
				}
				sc.sandbox.mu.Lock()
				leak, _ := json.Marshal(map[string]any{"spawnEnvs": sc.sandbox.spawnEnvs, "writes": sc.sandbox.writes, "runs": sc.sandbox.runs})
				sc.sandbox.mu.Unlock()
				if strings.Contains(string(leak), privateKey) {
					t.Fatal("the private key reached the sandbox (spawn env, written files or run commands)")
				}
				attached := sc.start(harness.StartOptions{ResumeFrom: resume})
				if got := claudecode.TSPortChannelReconnect(sess); !reflect.DeepEqual(got, want) {
					t.Fatalf("fresh channel reconnect = %+v, want %+v", got, want)
				}
				if got := claudecode.TSPortChannelReconnect(attached); !reflect.DeepEqual(got, want) {
					t.Fatalf("attached channel reconnect = %+v, want %+v", got, want)
				}
				for name, s := range map[string]harness.Session{"fresh": sess, "attached": attached} {
					if got := claudecode.PortcarryharChannelKeepAlive(s); got != 100*time.Millisecond {
						t.Fatalf("%s channel keepalive = %v", name, got)
					}
				}
				again, err := attached.DoDetach(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if br2, _ := ccResumeData(t, again)["bridge"].(map[string]any); br2["privateKey"] != privateKey {
					t.Fatalf("attached resume.data = %s", again.Data)
				}
			}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > resumes the exact conversation after detaching and attaching
		{name: "resumes the exact conversation after detaching and attaching", settings: claudecode.Settings{AutoMode: ccBool(true)}, run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{ResumeFrom: ccResumeState(t, map[string]any{"claudeSessionId": "claude-session-1"})})
			resume, err := sess.DoDetach(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			attached := sc.start(harness.StartOptions{ResumeFrom: resume})
			sc.prompt(attached, "Continue the work.", harness.TurnSettings{})
			start := sc.lastStart()
			ccMatchObject(t, start, map[string]any{"resumeSessionId": "claude-session-1", "autoMode": true})
			if _, ok := start["continue"]; ok {
				t.Fatalf("start must not carry continue: %v", start)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > persists the init session id when detaching after a terminal error without finish
		{name: "persists the init session id when detaching after a terminal error without finish",
			script: func(n int, turn *bridgetest.Turn, start map[string]any) {
				if n == 1 {
					turn.Emit(ccInitFrame(start["startId"], "claude-session-error"))
					turn.Emit(map[string]any{"type": "error", "startId": start["startId"], "error": "boom"})
					return
				}
				frame := ccFinish("stop")
				frame["startId"] = start["startId"]
				turn.Emit(frame)
			},
			run: func(t *testing.T, sc *ccScenario) {
				sess := sc.start(harness.StartOptions{})
				control, err := sess.DoPromptTurn(t.Context(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Trigger a terminal error."), Emit: func(harness.StreamPart) {}})
				if err != nil {
					t.Fatal(err)
				}
				testwait.Recv(t, control.Done())
				if err := control.Err(); err == nil || !strings.Contains(err.Error(), "boom") {
					t.Fatalf("turn error = %v, want boom", err)
				}
				resume, err := sess.DoDetach(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if got := ccResumeData(t, resume)["claudeSessionId"]; got != "claude-session-error" {
					t.Fatalf("resume.data = %s", resume.Data)
				}
				resumed := sc.start(harness.StartOptions{ResumeFrom: resume})
				sc.prompt(resumed, "Resume the exact conversation.", harness.TurnSettings{})
				ccMatchObject(t, sc.lastStart(), map[string]any{"resumeSessionId": "claude-session-error"})
			}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > persists the init session id when suspending an unfinished turn
		{name: "persists the init session id when suspending an unfinished turn",
			script: func(n int, turn *bridgetest.Turn, start map[string]any) {
				turn.Emit(ccInitFrame(start["startId"], "claude-session-suspended"))
			},
			run: func(t *testing.T, sc *ccScenario) {
				sess := sc.start(harness.StartOptions{})
				var mu sync.Mutex
				seenInit := false
				if _, err := sess.DoPromptTurn(t.Context(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Keep this turn running."), Emit: func(p harness.StreamPart) {
					if p.PartType() == "raw" {
						mu.Lock()
						seenInit = true
						mu.Unlock()
					}
				}}); err != nil {
					t.Fatal(err)
				}
				// TS dispatches the init event synchronously before suspending; here the bridge sends it.
				sc.waitFor("the init event", func() bool { mu.Lock(); defer mu.Unlock(); return seenInit })
				cont, err := sess.DoSuspendTurn(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				var data map[string]any
				_ = json.Unmarshal(cont.Data, &data)
				if data["claudeSessionId"] != "claude-session-suspended" {
					t.Fatalf("continue.data = %s", cont.Data)
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newCCScenario(t, c)) })
	}
}

// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > customizes real credentials when request transformations are unavailable
func TestTSCCCustomizesRealCredentialsWhenTransformationsUnavailable(t *testing.T) {
	var warnings []string
	prev := harnessutil.Warn
	harnessutil.Warn = func(m string) { warnings = append(warnings, m) }
	t.Cleanup(func() { harnessutil.Warn = prev })

	var forwarded []harness.CredentialForwardingOptions
	sc := newCCScenario(t, ccCase{plain: true, settings: claudecode.Settings{
		Auth: harness.AuthEnvironment(map[string]string{"ANTHROPIC_API_KEY": "anthropic-secret"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			forwarded = append(forwarded, o)
			return "caller-managed-credential", nil
		},
	}})
	start := sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "Hello")
	if want := []harness.CredentialForwardingOptions{{Credential: "anthropic-secret", EnvironmentVariableName: "ANTHROPIC_API_KEY"}}; !reflect.DeepEqual(forwarded, want) {
		t.Fatalf("forwarded = %+v, want %+v", forwarded, want)
	}
	ccMatchObject(t, start, map[string]any{"env": map[string]any{"ANTHROPIC_API_KEY": "caller-managed-credential"}})
	if b, _ := json.Marshal(sc.sandbox.spawnEnvs[0]); strings.Contains(string(b), "anthropic-secret") {
		t.Fatalf("spawn env leaked the secret: %s", b)
	}
	if len(warnings) != 0 {
		t.Fatalf("warned before the real credential was forwarded: %q", warnings)
	}

	identity := newCCScenario(t, ccCase{plain: true, settings: claudecode.Settings{
		Auth: harness.AuthEnvironment(map[string]string{"ANTHROPIC_API_KEY": "anthropic-secret"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			return o.Credential, nil
		},
	}})
	identity.start(harness.StartOptions{SessionID: "s2", SessionWorkDir: "/vercel/sandbox/claude-code-s2"})
	if want := []string{harnessutil.CredentialBrokeringUnavailableWarning}; !reflect.DeepEqual(warnings, want) {
		t.Fatalf("warnings = %q, want %q", warnings, want)
	}
}
