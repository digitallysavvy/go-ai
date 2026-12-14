package ai

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func TestCoreRejectsAmbiguousToolNames(t *testing.T) {
	ctx := context.Background()
	model := &testutil.MockLanguageModel{}
	tools := []types.Tool{{Name: "search", Type: types.ToolTypeProviderDefined}, {Name: "search"}}
	request := textBatchRequest("req", "model")
	request.Text.Tools = tools
	tests := map[string]func() error{
		"generate": func() error {
			_, err := GenerateText(ctx, GenerateTextOptions{Model: model, Prompt: "go", Tools: tools})
			return err
		},
		"stream": func() error {
			_, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "go", Tools: tools})
			return err
		},
		"start batch": func() error {
			_, err := ExperimentalStartBatch(ctx, StartBatchOptions{Provider: &mockBatchV4{}, Requests: []BatchRequest{request}})
			return err
		},
		"batch results": func() error {
			_, err := ExperimentalGetBatchResults(ctx, GetBatchResultsOptions{Provider: &mockBatchV4{}, Tools: tools})
			return err
		},
		"resume approval": func() error {
			_, err := ResumeToolApprovals(ctx, ResumeToolApprovalsOptions{Tools: tools})
			return err
		},
	}
	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			err := run()
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) || invalid.Field != "tools" || invalid.Message != `two tools of the request are named "search": tool names must be unique` {
				t.Fatalf("error = %v, want duplicate name refusal", err)
			}
		})
	}
}

func TestGenerateToolExecutionUsesCallFlag(t *testing.T) {
	for _, toolType := range []string{types.ToolTypeFunction, types.ToolTypeProviderDefined} {
		t.Run(string(toolType), func(t *testing.T) {
			for _, hosted := range []bool{false, true} {
				var executions atomic.Int32
				tool := types.Tool{Name: "search", Type: toolType, ProviderExecuted: true, ProviderID: "mock.search", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executions.Add(1)
					return "found", nil
				}}
				model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "c", ToolName: tool.Name, RawArguments: "{}", ProviderExecuted: hosted}}}, nil
				}}
				result, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "go", Tools: []types.Tool{tool}, StopWhen: []StopCondition{IsStepCount(1)}})
				if err != nil {
					t.Fatal(err)
				}
				if hosted {
					if executions.Load() != 0 {
						t.Fatal("executed a provider call locally")
					}
				} else if executions.Load() != 1 || len(result.ToolResults) != 1 || result.ToolResults[0].Result != "found" {
					t.Fatalf("client call executions = %d, results = %+v", executions.Load(), result.ToolResults)
				}
			}
		})
	}
}

func TestBatchToolsAreParsedWithoutLocalExecution(t *testing.T) {
	var executions atomic.Int32
	tool := types.Tool{Name: "search", ProviderExecuted: true, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executions.Add(1)
		return "unexpected", nil
	}}
	model := &mockBatchV4{providerName: "mock.batch", resultsFn: func(context.Context, provider.BatchV4OperationOptions) (provider.BatchV4ItemResultStream, error) {
		return &mockBatchItemStream{items: []provider.BatchV4ItemResult{{
			Type: provider.BatchRequestTypeText, ID: "r", Status: provider.BatchItemSucceeded,
			TextResult: &types.GenerateResult{ToolCalls: []types.ToolCall{
				{ID: "client", ToolName: "search", RawArguments: "{}"},
				{ID: "hosted", ToolName: "search", RawArguments: "{}", ProviderExecuted: true},
			}},
		}}}, nil
	}}
	stream, err := ExperimentalGetBatchResults(context.Background(), GetBatchResultsOptions{
		Provider: model, Batch: BatchReference{Version: 2, ID: "batch", Provider: model.Provider()}, Tools: []types.Tool{tool},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stream.Close(); err != nil {
			t.Errorf("close batch results stream: %v", err)
		}
	})
	item, err := stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	got := item.Text.ToolCalls
	if len(got) != 2 || got[0].Invalid || got[0].ProviderExecuted || got[1].Invalid || !got[1].ProviderExecuted || executions.Load() != 0 {
		t.Fatalf("batch calls = %+v, local executions = %d", got, executions.Load())
	}
}

func TestStreamedToolResultUsesCallDispatch(t *testing.T) {
	tool := &types.Tool{ProviderExecuted: true, SupportsDeferredResults: true}
	for _, tc := range []struct {
		name      string
		flag      bool
		explicit  bool
		fromModel bool
		want      bool
	}{
		{name: "adapter explicitly client", explicit: true},
		{name: "adapter falls back to deferred definition", want: true},
		{name: "adapter hosted call", flag: true, want: true},
		{name: "model result remains hosted", explicit: true, fromModel: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := enrichStreamedToolResultForModelOutput(
				context.Background(), types.ToolResult{ToolCallID: "c", Result: "value"},
				tc.fromModel,
				[]types.ToolCall{{ID: "c", ToolName: "search", ProviderExecuted: tc.flag, ProviderExecutedSet: tc.explicit}},
				map[string]*types.Tool{"search": tool}, nil,
			)
			if err != nil || result.ProviderExecuted != tc.want {
				t.Fatalf("result = %+v, err = %v, want providerExecuted = %t", result, err, tc.want)
			}
		})
	}
}
