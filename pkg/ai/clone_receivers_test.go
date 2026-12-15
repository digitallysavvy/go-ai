package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Messages the SDK hands to caller code (PrepareStep, step and finish events,
// stop conditions, the result) are the caller's to change. Changing one must
// change neither the SDK's own state (what the model is sent in the next step,
// what the result and the other events hold) nor the messages the caller passed
// in. Each case scribbles every nested kind of the messages one receiver gets
// (cloneModelMessageKinds) and compares the whole run with a control run that
// scribbles nothing.

type receiverRun struct {
	input   string   // JSON of the caller's messages after the call
	prompts []string // JSON of the messages of each model call
	result  string   // JSON of ResponseMessages, Response.Messages and each step's messages
}

func receiverMessagesJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func scribbleAll(msgs []types.Message) {
	for _, kind := range cloneModelMessageKinds {
		cloneModelMessageScribble(reflect.ValueOf(msgs), kind.set, map[uintptr]bool{})
	}
}

func receiverScenario(t *testing.T, scribbleAt string) receiverRun {
	t.Helper()
	in := cloneModelMessageFixture()
	in = in[:1] // the user message; the tool exchange is produced by the model below
	var run receiverRun
	calls := 0
	model := &testutil.MockLanguageModel{ToolSupport: true, DoGenerateFunc: func(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		calls++
		run.prompts = append(run.prompts, receiverMessagesJSON(t, o.Prompt.Messages))
		if calls == 1 {
			return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{
				{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"nested": map[string]interface{}{"k": "v"}, "list": []interface{}{"x"}}},
			}}, nil
		}
		return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
	}}
	tool := types.Tool{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"r": map[string]interface{}{"k": "result"}}, nil
		}}
	at := func(name string, msgs []types.Message) {
		if name == scribbleAt {
			scribbleAll(msgs)
		}
	}
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: model, Messages: in, Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(3)},
		PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
			at("PrepareStep.Messages", o.Messages)
			at("PrepareStep.InitialMessages", o.InitialMessages)
			at("PrepareStep.ResponseMessages", o.ResponseMessages)
			return PrepareStepOptions{}
		},
		OnStepStart: func(_ context.Context, e OnStepStartEvent) { at("OnStepStart.Messages", e.Messages) },
		OnStepEndEvent: func(_ context.Context, e OnStepFinishEvent) {
			at("OnStepFinish.Response.Messages", e.Response.Messages)
		},
		OnEndEvent: func(_ context.Context, e OnFinishEvent) {
			at("OnFinish.ResponseMessages", e.ResponseMessages)
			at("OnFinish.FinalStep.Response.Messages", e.FinalStep.Response.Messages)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	switch scribbleAt {
	case "result.ResponseMessages":
		scribbleAll(res.ResponseMessages)
	case "result.Response.Messages":
		scribbleAll(res.Response.Messages)
	case "result.Steps[0].Response.Messages":
		scribbleAll(res.Steps[0].Response.Messages)
	}
	run.input = receiverMessagesJSON(t, in)
	if scribbleAt == "" || len(scribbleAt) < 7 || scribbleAt[:7] != "result." {
		run.result = receiverMessagesJSON(t, []interface{}{res.ResponseMessages, res.Response.Messages, res.Steps[0].Response.Messages, res.Steps[1].Response.Messages})
	}
	return run
}

func TestMessagesHandedToCallerCodeAreIndependent(t *testing.T) {
	control := receiverScenario(t, "")
	if len(control.prompts) != 2 {
		t.Fatalf("control run made %d model calls, want 2", len(control.prompts))
	}
	for _, at := range []string{
		"PrepareStep.Messages", "PrepareStep.InitialMessages", "PrepareStep.ResponseMessages",
		"OnStepStart.Messages", "OnStepFinish.Response.Messages",
		"OnFinish.ResponseMessages", "OnFinish.FinalStep.Response.Messages",
	} {
		t.Run(at, func(t *testing.T) {
			got := receiverScenario(t, at)
			if got.input != control.input {
				t.Errorf("the caller's messages changed:\n got %s\nwant %s", got.input, control.input)
			}
			for i := range control.prompts {
				if i < len(got.prompts) && got.prompts[i] != control.prompts[i] {
					t.Errorf("model call %d was sent changed messages:\n got %s\nwant %s", i+1, got.prompts[i], control.prompts[i])
				}
			}
			if got.result != control.result {
				t.Errorf("the result holds changed messages:\n got %s\nwant %s", got.result, control.result)
			}
		})
	}
	// After the call returns: changing one holder of messages in the result
	// changes no other holder and not the caller's messages.
	for _, at := range []string{"result.ResponseMessages", "result.Response.Messages", "result.Steps[0].Response.Messages"} {
		t.Run(at, func(t *testing.T) {
			in := cloneModelMessageFixture()[:1]
			res := receiverScenarioResult(t, in)
			holders := func() string {
				return receiverMessagesJSON(t, []interface{}{res.ResponseMessages, res.Response.Messages, res.Steps[0].Response.Messages, res.Steps[1].Response.Messages})
			}
			before, inBefore := holders(), receiverMessagesJSON(t, in)
			var scribbled []types.Message
			switch at {
			case "result.ResponseMessages":
				scribbled = res.ResponseMessages
			case "result.Response.Messages":
				scribbled = res.Response.Messages
			default:
				scribbled = res.Steps[0].Response.Messages
			}
			snapshot := receiverMessagesJSON(t, scribbled)
			scribbleAll(scribbled)
			if receiverMessagesJSON(t, scribbled) == snapshot {
				t.Fatal("scribbling changed nothing: the test does not reach any nested value")
			}
			// every other holder is unchanged: compare each with the same
			// holder of a fresh run
			fresh := receiverScenarioResult(t, cloneModelMessageFixture()[:1])
			others := map[string]string{
				"ResponseMessages":           receiverMessagesJSON(t, fresh.ResponseMessages),
				"Response.Messages":          receiverMessagesJSON(t, fresh.Response.Messages),
				"Steps[0].Response.Messages": receiverMessagesJSON(t, fresh.Steps[0].Response.Messages),
				"Steps[1].Response.Messages": receiverMessagesJSON(t, fresh.Steps[1].Response.Messages),
			}
			now := map[string]string{
				"ResponseMessages":           receiverMessagesJSON(t, res.ResponseMessages),
				"Response.Messages":          receiverMessagesJSON(t, res.Response.Messages),
				"Steps[0].Response.Messages": receiverMessagesJSON(t, res.Steps[0].Response.Messages),
				"Steps[1].Response.Messages": receiverMessagesJSON(t, res.Steps[1].Response.Messages),
			}
			for name, want := range others {
				if "result."+name == at {
					continue
				}
				if now[name] != want {
					t.Errorf("changing %s changed %s:\n got %s\nwant %s", at, name, now[name], want)
				}
			}
			if receiverMessagesJSON(t, in) != inBefore {
				t.Errorf("changing %s changed the caller's messages", at)
			}
			_ = before
			_ = holders
		})
	}
}

func receiverScenarioResult(t *testing.T, in []types.Message) *GenerateTextResult {
	t.Helper()
	calls := 0
	model := &testutil.MockLanguageModel{ToolSupport: true, DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		calls++
		if calls == 1 {
			return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{
				{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"nested": map[string]interface{}{"k": "v"}, "list": []interface{}{"x"}}},
			}}, nil
		}
		return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
	}}
	tool := types.Tool{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"r": map[string]interface{}{"k": "result"}}, nil
		}}
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: in, Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(3)}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// The same for StreamText: what PrepareStep and OnStepStart receive is the
// caller's to change; the next model call and the final messages are those of
// a run that changed nothing.
func TestStreamTextMessagesHandedToCallerCodeAreIndependent(t *testing.T) {
	run := func(t *testing.T, scribbleAt string) (prompts []string, final string, input string) {
		in := cloneModelMessageFixture()[:1]
		calls := 0
		model := &testutil.MockLanguageModel{ToolSupport: true, DoStreamFunc: func(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
			calls++
			prompts = append(prompts, receiverMessagesJSON(t, o.Prompt.Messages))
			if calls == 1 {
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"nested": map[string]interface{}{"k": "v"}, "list": []interface{}{"x"}}}},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
				}), nil
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "done"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		}}
		tool := types.Tool{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return map[string]interface{}{"r": map[string]interface{}{"k": "result"}}, nil
			}}
		at := func(name string, msgs []types.Message) {
			if name == scribbleAt {
				scribbleAll(msgs)
			}
		}
		res, err := StreamText(context.Background(), StreamTextOptions{
			Model: model, Messages: in, Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(3)},
			PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
				at("PrepareStep.Messages", o.Messages)
				at("PrepareStep.InitialMessages", o.InitialMessages)
				at("PrepareStep.ResponseMessages", o.ResponseMessages)
				return PrepareStepOptions{}
			},
			OnStepStart: func(_ context.Context, e OnStepStartEvent) { at("OnStepStart.Messages", e.Messages) },
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Text()
		steps := res.Steps()
		final = receiverMessagesJSON(t, []interface{}{steps[0].Response.Messages, steps[1].Response.Messages})
		return prompts, final, receiverMessagesJSON(t, in)
	}
	controlPrompts, controlFinal, controlInput := run(t, "")
	if len(controlPrompts) != 2 {
		t.Fatalf("control run made %d model calls, want 2", len(controlPrompts))
	}
	for _, at := range []string{"PrepareStep.Messages", "PrepareStep.InitialMessages", "PrepareStep.ResponseMessages", "OnStepStart.Messages"} {
		t.Run(at, func(t *testing.T) {
			prompts, final, input := run(t, at)
			if input != controlInput {
				t.Errorf("the caller's messages changed:\n got %s\nwant %s", input, controlInput)
			}
			for i := range controlPrompts {
				if i < len(prompts) && prompts[i] != controlPrompts[i] {
					t.Errorf("model call %d was sent changed messages:\n got %s\nwant %s", i+1, prompts[i], controlPrompts[i])
				}
			}
			if final != controlFinal {
				t.Errorf("the steps hold changed messages:\n got %s\nwant %s", final, controlFinal)
			}
		})
	}
}
