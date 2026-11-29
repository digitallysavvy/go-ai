package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS generate-text.ts passes the call's prompt / messages through
// standardizePrompt (allowSystemInMessages default false) once, before any
// step; the messages a PrepareStep returns are not checked. The Go step loop
// therefore allows system messages in its step prompts, which is only safe
// while the call's own messages are always rejected first. These tests pin
// every entry path.

func r100gen2SystemMessages() []types.Message {
	return []types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "injected"}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hello"}}},
	}
}

func r100gen2ExpectRejected(t *testing.T, model *testutil.MockLanguageModel, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "System messages are not allowed") {
		t.Fatalf("err = %v, want the system-message rejection", err)
	}
	if len(model.GenerateCalls) != 0 {
		t.Fatalf("model called %d times", len(model.GenerateCalls))
	}
}

func TestR100gen2GenerateTextRejectsCallerSystemMessageOnEveryPath(t *testing.T) {
	prepareNothing := func(_ context.Context, o PrepareStepOptions) PrepareStepOptions { return PrepareStepOptions{} }
	prepareSystem := func(ctx context.Context, o PrepareStepOptions) PrepareStepOptions {
		return integPort2SystemPrepareStep(ctx, o)
	}
	toolRan := false
	cases := map[string]func(m []types.Message) GenerateTextOptions{
		"no prepare step": func(m []types.Message) GenerateTextOptions {
			return GenerateTextOptions{Messages: m}
		},
		"prepare step returns nothing": func(m []types.Message) GenerateTextOptions {
			return GenerateTextOptions{Messages: m, PrepareStep: prepareNothing}
		},
		"prepare step adds its own system message": func(m []types.Message) GenerateTextOptions {
			return GenerateTextOptions{Messages: m, PrepareStep: prepareSystem}
		},
		"with max steps": func(m []types.Message) GenerateTextOptions {
			return GenerateTextOptions{Messages: m, StopWhen: []StopCondition{StepCountIs(3)}}
		},
		"approval resume": func(m []types.Message) GenerateTextOptions {
			call := types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}
			m = append(m,
				types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{}},
					types.ToolApprovalRequestContent{ApprovalID: "a1", ToolCallID: "c1", ToolCall: call},
				}},
				types.Message{Role: types.RoleTool, Content: []types.ContentPart{
					types.ToolApprovalResponseContent{ApprovalID: "a1", Approved: true},
				}},
			)
			return GenerateTextOptions{Messages: m, Tools: []types.Tool{{
				Name: "t", Description: "t",
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					toolRan = true
					return "ok", nil
				},
			}}, PrepareStep: prepareNothing}
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			model := &testutil.MockLanguageModel{}
			opts := build(r100gen2SystemMessages())
			opts.Model = model
			_, err := GenerateText(context.Background(), opts)
			r100gen2ExpectRejected(t, model, err)
			if toolRan {
				t.Fatal("a tool ran for a rejected call")
			}
		})
	}
}

func TestR100gen2GenerateTextAllowSystemInMessagesOptInStillWorks(t *testing.T) {
	model := &testutil.MockLanguageModel{}
	if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: r100gen2SystemMessages(), AllowSystemInMessages: true}); err != nil {
		t.Fatalf("opt-in: %v", err)
	}
}
