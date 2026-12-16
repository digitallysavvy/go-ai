package claudecode_test

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
)

const ccInstructions = "Use turbo build --concurrency=4."

func ccContinueState(t *testing.T, data map[string]any) *harness.ContinueTurnState {
	t.Helper()
	s, err := harness.NewContinueTurnState(claudecode.HarnessID, data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ccResumeState(t *testing.T, data map[string]any) *harness.ResumeSessionState {
	t.Helper()
	s, err := harness.NewResumeSessionState(claudecode.HarnessID, data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Cases of claude-code-instructions.test.ts. TS stubs SandboxChannel and
// reads the recorded `start` messages; Go reads the start frames a bridgetest
// server received over a real WebSocket.
func TestTSCCInstructionsTransport(t *testing.T) {
	ts := harness.TurnSettings{Instructions: ccInstructions}
	cases := []ccCase{
		// TS: packages/harness-claude-code/src/claude-code-instructions.test.ts :: claude-code adapter — instructions transport > keeps instructions separate from every user message
		{name: "keeps instructions separate from every user message", run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{})
			sc.prompt(sess, "first turn", ts)
			if s := sc.lastStart(); s["prompt"] != "first turn" || s["instructions"] != ccInstructions {
				t.Fatalf("first start = %v", s)
			}
			sc.prompt(sess, "second turn", ts)
			if s := sc.lastStart(); s["prompt"] != "second turn" || s["instructions"] != ccInstructions {
				t.Fatalf("second start = %v", s)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-instructions.test.ts :: claude-code adapter — instructions transport > keeps instructions separate when resuming a session
		{name: "keeps instructions separate when resuming a session", run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{ResumeFrom: ccResumeState(t, map[string]any{})})
			sc.prompt(sess, "resumed turn", ts)
			if s := sc.lastStart(); s["prompt"] != "resumed turn" || s["instructions"] != ccInstructions {
				t.Fatalf("start = %v", s)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-instructions.test.ts :: claude-code adapter — instructions transport > forwards instructions when rerunning a suspended turn
		{name: "forwards instructions when rerunning a suspended turn", run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{ContinueFrom: ccContinueState(t, map[string]any{})})
			c, err := sess.DoContinueTurn(t.Context(), harness.ContinueTurnOptions{TurnSettings: ts, Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			_ = c
			sc.waitStarts(1)
			if s := sc.lastStart(); s["prompt"] != "Continue." || s["instructions"] != ccInstructions || s["continue"] != true {
				t.Fatalf("start = %v", s)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-instructions.test.ts :: claude-code adapter — instructions transport > reruns a recovered suspended turn only once
		{name: "reruns a recovered suspended turn only once", run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{ContinueFrom: ccContinueState(t, map[string]any{})})
			for i := 0; i < 2; i++ {
				if _, err := sess.DoContinueTurn(t.Context(), harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}}); err != nil {
					t.Fatalf("DoContinueTurn #%d: %v", i+1, err)
				}
			}
			sc.waitStarts(1)
			time.Sleep(200 * time.Millisecond) // a second start, if sent, arrives by now
			got := sc.startFrames()
			if len(got) != 1 || got[0]["prompt"] != "Continue." || got[0]["continue"] != true {
				t.Fatalf("starts = %v", got)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-instructions.test.ts :: claude-code adapter — instructions transport > does not rerun a recovered session after its first prompt starts
		{name: "does not rerun a recovered session after its first prompt starts", run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{ResumeFrom: ccResumeState(t, map[string]any{})})
			sc.prompt(sess, "Recovered prompt", harness.TurnSettings{})
			if _, err := sess.DoContinueTurn(t.Context(), harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}}); err != nil {
				t.Fatalf("DoContinueTurn: %v", err)
			}
			time.Sleep(200 * time.Millisecond) // a rerun start, if sent, arrives by now
			got := sc.startFrames()
			if len(got) != 1 || got[0]["prompt"] != "Recovered prompt" || got[0]["continue"] != true {
				t.Fatalf("starts = %v", got)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-instructions.test.ts :: claude-code adapter — instructions transport > distinguishes parked session resume from suspended turn continuation
		{name: "distinguishes parked session resume from suspended turn continuation", run: func(t *testing.T, sc *ccScenario) {
			bridgeState := map[string]any{"bridge": map[string]any{"port": 4319, "privateKey": claudecode.R91carryTestKeys.PrivateKey, "lastSeenEventId": 7}}
			sc.start(harness.StartOptions{ResumeFrom: ccResumeState(t, bridgeState)})
			sc.waitFor("the parked resume to connect", func() bool { return len(sc.srv.HandshakeHeaders()) >= 1 })
			time.Sleep(150 * time.Millisecond)
			if n := sc.countFrames("resume"); n != 0 {
				t.Fatalf("parked session resume sent %d resume frames, want 0 (open without the resume flag)", n)
			}
			sc.start(harness.StartOptions{ContinueFrom: ccContinueState(t, bridgeState)})
			sc.waitFor("the continuation to open with resume", func() bool { return sc.countFrames("resume") == 1 })
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newCCScenario(t, c)) })
	}
}
