package ai

import (
	"context"
	"reflect"
	"sync"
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

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.request > should carry messages from prepareStep forward to the next step
func TestGenerateText_PreparedRequestMessagesContinuation(t *testing.T) {
	prepared := r71streamUserMessages("prepared prompt")
	var prepareMessages [][]types.Message
	first := r87cgenToolCalls(types.ToolCallContent{ToolCallID: "call-1", ToolName: "tool1", Input: `{ "value": "test" }`})
	first.Warnings = []types.Warning{}
	second := r87cgenResult(r87cgenText("Done."))
	second.Warnings = []types.Warning{}
	tool := r72genValueTool("tool1")
	tool.Parameters = r87cstreambZodValueSchema
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    r72genSeqModel(t, first, second),
		Prompt:   "prompt",
		Tools:    []types.Tool{tool},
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

func TestGenerateText_RequestIncludePrecedence(t *testing.T) {
	model := r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
		result := r87cgenResult(r87cgenText("Hello, world!"))
		result.RawRequest = "test body"
		result.Warnings = []types.Warning{}
		return result, nil
	})
	cases := []struct {
		name                  string
		include, experimental *IncludeOptions
		want                  types.StepRequest
	}{
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.request > should accept deprecated experimental_include as an alias for include
		{name: "experimental alias", experimental: &IncludeOptions{RequestBody: true}, want: types.StepRequest{Body: "test body"}},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.request > should prefer include over deprecated experimental_include
		{name: "include wins", include: &IncludeOptions{RequestBody: false}, experimental: &IncludeOptions{RequestBody: true}},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.request > should exclude request body and request messages by default
		{name: "default"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := GenerateText(context.Background(), GenerateTextOptions{
				Model: model, Prompt: "prompt", Include: tc.include, ExperimentalInclude: tc.experimental,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(result.Request, tc.want) {
				t.Errorf("request = %#v, want %#v", result.Request, tc.want)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.request > should resolve with messages from after prepareStep
func TestStreamText_RequestMessagesAfterPrepareStep(t *testing.T) {
	prepared := r71streamUserMessages("prepared prompt")
	chunks := append([]provider.StreamChunk{r87cstreamMeta("id-0")}, r87cstreambObjectStep("Hello")...)
	result := r71streamRun(t, StreamTextOptions{
		Model:   r71streamModel(nil, chunks),
		Prompt:  "test-input",
		Include: &IncludeOptions{RequestMessages: true},
		PrepareStep: func(_ context.Context, step PrepareStepOptions) PrepareStepOptions {
			step.Messages = prepared
			return step
		},
	})
	if got := result.Request().Messages; !reflect.DeepEqual(got, prepared) {
		t.Errorf("request messages = %#v, want %#v", got, prepared)
	}
	if got := result.Steps()[0].Request.Messages; !reflect.DeepEqual(got, prepared) {
		t.Errorf("first step request messages = %#v, want %#v", got, prepared)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.request > should carry messages from prepareStep forward to the next step
func TestStreamText_PreparedRequestMessagesContinuation(t *testing.T) {
	prepared := r71streamUserMessages("prepared prompt")
	var mu sync.Mutex
	var prepareMessages [][]types.Message
	first := []provider.StreamChunk{
		{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}},
		r87cstreambCall("call-1", "tool1", `{ "value": "test" }`),
		r87cstreambFinish(types.FinishReasonToolCalls, ""),
	}
	second := append(
		[]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}}},
		r87cstreambObjectStep("Done.")...,
	)
	tool := r72genValueTool("tool1")
	tool.Parameters = r87cstreambZodValueSchema
	result := r71streamRun(t, StreamTextOptions{
		Model:    r71streamModel(nil, first, second),
		Prompt:   "prompt",
		Tools:    []types.Tool{tool},
		StopWhen: []StopCondition{IsStepCount(3)},
		Include:  &IncludeOptions{RequestMessages: true},
		PrepareStep: func(_ context.Context, step PrepareStepOptions) PrepareStepOptions {
			mu.Lock()
			prepareMessages = append(prepareMessages, append([]types.Message(nil), step.Messages...))
			mu.Unlock()
			if step.StepNumber == 0 {
				step.Messages = prepared
			}
			return step
		},
	})
	steps := result.Steps()
	mu.Lock()
	defer mu.Unlock()
	if len(steps) != 2 || len(prepareMessages) != 2 {
		t.Fatalf("steps = %d, PrepareStep calls = %d", len(steps), len(prepareMessages))
	}
	want := append(append([]types.Message(nil), prepared...), steps[0].Response.Messages...)
	if !reflect.DeepEqual(prepareMessages[1], want) {
		t.Errorf("second PrepareStep messages = %#v, want %#v", prepareMessages[1], want)
	}
	if !reflect.DeepEqual(steps[1].Request.Messages, want) {
		t.Errorf("second step request messages = %#v, want %#v", steps[1].Request.Messages, want)
	}
}
