package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r71genJSON is v marshaled to JSON and decoded back into plain values (the
// TS shape that MarshalJSON emits), without Go's extra top-level tool_calls
// message field, so it compares with a TS inline snapshot.
func r71genJSON(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if msgs, ok := out.([]interface{}); ok {
		for _, m := range msgs {
			if mm, ok := m.(map[string]interface{}); ok {
				delete(mm, "tool_calls")
			}
		}
	}
	return out
}

func r71genCheckJSON(t *testing.T, name string, got, want interface{}) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.MarshalIndent(got, "", " ")
		w, _ := json.MarshalIndent(want, "", " ")
		t.Errorf("%s =\n%s\nwant\n%s", name, g, w)
	}
}

type r71genObj = map[string]interface{}

const (
	r71genCodeExecID  = "srvtoolu_01CberhXc9TgYXrCZU8bQoks"
	r71genContainerID = "container_011CWHQB57xVregfCMPrKgew"
	r71genIntro       = "I'll help you simulate this dice game between two players! Let me run the game where both players roll dice each round until one player wins 3 rounds."
	r71genStdout      = "============================================================\nDICE GAME: First to 3 Round Wins\n============================================================\n\nRound 1:\n  Player 1 rolls: 6\n  Player 2 rolls: 6\n  → Draw! No points awarded.\n  Score: Player 1: 0 | Player 2: 0\n"
	r71genFinalText   = "**Game Over!**\n\nPlayer 1 dominated this game with a decisive 3-0 victory!"
)

// The dice game rounds: per step, the two rollDie calls (id, player).
var r71genRounds = [][2][2]string{
	{{"toolu_01PMcE1JBKCeLjn83cgUCvR5", "player2"}, {"toolu_01MZf5QJ1EQyd2yGyeLzBxAS", "player1"}},
	{{"toolu_01UvVQ2xwA6preZppeajCkYK", "player1"}, {"toolu_01BghspNownQFtRgv8jVicr3", "player2"}},
	{{"toolu_01T7Upuuv8C71nq7DZ9ZPNQW", "player1"}, {"toolu_016Da1tDet9Bf7dAdYTkF5Ar", "player2"}},
	{{"toolu_01DiUBRds64sNajVPTZRrDSM", "player1"}, {"toolu_01XQa3r3y1Fe8rnkGSncq626", "player2"}},
}

func r71genRoll(player string) int {
	if player == "player1" {
		return 6
	}
	return 3
}

// r71genDiceResponses is the five model responses of the TS fixture
// (anthropic-programmatic-tool-calling.1.json as generate-text.test.ts mocks
// it). The code_execution input is {"code": ...}: the TS fixture's extra
// "type" key is dropped there only because its zod inputSchema strips
// unknown keys, which a JSON Schema does not do.
func r71genDiceResponses() []*types.GenerateResult {
	i64 := func(v int64) *int64 { return &v }
	use := func(in, out int64) types.Usage {
		return types.Usage{InputTokens: i64(in), InputDetails: &types.InputTokenDetails{NoCacheTokens: i64(in)}, OutputTokens: i64(out), OutputDetails: &types.OutputTokenDetails{TextTokens: i64(out)}, TotalTokens: i64(in + out)}
	}
	meta := func() map[string]interface{} {
		return r71genObj{"anthropic": r71genObj{"container": r71genObj{"id": r71genContainerID}}}
	}
	response := func(id string, ms int64) *types.ResponseMetadata {
		return &types.ResponseMetadata{ID: id, Timestamp: time.UnixMilli(ms), ModelID: "claude-sonnet-4-5-20250929"}
	}
	ids := []string{"msg_01V3gktwqnMAsXxpJ6sG9KDR", "msg_01DmEmveJkWRUR1y41DfGfEQ", "msg_01AxicwpZwTqKCtty95VTAoL", "msg_01TjXmSMrfqKVMpHHM3wMaBy", "msg_01LPPbjvqcSgBPfApMEiJ4qv"}
	var out []*types.GenerateResult
	for n, round := range r71genRounds {
		r := &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, Usage: use(0, 0), ProviderMetadata: meta(), ResponseMetadata: response(ids[n], int64(n)*1000)}
		if n == 0 {
			r.Usage = use(3369, 577)
			code := types.ToolCall{ID: r71genCodeExecID, ToolName: "code_execution", Arguments: r71genObj{"code": "game_loop()"}, RawArguments: `{"code":"game_loop()"}`, ProviderExecuted: true}
			r.Content = append(r.Content, types.TextContent{Text: r71genIntro},
				types.ToolCallContent{ToolCallID: code.ID, ToolName: code.ToolName, Input: code.RawArguments, ProviderExecuted: true})
			r.ToolCalls = append(r.ToolCalls, code)
		}
		for _, c := range round {
			raw := `{ "player": "` + c[1] + `" }`
			r.Content = append(r.Content, types.ToolCallContent{ToolCallID: c[0], ToolName: "rollDie", Input: raw})
			r.ToolCalls = append(r.ToolCalls, types.ToolCall{ID: c[0], ToolName: "rollDie", Arguments: r71genObj{"player": c[1]}, RawArguments: raw})
		}
		out = append(out, r)
	}
	out = append(out, &types.GenerateResult{
		Content: []types.ContentPart{
			types.ToolResultContent{ToolCallID: r71genCodeExecID, ToolName: "code_execution", ProviderExecuted: true,
				Result: r71genObj{"type": "code_execution_result", "stdout": r71genStdout, "stderr": "", "return_code": float64(0), "content": []interface{}{}}},
			types.TextContent{Text: r71genFinalText},
		},
		FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: use(4243, 229), ResponseMetadata: response(ids[4], 4000),
	})
	return out
}

// r71genDiceResponseMessages is the TS result.responseMessages inline
// snapshot (undefined fields dropped).
func r71genDiceResponseMessages() []interface{} {
	call := func(id, name string, input r71genObj, providerExecuted bool) r71genObj {
		p := r71genObj{"type": "tool-call", "toolCallId": id, "toolName": name, "input": input}
		if providerExecuted {
			p["providerExecuted"] = true
		}
		return p
	}
	result := func(id, name string, value interface{}) r71genObj {
		return r71genObj{"type": "tool-result", "toolCallId": id, "toolName": name, "output": r71genObj{"type": "json", "value": value}}
	}
	var msgs []interface{}
	for n, round := range r71genRounds {
		var calls, results []interface{}
		if n == 0 {
			calls = append(calls, r71genObj{"type": "text", "text": r71genIntro}, call(r71genCodeExecID, "code_execution", r71genObj{"code": "game_loop()"}, true))
		}
		for _, c := range round {
			calls = append(calls, call(c[0], "rollDie", r71genObj{"player": c[1]}, false))
			results = append(results, result(c[0], "rollDie", float64(r71genRoll(c[1]))))
		}
		msgs = append(msgs, r71genObj{"role": "assistant", "content": calls}, r71genObj{"role": "tool", "content": results})
	}
	msgs = append(msgs, r71genObj{"role": "assistant", "content": []interface{}{
		result(r71genCodeExecID, "code_execution", r71genObj{"type": "code_execution_result", "stdout": r71genStdout, "stderr": "", "return_code": float64(0), "content": []interface{}{}}),
		r71genObj{"type": "text", "text": r71genFinalText},
	}})
	return msgs
}

// generate-text.test.ts 'programmatic tool calling' > '5 steps:
// code_execution triggers client tool across multiple turns (dice game
// fixture)': every describe block (step inputs, responseMessages,
// toolCalls/toolResults, tool execution, steps, text, finishReason,
// totalUsage, prepareStep calls, onStepFinish, onFinish). Appendix A rows:
// generate-text.test.ts 10487, 10900 and 11054 (10505, 10918 and 11072 at
// 30548ee7f9: result.responseMessages, result.steps length, onFinish
// responseMessages).
func TestR71Gen_GenerateText_ProgrammaticToolCallingDiceGame(t *testing.T) {
	responses := r71genDiceResponses()
	var mu sync.Mutex
	var calls []*provider.GenerateOptions
	model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoGenerateFunc: func(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, o)
			return responses[len(calls)-1], nil
		}}
	type prepareCall struct {
		modelID    string
		stepNumber int
		steps      int
		messages   int
	}
	var prepareCalls []prepareCall
	var rolls [][]string
	var stepEvents []OnStepFinishEvent
	var endEvent OnFinishEvent
	rollDieOptions := r71genObj{"anthropic": r71genObj{"allowedCallers": []interface{}{"code_execution_20250825"}}}
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Play a dice game between two players.",
		Tools: []types.Tool{
			{Name: "code_execution", ProviderExecuted: true, SupportsDeferredResults: true,
				Parameters: r71genObj{"type": "object", "properties": r71genObj{"code": r71genObj{"type": "string"}}, "required": []interface{}{"code"}}},
			{Name: "rollDie", Description: "Roll a die and return the result.",
				Parameters:      r71genObj{"type": "object", "properties": r71genObj{"player": r71genObj{"type": "string", "enum": []interface{}{"player1", "player2"}}}, "required": []interface{}{"player"}, "additionalProperties": false},
				ProviderOptions: rollDieOptions,
				Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					p, _ := in["player"].(string)
					mu.Lock()
					rolls[len(rolls)-1] = append(rolls[len(rolls)-1], p)
					mu.Unlock()
					return r71genRoll(p), nil
				}},
		},
		StopWhen: []StopCondition{IsStepCount(10)},
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			mu.Lock()
			prepareCalls = append(prepareCalls, prepareCall{modelID: s.Model.ModelID(), stepNumber: s.StepNumber, steps: len(s.Steps), messages: len(s.Messages)})
			rolls = append(rolls, nil)
			mu.Unlock()
			// Forward the container ID from the previous step (TS
			// forwardAnthropicContainerIdFromLastStep).
			if s.StepNumber > 0 && len(s.Steps) > 0 {
				last := s.Steps[len(s.Steps)-1]
				if a, ok := last.ProviderMetadata["anthropic"].(map[string]interface{}); ok {
					if c, ok := a["container"].(map[string]interface{}); ok && c["id"] != nil {
						s.ProviderOptions = r71genObj{"anthropic": r71genObj{"container": r71genObj{"id": c["id"]}}}
					}
				}
			}
			return s
		},
		OnStepEndEvent: func(_ context.Context, e OnStepFinishEvent) { stepEvents = append(stepEvents, e) },
		OnEndEvent:     func(_ context.Context, e OnFinishEvent) { endEvent = e },
	})
	if err != nil {
		t.Fatal(err)
	}

	// Each subtest below asserts one TS case of the dice-game describe; the
	// run above is shared (TS runs it once in beforeEach).
	user := r71genObj{"role": "user", "content": []interface{}{r71genObj{"type": "text", "text": "Play a dice game between two players."}}}
	want := r71genDiceResponseMessages()
	if len(calls) != 5 {
		t.Fatalf("model calls = %d, want 5", len(calls))
	}
	// Step n+1's prompt is the user message plus the first 2n response
	// messages (TS step 1, 2, 3 inline snapshots and the step 5 snapshot).
	checkPrompt := func(t *testing.T, n int) {
		t.Helper()
		wantPrompt := append([]interface{}{user}, want[:2*n]...)
		r71genCheckJSON(t, fmt.Sprintf("doGenerateCalls[%d].prompt", n), r71genJSON(t, calls[n].Prompt.Messages), wantPrompt)
		if calls[n].Prompt.System != "" {
			t.Errorf("step %d system = %q", n, calls[n].Prompt.System)
		}
	}
	wantReasons := []types.FinishReason{"tool-calls", "tool-calls", "tool-calls", "tool-calls", "stop"}
	wantUsage := r71genObj{"inputTokens": float64(7612), "inputTokenDetails": r71genObj{"noCacheTokens": float64(7612)},
		"outputTokens": float64(806), "outputTokenDetails": r71genObj{"textTokens": float64(806)}, "totalTokens": float64(8418)}

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should send correct prompt in step 1
	t.Run("step inputs: prompt in step 1", func(t *testing.T) {
		checkPrompt(t, 0)
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should send correct tools in step 1
	t.Run("step inputs: tools in step 1", func(t *testing.T) {
		tools := calls[0].Tools
		if len(tools) != 2 || tools[0].Name != "code_execution" || !tools[0].ProviderExecuted || tools[1].Name != "rollDie" ||
			tools[1].Description != "Roll a die and return the result." || !reflect.DeepEqual(tools[1].ProviderOptions, rollDieOptions) {
			t.Errorf("step 1 tools = %+v", tools)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should include assistant messages and tool results in step 2 prompt
	t.Run("step inputs: prompt in step 2", func(t *testing.T) {
		checkPrompt(t, 1)
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should forward container ID via providerOptions in step 2
	t.Run("step inputs: container ID in providerOptions", func(t *testing.T) {
		// Not in step 1.
		if calls[0].ProviderOptions != nil {
			t.Errorf("step 1 providerOptions = %v, want none", calls[0].ProviderOptions)
		}
		// Every later step forwards the previous step's container (steps 1-4
		// all carry it).
		wantOpts := r71genObj{"anthropic": r71genObj{"container": r71genObj{"id": r71genContainerID}}}
		for n := 1; n < 5; n++ {
			if !reflect.DeepEqual(calls[n].ProviderOptions, wantOpts) {
				t.Errorf("step %d providerOptions = %v, want %v", n+1, calls[n].ProviderOptions, wantOpts)
			}
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > step inputs > should include all previous messages in step 5 prompt (final step)
	t.Run("step inputs: prompt in step 5", func(t *testing.T) {
		checkPrompt(t, 4)
	})

	// Steps 3 and 4 prompts (TS "step 3 prompt (round 3)" has its own case).
	t.Run("step inputs: prompts in steps 3 and 4", func(t *testing.T) {
		checkPrompt(t, 2)
		checkPrompt(t, 3)
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.responseMessages > should contain response messages from all steps
	t.Run("result.responseMessages", func(t *testing.T) {
		r71genCheckJSON(t, "result.responseMessages", r71genJSON(t, res.ResponseMessages), want)
	})

	var callIDs, resultIDs []string
	for _, c := range res.ToolCalls {
		callIDs = append(callIDs, c.ID)
	}
	for _, r := range res.ToolResults {
		resultIDs = append(resultIDs, r.ToolCallID)
	}
	wantCallIDs := []string{r71genCodeExecID}
	var wantResultIDs []string
	for _, round := range r71genRounds {
		wantCallIDs = append(wantCallIDs, round[0][0], round[1][0])
		wantResultIDs = append(wantResultIDs, round[0][0], round[1][0])
	}
	wantResultIDs = append(wantResultIDs, r71genCodeExecID)
	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.toolCalls and result.toolResults > should return toolCalls from all steps
	t.Run("result.toolCalls ids", func(t *testing.T) {
		if !reflect.DeepEqual(callIDs, wantCallIDs) {
			t.Errorf("result.toolCalls ids = %v, want %v", callIDs, wantCallIDs)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.toolCalls and result.toolResults > should return empty finalStep.toolCalls when final step has no tool calls
	t.Run("finalStep.toolCalls empty", func(t *testing.T) {
		if len(res.FinalStep.ToolCalls) != 0 {
			t.Errorf("finalStep.toolCalls = %v, want []", res.FinalStep.ToolCalls)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.toolCalls and result.toolResults > should return toolResults from all steps
	t.Run("result.toolResults ids", func(t *testing.T) {
		if !reflect.DeepEqual(resultIDs, wantResultIDs) {
			t.Errorf("result.toolResults ids = %v, want %v", resultIDs, wantResultIDs)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.toolCalls and result.toolResults > should return final step toolResults from finalStep
	t.Run("finalStep.toolResults", func(t *testing.T) {
		// The deferred provider result, input and dynamic undefined,
		// providerExecuted true.
		if fr := res.FinalStep.ToolResults; len(fr) != 1 || fr[0].ToolCallID != r71genCodeExecID || fr[0].ToolName != "code_execution" ||
			!fr[0].ProviderExecuted || fr[0].Input != nil || fr[0].Dynamic || fr[0].Error != nil ||
			!reflect.DeepEqual(fr[0].Result, r71genObj{"type": "code_execution_result", "stdout": r71genStdout, "stderr": "", "return_code": float64(0), "content": []interface{}{}}) {
			t.Errorf("finalStep.toolResults = %+v", fr)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > tool execution > should execute rollDie tool 4 times (twice per step for steps 1 and 2)
	t.Run("rollDie executions", func(t *testing.T) {
		// TS records them in call order; Go runs a step's calls concurrently
		// without ToolCallConcurrency, so each step's players are compared
		// sorted.
		if len(rolls) != 5 || len(rolls[4]) != 0 {
			t.Fatalf("rollDie executions per step = %v", rolls)
		}
		for n, round := range r71genRounds {
			got := append([]string(nil), rolls[n]...)
			sort.Strings(got)
			wantPlayers := []string{round[0][1], round[1][1]}
			sort.Strings(wantPlayers)
			if !reflect.DeepEqual(got, wantPlayers) {
				t.Errorf("step %d rollDie players = %v, want %v", n+1, rolls[n], wantPlayers)
			}
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.steps > should contain 5 steps
	t.Run("result.steps length", func(t *testing.T) {
		if len(res.Steps) != 5 {
			t.Fatalf("steps = %d, want 5", len(res.Steps))
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.steps > should have correct finishReason for each step
	t.Run("result.steps finish reasons", func(t *testing.T) {
		for n, r := range wantReasons {
			if res.Steps[n].FinishReason != r {
				t.Errorf("steps[%d].finishReason = %q, want %q", n, res.Steps[n].FinishReason, r)
			}
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.text > should return final text from last step
	t.Run("result.text", func(t *testing.T) {
		if res.Text != r71genFinalText {
			t.Errorf("text = %q", res.Text)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.finishReason > should return stop from final step
	t.Run("result.finishReason", func(t *testing.T) {
		if res.FinishReason != types.FinishReasonStop {
			t.Errorf("finishReason = %q", res.FinishReason)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > result.totalUsage > should sum token usage across all steps
	t.Run("result.totalUsage", func(t *testing.T) {
		r71genCheckJSON(t, "result.totalUsage", r71genJSON(t, res.Usage), wantUsage)
		r71genCheckJSON(t, "result.TotalUsage", r71genJSON(t, res.TotalUsage), wantUsage) //nolint:staticcheck // deprecated alias of Usage
	})

	wantPrepare := []prepareCall{{"mock-model-id", 0, 0, 1}, {"mock-model-id", 1, 1, 3}, {"mock-model-id", 2, 2, 5}, {"mock-model-id", 3, 3, 7}, {"mock-model-id", 4, 4, 9}}

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > prepareStep calls > should call prepareStep for each step with correct stepNumber
	t.Run("prepareStep: stepNumber of each call", func(t *testing.T) {
		if len(prepareCalls) != 5 {
			t.Fatalf("prepareStep calls = %d, want 5", len(prepareCalls))
		}
		for n := range prepareCalls {
			if prepareCalls[n].stepNumber != n || prepareCalls[n].modelID != wantPrepare[n].modelID {
				t.Errorf("prepareStep call %d = %+v, want %+v", n, prepareCalls[n], wantPrepare[n])
			}
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > prepareStep calls > should pass empty steps array for first prepareStep call
	t.Run("prepareStep: empty steps for the first call", func(t *testing.T) {
		if len(prepareCalls) == 0 || prepareCalls[0].steps != 0 {
			t.Errorf("prepareStep calls = %+v", prepareCalls)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > prepareStep calls > should pass accumulated steps to subsequent prepareStep calls
	t.Run("prepareStep: accumulated steps", func(t *testing.T) {
		for n := 1; n < len(prepareCalls); n++ {
			if prepareCalls[n].steps != wantPrepare[n].steps {
				t.Errorf("prepareStep call %d steps = %d, want %d", n, prepareCalls[n].steps, wantPrepare[n].steps)
			}
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > prepareStep calls > should pass accumulated messages to prepareStep
	t.Run("prepareStep: accumulated messages", func(t *testing.T) {
		for n := range prepareCalls {
			if prepareCalls[n].messages != wantPrepare[n].messages {
				t.Errorf("prepareStep call %d messages = %d, want %d", n, prepareCalls[n].messages, wantPrepare[n].messages)
			}
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onStepFinish callback > should be called for each step
	t.Run("onStepFinish: called for each step", func(t *testing.T) {
		if len(stepEvents) != 5 {
			t.Fatalf("onStepFinish calls = %d, want 5", len(stepEvents))
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onStepFinish callback > should contain correct finishReason for each step
	t.Run("onStepFinish: finish reasons", func(t *testing.T) {
		if len(stepEvents) != 5 {
			t.Fatalf("onStepFinish calls = %d, want 5", len(stepEvents))
		}
		for n, r := range wantReasons {
			if stepEvents[n].FinishReason != r {
				t.Errorf("onStepFinish[%d].finishReason = %q, want %q", n, stepEvents[n].FinishReason, r)
			}
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onStepFinish callback > should contain provider metadata with container ID for steps 1 and 2
	t.Run("onStepFinish: provider metadata with container ID", func(t *testing.T) {
		if len(stepEvents) < 2 {
			t.Fatalf("onStepFinish calls = %d", len(stepEvents))
		}
		for n := 0; n < 2; n++ {
			r71genCheckJSON(t, "onStepFinish.providerMetadata", r71genJSON(t, stepEvents[n].ProviderMetadata),
				r71genObj{"anthropic": r71genObj{"container": r71genObj{"id": r71genContainerID}}})
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onFinish callback > should be called with correct text
	t.Run("onFinish: text", func(t *testing.T) {
		if endEvent.Text != r71genFinalText {
			t.Errorf("onFinish text = %q", endEvent.Text)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onFinish callback > should be called with correct finishReason
	t.Run("onFinish: finishReason", func(t *testing.T) {
		if endEvent.FinishReason != types.FinishReasonStop {
			t.Errorf("onFinish finishReason = %q", endEvent.FinishReason)
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onFinish callback > should contain all steps
	t.Run("onFinish: steps", func(t *testing.T) {
		if len(endEvent.Steps) != 5 {
			t.Errorf("onFinish steps = %d", len(endEvent.Steps))
		}
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onFinish callback > should contain correct usage
	t.Run("onFinish: usage", func(t *testing.T) {
		r71genCheckJSON(t, "onFinish.usage", r71genJSON(t, endEvent.Usage), wantUsage)
	})

	// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > programmatic tool calling > 5 steps: code_execution triggers client tool across multiple turns (dice game fixture) > onFinish callback > should contain response messages from all steps
	t.Run("onFinish: response messages", func(t *testing.T) {
		if len(endEvent.ResponseMessages) != 9 {
			t.Errorf("onFinish responseMessages = %d", len(endEvent.ResponseMessages))
		}
	})
}

func r71genMarshal(t *testing.T, v interface{}) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
