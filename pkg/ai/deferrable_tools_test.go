package ai

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func TestDeferrableTools_ProviderExecutedTool(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		hosted bool
	}{
		{name: "unmarked call"},
		{name: "explicitly hosted call", hosted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var executions atomic.Int32
			searchTool := types.Tool{
				Name:                    "tool-search-bm25",
				Description:             "Search using BM25",
				Parameters:              map[string]interface{}{"type": "object"},
				ProviderExecuted:        true,
				SupportsDeferredResults: true,
				Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
					executions.Add(1)
					return "local search result", nil
				},
			}

			callCount := 0
			model := &testutil.MockLanguageModel{
				DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
					callCount++
					if callCount == 1 {
						// First call: model requests tool
						return &types.GenerateResult{
							Text:         "",
							FinishReason: types.FinishReasonToolCalls,
							ToolCalls: []types.ToolCall{
								{
									ID:                  "call_1",
									ToolName:            "tool-search-bm25",
									Arguments:           map[string]interface{}{"query": "test"},
									ProviderExecuted:    tc.hosted,
									ProviderExecutedSet: tc.hosted,
								},
							},
						}, nil
					}
					// Second call: model provides final response
					return &types.GenerateResult{
						Text:         "Found results",
						FinishReason: types.FinishReasonStop,
						Content: []types.ContentPart{
							types.ToolResultContent{
								ToolCallID: "call_1",
								ToolName:   "tool-search-bm25",
								Result:     map[string]interface{}{"results": []string{"result"}},
							},
						},
					}, nil
				},
			}

			result, err := GenerateText(context.Background(), GenerateTextOptions{
				Model:    model,
				Prompt:   "Search for test",
				Tools:    []types.Tool{searchTool},
				StopWhen: []StopCondition{StepCountIs(5)},
			})

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result.Text != "Found results" {
				t.Errorf("unexpected text: %s", result.Text)
			}
			if callCount != 2 || len(result.Steps) != 2 {
				t.Fatalf("model calls = %d, steps = %d, want 2 each", callCount, len(result.Steps))
			}
			wantLocal := 1
			if tc.hosted {
				wantLocal = 0
			}
			first, second := result.Steps[0].ToolResults, result.Steps[1].ToolResults
			if executions.Load() != int32(wantLocal) || len(first) != wantLocal || len(second) != 1 || len(result.ToolResults) != wantLocal+1 {
				t.Fatalf("local executions = %d, step results = %d then %d, total results = %d; want %d, %d, 1, %d",
					executions.Load(), len(first), len(second), len(result.ToolResults), wantLocal, wantLocal, wantLocal+1)
			}
			if !tc.hosted {
				if got := first[0]; got.ToolCallID != "call_1" || got.ToolName != searchTool.Name ||
					got.ProviderExecuted || got.ProviderExecutedSet || got.Result != "local search result" {
					t.Fatalf("first step tool result = %+v, want local search result for call_1", got)
				}
			}
			if got := second[0]; got.ToolCallID != "call_1" || got.ToolName != searchTool.Name || !got.ProviderExecuted ||
				!reflect.DeepEqual(got.Result, map[string]interface{}{"results": []string{"result"}}) {
				t.Fatalf("second step tool result = %+v, want provider result for call_1", got)
			}
			if want := slices.Concat(first, second); !reflect.DeepEqual(result.ToolResults, want) {
				t.Errorf("aggregate tool results = %+v, want step results in order %+v", result.ToolResults, want)
			}
		})
	}
}

// TestDeferrableTools_LocalTool tests that local tools are executed normally
func TestDeferrableTools_LocalTool(t *testing.T) {
	t.Parallel()

	executed := false
	localTool := types.Tool{
		Name:        "get_weather",
		Description: "Get weather info",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
			executed = true
			return map[string]interface{}{"temperature": 72}, nil
		},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount == 1 {
				return &types.GenerateResult{
					Text:         "",
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{
						{
							ID:        "call_1",
							ToolName:  "get_weather",
							Arguments: map[string]interface{}{"location": "SF"},
						},
					},
				}, nil
			}
			return &types.GenerateResult{
				Text:         "It's 72 degrees",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "What's the weather?",
		Tools:    []types.Tool{localTool},
		StopWhen: []StopCondition{StepCountIs(5)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !executed {
		t.Error("expected local tool to be executed")
	}
	if result.ToolResults[0].ProviderExecuted {
		t.Error("expected tool result to be marked as local (not provider-executed)")
	}
}

func TestDeferrableTools_ErrorResult(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		hosted bool
	}{
		{name: "unmarked call"},
		{name: "explicitly hosted call", hosted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var executions atomic.Int32
			searchErr := errors.New("local search failed")
			searchTool := types.Tool{
				Name:             "tool-search-bm25",
				Description:      "Search using BM25",
				Parameters:       map[string]interface{}{"type": "object"},
				ProviderExecuted: true,
				Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
					executions.Add(1)
					return nil, searchErr
				},
			}

			model := &testutil.MockLanguageModel{
				DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
					return &types.GenerateResult{
						Text:         "",
						FinishReason: types.FinishReasonToolCalls,
						ToolCalls: []types.ToolCall{
							{
								ID:                  "call_1",
								ToolName:            "tool-search-bm25",
								Arguments:           map[string]interface{}{"query": "test"},
								ProviderExecuted:    tc.hosted,
								ProviderExecutedSet: tc.hosted,
							},
						},
					}, nil
				},
			}

			result, err := GenerateText(context.Background(), GenerateTextOptions{
				Model:    model,
				Prompt:   "Search for test",
				Tools:    []types.Tool{searchTool},
				MaxSteps: intPtr(1),
			})

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(result.ToolResults) != 0 {
				t.Fatalf("tool results = %+v, want no successful results", result.ToolResults)
			}
			if tc.hosted {
				if executions.Load() != 0 || len(result.Content) != 1 {
					t.Fatalf("local executions = %d, content = %#v; want only the hosted call", executions.Load(), result.Content)
				}
				if call, ok := result.Content[0].(types.ToolCallContent); !ok || call.ToolCallID != "call_1" || !call.ProviderExecuted {
					t.Fatalf("content[0] = %#v, want hosted call_1", result.Content[0])
				}
				return
			}
			if executions.Load() != 1 || len(result.Content) != 2 {
				t.Fatalf("local executions = %d, content = %#v; want the call and its local error", executions.Load(), result.Content)
			}
			if part, ok := result.Content[1].(types.ToolErrorContent); !ok || part.ToolCallID != "call_1" ||
				part.ToolName != searchTool.Name || part.ProviderExecuted || !errors.Is(part.Err, searchErr) {
				t.Fatalf("content[1] = %#v, want local search error for call_1", result.Content[1])
			}
		})
	}
}

// TestDeferrableTools_PendingResult tests handling of pending provider-executed tool results
func TestValidateToolResults_PendingResult(t *testing.T) {
	t.Parallel()

	// Pending provider-executed tools (no result or error yet) should be allowed
	// They will be resolved in subsequent provider responses
	results := []types.ToolResult{
		{
			ToolCallID:       "call_1",
			ToolName:         "tool-search-bm25",
			Result:           nil,
			Error:            nil,
			ProviderExecuted: true,
		},
	}

	err := validateToolResults(results)
	if err != nil {
		t.Fatalf("unexpected error for pending tool result: %v", err)
	}
}

// TestValidateToolResults_ValidResults tests that valid results pass validation
func TestValidateToolResults_ValidResults(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		results []types.ToolResult
		wantErr bool
	}{
		{
			name: "provider-executed with result",
			results: []types.ToolResult{
				{
					ToolCallID:       "call_1",
					ToolName:         "tool-search-bm25",
					Result:           map[string]interface{}{"results": []string{"item1"}},
					Error:            nil,
					ProviderExecuted: true,
				},
			},
			wantErr: false,
		},
		{
			name: "provider-executed with error",
			results: []types.ToolResult{
				{
					ToolCallID:       "call_1",
					ToolName:         "tool-search-bm25",
					Result:           nil,
					Error:            errors.New("search failed"),
					ProviderExecuted: true,
				},
			},
			wantErr: false,
		},
		{
			name: "local tool with result",
			results: []types.ToolResult{
				{
					ToolCallID:       "call_1",
					ToolName:         "get_weather",
					Result:           map[string]interface{}{"temp": 72},
					Error:            nil,
					ProviderExecuted: false,
				},
			},
			wantErr: false,
		},
		{
			name: "local tool with error",
			results: []types.ToolResult{
				{
					ToolCallID:       "call_1",
					ToolName:         "get_weather",
					Result:           nil,
					Error:            errors.New("weather API down"),
					ProviderExecuted: false,
				},
			},
			wantErr: false,
		},
		{
			name: "provider-executed without result or error (pending)",
			results: []types.ToolResult{
				{
					ToolCallID:       "call_1",
					ToolName:         "tool-search-bm25",
					Result:           nil,
					Error:            nil,
					ProviderExecuted: true,
				},
			},
			wantErr: false, // Pending is allowed - will be resolved in next step
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateToolResults(tt.results)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateToolResults() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// TestDeferrableTools_MixedLocalAndProvider tests handling of both local and provider tools
func TestDeferrableTools_MixedLocalAndProvider(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		hosted bool
	}{
		{name: "unmarked call"},
		{name: "explicitly hosted call", hosted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var weatherExecutions, searchExecutions atomic.Int32
			localTool := types.Tool{
				Name:        "get_weather",
				Description: "Get weather info",
				Parameters:  map[string]interface{}{"type": "object"},
				Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
					weatherExecutions.Add(1)
					return map[string]interface{}{"temperature": 72}, nil
				},
			}

			providerTool := types.Tool{
				Name:                    "tool-search-bm25",
				Description:             "Search using BM25",
				Parameters:              map[string]interface{}{"type": "object"},
				ProviderExecuted:        true,
				SupportsDeferredResults: true,
				Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
					searchExecutions.Add(1)
					return "local search result", nil
				},
			}

			callCount := 0
			model := &testutil.MockLanguageModel{
				DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
					callCount++
					if callCount == 1 {
						// Request both tools
						return &types.GenerateResult{
							Text:         "",
							FinishReason: types.FinishReasonToolCalls,
							ToolCalls: []types.ToolCall{
								{
									ID:        "call_1",
									ToolName:  "get_weather",
									Arguments: map[string]interface{}{"location": "SF"},
								},
								{
									ID:                  "call_2",
									ToolName:            "tool-search-bm25",
									Arguments:           map[string]interface{}{"query": "test"},
									ProviderExecuted:    tc.hosted,
									ProviderExecutedSet: tc.hosted,
								},
							},
						}, nil
					}
					return &types.GenerateResult{
						Text:         "Weather is 72 degrees, found search results",
						FinishReason: types.FinishReasonStop,
						// The provider delivers the deferred result of call_2.
						Content: []types.ContentPart{types.ToolResultContent{
							ToolCallID: "call_2", ToolName: "tool-search-bm25", Result: "found",
						}},
					}, nil
				},
			}

			result, err := GenerateText(context.Background(), GenerateTextOptions{
				Model:    model,
				Prompt:   "Get weather and search",
				Tools:    []types.Tool{localTool, providerTool},
				StopWhen: []StopCondition{StepCountIs(5)},
			})

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if callCount != 2 || len(result.Steps) != 2 {
				t.Fatalf("model calls = %d, steps = %d, want 2 each", callCount, len(result.Steps))
			}
			wantSearchExecutions := 1
			if tc.hosted {
				wantSearchExecutions = 0
			}
			if weatherExecutions.Load() != 1 || searchExecutions.Load() != int32(wantSearchExecutions) {
				t.Fatalf("local weather executions = %d, local search executions = %d; want 1 and %d",
					weatherExecutions.Load(), searchExecutions.Load(), wantSearchExecutions)
			}
			first, second := result.Steps[0].ToolResults, result.Steps[1].ToolResults
			if len(first) != 1+wantSearchExecutions || len(second) != 1 || len(result.ToolResults) != 2+wantSearchExecutions {
				t.Fatalf("step results = %d then %d, total results = %d; want %d, 1, %d",
					len(first), len(second), len(result.ToolResults), 1+wantSearchExecutions, 2+wantSearchExecutions)
			}
			if got := first[0]; got.ToolCallID != "call_1" || got.ToolName != localTool.Name || got.ProviderExecuted ||
				!reflect.DeepEqual(got.Result, map[string]interface{}{"temperature": 72}) {
				t.Fatalf("first tool result = %+v, want local weather result for call_1", got)
			}
			if !tc.hosted {
				if got := first[1]; got.ToolCallID != "call_2" || got.ToolName != providerTool.Name ||
					got.ProviderExecuted || got.ProviderExecutedSet || got.Result != "local search result" {
					t.Fatalf("second tool result = %+v, want local search result for call_2", got)
				}
			}
			if got := second[0]; got.ToolCallID != "call_2" || got.ToolName != providerTool.Name || !got.ProviderExecuted || got.Result != "found" {
				t.Fatalf("second step tool result = %+v, want deferred provider result for call_2", got)
			}
			if want := slices.Concat(first, second); !reflect.DeepEqual(result.ToolResults, want) {
				t.Errorf("aggregate tool results = %+v, want step results in order %+v", result.ToolResults, want)
			}
		})
	}
}

// TestToolExecutionError tests the ToolExecutionError wrapper
func TestToolExecutionError(t *testing.T) {
	t.Parallel()

	baseErr := errors.New("network timeout")

	tests := []struct {
		name             string
		toolCallID       string
		toolName         string
		err              error
		providerExecuted bool
		wantContains     string
	}{
		{
			name:             "local tool error",
			toolCallID:       "call_1",
			toolName:         "get_weather",
			err:              baseErr,
			providerExecuted: false,
			wantContains:     "local",
		},
		{
			name:             "provider tool error",
			toolCallID:       "call_2",
			toolName:         "tool-search-bm25",
			err:              baseErr,
			providerExecuted: true,
			wantContains:     "provider-executed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := wrapToolExecutionError(tt.toolCallID, tt.toolName, tt.err, tt.providerExecuted)
			if err == nil {
				t.Fatal("expected error, got nil")
			}

			toolErr, ok := err.(*types.ToolExecutionError)
			if !ok {
				t.Fatalf("expected ToolExecutionError, got %T", err)
			}

			if toolErr.ToolCallID != tt.toolCallID {
				t.Errorf("expected ToolCallID %s, got %s", tt.toolCallID, toolErr.ToolCallID)
			}
			if toolErr.ToolName != tt.toolName {
				t.Errorf("expected ToolName %s, got %s", tt.toolName, toolErr.ToolName)
			}
			if toolErr.ProviderExecuted != tt.providerExecuted {
				t.Errorf("expected ProviderExecuted %v, got %v", tt.providerExecuted, toolErr.ProviderExecuted)
			}

			errMsg := err.Error()
			if errMsg == "" {
				t.Error("error message should not be empty")
			}
		})
	}
}

// TestDeferredToolContinuesStepLoop verifies that a provider tool with SupportsDeferredResults
// causes the step loop to continue when no inline result arrives in the first response.
// Step 1: model returns a deferred tool call, no inline result, FinishReason != ToolCalls.
// Step 2: model returns the deferred result + final text.
func TestDeferredToolContinuesStepLoop(t *testing.T) {
	t.Parallel()

	deferredTool := types.Tool{
		Name:                    "anthropic.web_search_20260209",
		Description:             "Web search (deferred)",
		Parameters:              map[string]interface{}{"type": "object"},
		ProviderExecuted:        true,
		SupportsDeferredResults: true,
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			switch callCount {
			case 1:
				// Step 1: model issues a deferred tool call; result not yet available.
				// FinishReason is Stop (not ToolCalls) — the loop must NOT break here.
				return &types.GenerateResult{
					Text:         "",
					FinishReason: types.FinishReasonStop,
					ToolCalls: []types.ToolCall{
						{
							ID:       "call_deferred_1",
							ToolName: "anthropic.web_search_20260209",
							Arguments: map[string]interface{}{
								"query": "latest AI news",
							},
						},
					},
					Content: []types.ContentPart{}, // no inline result yet
				}, nil
			case 2:
				// Step 2: provider delivers the deferred result; model generates final text.
				return &types.GenerateResult{
					Text:         "Here are the latest AI news results.",
					FinishReason: types.FinishReasonStop,
					Content: []types.ContentPart{
						types.ToolResultContent{
							ToolCallID: "call_deferred_1",
							ToolName:   "anthropic.web_search_20260209",
							Result:     map[string]interface{}{"results": []string{"AI news item 1"}},
						},
					},
				}, nil
			}
			t.Fatalf("unexpected call count: %d", callCount)
			return nil, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Search for AI news",
		Tools:    []types.Tool{deferredTool},
		StopWhen: []StopCondition{StepCountIs(5)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if callCount != 2 {
		t.Errorf("expected 2 model calls, got %d", callCount)
	}
	if result.Text != "Here are the latest AI news results." {
		t.Errorf("unexpected text: %q", result.Text)
	}
	if len(result.Steps) != 2 {
		t.Errorf("expected 2 steps, got %d", len(result.Steps))
	}
}

// TestDeferredToolResolvesOnResult verifies that once a tool-result arrives in a response,
// the pending entry is removed and the loop exits when no further work remains.
func TestDeferredToolResolvesOnResult(t *testing.T) {
	t.Parallel()

	deferredTool := types.Tool{
		Name:                    "anthropic.web_search_20260209",
		Description:             "Web search (deferred)",
		Parameters:              map[string]interface{}{"type": "object"},
		ProviderExecuted:        true,
		SupportsDeferredResults: true,
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			switch callCount {
			case 1:
				return &types.GenerateResult{
					FinishReason: types.FinishReasonStop,
					ToolCalls: []types.ToolCall{
						{ID: "call_1", ToolName: "anthropic.web_search_20260209", Arguments: map[string]interface{}{"query": "test"}},
					},
					Content: []types.ContentPart{},
				}, nil
			case 2:
				// Deliver the result inline — pendingDeferredToolCalls should clear.
				return &types.GenerateResult{
					Text:         "Done",
					FinishReason: types.FinishReasonStop,
					Content: []types.ContentPart{
						types.ToolResultContent{
							ToolCallID: "call_1",
							ToolName:   "anthropic.web_search_20260209",
							Result:     "search results",
						},
					},
				}, nil
			}
			t.Fatalf("unexpected call %d — loop should have exited after step 2", callCount)
			return nil, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Search test",
		Tools:    []types.Tool{deferredTool},
		StopWhen: []StopCondition{StepCountIs(5)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The loop must exit after step 2 — callCount must be exactly 2.
	if callCount != 2 {
		t.Errorf("expected exactly 2 model calls (deferred resolved), got %d", callCount)
	}
	if len(result.Steps) != 2 {
		t.Errorf("expected 2 steps, got %d", len(result.Steps))
	}
}

// TestDeferredToolContinuesStepLoopStreaming is the streaming equivalent of
// TestDeferredToolContinuesStepLoop. It verifies that processStream starts a
// second DoStream call when a deferred provider tool has no inline result in
// step 1, and that it exits after the deferred result arrives as a
// ChunkTypeToolResult in step 2.
func TestDeferredToolContinuesStepLoopStreaming(t *testing.T) {
	t.Parallel()

	deferredTool := types.Tool{
		Name:                    "anthropic.web_search_20260209",
		Description:             "Web search (deferred)",
		Parameters:              map[string]interface{}{"type": "object"},
		ProviderExecuted:        true,
		SupportsDeferredResults: true,
	}

	var mu sync.Mutex
	streamCallCount := 0
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(_ context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
			mu.Lock()
			streamCallCount++
			n := streamCallCount
			mu.Unlock()
			switch n {
			case 1:
				// Step 1: deferred tool call; no inline result; FinishReason is Stop.
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{
						Type: provider.ChunkTypeToolCall,
						ToolCall: &types.ToolCall{
							ID:        "call_deferred_1",
							ToolName:  "anthropic.web_search_20260209",
							Arguments: map[string]interface{}{"query": "AI news"},
						},
					},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}), nil
			case 2:
				// Step 2: provider delivers the result inline, then final text.
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{
						Type: provider.ChunkTypeToolResult,
						ToolResult: &types.ToolResult{
							ToolCallID: "call_deferred_1",
							ToolName:   "anthropic.web_search_20260209",
							Result:     "search results",
						},
					},
					{Type: provider.ChunkTypeText, Text: "Done"},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}), nil
			}
			t.Errorf("unexpected stream call %d — loop should have exited", n)
			return nil, nil
		},
	}

	done := make(chan *StreamTextResult, 1)
	result, err := StreamText(context.Background(), StreamTextOptions{
		StopWhen: []StopCondition{IsLoopFinished()},
		Model:    model,
		Prompt:   "search",
		Tools:    []types.Tool{deferredTool},
		OnFinish: func(r *StreamTextResult) {
			done <- r
		},
	})
	if err != nil {
		t.Fatalf("StreamText failed: %v", err)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out — processStream did not terminate")
	}

	mu.Lock()
	calls := streamCallCount
	mu.Unlock()

	if calls != 2 {
		t.Errorf("expected 2 stream calls, got %d", calls)
	}
	if result.Text() != "Done" {
		t.Errorf("text = %q, want %q", result.Text(), "Done")
	}
}

// TestNonDeferredProviderToolDoesNotContinue verifies that a provider tool WITHOUT
// SupportsDeferredResults causes the loop to exit after the first response,
// even if no inline result is present.
func TestNonDeferredProviderToolDoesNotContinue(t *testing.T) {
	t.Parallel()

	// ProviderExecuted=true but SupportsDeferredResults=false (default).
	providerTool := types.Tool{
		Name:             "anthropic.computer_20251124",
		Description:      "Computer use (not deferred)",
		Parameters:       map[string]interface{}{"type": "object"},
		ProviderExecuted: true,
		// SupportsDeferredResults defaults to false
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			// Return a tool call with FinishReason != ToolCalls and no inline result.
			// Without deferred support the loop must exit immediately.
			return &types.GenerateResult{
				FinishReason: types.FinishReasonStop,
				ToolCalls: []types.ToolCall{
					{ID: "call_1", ToolName: "anthropic.computer_20251124", Arguments: map[string]interface{}{}},
				},
				Content: []types.ContentPart{},
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Take a screenshot",
		Tools:    []types.Tool{providerTool},
		StopWhen: []StopCondition{StepCountIs(5)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if callCount != 1 {
		t.Errorf("expected 1 model call (non-deferred exits immediately), got %d", callCount)
	}
	if len(result.Steps) != 1 {
		t.Errorf("expected 1 step, got %d", len(result.Steps))
	}
}

// TS convertLanguageModelContent throws "Tool call <id> not found." for a
// tool-result part that answers no tool call of the response unless the tool
// is a provider tool that supports deferred results.
func TestGenerateText_ToolResultWithoutCallThrows(t *testing.T) {
	t.Parallel()
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				FinishReason: types.FinishReasonStop,
				Content: []types.ContentPart{types.ToolResultContent{
					ToolCallID: "orphan", ToolName: "t", Result: "x",
				}},
			}, nil
		},
	}
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi"})
	if err == nil || err.Error() != "Tool call orphan not found." {
		t.Fatalf("err = %v, want Tool call orphan not found.", err)
	}
}
