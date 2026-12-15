package codex_test

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/codex"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
)

const cxInstructions = "Use turbo build --concurrency=4."

// cxInsScenario is the fixture of codex-instructions.test.ts. TS stubs
// SandboxChannel and reads the recorded `start` messages; Go reads the frames
// a bridgetest server received over a real WebSocket, and the commands and
// files a recording sandbox saw.
type cxInsScenario struct {
	t       *testing.T
	srv     *bridgetest.Server
	sandbox *cxRecSandbox

	mu     sync.Mutex
	starts []map[string]any
	frames []string
}

func newCXInsScenario(t *testing.T, opts bridgetest.Options) *cxInsScenario {
	t.Helper()
	sc := &cxInsScenario{t: t}
	opts.PublicKey = bridgeauthkeys.Testing().PublicKey
	if opts.OnConnection == nil {
		opts.OnStart = func(turn *bridgetest.Turn, start map[string]any) {
			sc.mu.Lock()
			sc.starts = append(sc.starts, start)
			sc.mu.Unlock()
			turn.Emit(finishFrame())
		}
	}
	opts.OnFrame = func(ft string) { sc.mu.Lock(); sc.frames = append(sc.frames, ft); sc.mu.Unlock() }
	sc.srv = bridgetest.NewServer(opts)
	t.Cleanup(sc.srv.Close)
	sc.sandbox = newCXRecSandbox(sc.srv)
	return sc
}

func (sc *cxInsScenario) start(opts harness.StartOptions) harness.Session {
	sc.t.Helper()
	return cxStartWith(sc.t, codex.Settings{}, sc.sandbox, opts)
}

func (sc *cxInsScenario) startFrames() []map[string]any {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return append([]map[string]any(nil), sc.starts...)
}

func (sc *cxInsScenario) countFrames(ft string) int {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	n := 0
	for _, f := range sc.frames {
		if f == ft {
			n++
		}
	}
	return n
}

func (sc *cxInsScenario) waitStarts(n int) map[string]any {
	sc.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if s := sc.startFrames(); len(s) >= n {
			return s[n-1]
		}
	}
	sc.t.Fatalf("timed out waiting for %d start frames, have %d", n, len(sc.startFrames()))
	return nil
}

// prompt runs one prompt turn (TS doPromptTurn with the given turn settings).
func (sc *cxInsScenario) prompt(sess harness.Session, text string, ts harness.TurnSettings) {
	sc.t.Helper()
	if _, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{TurnSettings: ts, Prompt: harness.TextPrompt(text), Emit: func(harness.StreamPart) {}}); err != nil {
		sc.t.Fatalf("DoPromptTurn(%q): %v", text, err)
	}
}

func cxResume(t *testing.T, data map[string]any) *harness.ResumeSessionState {
	t.Helper()
	s, err := harness.NewResumeSessionState(codex.HarnessID, data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func cxContinue(t *testing.T, data map[string]any) *harness.ContinueTurnState {
	t.Helper()
	s, err := harness.NewContinueTurnState(codex.HarnessID, data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func cxWeatherTool(schema string) harness.ToolSpec {
	return harness.ToolSpec{Name: "get_weather", Description: "Get weather", InputSchema: json.RawMessage(schema)}
}

func cxNormalize(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTSCXInstructionsTransport(t *testing.T) {
	ts := harness.TurnSettings{Instructions: cxInstructions}
	weather := `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`
	cases := []struct {
		name string
		run  func(t *testing.T, sc *cxInsScenario)
	}{
		// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — instructions transport > keeps instructions separate from every user message
		{"keeps instructions separate from every user message", func(t *testing.T, sc *cxInsScenario) {
			sess := sc.start(harness.StartOptions{})
			sc.prompt(sess, "first turn", ts)
			if s := sc.waitStarts(1); s["prompt"] != "first turn" || s["instructions"] != cxInstructions {
				t.Fatalf("first start = %v", s)
			}
			sc.prompt(sess, "second turn", ts)
			if s := sc.waitStarts(2); s["prompt"] != "second turn" || s["instructions"] != cxInstructions {
				t.Fatalf("second start = %v", s)
			}
		}},
		// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — instructions transport > passes dynamic tools without changing user messages
		{"passes dynamic tools without changing user messages", func(t *testing.T, sc *cxInsScenario) {
			tools := []harness.ToolSpec{cxWeatherTool(weather)}
			sess := sc.start(harness.StartOptions{})
			sc.prompt(sess, "use the weather tool", harness.TurnSettings{Tools: tools})
			first := sc.waitStarts(1)
			if first["prompt"] != "use the weather tool" || !reflect.DeepEqual(first["tools"], cxNormalize(t, tools)) {
				t.Fatalf("first start = %v", first)
			}
			sc.prompt(sess, "use it again", harness.TurnSettings{Tools: tools})
			second := sc.waitStarts(2)
			if second["prompt"] != "use it again" || !reflect.DeepEqual(second["tools"], cxNormalize(t, tools)) {
				t.Fatalf("second start = %v", second)
			}
		}},
		// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — instructions transport > keeps instructions separate when resuming a session
		{"keeps instructions separate when resuming a session", func(t *testing.T, sc *cxInsScenario) {
			sess := sc.start(harness.StartOptions{ResumeFrom: cxResume(t, map[string]any{"threadId": "thread-abc"})})
			sc.prompt(sess, "resumed turn", ts)
			s := sc.waitStarts(1)
			if s["prompt"] != "resumed turn" || s["instructions"] != cxInstructions || s["resumeThreadId"] != "thread-abc" {
				t.Fatalf("start = %v", s)
			}
		}},
		// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — instructions transport > starts a fresh native thread when resumed turn configuration changes
		{"starts a fresh native thread when resumed turn configuration changes", func(t *testing.T, sc *cxInsScenario) {
			first := sc.start(harness.StartOptions{ResumeFrom: cxResume(t, map[string]any{"threadId": "thread-abc"})})
			sc.prompt(first, "first turn", harness.TurnSettings{Instructions: "Use the previous turn instructions."})
			sc.waitStarts(1)
			persisted, err := first.DoDetach(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			resumed := sc.start(harness.StartOptions{ResumeFrom: persisted})
			sc.prompt(resumed, "resumed turn", harness.TurnSettings{Instructions: "Use the current turn instructions."})
			s := sc.waitStarts(2)
			if s["restartThread"] != true {
				t.Fatalf("restartThread = %v, want true (start %v)", s["restartThread"], s)
			}
			if _, has := s["resumeThreadId"]; has {
				t.Fatalf("resumeThreadId = %v, want unset", s["resumeThreadId"])
			}
		}},
		// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — instructions transport > preserves the native thread when persisted tool keys are reordered
		{"preserves the native thread when persisted tool keys are reordered", func(t *testing.T, sc *cxInsScenario) {
			first := sc.start(harness.StartOptions{ResumeFrom: cxResume(t, map[string]any{"threadId": "thread-abc"})})
			sc.prompt(first, "first turn", harness.TurnSettings{Tools: []harness.ToolSpec{cxWeatherTool(weather)}, Instructions: "Use the weather tool."})
			sc.waitStarts(1)
			persisted, err := first.DoDetach(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			resumed := sc.start(harness.StartOptions{ResumeFrom: persisted})
			reordered := `{"required":["city"],"properties":{"city":{"type":"string"}},"type":"object"}`
			sc.prompt(resumed, "resumed turn", harness.TurnSettings{Tools: []harness.ToolSpec{cxWeatherTool(reordered)}, Instructions: "Use the weather tool."})
			s := sc.waitStarts(2)
			if _, has := s["restartThread"]; has {
				t.Fatalf("restartThread = %v, want unset (start %v)", s["restartThread"], s)
			}
		}},
		// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — instructions transport > preserves the native thread while replacing a legacy fingerprint
		{"preserves the native thread while replacing a legacy fingerprint", func(t *testing.T, sc *cxInsScenario) {
			sess := sc.start(harness.StartOptions{ResumeFrom: cxResume(t, map[string]any{"threadId": "thread-abc", "turnConfigurationFingerprint": "legacy-fingerprint"})})
			sc.prompt(sess, "resumed turn", harness.TurnSettings{Instructions: "Use the current turn instructions."})
			s := sc.waitStarts(1)
			if _, has := s["restartThread"]; has || s["resumeThreadId"] != "thread-abc" {
				t.Fatalf("start = %v, want no restartThread and resumeThreadId thread-abc", s)
			}
			persisted, err := sess.DoDetach(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var data struct {
				Fingerprint string `json:"turnConfigurationFingerprint"`
			}
			if err := json.Unmarshal(persisted.Data, &data); err != nil || !regexp.MustCompile(`^v2:`).MatchString(data.Fingerprint) {
				t.Fatalf("persisted data = %s (%v), want a v2: fingerprint", persisted.Data, err)
			}
		}},
		// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — instructions transport > forwards instructions when rerunning a suspended turn
		{"forwards instructions when rerunning a suspended turn", func(t *testing.T, sc *cxInsScenario) {
			sess := sc.start(harness.StartOptions{ContinueFrom: cxContinue(t, map[string]any{"threadId": "thread-abc"})})
			if _, err := sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{TurnSettings: ts, Emit: func(harness.StreamPart) {}}); err != nil {
				t.Fatal(err)
			}
			s := sc.waitStarts(1)
			if s["prompt"] != "Continue." || s["instructions"] != cxInstructions || s["resumeThreadId"] != "thread-abc" {
				t.Fatalf("start = %v", s)
			}
		}},
		// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — instructions transport > reruns a recovered suspended turn only once
		{"reruns a recovered suspended turn only once", func(t *testing.T, sc *cxInsScenario) {
			sess := sc.start(harness.StartOptions{ContinueFrom: cxContinue(t, map[string]any{"threadId": "thread-abc"})})
			for i := 0; i < 2; i++ {
				if _, err := sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}}); err != nil {
					t.Fatalf("DoContinueTurn #%d: %v", i+1, err)
				}
			}
			sc.waitStarts(1)
			time.Sleep(200 * time.Millisecond) // a second start, if sent, arrives by now
			got := sc.startFrames()
			if len(got) != 1 || got[0]["prompt"] != "Continue." || got[0]["resumeThreadId"] != "thread-abc" {
				t.Fatalf("starts = %v", got)
			}
		}},
		// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — instructions transport > does not rerun a recovered session after its first prompt starts
		{"does not rerun a recovered session after its first prompt starts", func(t *testing.T, sc *cxInsScenario) {
			sess := sc.start(harness.StartOptions{ResumeFrom: cxResume(t, map[string]any{"threadId": "thread-abc"})})
			sc.prompt(sess, "Recovered prompt", harness.TurnSettings{})
			sc.waitStarts(1)
			if _, err := sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}}); err != nil {
				t.Fatalf("DoContinueTurn: %v", err)
			}
			time.Sleep(200 * time.Millisecond) // a rerun start, if sent, arrives by now
			got := sc.startFrames()
			if len(got) != 1 || got[0]["prompt"] != "Recovered prompt" || got[0]["resumeThreadId"] != "thread-abc" {
				t.Fatalf("starts = %v", got)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newCXInsScenario(t, bridgetest.Options{})) })
	}
}

func TestTSCXAttachReplayMode(t *testing.T) {
	bridgeState := func() map[string]any {
		return map[string]any{"threadId": "thread-abc", "bridge": map[string]any{"port": 4319, "privateKey": bridgeauthkeys.Testing().PrivateKey, "lastSeenEventId": 7}}
	}
	// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — attach replay mode > attaches a parked session without replaying old turn events
	t.Run("attaches a parked session without replaying old turn events", func(t *testing.T) {
		sc := newCXInsScenario(t, bridgetest.Options{})
		sess := sc.start(harness.StartOptions{ResumeFrom: cxResume(t, bridgeState())})
		if n := sc.sandbox.SpawnCount(); n != 0 {
			t.Fatalf("spawned %d bridges, want 0 (attach)", n)
		}
		time.Sleep(150 * time.Millisecond)
		if n := sc.countFrames("resume"); n != 0 {
			t.Fatalf("a parked attach sent %d resume frames, want 0 (open without the resume flag)", n)
		}
		sc.prompt(sess, "next user turn", harness.TurnSettings{})
		s := sc.waitStarts(1)
		if s["type"] != "start" || s["prompt"] != "next user turn" {
			t.Fatalf("start = %v", s)
		}
		if _, has := s["resumeThreadId"]; has {
			t.Fatalf("resumeThreadId = %v, want unset", s["resumeThreadId"])
		}
	})
	// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — attach replay mode > attaches a suspended turn by requesting replay from the cursor
	t.Run("attaches a suspended turn by requesting replay from the cursor", func(t *testing.T) {
		sc := newCXInsScenario(t, bridgetest.Options{})
		sc.start(harness.StartOptions{ContinueFrom: cxContinue(t, bridgeState())})
		deadline := time.Now().Add(5 * time.Second)
		for sc.countFrames("resume") != 1 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if n := sc.countFrames("resume"); n != 1 {
			t.Fatalf("resume frames = %d, want 1 (open with the resume flag)", n)
		}
		if n := sc.sandbox.SpawnCount(); n != 0 {
			t.Fatalf("spawned %d bridges, want 0 (attach)", n)
		}
	})
	// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — attach replay mode > marks detach as parked and suspend as replayable
	t.Run("marks detach as parked and suspend as replayable", func(t *testing.T) {
		// TS stubs channel.suspend() to return 7; Go reads the cursor of a real
		// channel, so the scripted bridge delivers seven numbered events before
		// its hello (seq 1..7), which the channel has seen when the hello opens it.
		sc := newCXInsScenario(t, bridgetest.Options{OnConnection: func(leg *bridgetest.Leg) {
			leg.Send(map[string]any{"type": "bridge-hello", "state": "idle"})
			for seq := 1; seq <= 7; seq++ {
				leg.Send(map[string]any{"type": "text-start", "id": "old", "seq": seq})
			}
		}})
		lastSeen := func(data json.RawMessage) float64 {
			var d struct {
				Bridge struct {
					LastSeenEventID float64 `json:"lastSeenEventId"`
				} `json:"bridge"`
			}
			if err := json.Unmarshal(data, &d); err != nil {
				t.Fatal(err)
			}
			return d.Bridge.LastSeenEventID
		}
		first := sc.start(harness.StartOptions{})
		time.Sleep(300 * time.Millisecond) // the seven events were sent right after the hello; a late read only shows as a smaller cursor
		detached, err := first.DoDetach(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if detached.Type != "resume-session" || lastSeen(detached.Data) != 7 {
			t.Fatalf("detach = %s %s, want resume-session with lastSeenEventId 7", detached.Type, detached.Data)
		}
		second := sc.start(harness.StartOptions{SessionID: "s2", SessionWorkDir: "/vercel/sandbox/codex-s2"})
		time.Sleep(300 * time.Millisecond)
		suspended, err := second.DoSuspendTurn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if suspended.Type != "continue-turn" || lastSeen(suspended.Data) != 7 {
			t.Fatalf("suspend = %s %s, want continue-turn with lastSeenEventId 7", suspended.Type, suspended.Data)
		}
	})
}

var cxSkillWrite = regexp.MustCompile(`/demo/`)

func TestTSCXSkills(t *testing.T) {
	demo := harness.Skill{Name: "demo", Description: "Demo skill.", Content: "Use reference.md.", Files: []harness.SkillFile{{Path: "reference.md", Content: "# Reference"}}}
	// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — skills > writes skills to sandbox HOME without sending skill metadata
	t.Run("writes skills to sandbox HOME without sending skill metadata", func(t *testing.T) {
		sc := newCXInsScenario(t, bridgetest.Options{})
		sess := sc.start(harness.StartOptions{})
		sc.prompt(sess, "use demo", harness.TurnSettings{Skills: []harness.Skill{demo}})
		all := sc.sandbox.everything()
		if strings.Contains(all, "mkdir -p '/home/agent/.codex'") {
			t.Fatal("the codex home was created for skills")
		}
		if !strings.Contains(all, "mkdir -p '/home/agent/.agents/skills'") {
			t.Fatalf("no skills directory was created:\n%s", all)
		}
		var skillWrites []string
		sc.sandbox.mu.Lock()
		for _, rec := range sc.sandbox.record {
			if path, content, ok := strings.Cut(rec, "\x00"); ok && cxSkillWrite.MatchString(path) && !strings.Contains(path, "\n") {
				skillWrites = append(skillWrites, path+"\x00"+content)
			}
		}
		sc.sandbox.mu.Unlock()
		sort.Strings(skillWrites) // TS arrayContaining: the order of the two writes is free
		want := []string{
			"/home/agent/.agents/skills/demo/SKILL.md\x00---\nname: demo\ndescription: Demo skill.\n---\n\nUse reference.md.",
			"/home/agent/.agents/skills/demo/reference.md\x00# Reference",
		}
		if !reflect.DeepEqual(skillWrites, want) {
			t.Fatalf("skill writes = %q, want %q", skillWrites, want)
		}
		if !strings.Contains(all, "/home/agent/.ai-sdk-harness/.agent-runs/s1/bridge/bridge-meta.json\x00"+`{"type":"codex","state":"starting"}`) {
			t.Fatalf("no bridge-meta.json write {type:codex,state:starting}:\n%s", all)
		}
		for i, env := range sc.sandbox.envs {
			if _, has := env["HOME"]; has {
				t.Fatalf("spawn env #%d sets HOME", i)
			}
			if _, has := env["CODEX_HOME"]; has {
				t.Fatalf("spawn env #%d sets CODEX_HOME", i)
			}
		}
		start := sc.waitStarts(1)
		if _, has := start["skills"]; has {
			t.Fatalf("start carries skills: %v", start["skills"])
		}
		raw, _ := json.Marshal(start)
		for _, leak := range []string{"Demo skill.", "Use reference.md.", "# Reference"} {
			if strings.Contains(string(raw), leak) {
				t.Fatalf("start frame carries skill content %q: %s", leak, raw)
			}
		}
	})
	// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — skills > starts a fresh native thread when skills change on a resumed session
	t.Run("starts a fresh native thread when skills change on a resumed session", func(t *testing.T) {
		sc := newCXInsScenario(t, bridgetest.Options{})
		sess := sc.start(harness.StartOptions{ResumeFrom: cxResume(t, map[string]any{"threadId": "thread-abc"})})
		sc.prompt(sess, "use demo", harness.TurnSettings{Skills: []harness.Skill{{Name: "demo", Description: "Demo skill.", Content: "Use the current skill."}}})
		s := sc.waitStarts(1)
		if s["restartThread"] != true {
			t.Fatalf("restartThread = %v, want true (start %v)", s["restartThread"], s)
		}
		if _, has := s["resumeThreadId"]; has {
			t.Fatalf("resumeThreadId = %v, want unset", s["resumeThreadId"])
		}
	})
	// TS: packages/harness-codex/src/codex-instructions.test.ts :: codex adapter — skills > rejects unsafe skill file paths before writing files
	t.Run("rejects unsafe skill file paths before writing files", func(t *testing.T) {
		sc := newCXInsScenario(t, bridgetest.Options{})
		sess := sc.start(harness.StartOptions{})
		bad := harness.Skill{Name: "demo", Description: "Demo skill.", Content: "Use reference.md.", Files: []harness.SkillFile{{Path: "../reference.md", Content: "# Reference"}}}
		_, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{TurnSettings: harness.TurnSettings{Skills: []harness.Skill{bad}}, Prompt: harness.TextPrompt("Use demo."), Emit: func(harness.StreamPart) {}})
		if err == nil || !strings.Contains(err.Error(), "Invalid Codex skill file path") {
			t.Fatalf("err = %v, want it to contain %q", err, "Invalid Codex skill file path")
		}
		if strings.Contains(sc.sandbox.everything(), "../reference.md") {
			t.Fatal("a skill file was written for the unsafe path")
		}
	})
}
