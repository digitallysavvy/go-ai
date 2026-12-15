package ai

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// stopped-by.test.ts. Each case runs through GenerateText and StreamText and
// checks the result's stoppedBy, the OnEnd stoppedBy and (stream) the finish
// part's stoppedBy, as the TS run() helper does. Go idiom: stoppedBy is a
// plain field/getter, not a promise.

type sbResponse struct {
	gen    *types.GenerateResult
	stream []provider.StreamChunk
}

func sbText(text string, finish types.FinishReason) sbResponse {
	return sbResponse{
		gen:    &types.GenerateResult{Text: text, Content: []types.ContentPart{types.TextContent{Text: text}}, FinishReason: finish},
		stream: append(tstoText("1", text), tstoFinish(finish)),
	}
}

func sbToolCall(finish types.FinishReason) sbResponse {
	tc := types.ToolCall{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"city": "Paris"}, RawArguments: `{ "city": "Paris" }`}
	return sbResponse{
		gen:    &types.GenerateResult{ToolCalls: []types.ToolCall{tc}, FinishReason: finish},
		stream: []provider.StreamChunk{{Type: provider.ChunkTypeToolCall, ToolCall: &tc}, tstoFinish(finish)},
	}
}

// TS: packages/ai/src/generate-text/stopped-by.test.ts :: stoppedBy (%s) > reports $name
func TestTSPortCore9_StoppedByReports(t *testing.T) {
	schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}}
	exec := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "sunny", nil
	}
	weather := types.Tool{Name: "weather", Parameters: schema, Execute: exec}
	noExecute := types.Tool{Name: "weather", Parameters: schema}
	needsApproval := types.Tool{Name: "weather", Parameters: schema, Execute: exec, ToolApproval: types.ToolApprovalStatusUserApproval}
	mcp := types.Tool{Name: "mcp_tool", ProviderExecuted: true, Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}}}
	mcpCall := types.ToolCall{ID: "mcp-call-1", ToolName: "mcp_tool", Arguments: map[string]interface{}{"query": "test"}, RawArguments: `{ "query": "test" }`, ProviderExecuted: true}
	approval := types.ToolApprovalRequestContent{ApprovalID: "mcp-approval-1", ToolCallID: "mcp-call-1"}
	mcpResponse := sbResponse{
		gen:    &types.GenerateResult{ToolCalls: []types.ToolCall{mcpCall}, Content: []types.ContentPart{approval}, FinishReason: types.FinishReasonToolCalls},
		stream: []provider.StreamChunk{{Type: provider.ChunkTypeToolCall, ToolCall: &mcpCall}, {Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &approval}, tstoFinish(types.FinishReasonToolCalls)},
	}
	cases := []struct {
		name      string
		responses []sbResponse
		tools     []types.Tool
		stop      []StopCondition
		want      StoppedBy
	}{
		{"model when the model gives a final answer", []sbResponse{sbText("It is sunny.", types.FinishReasonStop)}, nil, nil, StoppedByModel},
		{"model when the model answers after tool results", []sbResponse{sbToolCall(types.FinishReasonToolCalls), sbText("It is sunny.", types.FinishReasonStop)}, []types.Tool{weather}, []StopCondition{IsStepCount(5)}, StoppedByModel},
		{"stop-condition when a stop condition ends a tool loop", []sbResponse{sbToolCall(types.FinishReasonToolCalls), sbToolCall(types.FinishReasonToolCalls), sbToolCall(types.FinishReasonToolCalls)}, []types.Tool{weather}, []StopCondition{IsStepCount(2)}, StoppedByStopCondition},
		{"tool-without-execute when a tool has no execute function", []sbResponse{sbToolCall(types.FinishReasonToolCalls)}, []types.Tool{noExecute}, []StopCondition{IsStepCount(5)}, StoppedByToolWithoutExecute},
		{"approval when a tool call needs an approval", []sbResponse{sbToolCall(types.FinishReasonToolCalls)}, []types.Tool{needsApproval}, []StopCondition{IsStepCount(5)}, StoppedByApproval},
		{"approval when a provider-executed tool needs an approval", []sbResponse{mcpResponse}, []types.Tool{mcp}, []StopCondition{IsStepCount(3)}, StoppedByApproval},
		{"model when the output limit cuts off a tool call", []sbResponse{sbToolCall(types.FinishReasonLength)}, []types.Tool{weather}, []StopCondition{IsStepCount(5)}, StoppedByModel},
		{"model when the model call is interrupted", []sbResponse{sbText("It is", types.FinishReasonInterrupted)}, nil, nil, StoppedByModel},
	}
	for _, tc := range cases {
		for _, method := range []string{"generate", "stream"} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				var mu sync.Mutex
				call := 0
				next := func() sbResponse {
					mu.Lock()
					defer mu.Unlock()
					r := tc.responses[call]
					call++
					return r
				}
				model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", ToolSupport: true,
					DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
						return next().gen, nil
					},
					DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
						return testutil.NewMockTextStream(append([]provider.StreamChunk(nil), next().stream...)), nil
					}}
				if method == "generate" {
					var onEnd StoppedBy
					result, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "What is the weather in Paris?", Tools: tc.tools, StopWhen: tc.stop,
						OnEnd: func(_ context.Context, r *GenerateTextResult, _ interface{}) { onEnd = r.StoppedBy }})
					if err != nil {
						t.Fatal(err)
					}
					if result.StoppedBy != tc.want || onEnd != tc.want {
						t.Fatalf("result = %q, onEnd = %q, want %q", result.StoppedBy, onEnd, tc.want)
					}
					return
				}
				var onEnd StoppedBy
				res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "What is the weather in Paris?", Tools: tc.tools, StopWhen: tc.stop,
					OnEnd: func(r *StreamTextResult) { onEnd = r.StoppedBy() }})
				if err != nil {
					t.Fatal(err)
				}
				_, chunks := r58FullStreamParts(t, res)
				finishPart := StoppedBy("")
				for _, c := range chunks {
					if c.Type == provider.ChunkTypeFinish {
						finishPart = StoppedBy(c.StoppedBy)
					}
				}
				if res.StoppedBy() != tc.want || onEnd != tc.want || finishPart != tc.want {
					t.Fatalf("result = %q, onEnd = %q, finish part = %q, want %q", res.StoppedBy(), onEnd, finishPart, tc.want)
				}
			})
		}
	}
}
