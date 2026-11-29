package ai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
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

// extract.test.ts describe('response validation') it.each rows that Go can
// express beyond the Port2gen table: a list element that was never set (the
// Go analogue of the "list with holes" rows: a nil element) is rejected, and
// a fractional number is judged by its decimals.
func TestR100gen2ExtractListAndFractionalValueRows(t *testing.T) {
	run := func(fields map[string]provider.ExtractionField, answers map[string]provider.ExtractionAnswer) error {
		_, err := port2genExtract(t, ExtractOptions{Model: port2genExtractModelAnswers(answers), State: port2genExtractState, Fields: fields})
		return err
	}
	list := map[string]provider.ExtractionField{"contacts": {Type: "list", Items: "text"}}
	for name, value := range map[string]interface{}{
		"a nil element":              []interface{}{"Ana", nil},
		"a nil first element":        []interface{}{nil},
		"a nil element in a number":  []interface{}{1.5, nil},
		"a typed nil pointer":        []interface{}{(*string)(nil)},
		"a bare scalar":              "Ana",
		"a number where text is due": []interface{}{"Ana", 2.5},
	} {
		err := run(list, map[string]provider.ExtractionAnswer{"contacts": {Type: "list", Value: value}})
		var target *providererrors.InvalidResponseDataError
		if !errors.As(err, &target) {
			t.Errorf("%s: err = %v, want InvalidResponseDataError", name, err)
		}
	}
	total := map[string]provider.ExtractionField{"total": {Type: "number", Decimals: port2genI(2)}}
	for value, ok := range map[float64]bool{1250.5: true, 1250.55: true, 1250.005: false, 0.001: false, 1e-7: false} {
		err := run(total, map[string]provider.ExtractionAnswer{"total": {Type: "number", Value: value}})
		if (err == nil) != ok {
			t.Errorf("value %v with 2 decimals: err = %v, want ok=%v", value, err, ok)
		}
	}
	// Fractional values are rejected for integer fields.
	integer := map[string]provider.ExtractionField{"n": {Type: "number", Integer: new(bool)}}
	*integer["n"].Integer = true
	if err := run(integer, map[string]provider.ExtractionAnswer{"n": {Type: "number", Value: 1.5}}); err == nil {
		t.Error("integer field accepted 1.5")
	}
}
