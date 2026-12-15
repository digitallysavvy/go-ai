package ai

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the generate-text.test.ts "tool choice enforcement" cases.

func tsp5ValueTool(name string) types.Tool {
	return types.Tool{Name: name, Parameters: r87cgenSchema("value")}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > should preserve interrupted output without enforcing tool choice %j
func TestTSPortCore5_GenInterruptedOutputWithoutToolChoiceEnforcement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		choice types.ToolChoice
	}{
		{`"required"`, types.RequiredToolChoice()},
		{`{"type":"tool","toolName":"tool1"}`, types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "tool1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := GenerateText(context.Background(), GenerateTextOptions{
				Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
					r := r87cgenResult(r87cgenText("Let me check"))
					r.FinishReason, r.RawFinishReason = types.FinishReasonInterrupted, ""
					return r, nil
				}),
				Prompt: "test-input", Tools: []types.Tool{{Name: "tool1", Parameters: r87cgenSchema()}}, ToolChoice: tc.choice,
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != "Let me check" || res.FinishReason != types.FinishReasonInterrupted || res.RawFinishReason != "" {
				t.Fatalf("text %q finish %q raw %q", res.Text, res.FinishReason, res.RawFinishReason)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > tool choice enforcement > should not repair or refine tool calls with none
func TestTSPortCore5_GenToolChoiceNoneSkipsRepairAndRefine(t *testing.T) {
	var repairs, refines atomic.Int32
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			r := r87cgenToolCalls(r87cgenCall("call-1", "tool1", "invalid json"), r87cgenCall("call-2", "tool2", `{"value":"x"}`))
			r.RawFinishReason = "tool_calls"
			return r, nil
		}),
		Tools:      []types.Tool{tsp5ValueTool("tool1"), tsp5ValueTool("tool2")},
		ToolChoice: types.NoneToolChoice(),
		RepairToolCall: func(context.Context, ToolCallRepairOptions) (*types.ToolCall, error) {
			repairs.Add(1)
			return nil, nil
		},
		ExperimentalRefineToolInput: map[string]ToolInputRefiner{"tool2": func(_ context.Context, o ToolInputRefinementOptions) (map[string]interface{}, error) {
			refines.Add(1)
			return o.ToolCall.Arguments, nil
		}},
		Prompt: "test-input",
	})
	var v *ToolChoiceViolationError
	if !errors.As(err, &v) || v.ToolChoice.Type != types.ToolChoiceNone {
		t.Fatalf("err = %v, want a none ToolChoiceViolationError", err)
	}
	if repairs.Load() != 0 || refines.Load() != 0 {
		t.Errorf("repair calls %d, refine calls %d, want 0", repairs.Load(), refines.Load())
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > tool choice enforcement > should allow text responses with none and preserve tool definitions
func TestTSPortCore5_GenToolChoiceNoneAllowsTextAndKeepsTools(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(_ int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			if len(o.Tools) != 1 || o.Tools[0].Name != "tool1" {
				t.Errorf("model tools = %v", r72genToolNames(o.Tools))
			}
			if o.ToolChoice.Type != types.ToolChoiceNone {
				t.Errorf("model toolChoice = %+v, want none", o.ToolChoice)
			}
			return r87cgenResult(r87cgenText("No tool call.")), nil
		}),
		Tools: []types.Tool{{Name: "tool1", Parameters: r87cgenSchema()}}, ToolChoice: types.NoneToolChoice(), Prompt: "test-input",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "No tool call." {
		t.Fatalf("text = %q", res.Text)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > tool choice enforcement > should reject when a required tool choice produces no tool call
func TestTSPortCore5_GenToolChoiceRequiredNoToolCall(t *testing.T) {
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenResult(types.ReasoningContent{Text: "I will not call the tool."}, r87cgenText("No tool call.")), nil
		}),
		Tools: []types.Tool{tsp5ValueTool("tool1")}, ToolChoice: types.RequiredToolChoice(), Prompt: "test-input",
	})
	var v *ToolChoiceViolationError
	if !errors.As(err, &v) {
		t.Fatalf("err = %v, want ToolChoiceViolationError", err)
	}
	if v.Error() != "Model response did not contain a tool call even though tool choice was required." ||
		v.ToolChoice.Type != types.ToolChoiceRequired || v.FinishReason != types.FinishReasonStop ||
		v.Provider != "mock-provider" || v.ModelID != "mock-model-id" {
		t.Errorf("error fields = %+v (%q)", v, v.Error())
	}
	want := []types.ContentPart{types.ReasoningContent{Text: "I will not call the tool."}, types.TextContent{Text: "No tool call."}}
	if !reflect.DeepEqual(v.Content, want) {
		t.Errorf("content = %#v, want %#v", v.Content, want)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > tool choice enforcement > should reject when a different tool is called instead of the required tool
func TestTSPortCore5_GenToolChoiceDifferentToolCalled(t *testing.T) {
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenResult(r87cgenCall("call-1", "tool2", `{ "value": "value" }`)), nil
		}),
		Tools:      []types.Tool{tsp5ValueTool("tool1"), tsp5ValueTool("tool2")},
		ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "tool1"},
		Prompt:     "test-input",
	})
	var v *ToolChoiceViolationError
	if !errors.As(err, &v) {
		t.Fatalf("err = %v, want ToolChoiceViolationError", err)
	}
	if v.Error() != "Model response did not contain a call to the required tool 'tool1'." ||
		v.ToolChoice.Type != types.ToolChoiceTool || v.ToolChoice.ToolName != "tool1" {
		t.Errorf("error = %+v (%q)", v, v.Error())
	}
}
