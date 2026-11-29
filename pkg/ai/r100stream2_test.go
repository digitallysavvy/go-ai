package ai

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS standardizePrompt rejects a system-role message in `messages` unless
// allowSystemInMessages is set, before any step runs. a5c83bcf8 lets a
// PrepareStep system message into later steps; these cases prove a
// caller-supplied system message still fails on every path, with no model call
// and no tool execution.
func TestR100stream2CallerSystemMessageStillRejected(t *testing.T) {
	system := types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "caller system"}}}
	user := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}
	approvalCall := types.ToolCall{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"city": "Paris"}}
	resume := []types.Message{
		system, user,
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "weather", Input: `{"city":"Paris"}`},
			types.ToolApprovalRequestContent{ApprovalID: "ap-1", ToolCallID: "call-1", ToolCall: approvalCall},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "ap-1", Approved: true}}},
	}
	prepareSystem := func(ctx context.Context, o PrepareStepOptions) PrepareStepOptions {
		return integPort2SystemPrepareStep(ctx, o)
	}
	cases := []struct {
		name     string
		messages []types.Message
		prepare  func(context.Context, PrepareStepOptions) PrepareStepOptions
	}{
		{"no PrepareStep", []types.Message{system, user}, nil},
		{"PrepareStep returning nothing", []types.Message{system, user},
			func(context.Context, PrepareStepOptions) PrepareStepOptions { return PrepareStepOptions{} }},
		{"PrepareStep adding its own system message", []types.Message{system, user}, prepareSystem},
		{"multi-step PrepareStep on later steps", []types.Message{system, user},
			func(ctx context.Context, o PrepareStepOptions) PrepareStepOptions {
				if o.StepNumber == 0 {
					return PrepareStepOptions{}
				}
				return prepareSystem(ctx, o)
			}},
		{"system message later in the list", []types.Message{user, system}, nil},
		{"approval resume", resume, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var executed, modelCalls atomic.Int32
			model := &testutil.MockLanguageModel{
				ProviderName: "p", ModelName: "m", ToolSupport: true,
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					n := modelCalls.Add(1)
					if n == 1 && tc.name != "approval resume" {
						return testutil.NewMockTextStream(port2streamWeatherCall()), nil
					}
					return testutil.NewMockTextStream(port2streamTextChunks("done")), nil
				},
			}
			tools := []types.Tool{{
				Name:       "weather",
				Parameters: valueStringSchema(),
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executed.Add(1)
					return "sunny", nil
				},
			}}
			opts := StreamTextOptions{
				Model: model, Messages: tc.messages, Tools: tools,
				StopWhen: []StopCondition{IsStepCount(3)}, PrepareStep: tc.prepare,
			}
			result, err := StreamText(context.Background(), opts)
			if err == nil && result != nil {
				err = result.ConsumeStream()
			}
			if err == nil || !strings.Contains(err.Error(), "System messages are not allowed") {
				t.Fatalf("err = %v, want the system message rejection", err)
			}
			if modelCalls.Load() != 0 || executed.Load() != 0 {
				t.Fatalf("model calls = %d, tool executions = %d, want 0 and 0", modelCalls.Load(), executed.Load())
			}
			// Control: the same call passes once the flag is set, so the
			// rejection above is the system-message check and nothing else.
			if tc.name == "approval resume" {
				return
			}
			opts.AllowSystemMessages = true
			ok, err := StreamText(context.Background(), opts)
			if err == nil {
				err = ok.ConsumeStream()
			}
			if err != nil {
				t.Fatalf("with AllowSystemMessages: %v", err)
			}
		})
	}
}

// TS logs a step's prompt warnings from the onStart of its model call, after
// convertToLanguageModelPrompt succeeded (stream-text.ts 2881). A step whose
// prompt conversion fails (here: the download of an image URL) logs none.
func TestR100stream2PromptWarningsNotLoggedWhenConversionFails(t *testing.T) {
	downloadErr := errors.New("download failed")
	failDownload := func(context.Context, []promptutils.DownloadRequest) ([]*promptutils.DownloadResult, error) {
		return nil, downloadErr
	}
	urlImage := types.Message{Role: types.RoleUser, Content: []types.ContentPart{
		types.ImageContent{URL: "https://example.com/a.png", MimeType: "image/png"},
	}}
	run := func(t *testing.T, opts StreamTextOptions) []LogWarningsOptions {
		t.Helper()
		var mu sync.Mutex
		var got []LogWarningsOptions
		opts.OnWarning = func(o LogWarningsOptions) { mu.Lock(); got = append(got, o); mu.Unlock() }
		opts.ExperimentalDownload = failDownload
		result, err := StreamText(context.Background(), opts)
		if err == nil {
			err = result.ConsumeStream()
		}
		if err == nil || !strings.Contains(err.Error(), "download failed") {
			t.Fatalf("err = %v, want the download failure", err)
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]LogWarningsOptions(nil), got...)
	}
	t.Run("first step", func(t *testing.T) {
		model := port2streamModel(&port2streamCalls{}, func(int, context.Context) (provider.TextStream, error) {
			return testutil.NewMockTextStream(port2streamTextChunks("done")), nil
		})
		got := run(t, StreamTextOptions{Model: model, Messages: []types.Message{r86genImageMessage(1), urlImage}})
		if len(got) != 0 {
			t.Fatalf("OnWarning calls = %+v, want none", got)
		}
	})
	t.Run("later step", func(t *testing.T) {
		model := port2streamModel(&port2streamCalls{}, func(n int, _ context.Context) (provider.TextStream, error) {
			if n == 1 {
				return testutil.NewMockTextStream(port2streamWeatherCall()), nil
			}
			return testutil.NewMockTextStream(port2streamTextChunks("done")), nil
		})
		tools := []types.Tool{{
			Name: "weather",
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "sunny", nil
			},
		}}
		got := run(t, StreamTextOptions{
			Model: model, Prompt: "hi", Tools: tools, StopWhen: []StopCondition{IsStepCount(3)},
			PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
				if o.StepNumber == 0 {
					return PrepareStepOptions{}
				}
				o.Messages = append(append([]types.Message(nil), o.Messages...), r86genImageMessage(1), urlImage)
				return o
			},
		})
		if len(got) != 0 {
			t.Fatalf("OnWarning calls = %+v, want none", got)
		}
	})
}

// Control for the later-step case above: with a working download the same
// PrepareStep messages log their deprecation once on that step.
func TestR100stream2LaterStepPromptWarningsLoggedOnSuccess(t *testing.T) {
	model := port2streamModel(&port2streamCalls{}, func(n int, _ context.Context) (provider.TextStream, error) {
		if n == 1 {
			return testutil.NewMockTextStream(port2streamWeatherCall()), nil
		}
		return testutil.NewMockTextStream(port2streamTextChunks("done")), nil
	})
	tools := []types.Tool{{
		Name: "weather",
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "sunny", nil
		},
	}}
	var mu sync.Mutex
	var got []LogWarningsOptions
	result, err := StreamText(context.Background(), StreamTextOptions{
		Model: model, Prompt: "hi", Tools: tools, StopWhen: []StopCondition{IsStepCount(3)},
		OnWarning: func(o LogWarningsOptions) { mu.Lock(); got = append(got, o); mu.Unlock() },
		PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
			if o.StepNumber == 0 {
				return PrepareStepOptions{}
			}
			o.Messages = append(append([]types.Message(nil), o.Messages...), r86genImageMessage(1))
			return o
		},
	})
	if err == nil {
		err = result.ConsumeStream()
	}
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || len(got[0].Warnings) != 1 || got[0].Warnings[0].Type != "deprecated" {
		t.Fatalf("OnWarning calls = %+v, want one deprecation batch", got)
	}
}
