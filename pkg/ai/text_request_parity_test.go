package ai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestGenerateText_RequestRetention(t *testing.T) {
	model := r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
		result := r87cgenResult(r87cgenText("Hello, world!"))
		result.RawRequest = "test body"
		return result, nil
	})
	cases := []struct {
		name         string
		include      *IncludeOptions
		wantMessages []types.Message
	}{
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.request > should include request body when retention.requestBody is true
		{name: "body", include: &IncludeOptions{RequestBody: true}},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.request > should include request messages when retention.requestMessages is true
		{name: "body and messages", include: &IncludeOptions{RequestBody: true, RequestMessages: true}, wantMessages: r71streamUserMessages("prompt")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "prompt", Include: tc.include})
			if err != nil {
				t.Fatal(err)
			}
			want := types.StepRequest{Body: "test body", Messages: tc.wantMessages}
			if !reflect.DeepEqual(result.Request, want) {
				t.Errorf("request = %#v, want %#v", result.Request, want)
			}
			if !reflect.DeepEqual(result.Steps[0].Request.Messages, tc.wantMessages) {
				t.Errorf("step request messages = %#v, want %#v", result.Steps[0].Request.Messages, tc.wantMessages)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.request > should contain messages from after prepareStep
func TestGenerateText_RequestMessagesAfterPrepareStep(t *testing.T) {
	prepared := r71streamUserMessages("prepared prompt")
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenResult(r87cgenText("Hello, world!")), nil
		}),
		Prompt:  "prompt",
		Include: &IncludeOptions{RequestMessages: true},
		PrepareStep: func(_ context.Context, step PrepareStepOptions) PrepareStepOptions {
			step.Messages = prepared
			return step
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Request.Messages, prepared) {
		t.Errorf("request messages = %#v, want %#v", result.Request.Messages, prepared)
	}
	if !reflect.DeepEqual(result.Steps[0].Request.Messages, prepared) {
		t.Errorf("step request messages = %#v, want %#v", result.Steps[0].Request.Messages, prepared)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.request > should carry messages from prepareStep forward to the next step
func TestGenerateText_RequestMessagesCarriedForward(t *testing.T) {
	prepared := r71streamUserMessages("prepared prompt")
	var prepareMessages [][]types.Message
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r72genSeqModel(t,
			r87cgenToolCalls(types.ToolCallContent{ToolCallID: "call-1", ToolName: "tool1", Input: `{ "value": "test" }`}),
			r87cgenResult(r87cgenText("Done."))),
		Prompt:   "prompt",
		Tools:    []types.Tool{r71streamTool1(true, nil, nil)},
		StopWhen: []StopCondition{IsStepCount(3)},
		Include:  &IncludeOptions{RequestMessages: true},
		PrepareStep: func(_ context.Context, step PrepareStepOptions) PrepareStepOptions {
			prepareMessages = append(prepareMessages, append([]types.Message(nil), step.Messages...))
			if step.StepNumber == 0 {
				step.Messages = prepared
			}
			return step
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Steps) != 2 || len(prepareMessages) != 2 {
		t.Fatalf("steps = %d, PrepareStep calls = %d", len(result.Steps), len(prepareMessages))
	}
	want := append(append([]types.Message(nil), prepared...), result.Steps[0].Response.Messages...)
	if !reflect.DeepEqual(prepareMessages[1], want) {
		t.Errorf("second PrepareStep messages = %#v, want %#v", prepareMessages[1], want)
	}
	if !reflect.DeepEqual(result.Steps[1].Request.Messages, want) {
		t.Errorf("second step request messages = %#v, want %#v", result.Steps[1].Request.Messages, want)
	}
}

func TestStreamText_RequestRetention(t *testing.T) {
	cases := []struct {
		name    string
		include *IncludeOptions
		want    types.StepRequest
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.request > should exclude request body and request messages by default
		{name: "default"},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.request > should include request body when retention.requestBody is true
		{name: "body", include: &IncludeOptions{RequestBody: true}, want: types.StepRequest{Body: "test body"}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.request > should include request messages when retention.requestMessages is true
		{
			name:    "body and messages",
			include: &IncludeOptions{RequestBody: true, RequestMessages: true},
			want:    types.StepRequest{Body: "test body", Messages: r71streamUserMessages("test-input")},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := r71streamRun(t, StreamTextOptions{Model: r87cstreamBodyModel(), Prompt: "test-input", Include: tc.include})
			if got := result.Request(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("request = %#v, want %#v", got, tc.want)
			}
			if got := result.Steps()[0].Request.Messages; !reflect.DeepEqual(got, tc.want.Messages) {
				t.Errorf("step request messages = %#v, want %#v", got, tc.want.Messages)
			}
		})
	}
}
