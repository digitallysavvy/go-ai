package telemetry_test

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// These four ports were red (tsportred) at harness-4 and pass since the
// core-11/core-12 fixes (rulings 24, 24a, 25, 26).
//
// Decide rows: provider.DecisionQuestion now has JSON tags, so
// ai.decision.questions uses the TS lowercase names
// ({"refund":{"type":"boolean","instructions":"Refund?"}}).

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with decide > records decision inputs, outputs, and usage through the %s API
func TestTSPortH4LegacyDecideInputsOutputsUsage(t *testing.T) {
	for _, api := range []string{"current", "deprecated"} {
		t.Run(api, func(t *testing.T) {
			rec, tel := l4Run(t, nil)
			in, out := 12, 2
			model := &h3DecisionModel{doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
				return &provider.DecisionResult{Answers: h3DecideAnswers(), Usage: &provider.DecisionUsage{InputTokens: &in, OutputTokens: &out}}, nil
			}}
			opts := ai.DecideOptions{Model: model, State: map[string]interface{}{"message": "Please refund me"},
				Questions: map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund?"}}, Telemetry: tel}
			var err error
			if api == "current" {
				_, err = ai.ExperimentalDecide(context.Background(), opts)
			} else {
				_, err = ai.ExperimentalEvaluate(context.Background(), opts) //nolint:staticcheck // TS experimental_evaluate parity
			}
			if err != nil {
				t.Fatal(err)
			}
			l4Check(t, rec, l4Snapshot(t, "decide > records decision inputs, outputs, and usage through the current API"), nil)
		})
	}
}

// Transform row: the TS transform rewrites the tool-call chunk in place
// before the deferred tool execution reads it, so the tool runs with
// "VALUE" and the ai.toolCall span records it. Go runs the tool call as it
// leaves the transform chain (ruling 24a), with the same result.

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText transform > telemetry should record transformed data when enabled
func TestTSPortH4LegacyStreamTextTransform(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	model := l4StreamModel(l4StreamMeta(),
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"}, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: ", "},
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "value"}, RawArguments: `{ "value": "value" }`}},
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: "world!"}, l4StreamFinish(`{"testProvider":{"testKey":"testValue"}}`))
	upper := func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		switch {
		case c.Type == provider.ChunkTypeText:
			c.Text = strings.ToUpper(c.Text)
		case c.Type == provider.ChunkTypeReasoning:
			c.Reasoning = strings.ToUpper(c.Reasoning)
		case c.Type == provider.ChunkTypeToolCall && c.ToolCall != nil && !c.ToolCall.Dynamic:
			tc := *c.ToolCall
			tc.Arguments = map[string]interface{}{"value": strings.ToUpper(tc.Arguments["value"].(string))}
			c.ToolCall = &tc
		case c.Type == provider.ChunkTypeToolResult && c.ToolResult != nil:
			r := *c.ToolResult
			if s, ok := r.Result.(string); ok {
				r.Result = strings.ToUpper(s)
			}
			c.ToolResult = &r
		}
		return []provider.StreamChunk{c}
	}
	l4Consume(t, ai.StreamTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, ExperimentalTransform: []ai.StreamTransformFunc{upper},
		Tools: l4StreamTool(func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return in["value"].(string) + "-result", nil
		})})
	l4Check(t, rec, l4Snapshot(t, "streamText transform > telemetry should record transformed data when enabled"), nil)
}

// Subagent rows: TS hands executeTool {callId, toolCallId, execute}; Go
// ExecuteTool wrappers read them from telemetry.ToolCallFromContext, which
// the callers of FireExecuteToolWithSettings now set (ruling 26).
// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateText > should execute subagent generateText inside executeToolCall context
func TestTSPortH4LegacySubagentGenerateTextCallID(t *testing.T) {
	_, got := l4Subagent(t, false)
	if got != "outer-test-call-id:call-1" {
		t.Errorf("callId:toolCallId seen by executeTool = %q, want %q", got, "outer-test-call-id:call-1")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText > should execute subagent streamText inside executeToolCall context
func TestTSPortH4LegacySubagentStreamTextCallID(t *testing.T) {
	_, got := l4Subagent(t, true)
	if got != "outer-test-call-id:call-1" {
		t.Errorf("callId:toolCallId seen by executeTool = %q, want %q", got, "outer-test-call-id:call-1")
	}
}
