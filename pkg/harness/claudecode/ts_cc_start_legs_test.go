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

// The three scripted-bridge cases of claude-code-start.integration.test.ts
// that createBridgeSession drives (the others are in r87_carry_test.go). TS
// scripts a WebSocketServer per case with `onConnection(socket)`; Go uses the
// bridgetest server's OnConnection legs: every leg answers for itself and the
// frames the host sends are decoded in arrival order.

var ccStartLegSettings = claudecode.Settings{TurnStartTimeout: 2 * time.Second}

func ccStopFinish() map[string]any {
	return map[string]any{
		"type": "finish", "finishReason": map[string]any{"unified": "stop"},
		"totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}},
	}
}

func ccStepFinish() map[string]any {
	return map[string]any{
		"type": "finish-step", "finishReason": map[string]any{"unified": "stop"},
		"usage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}},
	}
}

// ccWith returns frame plus the extra fields (a copy).
func ccWith(frame map[string]any, extra map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range frame {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// ccBridgeData decodes the `bridge` object of a lifecycle state's data.
func ccBridgeData(t *testing.T, data json.RawMessage) map[string]any {
	t.Helper()
	var d struct {
		Bridge map[string]any `json:"bridge"`
	}
	if err := json.Unmarshal(data, &d); err != nil || d.Bridge == nil {
		t.Fatalf("lifecycle data has no bridge object: %s (%v)", data, err)
	}
	return d.Bridge
}

// ccDiagnostics collects the diagnostic messages reported through
// StartOptions.Observability.Report.
type ccDiagnostics struct {
	seen chan string
}

func newCCDiagnostics() *ccDiagnostics { return &ccDiagnostics{seen: make(chan string, 16)} }

func (d *ccDiagnostics) observability() *harness.Observability {
	return &harness.Observability{Report: func(x harness.Diagnostic) {
		select {
		case d.seen <- x.Message:
		default:
		}
	}}
}

// waitFor blocks until the diagnostic message was reported (TS: a promise
// resolved by the report callback).
func (d *ccDiagnostics) waitFor(t *testing.T, message string) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case m := <-d.seen:
			if m == message {
				return
			}
		case <-timeout:
			t.Fatalf("diagnostic %q was never reported", message)
		}
	}
}

// TS: packages/harness-claude-code/src/claude-code-start.integration.test.ts :: Claude Code turn start delivery > preserves turn identity and replay checkpoints across suspension (legacy state: %s)
func TestTSCCStartIdentityAcrossSuspension(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "legacy state: false"
		if legacy {
			name = "legacy state: true"
		}
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var startID string
			starts := 0
			var resumeCursors []float64
			diag := newCCDiagnostics()
			sc := newCCScenario(t, ccCase{settings: ccStartLegSettings, server: func(o *bridgetest.Options) {
				o.OnStart, o.OnUserMessage, o.OnFrame, o.OnToolResult, o.OnToolApproval = nil, nil, nil, nil, nil
				o.OnConnection = func(leg *bridgetest.Leg) {
					leg.Send(map[string]any{"type": "bridge-hello", "state": "running", "lastSeq": 6})
					leg.OnMessage(func(m map[string]any) {
						switch m["type"] {
						case "start":
							mu.Lock()
							starts++
							startID, _ = m["startId"].(string)
							id := startID
							mu.Unlock()
							for i, ev := range []map[string]any{
								{"type": "stream-start"},
								{"type": "text-start", "id": "text"},
								{"type": "text-delta", "id": "text", "delta": "first"},
								ccStepFinish(),
								{"type": "text-delta", "id": "text", "delta": "tail"},
								{"type": "sandbox-log", "source": "test", "stream": "stdout", "line": "tail delivered"},
							} {
								leg.Send(ccWith(ev, map[string]any{"seq": i + 1, "startId": id}))
							}
						case "resume":
							mu.Lock()
							cursor, _ := m["lastSeenEventId"].(float64)
							resumeCursors = append(resumeCursors, cursor)
							id := startID
							mu.Unlock()
							for i, ev := range []map[string]any{
								{"type": "text-delta", "id": "text", "delta": "tail"},
								{"type": "text-end", "id": "text"},
								ccStopFinish(),
							} {
								leg.Send(ccWith(ev, map[string]any{"seq": i + 5, "startId": id}))
							}
						}
					})
				}
			}})
			// The pin happens inside the emit of the finish-step, before the
			// next event is dispatched (TS: the checkpoint on the event).
			ctl := make(chan harness.PromptControl, 1)
			sess := sc.start(harness.StartOptions{SessionID: "s1", Observability: diag.observability()})
			first, err := sess.DoPromptTurn(t.Context(), harness.PromptTurnOptions{
				Prompt: harness.TextPrompt("Work."),
				Emit: func(p harness.StreamPart) {
					if p.PartType() != "finish-step" {
						return
					}
					c := <-ctl
					pinner, ok := c.(harness.CheckpointPinner)
					if !ok {
						t.Error("the prompt control does not expose a replay checkpoint")
						return
					}
					_ = pinner.PinCheckpoint() // never released: the turn is suspended
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			ctl <- first
			diag.waitFor(t, "tail delivered")
			continueFrom, err := sess.DoSuspendTurn(t.Context())
			if err != nil {
				t.Fatalf("DoSuspendTurn: %v", err)
			}
			testwait.Recv(t, first.Done())
			mu.Lock()
			wantStartID := startID
			mu.Unlock()
			br := ccBridgeData(t, continueFrom.Data)
			if br["startId"] != wantStartID || wantStartID == "" || br["lastSeenEventId"] != float64(4) {
				t.Fatalf("suspended bridge state = %v, want startId %q and lastSeenEventId 4", br, wantStartID)
			}
			if legacy {
				delete(br, "startId")
				var data map[string]any
				if err := json.Unmarshal(continueFrom.Data, &data); err != nil {
					t.Fatal(err)
				}
				data["bridge"] = br
				if continueFrom, err = harness.NewContinueTurnState(claudecode.HarnessID, data); err != nil {
					t.Fatal(err)
				}
			}
			resumed := sc.start(harness.StartOptions{SessionID: "s1", ContinueFrom: continueFrom})
			events := &ccEvents{}
			continued, err := resumed.DoContinueTurn(t.Context(), harness.ContinueTurnOptions{Emit: events.emit})
			if err != nil {
				t.Fatalf("DoContinueTurn: %v", err)
			}
			testwait.Recv(t, continued.Done())
			if err := continued.Err(); err != nil {
				t.Fatalf("continued turn error: %v", err)
			}
			mu.Lock()
			gotStarts, cursors := starts, append([]float64(nil), resumeCursors...)
			mu.Unlock()
			if gotStarts != 1 {
				t.Fatalf("start frames = %d, want 1", gotStarts)
			}
			if !reflect.DeepEqual(cursors, []float64{4}) {
				t.Fatalf("resume lastSeenEventId = %v, want [4]", cursors)
			}
			var types []string
			for _, e := range events.snapshot() {
				types = append(types, e["type"].(string))
				if _, has := e["startId"]; has {
					t.Fatalf("event %v carries a startId", e)
				}
			}
			if !reflect.DeepEqual(types, []string{"text-delta", "text-end", "finish"}) {
				t.Fatalf("events = %v, want [text-delta text-end finish]", types)
			}
			detached, err := resumed.DoDetach(t.Context())
			if err != nil {
				t.Fatalf("DoDetach: %v", err)
			}
			if got := ccBridgeData(t, detached.Data)["startId"]; got != wantStartID {
				t.Fatalf("detached bridge startId = %v, want %q", got, wantStartID)
			}
		})
	}
}

// TS: packages/harness-claude-code/src/claude-code-start.integration.test.ts :: Claude Code turn start delivery > keeps the correct identifier during %s recovery
func TestTSCCStartIdentifierDuringRecovery(t *testing.T) {
	for _, recovery := range []string{"replay", "rerun"} {
		t.Run(recovery, func(t *testing.T) {
			var mu sync.Mutex
			var starts []string
			leg2 := 0
			sc := newCCScenario(t, ccCase{settings: ccStartLegSettings, server: func(o *bridgetest.Options) {
				o.OnStart, o.OnUserMessage, o.OnFrame, o.OnToolResult, o.OnToolApproval = nil, nil, nil, nil, nil
				o.OnConnection = func(leg *bridgetest.Leg) {
					mu.Lock()
					leg2++
					n := leg2
					mu.Unlock()
					if n == 2 { // the attach to the suspended bridge: closed at once
						leg.Close(1005, "")
						return
					}
					leg.Send(map[string]any{"type": "bridge-hello", "state": "waiting", "lastSeq": 3})
					leg.OnMessage(func(m map[string]any) {
						typ, _ := m["type"].(string)
						id, _ := m["startId"].(string)
						if typ == "start" {
							mu.Lock()
							starts = append(starts, id)
							mu.Unlock()
						}
						if typ == "start" || typ == "resume" {
							if id == "" {
								id = "suspended-turn"
							}
							leg.Send(ccWith(ccStopFinish(), map[string]any{"seq": 3, "startId": id}))
						}
					})
				}
			}})
			if recovery == "replay" {
				sc.sandbox.recSandbox.testSandbox.Sandbox.SetFile(
					"/home/agent/.ai-sdk-harness/.agent-runs/s1/bridge/event-log.ndjson", "{\"type\":\"finish\"}\n")
			}
			// The first start spawns leg 1 (TS createBridgeSession).
			sc.start(harness.StartOptions{SessionID: "s1"})
			resumed := sc.start(harness.StartOptions{SessionID: "s1", ContinueFrom: ccContinueState(t, map[string]any{
				"bridge": map[string]any{
					"port": 4000, "privateKey": claudecode.R91carryTestKeys.PrivateKey,
					"lastSeenEventId": 1, "startId": "suspended-turn",
				},
			})})
			events := &ccEvents{}
			control, err := resumed.DoContinueTurn(t.Context(), harness.ContinueTurnOptions{Emit: events.emit})
			if err != nil {
				t.Fatalf("DoContinueTurn: %v", err)
			}
			testwait.Recv(t, control.Done())
			if err := control.Err(); err != nil {
				t.Fatalf("turn error: %v", err)
			}
			var types []string
			for _, e := range events.snapshot() {
				types = append(types, e["type"].(string))
			}
			if !reflect.DeepEqual(types, []string{"finish"}) {
				t.Fatalf("events = %v, want [finish]", types)
			}
			mu.Lock()
			defer mu.Unlock()
			if recovery == "replay" {
				if len(starts) != 0 {
					t.Fatalf("start frames = %v, want none for a replay", starts)
				}
				return
			}
			if len(starts) != 1 || starts[0] == "suspended-turn" || starts[0] == "" {
				t.Fatalf("start ids = %v, want one fresh id different from suspended-turn", starts)
			}
		})
	}
}

// TS: packages/harness-claude-code/src/claude-code-start.integration.test.ts :: Claude Code turn start delivery > isolates the next turn from %s events of an aborted turn
func TestTSCCStartIsolatesAbortedTurnEvents(t *testing.T) {
	for _, delivery := range []string{"in-transit", "buffered", "replayed"} {
		t.Run(delivery, func(t *testing.T) {
			var mu sync.Mutex
			var firstID, secondID string
			var starts []string
			var sequence float64
			legs := 0
			var sendAnswer func()
			answerReady := make(chan struct{})
			var answerOnce sync.Once
			textReceived := make(chan struct{})
			var textOnce sync.Once
			diag := newCCDiagnostics()
			sc := newCCScenario(t, ccCase{settings: ccStartLegSettings, server: func(o *bridgetest.Options) {
				o.OnStart, o.OnUserMessage, o.OnFrame, o.OnToolResult, o.OnToolApproval = nil, nil, nil, nil, nil
				o.OnConnection = func(leg *bridgetest.Leg) {
					mu.Lock()
					legs++
					current := legs
					last := sequence
					mu.Unlock()
					leg.Send(map[string]any{"type": "bridge-hello", "state": "waiting", "lastSeq": last, "capabilities": map[string]any{"idempotentStart": true}})
					send := func(ev map[string]any) {
						mu.Lock()
						sequence++
						seq := sequence
						mu.Unlock()
						leg.Send(ccWith(ev, map[string]any{"seq": seq}))
					}
					sendTail := func() {
						mu.Lock()
						id := firstID
						mu.Unlock()
						for _, ev := range []map[string]any{
							{"type": "text-delta", "id": "old", "delta": "two"},
							{"type": "text-end", "id": "old"},
							{"type": "raw", "rawValue": "old"},
							ccStepFinish(),
							ccStopFinish(),
							{"type": "error", "error": "old failure"},
						} {
							send(ccWith(ev, map[string]any{"startId": id}))
						}
						send(map[string]any{"type": "sandbox-log", "source": "test", "stream": "stdout", "line": "tail delivered"})
					}
					leg.OnMessage(func(m map[string]any) {
						typ, _ := m["type"].(string)
						if typ == "abort" && delivery == "buffered" {
							sendTail()
						}
						if typ == "resume" && current == 2 {
							sendTail()
						}
						if typ != "start" {
							return
						}
						id, _ := m["startId"].(string)
						mu.Lock()
						starts = append(starts, id)
						isFirst := firstID == ""
						if isFirst {
							firstID = id
						} else {
							secondID = id
						}
						mu.Unlock()
						if isFirst {
							send(map[string]any{"type": "stream-start", "startId": id})
							send(map[string]any{"type": "text-start", "id": "old", "startId": id})
							send(map[string]any{"type": "text-delta", "id": "old", "delta": "one", "startId": id})
							return
						}
						if delivery == "replayed" && current == 1 {
							mu.Lock()
							sequence += 10
							mu.Unlock()
							leg.Close(1001, "lost new start")
							return
						}
						mu.Lock()
						sendAnswer = func() {
							for _, ev := range []map[string]any{
								{"type": "stream-start"},
								{"type": "text-start", "id": "new"},
								{"type": "text-delta", "id": "new", "delta": "pineapple"},
								{"type": "text-end", "id": "new"},
								ccStopFinish(),
							} {
								send(ccWith(ev, map[string]any{"startId": id}))
							}
						}
						mu.Unlock()
						answerOnce.Do(func() { close(answerReady) })
						if delivery == "in-transit" {
							sendTail()
						}
					})
				}
			}})
			sess := sc.start(harness.StartOptions{SessionID: "s1", Observability: diag.observability()})
			ctx, cancel := context.WithCancelCause(t.Context())
			first, err := sess.DoPromptTurn(ctx, harness.PromptTurnOptions{
				Prompt: harness.TextPrompt("Count."),
				Emit: func(p harness.StreamPart) {
					if p.PartType() == "text-delta" {
						textOnce.Do(func() { close(textReceived) })
					}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			testwait.Recv(t, textReceived)
			cancel(errors.New("cancelled"))
			testwait.Recv(t, first.Done())
			if err := first.Err(); err == nil || !strings.Contains(err.Error(), "cancelled") {
				t.Fatalf("first turn error = %v, want cancelled", err)
			}
			if delivery == "buffered" {
				diag.waitFor(t, "tail delivered")
			}
			events := &ccEvents{}
			second, err := sess.DoPromptTurn(t.Context(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Answer pineapple."), Emit: events.emit})
			if err != nil {
				t.Fatal(err)
			}
			if delivery != "buffered" {
				diag.waitFor(t, "tail delivered")
			}
			testwait.Recv(t, answerReady)
			if got := events.snapshot(); len(got) != 0 {
				t.Fatalf("events before the answer = %v, want none", got)
			}
			select {
			case <-second.Done():
				t.Fatalf("the next turn settled on a stale event: %v", second.Err())
			default:
			}
			mu.Lock()
			answer := sendAnswer
			mu.Unlock()
			answer()
			testwait.Recv(t, second.Done())
			if err := second.Err(); err != nil {
				t.Fatalf("second turn error = %v", err)
			}
			var types, deltas []string
			for _, e := range events.snapshot() {
				types = append(types, e["type"].(string))
				if e["type"] == "text-delta" {
					deltas = append(deltas, e["delta"].(string))
				}
				if _, has := e["startId"]; has {
					t.Fatalf("event %v carries a startId", e)
				}
			}
			if !reflect.DeepEqual(types, []string{"stream-start", "text-start", "text-delta", "text-end", "finish"}) {
				t.Fatalf("events = %v", types)
			}
			if !reflect.DeepEqual(deltas, []string{"pineapple"}) {
				t.Fatalf("deltas = %v, want [pineapple]", deltas)
			}
			mu.Lock()
			defer mu.Unlock()
			if secondID == firstID || secondID == "" {
				t.Fatalf("start ids first %q second %q, want different", firstID, secondID)
			}
			want := []string{firstID, secondID}
			if delivery == "replayed" {
				want = []string{firstID, secondID, secondID}
			}
			if !reflect.DeepEqual(starts, want) {
				t.Fatalf("start ids = %v, want %v", starts, want)
			}
		})
	}
}
