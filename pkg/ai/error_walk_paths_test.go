package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Every step the SDK applies to EVERY error of a call (retry classification,
// gateway wrapping, OnError / OnStepError building, telemetry redaction,
// error-to-UI-chunk conversion, tool error handling) uses the bounded walk in
// pkg/internal/errwalk. Each test runs one call path on every error shape
// (cycles included) under a watchdog: a cyclic Unwrap chain must not hang or
// crash the call.

func errorWalkAllShapes() []abortCauseShape { return abortCauseShapes() }

// Default retry settings: the retry loop classifies the error (retryable or
// not) before returning it.
func TestErrorWalkGenerateTextDefaultRetries(t *testing.T) {
	for _, tc := range errorWalkAllShapes() {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err()
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				return nil, err
			}}
			var gotErr error
			abortCauseWatchdog(t, "GenerateText", func() {
				_, gotErr = GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi"})
			})
			if gotErr == nil {
				t.Fatal("GenerateText did not fail")
			}
		})
	}
}

func TestErrorWalkGenerateObject(t *testing.T) {
	zero := 0
	for _, tc := range errorWalkAllShapes() {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err()
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				return nil, err
			}}
			var gotErr error
			abortCauseWatchdog(t, "GenerateObject", func() {
				_, gotErr = GenerateObject(context.Background(), GenerateObjectOptions{
					Model: model, Prompt: "hi", Schema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object"}), MaxRetries: &zero,
				})
			})
			if gotErr == nil {
				t.Fatal("GenerateObject did not fail")
			}
		})
	}
}

// A tool whose Execute returns the error: the tool error is handled (a tool
// result of the step) and the loop goes on.
func TestErrorWalkToolErrorGenerateText(t *testing.T) {
	zero := 0
	for _, tc := range errorWalkAllShapes() {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err()
			tools := []types.Tool{{
				Name: "boom", Description: "fails", Parameters: map[string]interface{}{"type": "object"},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return nil, err
				},
			}}
			calls := 0
			model := &testutil.MockLanguageModel{ToolSupport: true, DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				calls++
				if calls == 1 {
					return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{
						{ID: "call_1", ToolName: "boom", Arguments: map[string]interface{}{}},
					}}, nil
				}
				return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
			}}
			abortCauseWatchdog(t, "GenerateText with a failing tool", func() {
				_, _ = GenerateText(context.Background(), GenerateTextOptions{
					Model: model, Prompt: "hi", Tools: tools, MaxRetries: &zero, StopWhen: []StopCondition{StepCountIs(3)},
				})
			})
		})
	}
}

// The same tool error through StreamText and the UI message stream (the error
// to error-chunk conversion).
func TestErrorWalkToolErrorStreamTextUIStream(t *testing.T) {
	zero := 0
	for _, tc := range errorWalkAllShapes() {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err()
			tools := []types.Tool{{
				Name: "boom", Description: "fails", Parameters: map[string]interface{}{"type": "object"},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return nil, err
				},
			}}
			calls := 0
			model := &testutil.MockLanguageModel{ToolSupport: true, DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				calls++
				if calls == 1 {
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call_1", ToolName: "boom", Arguments: map[string]interface{}{}}},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
					}), nil
				}
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeText, Text: "done"},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}), nil
			}}
			abortCauseWatchdog(t, "StreamText with a failing tool", func() {
				result, startErr := StreamText(context.Background(), StreamTextOptions{
					Model: model, Prompt: "hi", Tools: tools, MaxRetries: &zero, StopWhen: []StopCondition{StepCountIs(3)},
				})
				if startErr != nil {
					return
				}
				chunks, errs := result.ToUIMessageStream(context.Background())
				for range chunks {
				}
				for range errs {
				}
			})
		})
	}
}

// A model error through StreamText, drained as a UI message stream.
func TestErrorWalkModelErrorUIStream(t *testing.T) {
	zero := 0
	for _, tc := range errorWalkAllShapes() {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err()
			model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				return testutil.NewMockTextStreamWithError(err), nil
			}}
			abortCauseWatchdog(t, "StreamText UI stream", func() {
				result, startErr := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi", MaxRetries: &zero})
				if startErr != nil {
					return
				}
				chunks, errs := result.ToUIMessageStream(context.Background())
				for range chunks {
				}
				for range errs {
				}
			})
		})
	}
}

// The typed half of IsGatewayCallRetryable (gateway error, provider error,
// IsRetryable, HTTP status) reads the error through the bounded walk.
func TestErrorWalkIsGatewayCallRetryableTypedHalf(t *testing.T) {
	for _, tc := range errorWalkAllShapes() {
		t.Run(tc.name, func(t *testing.T) {
			var got bool
			abortCauseWatchdog(t, "IsGatewayCallRetryable", func() { got = IsGatewayCallRetryable(tc.err()) })
			if got {
				t.Error("an error without a retryable cause is reported as retryable")
			}
		})
	}
}

// The public typed accessors are bounded too.
func TestErrorWalkPublicIsHelpers(t *testing.T) {
	for _, tc := range errorWalkAllShapes() {
		t.Run(tc.name, func(t *testing.T) {
			abortCauseWatchdog(t, "Is helpers", func() {
				err := tc.err()
				if IsNoOutputGeneratedError(err) || IsInvalidToolInputError(err) || IsNoSuchToolError(err) || IsMessageConversionError(err) {
					t.Error("a plain error is reported as an SDK error")
				}
			})
		})
	}
}
