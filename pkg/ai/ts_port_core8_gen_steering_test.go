package ai

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// generate-text-steering.test.ts ports. The model is a mock whose Nth
// response is produced by a function of the call (so a response can steer
// while the model runs, as the TS createModel does). Go idiom: a user message
// is a list of text parts, so the TS string-content form is compared through
// the text of the first part; "undefined" last user text is "".

type tsp8GenModel struct {
	mu        sync.Mutex
	responses []func() *types.GenerateResult
	calls     [][]types.Message
	n         int
}

func (m *tsp8GenModel) model() *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", ToolSupport: true,
		DoGenerateFunc: func(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			m.mu.Lock()
			m.calls = append(m.calls, append([]types.Message(nil), o.Prompt.Messages...))
			i := m.n
			m.n++
			m.mu.Unlock()
			return m.responses[i](), nil
		}}
}

func tsp8Resp(text string) *types.GenerateResult {
	return &types.GenerateResult{Text: text, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: *tsp8Usage}
}

func tsp8WeatherCall() *types.GenerateResult {
	return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool_calls", Usage: *tsp8Usage,
		ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"city": "Paris"}, RawArguments: `{ "city": "Paris" }`}}}
}

func tsp8WeatherTool(exec func(city string) string) types.Tool {
	return types.Tool{Name: "weather", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}},
		Execute: func(_ context.Context, a map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return exec(a["city"].(string)), nil
		}}
}

// tsp8LastUser is TS lastUserText: the first text part of the last prompt
// message when it is a user message, "" (TS undefined) otherwise.
func tsp8LastUser(msgs []types.Message) string {
	last := msgs[len(msgs)-1]
	if last.Role != types.RoleUser || len(last.Content) == 0 {
		return ""
	}
	if tc, ok := last.Content[0].(types.TextContent); ok {
		return tc.Text
	}
	return ""
}

func tsp8GenSteer(t *testing.T, m *tsp8GenModel, opts GenerateTextOptions) (*GenerateTextResult, error) {
	t.Helper()
	opts.Model = m.model()
	if opts.Prompt == "" && opts.Messages == nil {
		opts.Prompt = "What is the weather in Paris?"
	}
	return GenerateText(context.Background(), opts)
}

func tsp8Outcome(t *testing.T, h *SteerHandle) SteeringOutcome { return waitOutcome(t, h) }

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should deliver a message sent during tool execution at the next step
func TestTSPortCore8_GenSteeringDuringToolExecution(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{tsp8WeatherCall, func() *types.GenerateResult { return tsp8Resp("It is sunny in Paris, Texas.") }}}
	res, err := tsp8GenSteer(t, m, GenerateTextOptions{Prompt: "What is the weather in Paris?", StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering,
		Tools: []types.Tool{tsp8WeatherTool(func(city string) string {
			h = steering.Steer("I meant Paris, Texas.", WithSteerID("steer-1"))
			return "sunny in " + city
		})}})
	if err != nil {
		t.Fatal(err)
	}
	want := SteeringOutcome{Delivered: true, ID: "steer-1", Message: tsp8UserText("I meant Paris, Texas."), StepNumber: 1}
	if o := tsp8Outcome(t, h); !reflect.DeepEqual(o, want) {
		t.Fatalf("outcome = %+v", o)
	}
	p := m.calls[1]
	if len(p) != 4 || p[1].Role != types.RoleAssistant || p[2].Role != types.RoleTool || p[3].Role != types.RoleUser || userText(p[3]) != "I meant Paris, Texas." {
		t.Fatalf("second prompt = %+v", p)
	}
	if tr, ok := p[2].Content[0].(types.ToolResultContent); !ok || tr.ToolCallID != "call-1" || tr.ToolName != "weather" || tr.Output == nil || tr.Output.Type != types.ToolResultOutputText || tr.Output.Value != "sunny in Paris" {
		t.Fatalf("tool message = %#v", p[2].Content[0])
	}
	if tc, ok := p[1].Content[0].(types.ToolCallContent); !ok || tc.ToolCallID != "call-1" || tc.ToolName != "weather" || !reflect.DeepEqual(tc.Arguments, map[string]interface{}{"city": "Paris"}) {
		t.Fatalf("assistant message = %#v", p[1].Content[0])
	}
	if res.Steps[0].ExperimentalSteeringMessages != nil || !reflect.DeepEqual(res.Steps[1].ExperimentalSteeringMessages, []types.Message{tsp8UserText("I meant Paris, Texas.")}) {
		t.Fatalf("step steering messages = %+v / %+v", res.Steps[0].ExperimentalSteeringMessages, res.Steps[1].ExperimentalSteeringMessages)
	}
	if res.Text != "It is sunny in Paris, Texas." {
		t.Fatalf("text = %q", res.Text)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should continue for another step when a message arrives during the final answer
func TestTSPortCore8_GenSteeringDuringFinalAnswer(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{
		func() *types.GenerateResult {
			h = steering.Steer("Also tell me about Tokyo.")
			return tsp8Resp("It is sunny in Paris.")
		},
		func() *types.GenerateResult { return tsp8Resp("Tokyo is rainy.") }}}
	res, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.calls) != 2 || tsp8LastUser(m.calls[1]) != "Also tell me about Tokyo." {
		t.Fatalf("calls = %d, last user = %q", len(m.calls), tsp8LastUser(m.calls[len(m.calls)-1]))
	}
	if o := tsp8Outcome(t, h); !o.Delivered || o.StepNumber != 1 {
		t.Fatalf("outcome = %+v", o)
	}
	if res.Text != "Tokyo is rainy." {
		t.Fatalf("text = %q", res.Text)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should deliver messages sent before the run in the first step
func TestTSPortCore8_GenSteeringBeforeRun(t *testing.T) {
	steering := NewSteering()
	h := steering.Steer("Answer in French.")
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{func() *types.GenerateResult { return tsp8Resp("Il fait beau.") }}}
	res, err := tsp8GenSteer(t, m, GenerateTextOptions{ExperimentalSteering: steering})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.calls) != 1 || tsp8LastUser(m.calls[0]) != "Answer in French." {
		t.Fatalf("calls = %d, last user = %q", len(m.calls), tsp8LastUser(m.calls[0]))
	}
	if o := tsp8Outcome(t, h); !o.Delivered || o.StepNumber != 0 {
		t.Fatalf("outcome = %+v", o)
	}
	if len(res.Steps[0].ExperimentalSteeringMessages) != 1 {
		t.Fatalf("step steering messages = %+v", res.Steps[0].ExperimentalSteeringMessages)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should add each message as its own user message in order
func TestTSPortCore8_GenSteeringEachMessageOwnUserMessage(t *testing.T) {
	steering := NewSteering()
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{
		func() *types.GenerateResult {
			steering.Steer("first")
			steering.Steer("second")
			return tsp8Resp("done")
		},
		func() *types.GenerateResult { return tsp8Resp("done again") }}}
	if _, err := tsp8GenSteer(t, m, GenerateTextOptions{Prompt: "hello", StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering}); err != nil {
		t.Fatal(err)
	}
	p := m.calls[1]
	got := p[len(p)-2:]
	if !reflect.DeepEqual(got, []types.Message{tsp8UserText("first"), tsp8UserText("second")}) {
		t.Fatalf("last two prompt messages = %#v", got)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should not deliver messages when the default stop condition ends the run
func TestTSPortCore8_GenSteeringDefaultStopCondition(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{
		func() *types.GenerateResult {
			h = steering.Steer("Also tell me about Tokyo.", WithSteerID("steer-1"))
			return tsp8Resp("It is sunny in Paris.")
		}}}
	if _, err := tsp8GenSteer(t, m, GenerateTextOptions{ExperimentalSteering: steering}); err != nil {
		t.Fatal(err)
	}
	want := SteeringOutcome{ID: "steer-1", Message: tsp8UserText("Also tell me about Tokyo."), Reason: SteeringStopCondition}
	if len(m.calls) != 1 || !reflect.DeepEqual(tsp8Outcome(t, h), want) {
		t.Fatalf("calls = %d, outcome = %+v", len(m.calls), tsp8Outcome(t, h))
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should not deliver messages when a stop condition ends a tool loop
func TestTSPortCore8_GenSteeringStopConditionEndsToolLoop(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{tsp8WeatherCall}}
	_, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(1)}, ExperimentalSteering: steering,
		Tools: []types.Tool{tsp8WeatherTool(func(string) string { h = steering.Steer("I meant Paris, Texas."); return "sunny" })}})
	if err != nil {
		t.Fatal(err)
	}
	if o := tsp8Outcome(t, h); len(m.calls) != 1 || o.Delivered || o.Reason != SteeringStopCondition {
		t.Fatalf("calls = %d, outcome = %+v", len(m.calls), o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should not deliver messages while a tool approval is pending
func TestTSPortCore8_GenSteeringToolApprovalPending(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{func() *types.GenerateResult { h = steering.Steer("Hurry up."); return tsp8WeatherCall() }}}
	tool := tsp8WeatherTool(func(string) string { return "sunny" })
	tool.ToolApproval = true
	res, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering, Tools: []types.Tool{tool}})
	if err != nil {
		t.Fatal(err)
	}
	last := res.Steps[len(res.Steps)-1].Content
	if _, ok := last[len(last)-1].(types.ToolApprovalRequestContent); !ok || len(m.calls) != 1 {
		t.Fatalf("last content = %#v, calls = %d", last[len(last)-1], len(m.calls))
	}
	if o := tsp8Outcome(t, h); o.Delivered || o.Reason != SteeringWaitingForToolResults {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should not deliver messages when the run is aborted
func TestTSPortCore8_GenSteeringAborted(t *testing.T) {
	steering := NewSteering()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var h *SteerHandle
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{tsp8WeatherCall}}
	_, err := GenerateText(ctx, GenerateTextOptions{Model: m.model(), Prompt: "What is the weather in Paris?", StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering,
		Tools: []types.Tool{tsp8WeatherTool(func(string) string { h = steering.Steer("I meant Paris, Texas."); cancel(); return "sunny" })}})
	if err == nil {
		t.Fatal("GenerateText succeeded after the abort")
	}
	if len(m.calls) != 1 {
		t.Fatalf("calls = %d", len(m.calls))
	}
	if o := tsp8Outcome(t, h); o.Delivered || o.Reason != SteeringAborted {
		t.Fatalf("outcome = %+v", o)
	}
	if o := tsp8Outcome(t, steering.Steer("after the abort")); o.Delivered || o.Reason != SteeringAborted {
		t.Fatalf("steer after abort = %+v", o)
	}
	if o := tsp8Outcome(t, steering.Queue("queued after the abort")); o.Delivered || o.Reason != SteeringAborted {
		t.Fatalf("queue after abort = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should not deliver messages when the run fails
func TestTSPortCore8_GenSteeringRunFails(t *testing.T) {
	steering := NewSteering()
	h := steering.Steer("hello")
	zero := 0
	boom := errors.New("provider failure")
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) { return nil, boom }}
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "What is the weather in Paris?", MaxRetries: &zero, ExperimentalSteering: steering})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	// The message was in the failed call's prompt: delivered at step 0.
	if o := tsp8Outcome(t, h); !o.Delivered || o.StepNumber != 0 {
		t.Fatalf("outcome = %+v", o)
	}
	if o := tsp8Outcome(t, steering.Steer("after the failure")); o.Delivered || o.Reason != SteeringError {
		t.Fatalf("after the failure = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should not deliver messages sent after the run finished
func TestTSPortCore8_GenSteeringSentAfterRunFinished(t *testing.T) {
	steering := NewSteering()
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{func() *types.GenerateResult { return tsp8Resp("done") }}}
	if _, err := tsp8GenSteer(t, m, GenerateTextOptions{Prompt: "hello", ExperimentalSteering: steering}); err != nil {
		t.Fatal(err)
	}
	if o := tsp8Outcome(t, steering.Steer("too late")); o.Delivered || o.Reason != SteeringFinished {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should pass steering messages to prepareStep and keep them out of response messages
func TestTSPortCore8_GenSteeringPrepareStepAndResponseMessages(t *testing.T) {
	steering := NewSteering()
	var lasts []types.Message
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{
		func() *types.GenerateResult {
			steering.Steer("Also tell me about Tokyo.")
			return tsp8Resp("It is sunny in Paris.")
		},
		func() *types.GenerateResult { return tsp8Resp("Tokyo is rainy.") }}}
	res, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering,
		PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
			lasts = append(lasts, o.Messages[len(o.Messages)-1])
			return PrepareStepOptions{}
		}})
	if err != nil {
		t.Fatal(err)
	}
	if len(lasts) < 2 || !reflect.DeepEqual(lasts[1], tsp8UserText("Also tell me about Tokyo.")) {
		t.Fatalf("prepareStep last messages = %#v", lasts)
	}
	var roles []types.MessageRole
	for _, msg := range res.ResponseMessages {
		roles = append(roles, msg.Role)
	}
	if !reflect.DeepEqual(roles, []types.MessageRole{types.RoleAssistant, types.RoleAssistant}) {
		t.Fatalf("response message roles = %v", roles)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should pass steering messages to prepareStep so rebuilt messages keep them in later steps
func TestTSPortCore8_GenSteeringPrepareStepRebuiltKeepsMessages(t *testing.T) {
	steering := NewSteering()
	var seen [][]types.Message
	steered := false
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{tsp8WeatherCall, tsp8WeatherCall, func() *types.GenerateResult { return tsp8Resp("It is sunny in Paris, Texas.") }}}
	_, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering,
		Tools: []types.Tool{tsp8WeatherTool(func(string) string {
			if !steered {
				steered = true
				steering.Steer("I meant Paris, Texas.")
			}
			return "sunny"
		})},
		PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
			seen = append(seen, o.ExperimentalSteeringMessages)
			msgs := append([]types.Message(nil), o.InitialMessages...)
			for _, s := range o.Steps {
				msgs = append(msgs, s.ExperimentalSteeringMessages...)
				msgs = append(msgs, s.Response.Messages...)
			}
			msgs = append(msgs, o.ExperimentalSteeringMessages...)
			return PrepareStepOptions{Messages: msgs}
		}})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 3 || seen[0] != nil || seen[2] != nil || !reflect.DeepEqual(seen[1], []types.Message{tsp8UserText("I meant Paris, Texas.")}) {
		t.Fatalf("prepareStep steering messages = %#v", seen)
	}
	for _, call := range []int{1, 2} {
		found := false
		for _, msg := range m.calls[call] {
			if msg.Role == types.RoleUser && len(msg.Content) > 0 {
				for _, p := range msg.Content {
					if tc, ok := p.(types.TextContent); ok && tc.Text == "I meant Paris, Texas." {
						found = true
					}
				}
			}
		}
		if !found {
			t.Fatalf("call %d prompt lacks the steering message: %+v", call, m.calls[call])
		}
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should not continue for a steering message after a step that finished with an error
func TestTSPortCore8_GenSteeringNoContinueAfterErrorFinish(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{
		func() *types.GenerateResult {
			h = steering.Steer("Also tell me about Tokyo.")
			r := tsp8Resp("It is")
			r.FinishReason, r.RawFinishReason = types.FinishReasonError, "error"
			return r
		},
		func() *types.GenerateResult { return tsp8Resp("Tokyo is rainy.") }}}
	res, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.calls) != 1 || res.FinishReason != types.FinishReasonError {
		t.Fatalf("calls = %d, finish = %q", len(m.calls), res.FinishReason)
	}
	if o := tsp8Outcome(t, h); o.Delivered || o.Reason != SteeringError {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should not deliver messages when the prompt is invalid
func TestTSPortCore8_GenSteeringInvalidPrompt(t *testing.T) {
	steering := NewSteering()
	h := steering.Steer("hello")
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{func() *types.GenerateResult { return tsp8Resp("unused") }}}
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: m.model(), Messages: []types.Message{}, ExperimentalSteering: steering})
	if err == nil {
		t.Fatal("GenerateText accepted an empty messages list")
	}
	if o := tsp8Outcome(t, h); o.Delivered || o.Reason != SteeringError {
		t.Fatalf("outcome = %+v", o)
	}
	if o := tsp8Outcome(t, steering.Steer("after the failure")); o.Delivered || o.Reason != SteeringError {
		t.Fatalf("after the failure = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should not deliver messages that prepareStep removes
func TestTSPortCore8_GenSteeringPrepareStepRemoves(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{tsp8WeatherCall, func() *types.GenerateResult { return tsp8Resp("It is sunny in Paris.") }}}
	res, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering,
		Tools: []types.Tool{tsp8WeatherTool(func(string) string { h = steering.Steer("I meant Paris, Texas."); return "sunny" })},
		PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
			return PrepareStepOptions{Messages: append(append([]types.Message(nil), o.InitialMessages...), o.ResponseMessages...)}
		}})
	if err != nil {
		t.Fatal(err)
	}
	if o := tsp8Outcome(t, h); o.Delivered || o.Reason != SteeringRemovedByPrepareStep {
		t.Fatalf("outcome = %+v", o)
	}
	if res.Steps[1].ExperimentalSteeringMessages != nil || tsp8LastUser(m.calls[1]) != "" {
		t.Fatalf("step 1 steering messages = %+v, last user = %q", res.Steps[1].ExperimentalSteeringMessages, tsp8LastUser(m.calls[1]))
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > queue > should wait until the current task is done to deliver a queued message
func TestTSPortCore8_GenQueueWaitsForTaskDone(t *testing.T) {
	steering := NewSteering()
	var h *SteerHandle
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{tsp8WeatherCall,
		func() *types.GenerateResult { return tsp8Resp("It is sunny in Paris.") },
		func() *types.GenerateResult { return tsp8Resp("The readme is updated.") }}}
	res, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering,
		Tools: []types.Tool{tsp8WeatherTool(func(string) string { h = steering.Queue("Then update the readme."); return "sunny" })}})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.calls) != 3 || tsp8LastUser(m.calls[1]) != "" || tsp8LastUser(m.calls[2]) != "Then update the readme." {
		t.Fatalf("calls = %d", len(m.calls))
	}
	if o := tsp8Outcome(t, h); !o.Delivered || o.StepNumber != 2 {
		t.Fatalf("outcome = %+v", o)
	}
	if res.Text != "The readme is updated." {
		t.Fatalf("text = %q", res.Text)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > queue > should deliver one queued message per task in order
func TestTSPortCore8_GenQueueOnePerTaskInOrder(t *testing.T) {
	steering := NewSteering()
	first := steering.Queue("Then update the readme.")
	second := steering.Queue("Then add a changelog entry.")
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{
		func() *types.GenerateResult { return tsp8Resp("It is sunny in Paris.") },
		func() *types.GenerateResult { return tsp8Resp("The readme is updated.") },
		func() *types.GenerateResult { return tsp8Resp("The changelog is updated.") }}}
	if _, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range m.calls {
		got = append(got, tsp8LastUser(c))
	}
	if !reflect.DeepEqual(got, []string{"What is the weather in Paris?", "Then update the readme.", "Then add a changelog entry."}) {
		t.Fatalf("last user texts = %q", got)
	}
	if o := tsp8Outcome(t, first); !o.Delivered || o.StepNumber != 1 {
		t.Fatalf("first = %+v", o)
	}
	if o := tsp8Outcome(t, second); !o.Delivered || o.StepNumber != 2 {
		t.Fatalf("second = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > queue > should deliver steering messages before queued messages
func TestTSPortCore8_GenQueueSteeringBeforeQueued(t *testing.T) {
	steering := NewSteering()
	queued := steering.Queue("Then update the readme.")
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{
		func() *types.GenerateResult { steering.Steer("Use Celsius."); return tsp8Resp("It is sunny in Paris.") },
		func() *types.GenerateResult { return tsp8Resp("It is 20 degrees.") },
		func() *types.GenerateResult { return tsp8Resp("The readme is updated.") }}}
	if _, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range m.calls {
		got = append(got, tsp8LastUser(c))
	}
	if !reflect.DeepEqual(got, []string{"What is the weather in Paris?", "Use Celsius.", "Then update the readme."}) {
		t.Fatalf("last user texts = %q", got)
	}
	if o := tsp8Outcome(t, queued); !o.Delivered || o.StepNumber != 2 {
		t.Fatalf("queued = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > queue > should not deliver a queued message when a stop condition ends the run
func TestTSPortCore8_GenQueueStopConditionEndsRun(t *testing.T) {
	steering := NewSteering()
	h := steering.Queue("Then update the readme.", WithSteerID("queued-1"))
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{func() *types.GenerateResult { return tsp8Resp("It is sunny in Paris.") }}}
	if _, err := tsp8GenSteer(t, m, GenerateTextOptions{ExperimentalSteering: steering}); err != nil {
		t.Fatal(err)
	}
	want := SteeringOutcome{ID: "queued-1", Message: tsp8UserText("Then update the readme."), Reason: SteeringStopCondition}
	if o := tsp8Outcome(t, h); len(m.calls) != 1 || !reflect.DeepEqual(o, want) {
		t.Fatalf("calls = %d, outcome = %+v", len(m.calls), o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > queue > should not deliver a queued message when the response finished with %s
func TestTSPortCore8_GenQueueNotDeliveredWhenResponseCutOff(t *testing.T) {
	for _, reason := range []types.FinishReason{types.FinishReasonLength, types.FinishReasonContentFilter} {
		t.Run(string(reason), func(t *testing.T) {
			steering := NewSteering()
			h := steering.Queue("Then update the readme.")
			m := &tsp8GenModel{responses: []func() *types.GenerateResult{func() *types.GenerateResult {
				r := tsp8Resp("It is sunny")
				r.FinishReason, r.RawFinishReason = reason, string(reason)
				return r
			}}}
			if _, err := tsp8GenSteer(t, m, GenerateTextOptions{StopWhen: []StopCondition{IsStepCount(5)}, ExperimentalSteering: steering}); err != nil {
				t.Fatal(err)
			}
			if o := tsp8Outcome(t, h); len(m.calls) != 1 || o.Delivered || o.Reason != SteeringFinished {
				t.Fatalf("calls = %d, outcome = %+v", len(m.calls), o)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > queue > should not deliver a queued message after the run finished
func TestTSPortCore8_GenQueueAfterRunFinished(t *testing.T) {
	steering := NewSteering()
	m := &tsp8GenModel{responses: []func() *types.GenerateResult{func() *types.GenerateResult { return tsp8Resp("It is sunny in Paris.") }}}
	if _, err := tsp8GenSteer(t, m, GenerateTextOptions{ExperimentalSteering: steering}); err != nil {
		t.Fatal(err)
	}
	if o := tsp8Outcome(t, steering.Queue("Then update the readme.", WithSteerID("late"))); o.Delivered || o.Reason != SteeringFinished || o.ID != "late" {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/generate-text-steering.test.ts :: generateText experimental_steering > should throw when the steering object is used by two runs at once
func TestTSPortCore8_GenSteeringTwoRunsAtOnce(t *testing.T) {
	steering := NewSteering()
	started, release := make(chan struct{}), make(chan struct{})
	m1 := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		close(started)
		<-release
		return tsp8Resp("first"), nil
	}}
	done := make(chan error, 1)
	go func() {
		_, err := GenerateText(context.Background(), GenerateTextOptions{Model: m1, Prompt: "hello", ExperimentalSteering: steering})
		done <- err
	}()
	<-started
	m2 := &tsp8GenModel{responses: []func() *types.GenerateResult{func() *types.GenerateResult { return tsp8Resp("second") }}}
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: m2.model(), Prompt: "hello", ExperimentalSteering: steering})
	want := "Invalid argument for parameter ExperimentalSteering: The steering object was already used by a generation. Create a new one with NewSteering() for each call."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
