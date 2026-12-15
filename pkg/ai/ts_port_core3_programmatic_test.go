package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of stream-text.test.ts > programmatic tool calling. The dice game
// fixture is r87cstreambDiceRunWith (r81streamDiceSteps with the full TS
// stdout and final text).

const tsp3DiceUser = `{"content":[{"text":"Play a dice game between two players.","type":"text"}],"role":"user"}`
const tsp3DiceFirstTool = `{"content":[` + `{"output":{"type":"json","value":6},"toolCallId":"toolu_019jKkXz4jAdwHweHBw92CVY","toolName":"rollDie","type":"tool-result"}],"role":"tool"}`

// tsp3DicePromptUpTo returns the prompt JSON of step n (0-based): the user
// message plus the response messages of the earlier steps.
func tsp3DicePrompt(t *testing.T, step int) string {
	t.Helper()
	msgs := `[` + tsp3DiceUser
	if step >= 1 {
		msgs += `,` + r87cstreambDiceFirstAssistant + `,` + tsp3DiceFirstTool
	}
	rolls := []struct {
		id, player string
		value      int
	}{{"toolu_015dGLMbwBKv1ZRQr6KdJzeH", "player2", 3}, {"toolu_01YYqBNq5mk1wMtv3PAqY44m", "player1", 6}, {"toolu_018WxjDkQG8h7i63poySGT2x", "player2", 3}}
	for i := 2; i <= step; i++ {
		r := rolls[i-2]
		msgs += `,` + r87cstreambRollTurn(r.id, r.player, r.value)
	}
	return msgs + `]`
}

func TestTSPortCore3_DiceStepPrompts(t *testing.T) {
	_, calls, _ := r87cstreambDiceRun(t)
	if len(calls) != 5 {
		t.Fatalf("doStream calls = %d, want 5", len(calls))
	}
	for _, tc := range []struct {
		name string
		step int
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should send correct prompt in step 1
		{"should send correct prompt in step 1", 0},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should include assistant messages and tool results in step 2 prompt
		{"should include assistant messages and tool results in step 2 prompt", 1},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should include all previous messages in step 5 prompt (final step)
		{"should include all previous messages in step 5 prompt (final step)", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r87cstreambAssert(t, "prompt", r87cstreambCallOptions(t, calls[tc.step])["prompt"], tsp3DicePrompt(t, tc.step))
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should send correct tools in step 1
//
// Idiom: TS tool definitions carry the zod-derived inputSchema (with a
// $schema key); Go passes the schema it was given, so $schema is compared
// after removal.
func TestTSPortCore3_DiceStep1Tools(t *testing.T) {
	_, calls, _ := r87cstreambDiceRun(t)
	tools := calls[0].Tools
	if len(tools) != 2 {
		t.Fatalf("tools = %d, want 2", len(tools))
	}
	code := tools[0]
	if code.Name != "code_execution" || code.Type != types.ToolTypeProviderDefined || code.ProviderID != "anthropic.code_execution_20250825" || len(code.ProviderArgs) != 0 {
		t.Errorf("tool 0 = %+v", code)
	}
	roll := tools[1]
	var schema map[string]interface{}
	b, _ := json.Marshal(roll.Parameters)
	_ = json.Unmarshal(b, &schema)
	delete(schema, "$schema")
	wantSchema := map[string]interface{}{"additionalProperties": false, "type": "object", "required": []interface{}{"player"},
		"properties": map[string]interface{}{"player": map[string]interface{}{"enum": []interface{}{"player1", "player2"}, "type": "string"}}}
	if roll.Name != "rollDie" || roll.Description != "Roll a die and return the result." || !reflect.DeepEqual(schema, wantSchema) ||
		!reflect.DeepEqual(roll.ProviderOptions, map[string]interface{}{"anthropic": map[string]interface{}{"allowedCallers": []interface{}{"code_execution_20250825"}}}) {
		t.Errorf("tool 1 = %+v (schema %v)", roll, schema)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should forward container ID via providerOptions in step 2
func TestTSPortCore3_DiceStep2ContainerProviderOptions(t *testing.T) {
	_, calls, _ := r87cstreambDiceRun(t)
	r87cstreambAssert(t, "providerOptions", calls[1].ProviderOptions, `{"anthropic":{"container":{"id":"container_011CWHPPTDTn1XufeRB9uHeH"}}}`)
}

// tsp3DiceObserved holds what the TS beforeEach records.
type tsp3DiceObserved struct {
	mu       sync.Mutex
	rolls    []string
	prepares []PrepareStepOptions
	stepEnds []OnStepFinishEvent
}

func tsp3DiceRun(t *testing.T) (*StreamTextResult, *tsp3DiceObserved, OnFinishEvent) {
	t.Helper()
	o := &tsp3DiceObserved{}
	r, _, end := r87cstreambDiceRunWith(t, r87cstreambDiceHooks{
		OnRoll: func(p string) { o.mu.Lock(); o.rolls = append(o.rolls, p); o.mu.Unlock() },
		OnPrepare: func(s PrepareStepOptions) {
			s.Steps = append([]types.StepResult(nil), s.Steps...)
			s.Messages = append([]types.Message(nil), s.Messages...)
			o.mu.Lock()
			o.prepares = append(o.prepares, s)
			o.mu.Unlock()
		},
		OnStepEnd: func(e OnStepFinishEvent) { o.mu.Lock(); o.stepEnds = append(o.stepEnds, e); o.mu.Unlock() },
	})
	return r, o, end
}

func TestTSPortCore3_DiceToolCallsAndResults(t *testing.T) {
	r, _, _ := tsp3DiceRun(t)
	var callIDs, resultIDs []string
	for _, c := range r.ToolCalls() {
		callIDs = append(callIDs, c.ID)
	}
	for _, tr := range r.ToolResults() {
		resultIDs = append(resultIDs, tr.ToolCallID)
	}
	final := r.FinalStep()
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.toolCalls and result.toolResults > should return toolCalls from all steps
	t.Run("should return toolCalls from all steps", func(t *testing.T) {
		r87cstreambAssert(t, "toolCalls ids", callIDs, `["srvtoolu_01MzSrFWsmzBdcoQkGWLyRjK","toolu_019jKkXz4jAdwHweHBw92CVY","toolu_015dGLMbwBKv1ZRQr6KdJzeH","toolu_01YYqBNq5mk1wMtv3PAqY44m","toolu_018WxjDkQG8h7i63poySGT2x"]`)
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.toolCalls and result.toolResults > should return empty finalStep.toolCalls when final step has no tool calls
	t.Run("should return empty finalStep.toolCalls when final step has no tool calls", func(t *testing.T) {
		if len(final.ToolCalls) != 0 {
			t.Errorf("finalStep.toolCalls = %v, want []", final.ToolCalls)
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.toolCalls and result.toolResults > should return toolResults from all steps
	t.Run("should return toolResults from all steps", func(t *testing.T) {
		r87cstreambAssert(t, "toolResults ids", resultIDs, `["toolu_019jKkXz4jAdwHweHBw92CVY","toolu_015dGLMbwBKv1ZRQr6KdJzeH","toolu_01YYqBNq5mk1wMtv3PAqY44m","toolu_018WxjDkQG8h7i63poySGT2x","srvtoolu_01MzSrFWsmzBdcoQkGWLyRjK"]`)
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.toolCalls and result.toolResults > should return final step toolResults from finalStep
	t.Run("should return final step toolResults from finalStep", func(t *testing.T) {
		// Idiom: dynamic and input are undefined on the deferred provider result.
		r87cstreambAssert(t, "finalStep.toolResults", final.ToolResults, `[{"toolCallId":"srvtoolu_01MzSrFWsmzBdcoQkGWLyRjK","toolName":"code_execution","providerExecuted":true,
			"result":{"content":[],"return_code":0,"stderr":"","stdout":`+tsp3JSONString(r87cstreambDiceStdout)+`,"type":"code_execution_result"}}]`)
	})
}

func tsp3JSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > tool execution > should execute rollDie tool 4 times (twice per step for steps 1 and 2)
func TestTSPortCore3_DiceRollDieExecutions(t *testing.T) {
	_, o, _ := tsp3DiceRun(t)
	o.mu.Lock()
	defer o.mu.Unlock()
	r87cstreambAssert(t, "rollDie executions", o.rolls, `["player1","player2","player1","player2"]`)
}

func TestTSPortCore3_DiceResultAccessors(t *testing.T) {
	r, _, _ := tsp3DiceRun(t)
	steps := r.Steps()
	allFinish := []types.FinishReason{"tool-calls", "tool-calls", "tool-calls", "tool-calls", "stop"}
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.steps > should contain 5 steps
	t.Run("should contain 5 steps", func(t *testing.T) {
		if len(steps) != 5 {
			t.Fatalf("steps = %d, want 5", len(steps))
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.steps > should have correct finishReason for each step
	t.Run("should have correct finishReason for each step", func(t *testing.T) {
		if len(steps) != 5 {
			t.Fatalf("steps = %d, want 5", len(steps))
		}
		for i, want := range allFinish {
			if steps[i].FinishReason != want {
				t.Errorf("steps[%d].finishReason = %q, want %q", i, steps[i].FinishReason, want)
			}
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.text > should return final text from last step
	t.Run("should return final text from last step", func(t *testing.T) {
		if !strings.Contains(r.Text(), "Game Results") {
			t.Errorf("text = %q, want it to contain Game Results", r.Text())
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.finishReason > should return stop from final step
	t.Run("should return stop from final step", func(t *testing.T) {
		if r.FinishReason() != types.FinishReasonStop {
			t.Errorf("finishReason = %q, want stop", r.FinishReason())
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.totalUsage > should sum token usage across all steps
	t.Run("should sum token usage across all steps", func(t *testing.T) {
		r87cstreambAssert(t, "totalUsage", r.Usage(), `{"inputTokenDetails":{"noCacheTokens":7920},"inputTokens":7920,"outputTokenDetails":{"textTokens":922},"outputTokens":922,"totalTokens":8842}`)
	})
}

func TestTSPortCore3_DicePrepareStepCalls(t *testing.T) {
	_, o, _ := tsp3DiceRun(t)
	o.mu.Lock()
	defer o.mu.Unlock()
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > prepareStep calls > should call prepareStep for each step with correct stepNumber
	t.Run("should call prepareStep for each step with correct stepNumber", func(t *testing.T) {
		if len(o.prepares) != 5 {
			t.Fatalf("prepareStep calls = %d, want 5", len(o.prepares))
		}
		for i, p := range o.prepares {
			if p.StepNumber != i {
				t.Errorf("prepareStep[%d].stepNumber = %d", i, p.StepNumber)
			}
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > prepareStep calls > should pass empty steps array for first prepareStep call
	t.Run("should pass empty steps array for first prepareStep call", func(t *testing.T) {
		if len(o.prepares) == 0 || len(o.prepares[0].Steps) != 0 {
			t.Fatalf("first prepareStep steps = %v, want empty", o.prepares)
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > prepareStep calls > should pass accumulated steps to subsequent prepareStep calls
	t.Run("should pass accumulated steps to subsequent prepareStep calls", func(t *testing.T) {
		if len(o.prepares) != 5 {
			t.Fatalf("prepareStep calls = %d, want 5", len(o.prepares))
		}
		for i := 1; i < 5; i++ {
			if len(o.prepares[i].Steps) != i {
				t.Errorf("prepareStep[%d].steps = %d, want %d", i, len(o.prepares[i].Steps), i)
			}
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > prepareStep calls > should pass accumulated messages to prepareStep
	t.Run("should pass accumulated messages to prepareStep", func(t *testing.T) {
		if len(o.prepares) != 5 {
			t.Fatalf("prepareStep calls = %d, want 5", len(o.prepares))
		}
		for i, p := range o.prepares {
			if want := 1 + 2*i; len(p.Messages) != want {
				t.Errorf("prepareStep[%d].messages = %d, want %d", i, len(p.Messages), want)
			}
		}
	})
}

func TestTSPortCore3_DiceOnStepFinish(t *testing.T) {
	_, o, _ := tsp3DiceRun(t)
	o.mu.Lock()
	defer o.mu.Unlock()
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onStepFinish callback > should be called for each step
	t.Run("should be called for each step", func(t *testing.T) {
		if len(o.stepEnds) != 5 {
			t.Fatalf("onStepFinish calls = %d, want 5", len(o.stepEnds))
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onStepFinish callback > should contain correct finishReason for each step
	t.Run("should contain correct finishReason for each step", func(t *testing.T) {
		if len(o.stepEnds) != 5 {
			t.Fatalf("onStepFinish calls = %d, want 5", len(o.stepEnds))
		}
		for i, want := range []types.FinishReason{"tool-calls", "tool-calls", "tool-calls", "tool-calls", "stop"} {
			if o.stepEnds[i].FinishReason != want {
				t.Errorf("onStepFinish[%d].finishReason = %q, want %q", i, o.stepEnds[i].FinishReason, want)
			}
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onStepFinish callback > should contain provider metadata with container ID for steps 1 and 2
	t.Run("should contain provider metadata with container ID for steps 1 and 2", func(t *testing.T) {
		if len(o.stepEnds) < 2 {
			t.Fatalf("onStepFinish calls = %d, want at least 2", len(o.stepEnds))
		}
		for i := 0; i < 2; i++ {
			r87cstreambAssert(t, fmt.Sprintf("onStepFinish[%d].providerMetadata", i), o.stepEnds[i].ProviderMetadata, `{"anthropic":{"container":{"id":"container_011CWHPPTDTn1XufeRB9uHeH"}}}`)
		}
	})
}

func TestTSPortCore3_DiceOnFinish(t *testing.T) {
	_, _, end := tsp3DiceRun(t)
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onFinish callback > should be called with correct text
	t.Run("should be called with correct text", func(t *testing.T) {
		if !strings.Contains(end.Text, "Game Results") {
			t.Errorf("onFinish text = %q", end.Text)
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onFinish callback > should be called with correct finishReason
	t.Run("should be called with correct finishReason", func(t *testing.T) {
		if end.FinishReason != types.FinishReasonStop {
			t.Errorf("onFinish finishReason = %q", end.FinishReason)
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onFinish callback > should contain all steps
	t.Run("should contain all steps", func(t *testing.T) {
		if len(end.Steps) != 5 {
			t.Errorf("onFinish steps = %d, want 5", len(end.Steps))
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onFinish callback > should contain correct usage
	t.Run("should contain correct usage", func(t *testing.T) {
		r87cstreambAssert(t, "onFinish usage", end.Usage, `{"inputTokenDetails":{"noCacheTokens":7920},"inputTokens":7920,"outputTokenDetails":{"textTokens":922},"outputTokens":922,"totalTokens":8842}`)
	})
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > stream events > should emit correct stream parts including tool calls and deferred results
//
// Idiom: TS prints dynamic and input as undefined on the deferred provider
// result; Go's false / nil are removed from the projection. Performance
// timings are not projected (TS mocks the clock).
func TestTSPortCore3_DiceStreamEvents(t *testing.T) {
	var parts []provider.StreamChunk
	r87cstreambDiceRunWith(t, r87cstreambDiceHooks{
		Parts: &parts,
		Steps: func(steps [][]provider.StreamChunk) {
			for n, step := range steps {
				step[0].ResponseMetadata.Headers = map[string]string{"call": fmt.Sprint(n + 1)}
			}
		},
	})
	got := r87cstreambParts(parts)
	for _, p := range got {
		if p["type"] == "tool-result" && p["providerExecuted"] == true {
			if v := reflect.ValueOf(p["input"]); !v.IsValid() || (v.Kind() == reflect.Map && v.IsNil()) {
				delete(p, "input")
			}
			if p["dynamic"] == false {
				delete(p, "dynamic")
			}
		}
	}
	const meta = `"providerMetadata":{"anthropic":{"container":{"id":"container_011CWHPPTDTn1XufeRB9uHeH"}}}`
	usage := func(in, out int) string {
		return fmt.Sprintf(`{"inputTokenDetails":{"noCacheTokens":%d},"inputTokens":%d,"outputTokenDetails":{"textTokens":%d},"outputTokens":%d,"totalTokens":%d}`, in, in, out, out, in+out)
	}
	finishStep := func(id string, ts string, call string, in, out int) string {
		return `{"finishReason":"tool-calls",` + meta + `,"response":{"headers":{"call":"` + call + `"},"id":"` + id + `","modelId":"claude-sonnet-4-5-20250929","timestamp":"` + ts + `"},"type":"finish-step","usage":` + usage(in, out) + `}`
	}
	roll := func(id, player string, value int) string {
		return `{"input":{"player":"` + player + `"},"toolCallId":"` + id + `","toolName":"rollDie","type":"tool-call"},` +
			`{"dynamic":false,"input":{"player":"` + player + `"},"output":` + fmt.Sprint(value) + `,"toolCallId":"` + id + `","toolName":"rollDie","type":"tool-result"}`
	}
	start := `{"request":{},"type":"start-step","warnings":[]}`
	want := `[{"type":"start"},` + start + `,
		{"id":"1","type":"text-start"},{"id":"1","text":"I'll help you simulate this game between two players where one is using a loaded die.","type":"text-delta"},{"id":"1","type":"text-end"},
		{"input":{"code":"game_loop()"},"providerExecuted":true,"toolCallId":"srvtoolu_01MzSrFWsmzBdcoQkGWLyRjK","toolName":"code_execution","type":"tool-call"},
		` + roll("toolu_019jKkXz4jAdwHweHBw92CVY", "player1", 6) + `,
		` + finishStep("msg_01ERcBqAvLTHWQDk9c9qJLWC", "1970-01-01T00:00:00.000Z", "1", 3369, 725) + `,
		` + start + `,` + roll("toolu_015dGLMbwBKv1ZRQr6KdJzeH", "player2", 3) + `,
		` + finishStep("msg_01KSVw3xmXbMNJPNMt46BC5W", "1970-01-01T00:00:01.000Z", "2", 0, 0) + `,
		` + start + `,` + roll("toolu_01YYqBNq5mk1wMtv3PAqY44m", "player1", 6) + `,
		` + finishStep("msg_016fLapHzDx8DG2SUcsGKyPA", "1970-01-01T00:00:02.000Z", "3", 0, 0) + `,
		` + start + `,` + roll("toolu_018WxjDkQG8h7i63poySGT2x", "player2", 3) + `,
		` + finishStep("msg_01MQHz6AzmwmZoTry5nk5EQC", "1970-01-01T00:00:03.000Z", "4", 0, 0) + `,
		` + start + `,
		{"output":{"content":[],"return_code":0,"stderr":"","stdout":` + tsp3JSONString(r87cstreambDiceStdout) + `,"type":"code_execution_result"},"providerExecuted":true,"toolCallId":"srvtoolu_01MzSrFWsmzBdcoQkGWLyRjK","toolName":"code_execution","type":"tool-result"},
		{"id":"2","type":"text-start"},{"id":"2","text":` + tsp3JSONString(r87cstreambDiceFinal) + `,"type":"text-delta"},{"id":"2","type":"text-end"},
		{"finishReason":"stop","rawFinishReason":"stop","response":{"headers":{"call":"5"},"id":"msg_01CfmDducyrt61n4Q7QS8VFK","modelId":"claude-sonnet-4-5-20250929","timestamp":"1970-01-01T00:00:04.000Z"},"type":"finish-step","usage":` + usage(4551, 197) + `},
		{"finishReason":"stop","rawFinishReason":"stop","stoppedBy":"model","totalUsage":` + usage(7920, 922) + `,"type":"finish"}]`
	r87cstreambAssert(t, "full stream", got, want)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > programmatic tool calling > should stop for client tool approval while a provider tool result is deferred
func TestTSPortCore3_StopsForApprovalWhileProviderResultDeferred(t *testing.T) {
	var mu sync.Mutex
	executed := 0
	var errs []error
	call := func(id, name, input string, providerExecuted bool) provider.StreamChunk {
		c := r87cstreambCall(id, name, input)
		c.ToolCall.ProviderExecuted, c.ToolCall.ProviderExecutedSet = providerExecuted, providerExecuted
		return c
	}
	step := []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}},
		call("program-call", "program", `{"code":"getHours()"}`, true),
		call("get-hours-call", "getHours", `{"member":"Ada"}`, false),
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: r87cstreambUsage()}}
	model := r71streamModel(nil, step)
	r, parts := tsp3Collect(t, StreamTextOptions{
		Model: model,
		Tools: []types.Tool{
			{Name: "program", Type: types.ToolTypeProviderDefined, ProviderID: "test.program", ProviderExecuted: true, SupportsDeferredResults: true,
				Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"code": map[string]interface{}{"type": "string"}}, "required": []interface{}{"code"}}},
			{Name: "getHours", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"member": map[string]interface{}{"type": "string"}}, "required": []interface{}{"member"}},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					mu.Lock()
					executed++
					mu.Unlock()
					return nil, nil
				}},
		},
		ToolApproval: map[string]types.ToolApprovalValue{"getHours": types.ToolApprovalStatusUserApproval},
		Prompt:       "Get Ada hours with a program.",
		StopWhen:     []StopCondition{StepCountIs(3)},
		Internal:     r87cstreambIDs(),
		OnError:      func(_ context.Context, err error) { mu.Lock(); errs = append(errs, err); mu.Unlock() },
	})
	mu.Lock()
	defer mu.Unlock()
	if n := len(model.StreamCalls); n != 1 {
		t.Errorf("model calls = %d, want 1", n)
	}
	if executed != 0 {
		t.Errorf("execute called %d times, want 0", executed)
	}
	if n := len(r.Steps()); n != 1 {
		t.Errorf("steps = %d, want 1", n)
	}
	var requests []provider.StreamChunk
	for _, p := range parts {
		if p.Type == provider.ChunkTypeError {
			t.Errorf("error part: %v", p.Err)
		}
		if p.Type == provider.ChunkTypeToolApprovalRequest {
			requests = append(requests, p)
		}
	}
	if len(errs) != 0 {
		t.Errorf("onError = %v", errs)
	}
	if len(requests) != 1 || requests[0].ToolApprovalRequest.ToolCall.ID != "get-hours-call" || requests[0].ToolApprovalRequest.ToolCall.ToolName != "getHours" {
		t.Fatalf("approval requests = %+v", requests)
	}
}
