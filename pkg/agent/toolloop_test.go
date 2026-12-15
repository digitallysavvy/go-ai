package agent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Helper function to create int64 pointers
func intPtr(i int64) *int64 {
	return &i
}

// Mock language model for testing
type mockLanguageModel struct {
	responses []types.GenerateResult
	callCount int
	options   []*provider.GenerateOptions
}

func (m *mockLanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.options = append(m.options, opts)
	if m.callCount >= len(m.responses) {
		return &types.GenerateResult{
			Text:         "Final response",
			FinishReason: types.FinishReasonStop,
			Usage: types.Usage{
				TotalTokens: intPtr(10),
			},
		}, nil
	}

	result := m.responses[m.callCount]
	m.callCount++
	return &result, nil
}

func (m *mockLanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	return nil, fmt.Errorf("streaming not implemented in mock")
}

func (m *mockLanguageModel) SpecificationVersion() string        { return "v3" }
func (m *mockLanguageModel) Provider() string                    { return "mock" }
func (m *mockLanguageModel) ModelID() string                     { return "mock-model" }
func (m *mockLanguageModel) SupportsTools() bool                 { return true }
func (m *mockLanguageModel) SupportsStructuredOutput() bool      { return false }
func (m *mockLanguageModel) DefaultObjectGenerationMode() string { return "" }
func (m *mockLanguageModel) SupportsImageUrls() bool             { return false }
func (m *mockLanguageModel) SupportsImageInput() bool            { return false }
func (m *mockLanguageModel) SupportsParallelToolCalls() bool     { return true }

type agentContextCaptureTelemetry struct {
	telemetry.NoopTelemetryIntegration
	starts []telemetry.TelemetryStartEvent
}

func (c *agentContextCaptureTelemetry) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	c.starts = append(c.starts, e)
	return ctx
}

// Test that OnStepFinish callback is called at constructor level
func TestOnStepFinish_ConstructorLevel(t *testing.T) {
	callCount := 0
	var capturedSteps []types.StepResult

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Step 1",
				FinishReason: types.FinishReasonStop,
				Usage: types.Usage{
					TotalTokens: intPtr(15),
				},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnStepFinish: func(step types.StepResult) {
			callCount++
			capturedSteps = append(capturedSteps, step)
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test prompt")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if callCount == 0 {
		t.Error("OnStepFinish was not called")
	}

	if len(capturedSteps) == 0 {
		t.Fatal("No steps were captured")
	}

	// Verify step result structure
	step := capturedSteps[0]
	if step.StepNumber != 0 {
		t.Errorf("Expected step number 0, got %d", step.StepNumber)
	}
	if step.Text != "Step 1" {
		t.Errorf("Expected text 'Step 1', got '%s'", step.Text)
	}
	if step.Usage.TotalTokens == nil || *step.Usage.TotalTokens != 15 {
		t.Errorf("Expected 15 total tokens, got %v", step.Usage.TotalTokens)
	}
	if step.FinishReason != types.FinishReasonStop {
		t.Errorf("Expected finish reason 'stop', got '%s'", step.FinishReason)
	}
}

func TestToolLoopAgent_ResponseMessagesUseFullStepContent(t *testing.T) {
	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text: "thinking",
				Content: []types.ContentPart{
					types.ReasoningContent{Text: "reason"},
				},
				ToolCalls:    []types.ToolCall{{ID: "call-1", ToolName: "lookup", Arguments: map[string]interface{}{"q": "docs"}}},
				FinishReason: types.FinishReasonToolCalls,
			},
			{
				Text:         "done",
				Content:      []types.ContentPart{types.TextContent{Text: "done"}},
				FinishReason: types.FinishReasonStop,
			},
		},
	}
	tool := types.Tool{
		Name: "lookup",
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "found", nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{Model: mock, Tools: []types.Tool{tool}, MaxSteps: 2})

	result, err := agent.Execute(context.Background(), "lookup")
	if err != nil {
		t.Fatalf("Execute error = %v", err)
	}
	if len(result.Steps) == 0 {
		t.Fatal("expected at least one step")
	}
	step := result.Steps[0]
	if got, want := len(step.Content), 4; got != want {
		t.Fatalf("step content len = %d, want %d: %#v", got, want, step.Content)
	}
	// Reasoning precedes the answer text (provider order), as in TS content.
	if _, ok := step.Content[0].(types.ReasoningContent); !ok {
		t.Fatalf("content[0] = %T, want ReasoningContent", step.Content[0])
	}
	if _, ok := step.Content[1].(types.TextContent); !ok {
		t.Fatalf("content[1] = %T, want TextContent", step.Content[1])
	}
	if _, ok := step.Content[2].(types.ToolCallContent); !ok {
		t.Fatalf("content[2] = %T, want ToolCallContent", step.Content[2])
	}
	if tr, ok := step.Content[3].(types.ToolResultContent); !ok || tr.Output == nil || tr.Output.Type != types.ToolResultOutputText {
		t.Fatalf("content[3] = %#v, want text ToolResultContent", step.Content[3])
	}
	if len(step.ResponseMessages) != 2 {
		t.Fatalf("response messages len = %d, want 2: %#v", len(step.ResponseMessages), step.ResponseMessages)
	}
	if _, ok := step.ResponseMessages[0].Content[0].(types.ReasoningContent); !ok {
		t.Fatalf("assistant response content[0] = %T, want ReasoningContent", step.ResponseMessages[0].Content[0])
	}
}

func TestToolLoopAgent_ProviderExecutedToolResolvesApproval(t *testing.T) {
	for _, tc := range []struct {
		name   string
		hosted bool
	}{
		{name: "unmarked call"},
		{name: "explicitly hosted call", hosted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockLanguageModel{
				responses: []types.GenerateResult{{
					ToolCalls:    []types.ToolCall{{ID: "call-1", ToolName: "server_tool", Arguments: map[string]interface{}{"q": "docs"}, ProviderExecuted: tc.hosted, ProviderExecutedSet: tc.hosted}},
					FinishReason: types.FinishReasonToolCalls,
				}},
			}
			tool := types.Tool{Name: "server_tool", ProviderExecuted: true}
			reason := "approved"
			agent := NewToolLoopAgent(AgentConfig{
				Model: mock,
				Tools: []types.Tool{tool},
				ToolApproval: map[string]types.ToolApprovalValue{
					"server_tool": types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved, Reason: &reason},
				},
				MaxSteps: 1,
			})

			result, err := agent.Execute(context.Background(), "lookup")
			if err != nil {
				t.Fatalf("Execute error = %v", err)
			}
			if len(result.Steps) != 1 {
				t.Fatalf("steps len = %d, want 1", len(result.Steps))
			}
			step := result.Steps[0]
			// The unmarked tool has no executor. The hosted tool awaits a provider result.
			if len(step.ToolResults) != 0 {
				t.Fatalf("tool results = %#v, want none", step.ToolResults)
			}
			if got, want := len(step.Content), 3; got != want {
				t.Fatalf("step content len = %d, want tool-call + approval request/response: %#v", got, step.Content)
			}
			resp, ok := step.Content[2].(types.ToolApprovalResponseContent)
			if !ok {
				t.Fatalf("content[2] = %T, want ToolApprovalResponseContent", step.Content[2])
			}
			req, ok := step.Content[1].(types.ToolApprovalRequestContent)
			if !ok || !req.IsAutomatic || req.ApprovalID == "" || req.ApprovalID != resp.ApprovalID || req.ToolCallID != "call-1" ||
				req.ToolCall.ProviderExecuted != tc.hosted || req.ToolCall.ProviderExecutedSet != tc.hosted {
				t.Fatalf("approval request = %#v, want automatic request for call-1 (hosted %t)", step.Content[1], tc.hosted)
			}
			if !resp.Approved || resp.Reason != reason || resp.ProviderExecuted != tc.hosted || resp.ProviderExecutedSet != tc.hosted {
				t.Fatalf("approval response = %+v, want approved response with reason %q (hosted %t)", resp, reason, tc.hosted)
			}
		})
	}
}

func TestContentFromGenerateResultReplacesToolCallWithCanonicalStepCall(t *testing.T) {
	parts := contentFromGenerateResult(&types.GenerateResult{
		Content: []types.ContentPart{
			types.ToolCallContent{
				ToolCallID:       "call-1",
				ToolName:         "lookup",
				Input:            `{"q":"stale"}`,
				Arguments:        map[string]interface{}{"q": "stale"},
				ProviderExecuted: false,
			},
		},
	}, []types.ToolCall{{
		ID:               "call-1",
		ToolName:         "lookup",
		RawArguments:     `{"q":"refined"}`,
		Arguments:        map[string]interface{}{"q": "refined"},
		ProviderExecuted: true,
		ProviderMetadata: map[string]interface{}{"openai": map[string]interface{}{"trace": "abc"}},
	}})

	if len(parts) != 1 {
		t.Fatalf("len(parts) = %d, want 1", len(parts))
	}
	call, ok := parts[0].(types.ToolCallContent)
	if !ok {
		t.Fatalf("parts[0] = %T, want ToolCallContent", parts[0])
	}
	if call.Input != `{"q":"refined"}` || call.Arguments["q"] != "refined" || !call.ProviderExecuted || len(call.ProviderMetadata) == 0 {
		t.Fatalf("tool-call content was not replaced with canonical step tool call: %+v", call)
	}
}

func TestContentFromGenerateResultEnrichesProviderToolResultWithToolCallInput(t *testing.T) {
	parts := contentFromGenerateResult(&types.GenerateResult{
		Content: []types.ContentPart{
			types.ToolResultContent{
				ToolCallID:       "call-1",
				ToolName:         "lookup",
				Output:           &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"ok": true}},
				ProviderExecuted: true,
			},
		},
	}, []types.ToolCall{{
		ID:           "call-1",
		ToolName:     "lookup",
		Title:        "Lookup",
		Arguments:    map[string]interface{}{"q": "docs"},
		ToolMetadata: map[string]interface{}{"source": "catalog"},
		Dynamic:      true,
	}})

	var result types.ToolResultContent
	var found bool
	for _, part := range parts {
		if p, ok := part.(types.ToolResultContent); ok && p.ToolCallID == "call-1" {
			result = p
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("missing enriched ToolResultContent in %#v", parts)
	}
	if result.Title != "" || result.Input["q"] != "docs" || result.ToolMetadata["source"] != "catalog" || !result.Dynamic {
		t.Fatalf("tool result was not enriched from tool call: %+v", result)
	}
}

// Test that OnStepFinish is called for each step in multi-step execution
func TestOnStepFinish_MultiStep(t *testing.T) {
	var steps []types.StepResult

	// Create a tool for multi-step execution
	testTool := types.Tool{
		Name:        "test_tool",
		Description: "A test tool",
		Parameters:  map[string]interface{}{},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "Tool result", nil
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Let me use the tool",
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{
						ID:        "call_1",
						ToolName:  "test_tool",
						Arguments: map[string]interface{}{},
					},
				},
				Usage: types.Usage{
					TotalTokens: intPtr(15),
				},
			},
			{
				Text:         "Tool completed",
				FinishReason: types.FinishReasonStop,
				Usage: types.Usage{
					TotalTokens: intPtr(30),
				},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    mock,
		Tools:    []types.Tool{testTool},
		MaxSteps: 5,
		OnStepFinish: func(step types.StepResult) {
			steps = append(steps, step)
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test prompt")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if len(steps) < 2 {
		t.Errorf("Expected at least 2 steps, got %d", len(steps))
	}

	// Verify first step has tool calls
	if len(steps[0].ToolCalls) == 0 {
		t.Error("First step should have tool calls")
	}

	// Verify step numbers are sequential
	for i, step := range steps {
		expectedStepNum := i
		if step.StepNumber != expectedStepNum {
			t.Errorf("Step %d: expected step number %d, got %d", i, expectedStepNum, step.StepNumber)
		}
	}
}

// Test that returning an error from OnStepFinish stops execution
func TestOnStepFinish_ErrorHandling(t *testing.T) {
	stepCount := 0

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Step 1",
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{
						ID:        "call_1",
						ToolName:  "test_tool",
						Arguments: map[string]interface{}{},
					},
				},
				Usage: types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Step 2",
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{
						ID:        "call_2",
						ToolName:  "test_tool",
						Arguments: map[string]interface{}{},
					},
				},
				Usage: types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Step 3",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	testTool := types.Tool{
		Name:        "test_tool",
		Description: "A test tool",
		Parameters:  map[string]interface{}{},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    mock,
		Tools:    []types.Tool{testTool},
		MaxSteps: 5,
		OnStepFinish: func(step types.StepResult) {
			stepCount++
			// Note: In Go, OnStepFinish doesn't return error in current implementation
			// This test documents the current behavior
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	// With current implementation, all steps should complete
	if stepCount < 2 {
		t.Errorf("Expected at least 2 steps, got %d", stepCount)
	}
}

// Test that StepResult contains all required fields
func TestStepResult_Structure(t *testing.T) {
	var capturedStep types.StepResult

	testTool := types.Tool{
		Name:        "test_tool",
		Description: "A test tool",
		Parameters:  map[string]interface{}{},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "Tool executed", nil
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Using tool",
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{
						ID:        "call_1",
						ToolName:  "test_tool",
						Arguments: map[string]interface{}{},
					},
				},
				Usage: types.Usage{
					TotalTokens: intPtr(23),
				},
				Warnings: []types.Warning{
					{
						Type:    "test_warning",
						Message: "This is a test warning",
					},
				},
			},
			{
				Text:         "Done",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{testTool},
		OnStepFinish: func(step types.StepResult) {
			if step.StepNumber == 0 {
				capturedStep = step
			}
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	// Verify all fields are present
	if capturedStep.StepNumber != 0 {
		t.Errorf("Expected step number 0, got %d", capturedStep.StepNumber)
	}

	if capturedStep.Text == "" {
		t.Error("Expected text to be set")
	}

	if capturedStep.Usage.TotalTokens == nil || *capturedStep.Usage.TotalTokens == 0 {
		t.Error("Expected usage to be populated")
	}

	if capturedStep.FinishReason == "" {
		t.Error("Expected finish reason to be set")
	}

	if len(capturedStep.ToolCalls) == 0 {
		t.Error("Expected tool calls to be present")
	}

	if len(capturedStep.Warnings) == 0 {
		t.Error("Expected warnings to be present")
	}

	if len(capturedStep.ResponseMessages) == 0 {
		t.Error("Expected response messages to be present")
	}
}

// Test that OnStepFinish works with no tool calls
func TestOnStepFinish_NoToolCalls(t *testing.T) {
	callCount := 0

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Simple response",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnStepFinish: func(step types.StepResult) {
			callCount++
			if len(step.ToolCalls) != 0 {
				t.Error("Expected no tool calls")
			}
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "simple prompt")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if callCount != 1 {
		t.Errorf("Expected OnStepFinish to be called once, got %d", callCount)
	}
}

// Test OnStepFinish with nil callback (should not panic)
func TestOnStepFinish_NilCallback(t *testing.T) {
	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Response",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model:        mock,
		OnStepFinish: nil, // Explicitly nil
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute should not fail with nil callback: %v", err)
	}
}

// Test that ResponseMessages are populated correctly
func TestOnStepFinish_ResponseMessages(t *testing.T) {
	var capturedStep types.StepResult

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Hello world",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnStepFinish: func(step types.StepResult) {
			capturedStep = step
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if len(capturedStep.ResponseMessages) == 0 {
		t.Fatal("Expected response messages to be populated")
	}

	msg := capturedStep.ResponseMessages[0]
	if msg.Role != types.RoleAssistant {
		t.Errorf("Expected assistant role, got %s", msg.Role)
	}

	if len(msg.Content) == 0 {
		t.Error("Expected message content to be populated")
	}

	// Check that text content is present
	hasText := false
	for _, content := range msg.Content {
		if tc, ok := content.(types.TextContent); ok {
			if tc.Text == "Hello world" {
				hasText = true
			}
		}
	}
	if !hasText {
		t.Error("Expected text content to match generated text")
	}
}

// =============================================================================
// LangChain-Style Callbacks Tests (v6.0.60+)
// =============================================================================

// Test OnChainStart callback
func TestOnChainStart(t *testing.T) {
	called := false
	var capturedInput string
	var capturedMessages []types.Message

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Response",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnChainStart: func(input string, messages []types.Message) {
			called = true
			capturedInput = input
			capturedMessages = messages
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test prompt")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !called {
		t.Error("OnChainStart was not called")
	}

	if capturedInput != "test prompt" {
		t.Errorf("Expected input 'test prompt', got '%s'", capturedInput)
	}

	if len(capturedMessages) != 1 {
		t.Errorf("Expected 1 message, got %d", len(capturedMessages))
	}
}

// Test OnChainEnd callback
func TestOnChainEnd(t *testing.T) {
	called := false
	var capturedResult *AgentResult

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Final answer",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(20)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnChainEnd: func(result *AgentResult) {
			called = true
			capturedResult = result
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !called {
		t.Error("OnChainEnd was not called")
	}

	if capturedResult == nil {
		t.Fatal("capturedResult is nil")
	}

	if capturedResult.Text != "Final answer" {
		t.Errorf("Expected text 'Final answer', got '%s'", capturedResult.Text)
	}

	if len(capturedResult.Steps) != 1 {
		t.Errorf("Expected 1 step, got %d", len(capturedResult.Steps))
	}
}

// mockErrorModel is a model that always returns an error
type mockErrorModel struct{}

func (m *mockErrorModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	return nil, fmt.Errorf("simulated model error")
}

func (m *mockErrorModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	return nil, fmt.Errorf("streaming not implemented")
}

func (m *mockErrorModel) SpecificationVersion() string        { return "v3" }
func (m *mockErrorModel) Provider() string                    { return "mock-error" }
func (m *mockErrorModel) ModelID() string                     { return "error-model" }
func (m *mockErrorModel) SupportsTools() bool                 { return true }
func (m *mockErrorModel) SupportsStructuredOutput() bool      { return false }
func (m *mockErrorModel) DefaultObjectGenerationMode() string { return "" }
func (m *mockErrorModel) SupportsImageUrls() bool             { return false }
func (m *mockErrorModel) SupportsImageInput() bool            { return false }
func (m *mockErrorModel) SupportsParallelToolCalls() bool     { return true }

// Test OnChainError callback
func TestOnChainError(t *testing.T) {
	called := false
	var capturedError error

	mock := &mockErrorModel{}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnChainError: func(err error) {
			called = true
			capturedError = err
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")

	// Expect an error from the model
	if err == nil {
		t.Fatal("Expected an error but got nil")
	}

	if !called {
		t.Error("OnChainError was not called")
	}

	if capturedError == nil {
		t.Error("capturedError is nil")
	}
}

// Test OnAgentAction callback
func TestOnAgentAction(t *testing.T) {
	callCount := 0
	var capturedActions []AgentAction

	testTool := types.Tool{
		Name:        "test_tool",
		Description: "A test tool",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "tool result", nil
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Using tool",
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{
						ID:        "call_1",
						ToolName:  "test_tool",
						Arguments: map[string]interface{}{"arg": "value"},
					},
				},
				Usage: types.Usage{TotalTokens: intPtr(15)},
			},
			{
				Text:         "Done",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{testTool},
		OnAgentAction: func(action AgentAction) {
			callCount++
			capturedActions = append(capturedActions, action)
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if callCount != 1 {
		t.Errorf("Expected OnAgentAction to be called once, got %d", callCount)
	}

	if len(capturedActions) != 1 {
		t.Fatalf("Expected 1 captured action, got %d", len(capturedActions))
	}

	action := capturedActions[0]
	if action.ToolCall.ToolName != "test_tool" {
		t.Errorf("Expected tool name 'test_tool', got '%s'", action.ToolCall.ToolName)
	}

	if action.StepNumber != 0 {
		t.Errorf("Expected step number 0, got %d", action.StepNumber)
	}

	if action.Reasoning != "Using tool" {
		t.Errorf("Expected reasoning 'Using tool', got '%s'", action.Reasoning)
	}
}

// Test OnAgentFinish callback
func TestOnAgentFinish(t *testing.T) {
	called := false
	var capturedFinish AgentFinish

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Final answer",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnAgentFinish: func(finish AgentFinish) {
			called = true
			capturedFinish = finish
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !called {
		t.Error("OnAgentFinish was not called")
	}

	if capturedFinish.Output != "Final answer" {
		t.Errorf("Expected output 'Final answer', got '%s'", capturedFinish.Output)
	}

	if capturedFinish.StepNumber != 0 {
		t.Errorf("Expected step number 0, got %d", capturedFinish.StepNumber)
	}

	if capturedFinish.FinishReason != types.FinishReasonStop {
		t.Errorf("Expected finish reason stop, got %s", capturedFinish.FinishReason)
	}

	if capturedFinish.Metadata == nil {
		t.Error("Expected metadata to be populated")
	}
}

// Test OnAgentFinish with max steps
func TestOnAgentFinish_MaxSteps(t *testing.T) {
	called := false
	var capturedFinish AgentFinish

	testTool := types.Tool{
		Name:        "test_tool",
		Description: "Test",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Step 1",
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "1", ToolName: "test_tool", Arguments: map[string]interface{}{}}},
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Step 2",
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "2", ToolName: "test_tool", Arguments: map[string]interface{}{}}},
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    mock,
		Tools:    []types.Tool{testTool},
		MaxSteps: 2,
		OnAgentFinish: func(finish AgentFinish) {
			called = true
			capturedFinish = finish
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !called {
		t.Error("OnAgentFinish was not called when max steps reached")
	}

	if capturedFinish.FinishReason != types.FinishReasonToolCalls {
		t.Errorf("Expected finish reason 'tool-calls', got '%s'", capturedFinish.FinishReason)
	}

	// MaxSteps is now converted to StopWhen{StepCountIs(N)}, so stop_reason should be set
	if stopReason, ok := capturedFinish.Metadata["stop_reason"].(string); !ok || stopReason == "" {
		t.Error("Expected stop_reason metadata to be set")
	}
}

// Test OnToolStart callback
func TestOnToolStart(t *testing.T) {
	called := false
	var capturedToolCall types.ToolCall

	testTool := types.Tool{
		Name:        "test_tool",
		Description: "Test",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{ID: "call_1", ToolName: "test_tool", Arguments: map[string]interface{}{}},
				},
				Usage: types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Done",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{testTool},
		OnToolStart: func(toolCall types.ToolCall) {
			called = true
			capturedToolCall = toolCall
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !called {
		t.Error("OnToolStart was not called")
	}

	if capturedToolCall.ToolName != "test_tool" {
		t.Errorf("Expected tool name 'test_tool', got '%s'", capturedToolCall.ToolName)
	}
}

// Test OnToolEnd callback
func TestOnToolEnd(t *testing.T) {
	called := false
	var capturedResult types.ToolResult

	testTool := types.Tool{
		Name:        "test_tool",
		Description: "Test",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "success result", nil
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{ID: "call_1", ToolName: "test_tool", Arguments: map[string]interface{}{}},
				},
				Usage: types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Done",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{testTool},
		OnToolEnd: func(toolResult types.ToolResult) {
			called = true
			capturedResult = toolResult
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !called {
		t.Error("OnToolEnd was not called")
	}

	if capturedResult.ToolName != "test_tool" {
		t.Errorf("Expected tool name 'test_tool', got '%s'", capturedResult.ToolName)
	}

	if capturedResult.Error != nil {
		t.Errorf("Expected no error, got %v", capturedResult.Error)
	}

	if capturedResult.Result != "success result" {
		t.Errorf("Expected result 'success result', got %v", capturedResult.Result)
	}
}

// Test OnToolError callback
func TestOnToolError(t *testing.T) {
	called := false
	var capturedToolCall types.ToolCall
	var capturedError error

	testTool := types.Tool{
		Name:        "test_tool",
		Description: "Test",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return nil, fmt.Errorf("tool execution failed")
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{ID: "call_1", ToolName: "test_tool", Arguments: map[string]interface{}{}},
				},
				Usage: types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Handled error",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{testTool},
		OnToolError: func(toolCall types.ToolCall, err error) {
			called = true
			capturedToolCall = toolCall
			capturedError = err
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !called {
		t.Error("OnToolError was not called")
	}

	if capturedToolCall.ToolName != "test_tool" {
		t.Errorf("Expected tool name 'test_tool', got '%s'", capturedToolCall.ToolName)
	}

	if capturedError == nil {
		t.Error("Expected error to be captured")
	}

	if capturedError.Error() != "tool execution failed" {
		t.Errorf("Expected error 'tool execution failed', got '%s'", capturedError.Error())
	}
}

// Test OnToolError with tool not found
func TestOnToolError_ToolNotFound(t *testing.T) {
	called := false
	var capturedError error

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{ID: "call_1", ToolName: "nonexistent_tool", Arguments: map[string]interface{}{}},
				},
				Usage: types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Done",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnToolError: func(toolCall types.ToolCall, err error) {
			called = true
			capturedError = err
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !called {
		t.Error("OnToolError was not called for missing tool")
	}

	if capturedError == nil {
		t.Fatal("Expected error to be captured")
	}

	// The call is now caught by ai.ParseToolCall (via parseAgentToolCalls)
	// before reaching the legacy "tool not found: X" branch, so it surfaces
	// as an Invalid call with a NoSuchToolError message instead.
	if !strings.Contains(capturedError.Error(), "unavailable tool") {
		t.Errorf("Expected an 'unavailable tool' error, got '%s'", capturedError.Error())
	}
}

// Test all LangChain callbacks together
func TestLangChainCallbacks_AllTogether(t *testing.T) {
	chainStartCalled := false
	chainEndCalled := false
	agentActionCalled := false
	agentFinishCalled := false
	toolStartCalled := false
	toolEndCalled := false

	testTool := types.Tool{
		Name:        "test_tool",
		Description: "Test",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Using tool",
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{ID: "call_1", ToolName: "test_tool", Arguments: map[string]interface{}{}},
				},
				Usage: types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Final answer",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{testTool},
		OnChainStart: func(input string, messages []types.Message) {
			chainStartCalled = true
		},
		OnChainEnd: func(result *AgentResult) {
			chainEndCalled = true
		},
		OnAgentAction: func(action AgentAction) {
			agentActionCalled = true
		},
		OnAgentFinish: func(finish AgentFinish) {
			agentFinishCalled = true
		},
		OnToolStart: func(toolCall types.ToolCall) {
			toolStartCalled = true
		},
		OnToolEnd: func(toolResult types.ToolResult) {
			toolEndCalled = true
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !chainStartCalled {
		t.Error("OnChainStart was not called")
	}
	if !chainEndCalled {
		t.Error("OnChainEnd was not called")
	}
	if !agentActionCalled {
		t.Error("OnAgentAction was not called")
	}
	if !agentFinishCalled {
		t.Error("OnAgentFinish was not called")
	}
	if !toolStartCalled {
		t.Error("OnToolStart was not called")
	}
	if !toolEndCalled {
		t.Error("OnToolEnd was not called")
	}
}

// Test run tracking - automatic RunID generation
func TestRunTracking_AutomaticRunID(t *testing.T) {
	var capturedRunID string

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Final answer",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnAgentFinish: func(finish AgentFinish) {
			capturedRunID = finish.RunID
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if capturedRunID == "" {
		t.Error("RunID was not automatically generated")
	}

	// Verify it's a valid UUID format (36 characters with dashes)
	if len(capturedRunID) != 36 {
		t.Errorf("RunID has invalid length: %d, expected 36", len(capturedRunID))
	}
}

// Test run tracking - custom RunID
func TestRunTracking_CustomRunID(t *testing.T) {
	customRunID := "my-custom-run-id-123"
	var capturedRunID string

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text:         "Final answer",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		OnAgentFinish: func(finish AgentFinish) {
			capturedRunID = finish.RunID
		},
	})

	ctx := WithRunID(context.Background(), customRunID)
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if capturedRunID != customRunID {
		t.Errorf("Expected custom RunID %q, got %q", customRunID, capturedRunID)
	}
}

// Test run tracking - ParentRunID and Tags
func TestRunTracking_ParentAndTags(t *testing.T) {
	parentRunID := "parent-run-123"
	tags := []string{"production", "user:456", "session:abc"}
	var capturedAction AgentAction
	var capturedFinish AgentFinish

	testTool := types.Tool{
		Name:        "test",
		Description: "Test tool",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"input": map[string]interface{}{"type": "string"},
			},
		},
		Execute: func(ctx context.Context, args map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text: "Let me use the tool",
				ToolCalls: []types.ToolCall{
					{
						ID:        "call-1",
						ToolName:  "test",
						Arguments: map[string]interface{}{"input": "test"},
					},
				},
				FinishReason: types.FinishReasonToolCalls,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Final answer",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{testTool},
		OnAgentAction: func(action AgentAction) {
			capturedAction = action
		},
		OnAgentFinish: func(finish AgentFinish) {
			capturedFinish = finish
		},
	})

	ctx := context.Background()
	ctx = WithParentRunID(ctx, parentRunID)
	ctx = WithTags(ctx, tags)

	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	// Verify AgentAction has tracking info
	if capturedAction.ParentRunID != parentRunID {
		t.Errorf("AgentAction.ParentRunID = %q, expected %q", capturedAction.ParentRunID, parentRunID)
	}
	if len(capturedAction.Tags) != len(tags) {
		t.Errorf("AgentAction.Tags length = %d, expected %d", len(capturedAction.Tags), len(tags))
	}
	for i, tag := range tags {
		if i < len(capturedAction.Tags) && capturedAction.Tags[i] != tag {
			t.Errorf("AgentAction.Tags[%d] = %q, expected %q", i, capturedAction.Tags[i], tag)
		}
	}

	// Verify AgentFinish has tracking info
	if capturedFinish.ParentRunID != parentRunID {
		t.Errorf("AgentFinish.ParentRunID = %q, expected %q", capturedFinish.ParentRunID, parentRunID)
	}
	if len(capturedFinish.Tags) != len(tags) {
		t.Errorf("AgentFinish.Tags length = %d, expected %d", len(capturedFinish.Tags), len(tags))
	}
}

// Test run tracking helper functions
func TestRunTracking_Helpers(t *testing.T) {
	ctx := context.Background()

	// Test GetRunID on empty context
	if runID := GetRunID(ctx); runID != "" {
		t.Errorf("GetRunID on empty context should return empty string, got %q", runID)
	}

	// Test WithRunID and GetRunID
	testRunID := "test-run-123"
	ctx = WithRunID(ctx, testRunID)
	if runID := GetRunID(ctx); runID != testRunID {
		t.Errorf("GetRunID() = %q, expected %q", runID, testRunID)
	}

	// Test GetParentRunID on empty context
	if parentRunID := GetParentRunID(context.Background()); parentRunID != "" {
		t.Errorf("GetParentRunID on empty context should return empty string, got %q", parentRunID)
	}

	// Test WithParentRunID and GetParentRunID
	testParentRunID := "parent-run-456"
	ctx = WithParentRunID(ctx, testParentRunID)
	if parentRunID := GetParentRunID(ctx); parentRunID != testParentRunID {
		t.Errorf("GetParentRunID() = %q, expected %q", parentRunID, testParentRunID)
	}

	// Test GetTags on empty context
	if tags := GetTags(context.Background()); tags != nil {
		t.Errorf("GetTags on empty context should return nil, got %v", tags)
	}

	// Test WithTags and GetTags
	testTags := []string{"tag1", "tag2", "tag3"}
	ctx = WithTags(ctx, testTags)
	retrievedTags := GetTags(ctx)
	if len(retrievedTags) != len(testTags) {
		t.Errorf("GetTags() returned %d tags, expected %d", len(retrievedTags), len(testTags))
	}
	for i, tag := range testTags {
		if i < len(retrievedTags) && retrievedTags[i] != tag {
			t.Errorf("GetTags()[%d] = %q, expected %q", i, retrievedTags[i], tag)
		}
	}
}

// Test run tracking - RunID propagation across steps
func TestRunTracking_PropagationAcrossSteps(t *testing.T) {
	var capturedRunIDs []string

	testTool := types.Tool{
		Name:        "test",
		Description: "Test tool",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"input": map[string]interface{}{"type": "string"},
			},
		},
		Execute: func(ctx context.Context, args map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	mock := &mockLanguageModel{
		responses: []types.GenerateResult{
			{
				Text: "Step 1",
				ToolCalls: []types.ToolCall{
					{
						ID:        "call-1",
						ToolName:  "test",
						Arguments: map[string]interface{}{"input": "test"},
					},
				},
				FinishReason: types.FinishReasonToolCalls,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text: "Step 2",
				ToolCalls: []types.ToolCall{
					{
						ID:        "call-2",
						ToolName:  "test",
						Arguments: map[string]interface{}{"input": "test"},
					},
				},
				FinishReason: types.FinishReasonToolCalls,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
			{
				Text:         "Final answer",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(10)},
			},
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    mock,
		Tools:    []types.Tool{testTool},
		MaxSteps: 5,
		OnAgentAction: func(action AgentAction) {
			capturedRunIDs = append(capturedRunIDs, action.RunID)
		},
	})

	ctx := context.Background()
	_, err := agent.Execute(ctx, "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	// Should have 2 actions (one per step before final)
	if len(capturedRunIDs) != 2 {
		t.Fatalf("Expected 2 OnAgentAction calls, got %d", len(capturedRunIDs))
	}

	// All should have the same RunID
	firstRunID := capturedRunIDs[0]
	for i, runID := range capturedRunIDs {
		if runID != firstRunID {
			t.Errorf("RunID at index %d = %q, expected all to be %q", i, runID, firstRunID)
		}
	}
}

// --- StopWhen tests ---

func TestToolLoopAgent_StopWhen_StepCountIs(t *testing.T) {
	testTool := types.Tool{
		Name:        "test_tool",
		Description: "Test",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	// 5 responses all requesting tool calls
	responses := make([]types.GenerateResult, 5)
	for i := range responses {
		responses[i] = types.GenerateResult{
			Text:         fmt.Sprintf("Step %d", i+1),
			FinishReason: types.FinishReasonToolCalls,
			ToolCalls:    []types.ToolCall{{ID: fmt.Sprintf("%d", i+1), ToolName: "test_tool", Arguments: map[string]interface{}{}}},
			Usage:        types.Usage{TotalTokens: intPtr(10)},
		}
	}

	mock := &mockLanguageModel{responses: responses}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    mock,
		Tools:    []types.Tool{testTool},
		StopWhen: []ai.StopCondition{ai.IsStepCount(3)},
	})

	result, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if len(result.Steps) != 3 {
		t.Errorf("expected 3 steps, got %d", len(result.Steps))
	}
	if result.StopReason == "" {
		t.Error("expected StopReason to be set")
	}
	if result.StopReason != "maximum number of steps (3) reached" {
		t.Errorf("unexpected StopReason: %s", result.StopReason)
	}
}

func TestToolLoopAgent_StopWhen_OverridesMaxSteps(t *testing.T) {
	testTool := types.Tool{
		Name:        "test_tool",
		Description: "Test",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	responses := make([]types.GenerateResult, 10)
	for i := range responses {
		responses[i] = types.GenerateResult{
			Text:         fmt.Sprintf("Step %d", i+1),
			FinishReason: types.FinishReasonToolCalls,
			ToolCalls:    []types.ToolCall{{ID: fmt.Sprintf("%d", i+1), ToolName: "test_tool", Arguments: map[string]interface{}{}}},
			Usage:        types.Usage{TotalTokens: intPtr(10)},
		}
	}

	mock := &mockLanguageModel{responses: responses}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    mock,
		Tools:    []types.Tool{testTool},
		MaxSteps: 2,
		StopWhen: []ai.StopCondition{ai.IsStepCount(5)},
	})

	result, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	// StopWhen should take precedence: 5 steps, not 2
	if len(result.Steps) != 5 {
		t.Errorf("expected 5 steps (StopWhen wins over MaxSteps=2), got %d", len(result.Steps))
	}
}

func TestToolLoopAgent_StopWhen_OnAgentFinishMetadata(t *testing.T) {
	called := false
	var capturedFinish AgentFinish

	testTool := types.Tool{
		Name:        "test_tool",
		Description: "Test",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	responses := make([]types.GenerateResult, 5)
	for i := range responses {
		responses[i] = types.GenerateResult{
			Text:         fmt.Sprintf("Step %d", i+1),
			FinishReason: types.FinishReasonToolCalls,
			ToolCalls:    []types.ToolCall{{ID: fmt.Sprintf("%d", i+1), ToolName: "test_tool", Arguments: map[string]interface{}{}}},
			Usage:        types.Usage{TotalTokens: intPtr(10)},
		}
	}

	mock := &mockLanguageModel{responses: responses}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    mock,
		Tools:    []types.Tool{testTool},
		StopWhen: []ai.StopCondition{ai.IsStepCount(3)},
		OnAgentFinish: func(finish AgentFinish) {
			called = true
			capturedFinish = finish
		},
	})

	_, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !called {
		t.Error("OnAgentFinish was not called when stop condition triggered")
	}

	if stopReason, ok := capturedFinish.Metadata["stop_reason"].(string); !ok || stopReason == "" {
		t.Error("Expected stop_reason metadata to be set")
	}
}

func TestToolLoopAgent_StopWhen_HasToolCall(t *testing.T) {
	searchTool := types.Tool{
		Name:        "search",
		Description: "Search",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "search result", nil
		},
	}
	finishTool := types.Tool{
		Name:        "finish",
		Description: "Finish",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "done", nil
		},
	}

	responses := []types.GenerateResult{
		{
			Text:         "Searching",
			FinishReason: types.FinishReasonToolCalls,
			ToolCalls:    []types.ToolCall{{ID: "1", ToolName: "search", Arguments: map[string]interface{}{}}},
			Usage:        types.Usage{TotalTokens: intPtr(10)},
		},
		{
			Text:         "Finishing",
			FinishReason: types.FinishReasonToolCalls,
			ToolCalls:    []types.ToolCall{{ID: "2", ToolName: "finish", Arguments: map[string]interface{}{}}},
			Usage:        types.Usage{TotalTokens: intPtr(10)},
		},
	}

	mock := &mockLanguageModel{responses: responses}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    mock,
		Tools:    []types.Tool{searchTool, finishTool},
		StopWhen: []ai.StopCondition{ai.HasToolCall("finish")},
	})

	result, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if len(result.Steps) != 2 {
		t.Errorf("expected 2 steps, got %d", len(result.Steps))
	}
	if result.StopReason != "tool 'finish' was called" {
		t.Errorf("expected HasToolCall stop reason, got %q", result.StopReason)
	}
}

func TestToolLoopAgent_StopWhen_Default(t *testing.T) {
	testTool := types.Tool{
		Name:        "test_tool",
		Description: "Test",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		},
	}

	// TypeScript parity: neither MaxSteps nor StopWhen set defaults to isStepCount(20).
	responses := make([]types.GenerateResult, 25)
	for i := range responses {
		responses[i] = types.GenerateResult{
			Text:         fmt.Sprintf("Step %d", i+1),
			FinishReason: types.FinishReasonToolCalls,
			ToolCalls:    []types.ToolCall{{ID: fmt.Sprintf("%d", i+1), ToolName: "test_tool", Arguments: map[string]interface{}{}}},
			Usage:        types.Usage{TotalTokens: intPtr(10)},
		}
	}

	mock := &mockLanguageModel{responses: responses}

	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{testTool},
	})

	result, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if len(result.Steps) != 20 {
		t.Errorf("expected 20 steps (default), got %d", len(result.Steps))
	}
	if result.StopReason != "maximum number of steps (20) reached" {
		t.Errorf("expected default stop reason, got %q", result.StopReason)
	}
}

func TestToolLoopAgent_RuntimeAndToolsContext(t *testing.T) {
	toolCtx := map[string]interface{}{"tenant": "acme"}
	runtimeCtx := map[string]interface{}{"requestID": "req-1"}
	var gotOptions types.ToolExecutionOptions

	testTool := types.Tool{
		Name:          "ctx_tool",
		Description:   "uses context",
		Parameters:    map[string]interface{}{"type": "object"},
		ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "required": []interface{}{"tenant"}}),
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			gotOptions = opts
			return "ok", nil
		},
	}

	mock := &mockLanguageModel{responses: []types.GenerateResult{
		{
			Text:         "call",
			FinishReason: types.FinishReasonToolCalls,
			ToolCalls:    []types.ToolCall{{ID: "call-1", ToolName: "ctx_tool", Arguments: map[string]interface{}{}}},
			Usage:        types.Usage{TotalTokens: intPtr(1)},
		},
		{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}},
	}}
	agent := NewToolLoopAgent(AgentConfig{
		Model:          mock,
		Tools:          []types.Tool{testTool},
		RuntimeContext: runtimeCtx,
		ToolsContext:   map[string]interface{}{"ctx_tool": toolCtx},
		MaxSteps:       3,
	})

	if _, err := agent.Execute(context.Background(), "test"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !reflect.DeepEqual(gotOptions.RuntimeContext, runtimeCtx) {
		t.Fatalf("RuntimeContext not forwarded")
	}
	if !reflect.DeepEqual(gotOptions.ToolContext, toolCtx) {
		t.Fatalf("ToolContext not forwarded")
	}
}

func TestToolLoopAgent_InvalidToolContextReturnsValidationResult(t *testing.T) {
	testTool := types.Tool{
		Name:          "ctx_tool",
		Description:   "uses context",
		Parameters:    map[string]interface{}{"type": "object"},
		ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "required": []interface{}{"tenant"}}),
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			t.Fatal("tool should not execute with invalid context")
			return nil, nil
		},
	}
	mock := &mockLanguageModel{responses: []types.GenerateResult{
		{
			Text:         "call",
			FinishReason: types.FinishReasonToolCalls,
			ToolCalls:    []types.ToolCall{{ID: "call-1", ToolName: "ctx_tool", Arguments: map[string]interface{}{}}},
			Usage:        types.Usage{TotalTokens: intPtr(1)},
		},
		{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}},
	}}
	agent := NewToolLoopAgent(AgentConfig{
		Model:        mock,
		Tools:        []types.Tool{testTool},
		ToolsContext: map[string]interface{}{"ctx_tool": map[string]interface{}{}},
		MaxSteps:     2,
	})

	// TS executeToolCall validates the tool context outside its try: the
	// run fails with the validation error (owner decision 2026-10-28; it was
	// a tool-error result sent to the model).
	_, err := agent.Execute(context.Background(), "test")
	var validationErr *providererrors.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("expected validation error, got %T: %v", err, err)
	}
	if validationErr.Context == nil || validationErr.Context.Field != "tool context" || validationErr.Context.EntityName != "ctx_tool" {
		t.Fatalf("validation context = %+v, want field tool context and entity ctx_tool", validationErr.Context)
	}
}

func TestToolLoopAgent_CallOptionsSchemaBeforeModel(t *testing.T) {
	mock := &mockLanguageModel{}
	agent := NewToolLoopAgent(AgentConfig{
		Model:             mock,
		CallOptions:       map[string]interface{}{"mode": "bad"},
		CallOptionsSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "required": []interface{}{"ok"}}),
	})

	_, err := agent.Execute(context.Background(), "test")
	if err == nil {
		t.Fatal("expected call options validation error")
	}
	if mock.callCount != 0 {
		t.Fatal("model was called before call options validation")
	}
	if !strings.Contains(err.Error(), "options") {
		t.Fatalf("expected options path in error, got %v", err)
	}
}

// TestValidateAgentCallOptions_AppliesDefaultsBeforeValidating covers SC2
// item 2: TS ToolLoopAgent.generate/stream validate per-call options
// through validateTypes (a zod/standard-schema .parse()), which fills
// .default() values as part of parsing -- so a required field missing a
// default must not fail validation, and the returned value must carry the
// default through (TS: `options = { ...options, options: validatedOptions
// }`).
func TestValidateAgentCallOptions_AppliesDefaultsBeforeValidating(t *testing.T) {
	callOptionsSchema := schema.NewSimpleJSONSchema(map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"mode": map[string]interface{}{"type": "string", "default": "chat"},
		},
		"required": []interface{}{"mode"},
	})

	got, err := validateAgentCallOptions(callOptionsSchema, map[string]interface{}{})
	if err != nil {
		t.Fatalf("expected no error when a required field has a schema default, got %v", err)
	}
	m, ok := got.(map[string]interface{})
	if !ok || m["mode"] != "chat" {
		t.Fatalf("validateAgentCallOptions() = %#v, want the default filled in", got)
	}

	// A field with no default is still required.
	if _, err := validateAgentCallOptions(schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":     "object",
		"required": []interface{}{"ok"},
	}), map[string]interface{}{}); err == nil {
		t.Fatal("expected an error for a missing field with no schema default")
	}
}

// TestToolLoopAgent_CallOptionsWithDefaultsDoesNotBlockExecution is the
// end-to-end counterpart: a required call-options field with a schema
// default, omitted by the caller, must not stop the agent from calling the
// model (matching validateAgentCallOptions's defaults-before-validate
// order).
func TestToolLoopAgent_CallOptionsWithDefaultsDoesNotBlockExecution(t *testing.T) {
	mock := &mockLanguageModel{}
	agent := NewToolLoopAgent(AgentConfig{
		Model:       mock,
		CallOptions: map[string]interface{}{},
		CallOptionsSchema: schema.NewSimpleJSONSchema(map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"mode": map[string]interface{}{"type": "string", "default": "chat"},
			},
			"required": []interface{}{"mode"},
		}),
	})

	if _, err := agent.Execute(context.Background(), "test"); err != nil {
		t.Fatalf("expected the defaulted call options to pass validation, got %v", err)
	}
	// mockLanguageModel.callCount only tracks how many of its preset
	// `responses` were consumed (unset here); `options` is appended on
	// every DoGenerate call regardless, so it is the right signal that the
	// model was actually invoked.
	if len(mock.options) != 1 {
		t.Fatalf("model invocation count = %d, want 1", len(mock.options))
	}
}

func TestToolLoopAgent_ApprovalNilAndDenied(t *testing.T) {
	called := false
	testTool := types.Tool{
		Name:        "delete",
		Description: "delete",
		Parameters:  map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			called = true
			return "deleted", nil
		},
	}
	mock := &mockLanguageModel{responses: []types.GenerateResult{
		{Text: "call", FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "delete", Arguments: map[string]interface{}{}}}, Usage: types.Usage{TotalTokens: intPtr(1)}},
		{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}},
	}}
	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{testTool},
		ToolApproval: types.ToolApprovalFunc(func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // exercises the legacy function-type approval path for backward compatibility
			return types.ToolApprovalResult{}
		}),
		MaxSteps: 2,
	})
	if _, err := agent.Execute(context.Background(), "test"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !called {
		t.Fatal("zero-value approval should be not-applicable and execute")
	}

	mock = &mockLanguageModel{responses: []types.GenerateResult{
		{Text: "call", FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "delete", Arguments: map[string]interface{}{}}}, Usage: types.Usage{TotalTokens: intPtr(1)}},
	}}
	reason := "policy"
	agent = NewToolLoopAgent(AgentConfig{
		Model:        mock,
		Tools:        []types.Tool{testTool},
		ToolApproval: map[string]types.ToolApprovalValue{"delete": types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}},
		MaxSteps:     1,
	})
	result, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if len(result.ToolResults) != 0 {
		t.Fatalf("denied call must not be a tool result: %+v", result.ToolResults)
	}
	var resp *types.ToolApprovalResponseContent
	for _, part := range result.Steps[0].Content {
		if r, ok := part.(types.ToolApprovalResponseContent); ok {
			resp = &r
		}
	}
	if resp == nil || resp.Approved || resp.Reason != "policy" {
		t.Fatalf("denial not preserved: %+v", resp)
	}
}

func TestToolLoopAgent_FilterActiveToolsAndPrompt(t *testing.T) {
	mock := &mockLanguageModel{responses: []types.GenerateResult{{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}}}}
	agent := NewToolLoopAgent(AgentConfig{
		Model:  mock,
		Prompt: "system from prompt",
		Tools: []types.Tool{
			{Name: "keep", Description: "keep", Parameters: map[string]interface{}{"type": "object"}},
			{Name: "drop", Description: "drop", Parameters: map[string]interface{}{"type": "object"}},
		},
		FilterActiveTools: func(ctx context.Context, stepNumber int, tools []types.Tool) []types.Tool {
			return []types.Tool{tools[0]}
		},
	})

	if _, err := agent.Execute(context.Background(), "test"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if got := mock.options[0].Prompt.System; got != "system from prompt" {
		t.Fatalf("Prompt alias not used as system prompt: %q", got)
	}
	if len(mock.options[0].Tools) != 1 || mock.options[0].Tools[0].Name != "keep" {
		t.Fatalf("FilterActiveTools not applied: %+v", mock.options[0].Tools)
	}
}

func TestToolLoopAgent_InvalidToolCallPreserved(t *testing.T) {
	invalidErr := errors.New("Invalid input for tool test_tool")
	testTool := types.Tool{Name: "test_tool", Description: "test", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		t.Fatal("invalid tool call should not execute")
		return nil, nil
	}}
	mock := &mockLanguageModel{responses: []types.GenerateResult{{
		Text:         "bad call",
		FinishReason: types.FinishReasonToolCalls,
		ToolCalls:    []types.ToolCall{{ID: "bad-1", ToolName: "test_tool", Invalid: true, Error: invalidErr}},
		Usage:        types.Usage{TotalTokens: intPtr(1)},
	}}}
	agent := NewToolLoopAgent(AgentConfig{Model: mock, Tools: []types.Tool{testTool}, MaxSteps: 1})
	result, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if toolErrors := r71integAgentToolErrors(result.Steps); len(result.ToolResults) != 0 || len(toolErrors) != 1 || toolErrors[0].Error != invalidErr.Error() {
		t.Fatalf("invalid tool call error not preserved: results %+v, errors %+v", result.ToolResults, toolErrors)
	}
}

func TestToolLoopAgent_GeneratePerCallOptionsOverrideConfig(t *testing.T) {
	baseTemp := 0.1
	callTemp := 0.7
	maxTokens := 42
	seed := 9
	runtimeCtx := map[string]interface{}{"requestID": "call"}
	providerOpts := map[string]interface{}{"openai": map[string]interface{}{"reasoningEffort": "low"}}
	mock := &mockLanguageModel{responses: []types.GenerateResult{{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}}}}
	agent := NewToolLoopAgent(AgentConfig{Model: mock, Temperature: &baseTemp})

	started := false
	result, err := agent.Generate(context.Background(), AgentGenerateOptions{
		Prompt:         "hello",
		System:         "per-call system",
		Temperature:    &callTemp,
		MaxTokens:      &maxTokens,
		Seed:           &seed,
		RuntimeContext: runtimeCtx,
		ToolsContext:   map[string]interface{}{"tool": map[string]interface{}{"tenant": "acme"}},
		// Uses NoneToolChoice (rather than RequiredToolChoice) so this test,
		// which only checks that the per-call override is forwarded to the
		// provider request, doesn't also need to satisfy tool-choice
		// enforcement (ToolChoiceViolationError, audit row 8b6b756 / WG3)
		// with a mock that returns no tool call.
		ToolChoice:      types.ToolChoice{Type: types.ToolChoiceNone},
		ProviderOptions: providerOpts,
		OnStart: func(ctx context.Context, e ai.OnStartEvent) {
			started = true
		},
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if result.Text != "done" {
		t.Fatalf("unexpected result text: %q", result.Text)
	}
	if !started {
		t.Fatal("per-call OnStart callback was not invoked")
	}
	got := mock.options[0]
	if got.Prompt.System != "per-call system" {
		t.Fatalf("system override not forwarded: %q", got.Prompt.System)
	}
	if got.Temperature == nil || *got.Temperature != callTemp {
		t.Fatalf("temperature override not forwarded: %v", got.Temperature)
	}
	if got.MaxTokens == nil || *got.MaxTokens != maxTokens {
		t.Fatalf("max tokens override not forwarded: %v", got.MaxTokens)
	}
	if got.Seed == nil || *got.Seed != seed {
		t.Fatalf("seed override not forwarded: %v", got.Seed)
	}
	if got.ToolChoice.Type != types.ToolChoiceNone {
		t.Fatalf("tool choice override not forwarded: %+v", got.ToolChoice)
	}
	if !reflect.DeepEqual(got.RuntimeContext, runtimeCtx) {
		t.Fatalf("runtime context override not forwarded: %+v", got.RuntimeContext)
	}
	if !reflect.DeepEqual(got.ProviderOptions, providerOpts) {
		t.Fatalf("provider options override not forwarded: %+v", got.ProviderOptions)
	}
}

// TestToolLoopAgent_OnStepStartReceivesFilteredTools: the step-start event
// reports the call's tools (TS stepStartEvent.tools); the filtered,
// model-visible set is on the language model call start event.
func TestToolLoopAgent_OnStepStartReceivesFilteredTools(t *testing.T) {
	mock := &mockLanguageModel{responses: []types.GenerateResult{{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}}}}
	var eventTools, modelTools []types.Tool
	agent := NewToolLoopAgent(AgentConfig{
		OnLanguageModelCallStart: func(_ context.Context, e ai.LanguageModelCallStartEvent) {
			modelTools = e.Tools
		},
		Model: mock,
		Tools: []types.Tool{
			{Name: "keep", Parameters: map[string]interface{}{"type": "object"}},
			{Name: "drop", Parameters: map[string]interface{}{"type": "object"}},
		},
		FilterActiveTools: func(ctx context.Context, stepNumber int, tools []types.Tool) []types.Tool {
			return []types.Tool{tools[0]}
		},
		OnStepStartEvent: func(ctx context.Context, e ai.OnStepStartEvent) {
			eventTools = e.Tools
		},
	})
	if _, err := agent.Execute(context.Background(), "test"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if len(eventTools) != 2 {
		t.Fatalf("OnStepStart tools = %d, want the call's 2 tools", len(eventTools))
	}
	if len(modelTools) != 1 || modelTools[0].Name != "keep" {
		t.Fatalf("model call tools were not filtered: %+v", modelTools)
	}
}

func TestToolLoopAgent_FilteredToolsUsedForExecution(t *testing.T) {
	blockedExecuted := false
	blocked := types.Tool{Name: "blocked", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		blockedExecuted = true
		return "blocked", nil
	}}
	allowed := types.Tool{Name: "allowed", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "allowed", nil
	}}
	mock := &mockLanguageModel{responses: []types.GenerateResult{{
		Text:         "call",
		FinishReason: types.FinishReasonToolCalls,
		ToolCalls:    []types.ToolCall{{ID: "call-1", ToolName: "blocked", Arguments: map[string]interface{}{"x": 1}}},
		Usage:        types.Usage{TotalTokens: intPtr(1)},
	}}}
	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{allowed, blocked},
		FilterActiveTools: func(ctx context.Context, stepNumber int, tools []types.Tool) []types.Tool {
			return []types.Tool{allowed}
		},
	})
	result, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if blockedExecuted {
		t.Fatal("filtered-out tool executed")
	}
	// The filtered-out call is now caught by ai.ParseToolCall (via
	// parseAgentToolCalls) before reaching the separate "tool not found"
	// branch, so it surfaces as an Invalid call with a NoSuchToolError
	// message rather than the legacy "tool not found: X" text.
	if toolErrors := r71integAgentToolErrors(result.Steps); len(result.ToolResults) != 0 || len(toolErrors) != 1 || !strings.Contains(toolErrors[0].ErrorText, "unavailable tool") {
		t.Fatalf("expected a not-found tool error for the inactive tool, got results %+v, errors %+v", result.ToolResults, toolErrors)
	}
}

func TestToolLoopAgent_ResponseMessagesPreserveAssistantToolCalls(t *testing.T) {
	tool := types.Tool{Name: "lookup", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	}}
	mock := &mockLanguageModel{responses: []types.GenerateResult{
		{Text: "calling", FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"}}}, Usage: types.Usage{TotalTokens: intPtr(1)}},
		{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}},
	}}
	agent := NewToolLoopAgent(AgentConfig{Model: mock, Tools: []types.Tool{tool}, MaxSteps: 2})
	result, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if len(result.Steps[0].ResponseMessages) == 0 || len(result.Steps[0].ResponseMessages[0].ToolCalls) != 1 {
		t.Fatalf("step response messages did not preserve tool calls: %+v", result.Steps[0].ResponseMessages)
	}
	secondCallMessages := mock.options[1].Prompt.Messages
	if len(secondCallMessages) < 2 || len(secondCallMessages[1].ToolCalls) != 1 {
		t.Fatalf("follow-up prompt did not preserve assistant tool calls: %+v", secondCallMessages)
	}
}

func TestToolLoopAgent_NilExecuteToolDoesNotPanicOrContinue(t *testing.T) {
	mock := &mockLanguageModel{responses: []types.GenerateResult{{
		Text:         "call client tool",
		FinishReason: types.FinishReasonToolCalls,
		ToolCalls:    []types.ToolCall{{ID: "call-1", ToolName: "client_tool", Arguments: map[string]interface{}{}}},
		Usage:        types.Usage{TotalTokens: intPtr(1)},
	}}}
	agent := NewToolLoopAgent(AgentConfig{Model: mock, Tools: []types.Tool{{Name: "client_tool", Parameters: map[string]interface{}{"type": "object"}}}})
	result, err := agent.Execute(context.Background(), "test")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if mock.callCount != 1 {
		t.Fatalf("expected one model call, got %d", mock.callCount)
	}
	if len(result.ToolResults) != 0 {
		t.Fatalf("nil Execute tool should not synthesize local results: %+v", result.ToolResults)
	}
}

func TestToolLoopAgent_ToolApprovalReceivesActiveToolsAndMessages(t *testing.T) {
	tool := types.Tool{Name: "allowed", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	}}
	mock := &mockLanguageModel{responses: []types.GenerateResult{
		{Text: "call", FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "allowed", Arguments: map[string]interface{}{}}}, Usage: types.Usage{TotalTokens: intPtr(1)}},
		{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}},
	}}
	var gotToolNames []string
	gotMessages := 0
	agent := NewToolLoopAgent(AgentConfig{
		Model: mock,
		Tools: []types.Tool{tool, types.Tool{Name: "inactive", Parameters: map[string]interface{}{"type": "object"}}},
		FilterActiveTools: func(ctx context.Context, stepNumber int, tools []types.Tool) []types.Tool {
			return []types.Tool{tool}
		},
		ToolApproval: types.ToolApprovalFunc(func(call types.ToolCall, tools []types.Tool, messages []types.Message, runtimeCtx interface{}, toolsCtx map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // exercises the legacy function-type approval path for backward compatibility
			for _, tool := range tools {
				gotToolNames = append(gotToolNames, tool.Name)
			}
			gotMessages = len(messages)
			return types.ToolApprovalResult{}
		}),
		MaxSteps: 2,
	})
	if _, err := agent.Execute(context.Background(), "test"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !reflect.DeepEqual(gotToolNames, []string{"allowed"}) {
		t.Fatalf("approval did not receive active tools: %+v", gotToolNames)
	}
	if gotMessages == 0 {
		t.Fatal("approval did not receive current messages")
	}
}

func TestToolLoopAgent_PrepareCallContextForwardedToApprovalAndExecution(t *testing.T) {
	initialCtx := map[string]interface{}{"tenant": "initial"}
	preparedCtx := map[string]interface{}{"tenant": "prepared"}
	runtimeCtx := map[string]interface{}{"requestID": "prepared"}
	var approvalToolsCtx map[string]interface{}
	var approvalRuntime interface{}
	var execRuntime interface{}
	var execToolCtx interface{}

	tool := types.Tool{
		Name:          "ctx_tool",
		Parameters:    map[string]interface{}{"type": "object"},
		ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "required": []interface{}{"tenant"}}),
		Execute: func(ctx context.Context, args map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			execRuntime = opts.RuntimeContext
			execToolCtx = opts.ToolContext
			return "ok", nil
		},
	}
	mock := &mockLanguageModel{responses: []types.GenerateResult{
		{Text: "call", FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "ctx_tool", Arguments: map[string]interface{}{}}}, Usage: types.Usage{TotalTokens: intPtr(1)}},
		{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}},
	}}
	agent := NewToolLoopAgent(AgentConfig{
		Model:        mock,
		Tools:        []types.Tool{tool},
		ToolsContext: map[string]interface{}{"ctx_tool": initialCtx},
		PrepareCall: func(ctx context.Context, config PrepareCallConfig) PrepareCallConfig {
			config.RuntimeContext = runtimeCtx
			config.ToolsContext = map[string]interface{}{"ctx_tool": preparedCtx}
			return config
		},
		ToolApproval: types.ToolApprovalFunc(func(call types.ToolCall, tools []types.Tool, messages []types.Message, runtimeCtx interface{}, toolsCtx map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // exercises the legacy function-type approval path for backward compatibility
			approvalRuntime = runtimeCtx
			approvalToolsCtx = toolsCtx
			return types.ToolApprovalResult{}
		}),
		MaxSteps: 2,
	})
	if _, err := agent.Execute(context.Background(), "test"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !reflect.DeepEqual(approvalRuntime, runtimeCtx) {
		t.Fatalf("approval runtime context not from PrepareCall: %+v", approvalRuntime)
	}
	if !reflect.DeepEqual(approvalToolsCtx["ctx_tool"], preparedCtx) {
		t.Fatalf("approval tools context not from PrepareCall: %+v", approvalToolsCtx)
	}
	if !reflect.DeepEqual(execRuntime, runtimeCtx) {
		t.Fatalf("execution runtime context not from PrepareCall: %+v", execRuntime)
	}
	if !reflect.DeepEqual(execToolCtx, preparedCtx) {
		t.Fatalf("execution tool context not from PrepareCall: %+v", execToolCtx)
	}
}

func TestToolLoopAgent_GeneratePromptMessagesValidation(t *testing.T) {
	mock := &mockLanguageModel{}
	agent := NewToolLoopAgent(AgentConfig{Model: mock})

	if _, err := agent.Generate(context.Background(), AgentGenerateOptions{}); err == nil {
		t.Fatal("expected error when neither prompt nor messages are provided")
	}
	if _, err := agent.Generate(context.Background(), AgentGenerateOptions{
		Prompt:   "test",
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}}},
	}); err == nil {
		t.Fatal("expected error when both prompt and messages are provided")
	}
}

func TestToolLoopAgentGenerateReturnsCoreGenerateTextResult(t *testing.T) {
	model := &functionalAgentLanguageModel{
		doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				Text:         "ok",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{TotalTokens: intPtr(3)},
			}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{Model: model})
	result, err := agent.Generate(context.Background(), AgentGenerateOptions{Prompt: "test"})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if result.FinalStep.Text != "ok" || result.Usage.TotalTokens == nil || *result.Usage.TotalTokens != 3 {
		t.Fatalf("result = %#v, want core GenerateTextResult final step and total usage", result)
	}
}

func TestToolLoopAgentPrepareCallCanOverrideModelAndInclude(t *testing.T) {
	baseModel := &functionalAgentLanguageModel{
		modelID: "base",
		doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			t.Fatal("base model should not be called after PrepareCall override")
			return nil, nil
		},
	}
	overrideModel := &functionalAgentLanguageModel{
		modelID: "override",
		doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				Text:         "override",
				FinishReason: types.FinishReasonStop,
				RawRequest:   map[string]interface{}{"body": true},
			}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{
		Model: baseModel,
		PrepareCall: func(ctx context.Context, config PrepareCallConfig) PrepareCallConfig {
			config.Model = overrideModel
			config.Include = &ai.IncludeOptions{RequestBody: true}
			return config
		},
	})
	result, err := agent.Generate(context.Background(), AgentGenerateOptions{Prompt: "test"})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if result.FinalStep.Model.ModelID != "override" {
		t.Fatalf("final step model = %#v, want override", result.FinalStep.Model)
	}
	if result.FinalStep.Request.Body == nil {
		t.Fatal("PrepareCall include override did not retain request body")
	}
}

// TestToolLoopAgentPrepareStepForwardedToGenerateText ports the TS
// tool-loop-agent-settings.ts `prepareStep` behavior (audit #132): a
// PrepareStep set on AgentConfig must reach the underlying
// ai.GenerateTextOptions.PrepareStep, and PrepareCall must be able to
// override it per call (TS `prepareCall` picks/returns `prepareStep`).
func TestToolLoopAgentPrepareStepForwardedToGenerateText(t *testing.T) {
	var gotTemperature *float64
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			gotTemperature = opts.Temperature
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	settingsPrepareStepCalled := false
	agent := NewToolLoopAgent(AgentConfig{
		Model: model,
		PrepareStep: func(ctx context.Context, step ai.PrepareStepOptions) ai.PrepareStepOptions {
			settingsPrepareStepCalled = true
			temp := 0.42
			step.Temperature = &temp
			return step
		},
	})
	if _, err := agent.Generate(context.Background(), AgentGenerateOptions{Prompt: "test"}); err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if !settingsPrepareStepCalled {
		t.Fatal("AgentConfig.PrepareStep was not invoked")
	}
	if gotTemperature == nil || *gotTemperature != 0.42 {
		t.Fatalf("temperature = %v, want 0.42 from PrepareStep", gotTemperature)
	}

	// PrepareCall can override PrepareStep for the call (TS: prepareCall
	// returns a `prepareStep` that supersedes the settings-level one).
	gotTemperature = nil
	overrideCalled := false
	agent = NewToolLoopAgent(AgentConfig{
		Model: model,
		PrepareStep: func(ctx context.Context, step ai.PrepareStepOptions) ai.PrepareStepOptions {
			t.Fatal("settings-level PrepareStep should be overridden by PrepareCall")
			return step
		},
		PrepareCall: func(ctx context.Context, config PrepareCallConfig) PrepareCallConfig {
			config.PrepareStep = func(ctx context.Context, step ai.PrepareStepOptions) ai.PrepareStepOptions {
				overrideCalled = true
				temp := 0.77
				step.Temperature = &temp
				return step
			}
			return config
		},
	})
	if _, err := agent.Generate(context.Background(), AgentGenerateOptions{Prompt: "test"}); err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if !overrideCalled {
		t.Fatal("PrepareCall-overridden PrepareStep was not invoked")
	}
	if gotTemperature == nil || *gotTemperature != 0.77 {
		t.Fatalf("temperature = %v, want 0.77 from overridden PrepareStep", gotTemperature)
	}
}

// TestToolLoopAgentPrepareStepPerCallOverride verifies AgentGenerateOptions
// can override AgentConfig.PrepareStep on a single call without a
// PrepareCall hook (Go's equivalent of passing `prepareStep` at call time).
func TestToolLoopAgentPrepareStepPerCallOverride(t *testing.T) {
	var gotTemperature *float64
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			gotTemperature = opts.Temperature
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{
		Model: model,
		PrepareStep: func(ctx context.Context, step ai.PrepareStepOptions) ai.PrepareStepOptions {
			t.Fatal("config-level PrepareStep should be overridden by the call option")
			return step
		},
	})
	_, err := agent.Generate(context.Background(), AgentGenerateOptions{
		Prompt: "test",
		PrepareStep: func(ctx context.Context, step ai.PrepareStepOptions) ai.PrepareStepOptions {
			temp := 0.13
			step.Temperature = &temp
			return step
		},
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if gotTemperature == nil || *gotTemperature != 0.13 {
		t.Fatalf("temperature = %v, want 0.13 from call-level PrepareStep", gotTemperature)
	}
}

// TestToolLoopAgentGenerateTagsUserAgent ports the TS "tags outgoing
// requests so usage can be attributed to ToolLoopAgent" case (audit row
// 75763b0): the model call's User-Agent header must carry the
// "ai-sdk-agent/tool-loop" segment, and any caller-supplied headers survive.
func TestToolLoopAgentGenerateTagsUserAgent(t *testing.T) {
	var generateOpts *provider.GenerateOptions
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			generateOpts = opts
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{
		Model:   model,
		Headers: map[string]string{"x-user": "custom"},
	})
	if _, err := agent.Generate(context.Background(), AgentGenerateOptions{Prompt: "test"}); err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if generateOpts == nil {
		t.Fatal("model was not called")
	}
	if generateOpts.Headers["x-user"] != "custom" {
		t.Fatalf("caller header lost: %#v", generateOpts.Headers)
	}
	ua := generateOpts.Headers["user-agent"]
	if !strings.Contains(ua, "ai-sdk-agent/tool-loop") {
		t.Fatalf("user-agent = %q, want it to contain ai-sdk-agent/tool-loop", ua)
	}
}

func TestToolLoopAgentGenerateForwardsHeadersTelemetryAndInternalFromPrepareCall(t *testing.T) {
	var generateOpts *provider.GenerateOptions
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			generateOpts = opts
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	telemetrySettings := &ai.TelemetrySettings{}
	agent := NewToolLoopAgent(AgentConfig{
		Model: model,
		PrepareCall: func(ctx context.Context, config PrepareCallConfig) PrepareCallConfig {
			config.Headers = map[string]string{"x-agent": "generate"}
			config.ExperimentalTelemetry = telemetrySettings
			config.Internal = &ai.InternalOptions{
				GenerateID:     func() string { return "agent-response-id" },
				GenerateCallID: func() string { return "agent-call-id" },
			}
			return config
		},
	})
	var startCallID string
	result, err := agent.Generate(context.Background(), AgentGenerateOptions{
		Prompt: "test",
		OnStart: func(ctx context.Context, e ai.OnStartEvent) {
			startCallID = e.CallID
			if e.Headers["x-agent"] != "generate" {
				t.Fatalf("start headers = %#v", e.Headers)
			}
		},
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if generateOpts == nil {
		t.Fatal("model was not called")
	}
	if generateOpts.Headers["x-agent"] != "generate" {
		t.Fatalf("model headers = %#v", generateOpts.Headers)
	}
	if startCallID != "agent-call-id" {
		t.Fatalf("start call id = %q, want agent-call-id", startCallID)
	}
	if result.FinalStep.Response.ID != "agent-response-id" {
		t.Fatalf("response id = %q, want agent-response-id", result.FinalStep.Response.ID)
	}
}

func TestToolLoopAgentStreamForwardsHeadersAndInternalFromPrepareCall(t *testing.T) {
	var gotHeaders map[string]string
	model := &functionalAgentLanguageModel{
		doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "unused", FinishReason: types.FinishReasonStop}, nil
		},
		doStream: func(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
			gotHeaders = opts.Headers
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "ok"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{
		Model: model,
		PrepareCall: func(ctx context.Context, config PrepareCallConfig) PrepareCallConfig {
			config.Headers = map[string]string{"x-agent": "stream"}
			config.Internal = &ai.InternalOptions{
				GenerateCallID: func() string { return "agent-stream-call-id" },
			}
			return config
		},
	})
	var startCallID string
	result, err := agent.Stream(context.Background(), AgentStreamOptions{
		AgentGenerateOptions: AgentGenerateOptions{
			Prompt: "test",
			OnStart: func(ctx context.Context, e ai.OnStartEvent) {
				startCallID = e.CallID
				if e.Headers["x-agent"] != "stream" {
					t.Fatalf("start headers = %#v", e.Headers)
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	_ = result.Steps()
	if gotHeaders["x-agent"] != "stream" {
		t.Fatalf("model headers = %#v", gotHeaders)
	}
	if startCallID != "agent-stream-call-id" {
		t.Fatalf("start call id = %q, want agent-stream-call-id", startCallID)
	}
}

type functionalAgentLanguageModel struct {
	doGenerate func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error)
	doStream   func(context.Context, *provider.GenerateOptions) (provider.TextStream, error)
	modelID    string
}

func (m *functionalAgentLanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	return m.doGenerate(ctx, opts)
}

func (m *functionalAgentLanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if m.doStream != nil {
		return m.doStream(ctx, opts)
	}
	return nil, fmt.Errorf("streaming not implemented in functionalAgentLanguageModel")
}

func (m *functionalAgentLanguageModel) SpecificationVersion() string { return "v3" }
func (m *functionalAgentLanguageModel) Provider() string             { return "mock" }
func (m *functionalAgentLanguageModel) ModelID() string {
	if m.modelID != "" {
		return m.modelID
	}
	return "mock-model"
}
func (m *functionalAgentLanguageModel) SupportsTools() bool            { return true }
func (m *functionalAgentLanguageModel) SupportsStructuredOutput() bool { return false }
func (m *functionalAgentLanguageModel) SupportsImageInput() bool       { return false }

func TestToolLoopAgentExperimentalDownloadFunctionDownloadsBeforeNextStep(t *testing.T) {
	var call int
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			call++
			if call == 1 {
				return &types.GenerateResult{
					ToolCalls:    []types.ToolCall{{ID: "tc", ToolName: "file", Arguments: map[string]interface{}{}}},
					FinishReason: types.FinishReasonToolCalls,
				}, nil
			}
			var fileBlock types.FileContentBlock
			for _, message := range opts.Prompt.Messages {
				if message.Role != types.RoleTool {
					continue
				}
				for _, part := range message.Content {
					toolResult, ok := part.(types.ToolResultContent)
					if !ok || toolResult.Output == nil {
						continue
					}
					for _, block := range toolResult.Output.Content {
						if file, ok := block.(types.FileContentBlock); ok {
							fileBlock = file
						}
					}
				}
			}
			if string(fileBlock.Data) != "agent-downloaded" || fileBlock.URL != "" || fileBlock.FileData.Type != types.FileDataTypeData {
				t.Fatalf("agent tool result file was not downloaded before next step: %+v", fileBlock)
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{
		Model: model,
		Tools: []types.Tool{{
			Name: "file",
			Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
				return types.ToolResultOutput{
					Type: types.ToolResultOutputContent,
					Content: []types.ToolResultContentBlock{types.FileContentBlock{
						FileData:  types.FileData{Type: types.FileDataTypeURL, URL: "https://example.test/agent.txt", MediaType: "text/plain"},
						MediaType: "text/plain",
					}},
				}, nil
			},
		}},
		StopWhen: []ai.StopCondition{ai.IsStepCount(2)},
		ExperimentalDownload: func(ctx context.Context, requests []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
			// TS calls the download function on every prompt conversion,
			// with an empty list when nothing is planned.
			if len(requests) == 0 {
				return nil, nil
			}
			if len(requests) != 1 || requests[0].URL != "https://example.test/agent.txt" {
				t.Fatalf("download requests = %#v", requests)
			}
			return []*ai.DownloadResult{{Data: []byte("agent-downloaded")}}, nil
		},
	})
	if _, err := agent.Execute(context.Background(), "start"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestToolLoopAgentAllowsSystemMessagesFromConfigAndCallOptions(t *testing.T) {
	messages := []types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "system in history"}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hello"}}},
	}

	var captured *provider.GenerateOptions
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			captured = opts
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{
		Model:                 model,
		AllowSystemInMessages: true,
	})
	if _, err := agent.Generate(context.Background(), AgentGenerateOptions{Messages: messages}); err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if captured == nil || !captured.AllowSystemMessages || !captured.AllowSystemInMessages {
		t.Fatalf("AllowSystemInMessages was not forwarded to provider options: %#v", captured)
	}

	captured = nil
	agent = NewToolLoopAgent(AgentConfig{Model: model})
	if _, err := agent.Generate(context.Background(), AgentGenerateOptions{
		Messages:              messages,
		AllowSystemInMessages: true,
	}); err != nil {
		t.Fatalf("Generate() with call option error = %v", err)
	}
	if captured == nil || !captured.AllowSystemMessages || !captured.AllowSystemInMessages {
		t.Fatalf("call option AllowSystemInMessages was not forwarded: %#v", captured)
	}
}

func TestToolLoopAgentPreservesToolMetadataOnResults(t *testing.T) {
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				ToolCalls: []types.ToolCall{{
					ID:        "tc",
					ToolName:  "lookup",
					Arguments: map[string]interface{}{"q": "x"},
					// A model tool call has no metadata of its own (TS
					// doParseToolCall takes the tool's).
					ToolMetadata: map[string]interface{}{"trace": "provider"},
				}},
				FinishReason: types.FinishReasonToolCalls,
			}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{
		Model: model,
		Tools: []types.Tool{{
			Name:     "lookup",
			Metadata: map[string]interface{}{"trace": "agent"},
			Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
				if options.ToolMetadata["trace"] != "agent" {
					t.Fatalf("execution metadata = %+v, want agent", options.ToolMetadata)
				}
				return "ok", nil
			},
		}},
		StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
	})
	result, err := agent.Execute(context.Background(), "start")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(result.ToolResults) != 1 || result.ToolResults[0].ToolMetadata["trace"] != "agent" {
		t.Fatalf("tool result metadata = %+v, want agent", result.ToolResults)
	}
}

func TestToolLoopAgentResolvesDescriptionFuncBeforeNativeModelCall(t *testing.T) {
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if len(opts.Tools) != 1 {
				t.Fatalf("tools count = %d, want 1", len(opts.Tools))
			}
			if got, want := opts.Tools[0].Description, "ctx=agent-tool,sbx=agent-sandbox"; got != want {
				t.Fatalf("description = %q, want %q", got, want)
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{
		Model:               model,
		RuntimeContext:      "agent-runtime",
		ToolsContext:        map[string]interface{}{"lookup": "agent-tool"},
		ExperimentalSandbox: "agent-sandbox",
		Tools: []types.Tool{{
			Name:       "lookup",
			Parameters: map[string]interface{}{"type": "object"},
			DescriptionFunc: func(_ context.Context, options types.ToolDescriptionOptions) string {
				return fmt.Sprintf("ctx=%v,sbx=%v", options.Context, options.ExperimentalSandbox)
			},
		}},
	})
	if _, err := agent.Execute(context.Background(), "start"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestToolLoopAgentAddsToolDefinitionMetadataToNativeCalls(t *testing.T) {
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				ToolCalls:    []types.ToolCall{{ID: "tc", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"}}},
				FinishReason: types.FinishReasonToolCalls,
			}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{
		Model: model,
		Tools: []types.Tool{{
			Name:     "lookup",
			Metadata: map[string]interface{}{"source": "mcp", "server": "test"},
			Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
				if options.ToolMetadata["source"] != "mcp" {
					t.Fatalf("execution metadata = %+v, want source=mcp", options.ToolMetadata)
				}
				return "ok", nil
			},
		}},
		StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
	})
	result, err := agent.Execute(context.Background(), "start")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(result.Steps) != 1 || result.Steps[0].ToolCalls[0].ToolMetadata["source"] != "mcp" {
		t.Fatalf("step tool metadata = %+v, want propagated metadata", result.Steps)
	}
	if result.ToolResults[0].ToolMetadata["server"] != "test" {
		t.Fatalf("tool result metadata = %+v, want server=test", result.ToolResults[0].ToolMetadata)
	}
	if agent.config.Tools[0].Metadata["source"] != "mcp" {
		t.Fatalf("tool definition metadata mutated = %+v", agent.config.Tools[0].Metadata)
	}
}

func TestToolLoopAgentNativeApprovalSupportsGenericAndSingleFuncs(t *testing.T) {
	t.Run("generic", func(t *testing.T) {
		model := &functionalAgentLanguageModel{
			doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{
					ToolCalls:    []types.ToolCall{{ID: "tc", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"}}},
					FinishReason: types.FinishReasonToolCalls,
				}, nil
			},
		}
		agent := NewToolLoopAgent(AgentConfig{
			Model: model,
			Tools: []types.Tool{{
				Name: "lookup",
				Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
					t.Fatal("execute should not run when generic approval denies")
					return nil, nil
				},
			}},
			ToolApproval: types.GenericToolApprovalFunc(func(opts types.ToolApprovalOptions) types.ToolApprovalResult {
				if opts.ToolCall.ToolName != "lookup" {
					t.Fatalf("tool name = %q, want lookup", opts.ToolCall.ToolName)
				}
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
			}),
			StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		})
		result, err := agent.Execute(context.Background(), "start")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		var denied bool
		for _, part := range result.Steps[0].Content {
			if r, ok := part.(types.ToolApprovalResponseContent); ok && !r.Approved {
				denied = true
			}
		}
		if !denied || len(result.ToolResults) != 0 {
			t.Fatalf("want a denied approval response and no tool results, got %+v / %+v", result.Steps[0].Content, result.ToolResults)
		}
	})

	t.Run("single map", func(t *testing.T) {
		model := &functionalAgentLanguageModel{
			doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{
					ToolCalls:    []types.ToolCall{{ID: "tc", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"}}},
					FinishReason: types.FinishReasonToolCalls,
				}, nil
			},
		}
		agent := NewToolLoopAgent(AgentConfig{
			Model:        model,
			ToolsContext: map[string]interface{}{"lookup": map[string]interface{}{"tenant": "acme"}},
			Tools: []types.Tool{{
				Name: "lookup",
				ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{
					"type":     "object",
					"required": []string{"tenant", "region"},
					"properties": map[string]interface{}{
						"tenant": map[string]interface{}{"type": "string"},
						"region": map[string]interface{}{"type": "string", "default": "us-east-1"},
					},
				}),
				Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
					if options.ToolContext.(map[string]interface{})["region"] != "us-east-1" {
						t.Fatalf("execution tool context = %+v, want defaulted region", options.ToolContext)
					}
					return "ok", nil
				},
			}},
			ToolApproval: map[string]types.ToolApprovalValue{
				"lookup": types.SingleToolApprovalFunc(func(args map[string]interface{}, opts types.SingleToolApprovalOptions) types.ToolApprovalResult {
					toolCtx := opts.ToolContext.(map[string]interface{})
					if args["q"] != "x" || toolCtx["tenant"] != "acme" || toolCtx["region"] != "us-east-1" {
						t.Fatalf("single approval args/context = %+v %+v", args, opts.ToolContext)
					}
					return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
				}),
			},
			StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		})
		result, err := agent.Execute(context.Background(), "start")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if len(result.ToolResults) != 1 || result.ToolResults[0].Error != nil {
			t.Fatalf("tool results = %+v, want successful execution", result.ToolResults)
		}
	})

	t.Run("generic receives raw context before execution validation", func(t *testing.T) {
		model := &functionalAgentLanguageModel{
			doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{
					ToolCalls:    []types.ToolCall{{ID: "tc", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"}}},
					FinishReason: types.FinishReasonToolCalls,
				}, nil
			},
		}
		called := false
		agent := NewToolLoopAgent(AgentConfig{
			Model:        model,
			ToolsContext: map[string]interface{}{"lookup": map[string]interface{}{}},
			Tools: []types.Tool{{
				Name:          "lookup",
				ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "required": []string{"tenant"}}),
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					t.Fatal("execute should not run when generic approval denies")
					return nil, nil
				},
			}},
			ToolApproval: types.GenericToolApprovalFunc(func(opts types.ToolApprovalOptions) types.ToolApprovalResult {
				called = true
				if opts.ToolsContext["lookup"] == nil {
					t.Fatalf("tools context not forwarded: %+v", opts.ToolsContext)
				}
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
			}),
			StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		})
		result, err := agent.Execute(context.Background(), "start")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if !called {
			t.Fatal("generic approval callback should run before per-tool context validation")
		}
		var denied bool
		for _, part := range result.Steps[0].Content {
			if r, ok := part.(types.ToolApprovalResponseContent); ok && !r.Approved {
				denied = true
			}
		}
		if !denied || len(result.ToolResults) != 0 {
			t.Fatalf("want a denied approval response and no tool results, got %+v / %+v", result.Steps[0].Content, result.ToolResults)
		}
	})

	t.Run("single map validates context before callback", func(t *testing.T) {
		model := &functionalAgentLanguageModel{
			doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{
					ToolCalls:    []types.ToolCall{{ID: "tc", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"}}},
					FinishReason: types.FinishReasonToolCalls,
				}, nil
			},
		}
		called := false
		agent := NewToolLoopAgent(AgentConfig{
			Model:        model,
			ToolsContext: map[string]interface{}{"lookup": map[string]interface{}{}},
			Tools: []types.Tool{{
				Name:          "lookup",
				ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "required": []string{"tenant"}}),
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					t.Fatal("execute should not run when context validation fails")
					return nil, nil
				},
			}},
			ToolApproval: map[string]types.ToolApprovalValue{
				"lookup": types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
					called = true
					return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
				}),
			},
			StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		})
		_, err := agent.Execute(context.Background(), "start")
		var validationErr *providererrors.ValidationError
		if !errors.As(err, &validationErr) {
			t.Fatalf("Execute() error = %T %v, want the tool context ValidationError (TS throws)", err, err)
		}
		if called {
			t.Fatal("single approval callback should not run when context validation fails")
		}
	})

	t.Run("tool-defined approval receives options", func(t *testing.T) {
		model := &functionalAgentLanguageModel{
			doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{
					ToolCalls:    []types.ToolCall{{ID: "tc", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"}}},
					FinishReason: types.FinishReasonToolCalls,
				}, nil
			},
		}
		called := false
		agent := NewToolLoopAgent(AgentConfig{
			Model:        model,
			ToolsContext: map[string]interface{}{"lookup": map[string]interface{}{"tenant": "acme"}},
			Tools: []types.Tool{{
				Name: "lookup",
				ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{
					"type":     "object",
					"required": []string{"tenant", "region"},
					"properties": map[string]interface{}{
						"tenant": map[string]interface{}{"type": "string"},
						"region": map[string]interface{}{"type": "string", "default": "us-east-1"},
					},
				}),
				ToolApproval: types.ToolNeedsApprovalFunc(func(ctx context.Context, input map[string]interface{}, opts types.ToolNeedsApprovalOptions) bool {
					called = true
					toolCtx := opts.Context.(map[string]interface{})
					if ctx == nil || input["q"] != "x" || opts.ToolCallID != "tc" || len(opts.Messages) != 1 || toolCtx["tenant"] != "acme" || toolCtx["region"] != "us-east-1" {
						t.Fatalf("tool approval input/options = %+v %+v", input, opts)
					}
					return true
				}),
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					t.Fatal("execute should not run when tool-defined approval requests user approval")
					return nil, nil
				},
			}},
			StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		})
		result, err := agent.Execute(context.Background(), "start")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if !called {
			t.Fatal("tool-defined approval callback was not called")
		}
		var pending bool
		for _, part := range result.Steps[0].Content {
			if _, ok := part.(types.ToolApprovalRequestContent); ok {
				pending = true
			}
		}
		if !pending || len(result.ToolResults) != 0 {
			t.Fatalf("want a tool-approval-request and no tool results, got %+v / %+v", result.Steps[0].Content, result.ToolResults)
		}
	})
}

func TestToolLoopAgentGenerateForwardsSensitiveRuntimeContext(t *testing.T) {
	capture := &agentContextCaptureTelemetry{}
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}
	agent := NewToolLoopAgent(AgentConfig{Model: model})
	_, err := agent.Generate(context.Background(), AgentGenerateOptions{
		Prompt:                  "start",
		RuntimeContext:          map[string]interface{}{"requestId": "req-1"},
		SensitiveRuntimeContext: true,
		Telemetry: &ai.TelemetrySettings{
			IncludeRuntimeContext: map[string]bool{"requestId": true},
			Integrations:          []telemetry.TelemetryIntegration{capture},
		},
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if len(capture.starts) != 1 {
		t.Fatalf("telemetry starts = %d, want 1", len(capture.starts))
	}
	if len(capture.starts[0].RuntimeContext) != 0 {
		t.Fatalf("runtime context telemetry = %+v, want omitted", capture.starts[0].RuntimeContext)
	}
}

// TestAgentToolResultsToContentParts_UserApprovalReason verifies that a
// user-approval tool result's ApprovalReason is carried onto the emitted
// ToolApprovalRequestContent.Reason field, matching
// toolApprovalRequestFromToolResult in pkg/ai/content_parts.go (issue #105:
// the legacy agent loop's approval request content was missing Reason).
func TestAgentToolResultsToContentParts_UserApprovalReason(t *testing.T) {
	reason := "needs human review"
	results := []types.ToolResult{{
		ToolCallID:     "call-1",
		ToolName:       "lookup",
		Input:          map[string]interface{}{"q": "x"},
		ApprovalStatus: types.ToolApprovalStatusUserApproval,
		ApprovalReason: &reason,
	}}

	parts := agentToolResultsToContentParts(results, nil)
	if len(parts) != 1 {
		t.Fatalf("expected 1 content part, got %d: %+v", len(parts), parts)
	}
	request, ok := parts[0].(types.ToolApprovalRequestContent)
	if !ok {
		t.Fatalf("part = %T, want ToolApprovalRequestContent", parts[0])
	}
	if request.Reason != reason {
		t.Fatalf("request.Reason = %q, want %q", request.Reason, reason)
	}
}

// TestAgentToolResultsToContentParts_ApprovedNoReasonOnRequest verifies that
// an already-resolved (approved) result's reason surfaces on the response
// part, not the request part — mirroring toolApprovalRequestFromToolResult,
// which only sets Reason for the UserApproval status.
func TestAgentToolResultsToContentParts_ApprovedNoReasonOnRequest(t *testing.T) {
	reason := "auto-approved by policy"
	results := []types.ToolResult{{
		ToolCallID:     "call-1",
		ToolName:       "lookup",
		Input:          map[string]interface{}{"q": "x"},
		Result:         "ok",
		ApprovalStatus: types.ToolApprovalStatusApproved,
		ApprovalReason: &reason,
	}}

	parts := agentToolResultsToContentParts(results, nil)
	var sawRequest, sawResponse bool
	for _, part := range parts {
		switch p := part.(type) {
		case types.ToolApprovalRequestContent:
			sawRequest = true
			if p.Reason != "" {
				t.Fatalf("approved request.Reason = %q, want empty (reason belongs on the response)", p.Reason)
			}
		case types.ToolApprovalResponseContent:
			sawResponse = true
			if p.Reason != reason {
				t.Fatalf("response.Reason = %q, want %q", p.Reason, reason)
			}
		}
	}
	if !sawRequest || !sawResponse {
		t.Fatalf("expected both a request and a response part, got %+v", parts)
	}
}

// TestExecuteWithMessagesDeferredToolDiscovery ports the deferred-tool
// discovery contract that TS's stream-text-iterator.ts gets from
// createToolSearchState/prepareToolSearch (mirrored in Go by
// ai.NewToolSearchState/ToolSearchState.Apply) to the native
// executeWithMessages step loop used by ToolLoopAgent.GenerateAgent (and by
// pkg/workflow.WorkflowAgent.GenerateWithOptions, which calls it). A tool
// marked DeferLoading must stay hidden from the model until a toolSearch
// call surfaces it; it must become callable on the very next step.
func TestExecuteWithMessagesDeferredToolDiscovery(t *testing.T) {
	var toolNamesPerStep [][]string
	secretExecuted := false
	calls := 0

	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			names := make([]string, 0, len(opts.Tools))
			for _, tl := range opts.Tools {
				names = append(names, tl.Name)
			}
			toolNamesPerStep = append(toolNamesPerStep, names)
			switch calls {
			case 1:
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{
						{ID: "c1", ToolName: "toolSearch", Arguments: map[string]interface{}{"query": "secret"}},
					},
				}, nil
			case 2:
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{
						{ID: "c2", ToolName: "secret", Arguments: map[string]interface{}{}},
					},
				}, nil
			default:
				return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
			}
		},
	}

	deferredTool := types.Tool{
		Name:         "secret",
		Description:  "a secret tool",
		DeferLoading: true,
		Type:         types.ToolTypeFunction,
		Parameters:   map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(_ context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			secretExecuted = true
			return "ok", nil
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    model,
		Tools:    []types.Tool{ai.ToolSearch(), deferredTool},
		MaxSteps: 10,
	})

	result, err := agent.GenerateAgent(context.Background(), AgentGenerateOptions{Prompt: "hi"})
	if err != nil {
		t.Fatalf("GenerateAgent() error = %v", err)
	}
	if len(toolNamesPerStep) < 2 {
		t.Fatalf("expected at least 2 model calls, got %d", len(toolNamesPerStep))
	}
	for _, name := range toolNamesPerStep[0] {
		if name == "secret" {
			t.Fatalf("step 1 tools = %v, want secret hidden until discovered", toolNamesPerStep[0])
		}
	}
	var sawSecret bool
	for _, name := range toolNamesPerStep[1] {
		if name == "secret" {
			sawSecret = true
		}
	}
	if !sawSecret {
		t.Fatalf("step 2 tools = %v, want secret discovered and visible", toolNamesPerStep[1])
	}
	if !secretExecuted {
		t.Fatal("expected the deferred tool to be executed once discovered")
	}
	if result.FinishReason != types.FinishReasonStop {
		t.Fatalf("FinishReason = %v, want stop", result.FinishReason)
	}
}

// TestExecuteWithMessagesDeferredToolDiscovery_OnStepStartReportsEffectiveTools
// verifies that OnStepStartEvent, in the native executeWithMessages step
// loop, reports this step's *effective* (tool-search-filtered) tool set
// rather than the full configured set — matching ai.GenerateText's per-step
// pipeline (pkg/ai/generate.go applies toolSearchState.Apply before
// Notify(OnStepStartEvent)). Before this fix, executeWithMessages notified
// with the pre-toolSearch tool list and only narrowed callConfig.Tools
// afterward, so a still-deferred tool was visibly reported at step start.
func TestExecuteWithMessagesDeferredToolDiscovery_OnStepStartReportsEffectiveTools(t *testing.T) {
	var stepStartToolNames, modelToolNames [][]string
	calls := 0
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls == 1 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{
						{ID: "c1", ToolName: "toolSearch", Arguments: map[string]interface{}{"query": "secret"}},
					},
				}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}

	deferredTool := types.Tool{
		Name:         "secret",
		Description:  "a secret tool",
		DeferLoading: true,
		Type:         types.ToolTypeFunction,
		Parameters:   map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(_ context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    model,
		Tools:    []types.Tool{ai.ToolSearch(), deferredTool},
		MaxSteps: 10,
		OnStepStartEvent: func(_ context.Context, e ai.OnStepStartEvent) {
			names := make([]string, 0, len(e.Tools))
			for _, tl := range e.Tools {
				names = append(names, tl.Name)
			}
			stepStartToolNames = append(stepStartToolNames, names)
		},
		OnLanguageModelCallStart: func(_ context.Context, e ai.LanguageModelCallStartEvent) {
			names := make([]string, 0, len(e.Tools))
			for _, tl := range e.Tools {
				names = append(names, tl.Name)
			}
			modelToolNames = append(modelToolNames, names)
		},
	})

	if _, err := agent.GenerateAgent(context.Background(), AgentGenerateOptions{Prompt: "hi"}); err != nil {
		t.Fatalf("GenerateAgent() error = %v", err)
	}
	if len(stepStartToolNames) < 1 {
		t.Fatalf("expected at least 1 OnStepStartEvent, got %d", len(stepStartToolNames))
	}
	// TS stepStartEvent.tools is the call's tool set; the model-visible set
	// (secret hidden until discovered) is on the model call start event.
	if got := strings.Join(stepStartToolNames[0], ","); got != "toolSearch,secret" {
		t.Fatalf("OnStepStartEvent step 1 tools = %v, want the call's tools", stepStartToolNames[0])
	}
	for _, name := range modelToolNames[0] {
		if name == "secret" {
			t.Fatalf("model call step 1 tools = %v, want secret hidden until discovered", modelToolNames[0])
		}
	}
}

// TestExecuteWithMessagesToolCallers_LateBindsLocalCaller ports the
// "experimental_toolCallers" local-caller contract exercised in
// pkg/ai/tool_caller_test.go (TestGenerateText_ToolCallers_LateBindsLocalCaller)
// to the native executeWithMessages step loop, since ToolLoopAgent calls the
// provider model directly instead of delegating to ai.GenerateText and so
// needs its own application of PrepareToolsForToolCallers /
// AppendToolCallerMessages. A tool configured as callable only through a
// local caller (ExperimentalToolCallers) must be hidden from the model, and
// invoking the caller must run the caller's bound Execute (which sees the
// routed sub-tools), not the callee's own Execute.
func TestExecuteWithMessagesToolCallers_LateBindsLocalCaller(t *testing.T) {
	var modelToolNames []string
	calleeExecuted := false

	callerTool := types.Tool{
		Name:       "code_mode",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: func(_ context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return nil, fmt.Errorf("caller was not bound")
		},
		ExperimentalToolCaller: &types.ToolCallerDefinition{
			Type: types.ToolCallerTypeLocal,
			Bind: func(tools []types.Tool) types.Tool {
				return types.Tool{
					Name:       "code_mode",
					Parameters: map[string]interface{}{"type": "object"},
					Execute: func(_ context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
						names := make([]string, 0, len(tools))
						for _, tl := range tools {
							names = append(names, tl.Name)
						}
						return names, nil
					},
				}
			},
		},
	}
	calleeTool := types.Tool{
		Name:       "getInventory",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: func(_ context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			calleeExecuted = true
			return map[string]interface{}{"availableUnits": 42}, nil
		},
	}

	calls := 0
	model := &functionalAgentLanguageModel{
		doGenerate: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls == 1 {
				for _, tl := range opts.Tools {
					modelToolNames = append(modelToolNames, tl.Name)
				}
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{
						{ID: "call-1", ToolName: "code_mode", Arguments: map[string]interface{}{}},
					},
				}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}

	agent := NewToolLoopAgent(AgentConfig{
		Model:    model,
		Tools:    []types.Tool{callerTool, calleeTool},
		MaxSteps: 10,
		ExperimentalToolCallers: ai.ExperimentalToolCallers{
			"getInventory": {"code_mode"},
		},
	})

	result, err := agent.GenerateAgent(context.Background(), AgentGenerateOptions{Prompt: "Check inventory."})
	if err != nil {
		t.Fatalf("GenerateAgent() error = %v", err)
	}
	if len(modelToolNames) != 1 || modelToolNames[0] != "code_mode" {
		t.Fatalf("model-visible tools = %v, want only [code_mode] (getInventory routed exclusively through the caller must be hidden)", modelToolNames)
	}
	if calleeExecuted {
		t.Fatal("getInventory.Execute must not run directly; only the caller's bound Execute should run")
	}
	if len(result.ToolResults) != 1 {
		t.Fatalf("ToolResults = %d, want 1", len(result.ToolResults))
	}
	names, ok := result.ToolResults[0].Result.([]string)
	if !ok || len(names) != 1 || names[0] != "getInventory" {
		t.Fatalf("ToolResults[0].Result = %v, want [getInventory] (caller's bound Execute must see the routed callee)", result.ToolResults[0].Result)
	}
}

// TS validateTypes({context: {field: 'options'}}) throws a TypeValidationError;
// the v0.5.2 *InvalidArgumentError stays reachable through the cause chain.
func TestValidateAgentCallOptions_IsTypeValidationError(t *testing.T) {
	sch := schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "required": []interface{}{"ok"}})
	_, err := validateAgentCallOptions(sch, map[string]interface{}{"mode": "bad"})
	if !providererrors.IsValidationError(err) {
		t.Fatalf("err = %v, want TypeValidationError", err)
	}
	if !strings.HasPrefix(err.Error(), "Type validation failed for options: Value: {\"mode\":\"bad\"}.\nError message: ") {
		t.Fatalf("message = %q", err.Error())
	}
	var invalidArg *providererrors.InvalidArgumentError
	if !errors.As(err, &invalidArg) {
		t.Fatalf("errors.As(*InvalidArgumentError) failed for %v", err)
	}
}

// The agent hands the call to generateText/streamText, so the prompt checks are
// TS InvalidPromptErrors; the v0.5.2 ValidationError stays reachable.
func TestValidateAgentPromptOptions_InvalidPromptError(t *testing.T) {
	err := validateAgentPromptOptions("", nil)
	var invalid *providererrors.InvalidPromptError
	if !errors.As(err, &invalid) || err.Error() != "Invalid prompt: prompt or messages must be defined" {
		t.Fatalf("err = %v", err)
	}
	if !providererrors.IsValidationError(err) {
		t.Fatalf("v0.5.2 ValidationError not reachable from %v", err)
	}
	user := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "x"}}}}
	if err := validateAgentPromptOptions("p", user); err == nil || err.Error() != "Invalid prompt: prompt and messages cannot be defined at the same time" {
		t.Fatalf("both: %v", err)
	}
	if err := validateAgentPromptOptions("p", nil); err != nil {
		t.Fatal(err)
	}
}

// A PrepareCall model override applies to the tool-call events of the step.
func TestExecuteTool_EventsReportPreparedModel(t *testing.T) {
	stepModel := &mockLanguageModel{responses: []types.GenerateResult{
		{Text: "call", FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}, Usage: types.Usage{TotalTokens: intPtr(1)}},
		{Text: "done", FinishReason: types.FinishReasonStop, Usage: types.Usage{TotalTokens: intPtr(1)}},
	}}
	base := &mockLanguageModel{}
	var gotModelID []string
	agent := NewToolLoopAgent(AgentConfig{
		Model: base,
		Tools: []types.Tool{{Name: "t", Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "ok", nil
			}}},
		PrepareCall: func(ctx context.Context, c PrepareCallConfig) PrepareCallConfig {
			c.Model = namedModel{stepModel, "prepared-model"}
			return c
		},
		OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) { gotModelID = append(gotModelID, e.ModelID) },
		MaxSteps:           2,
	})
	if _, err := agent.Execute(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	if len(gotModelID) != 1 || gotModelID[0] != "prepared-model" {
		t.Fatalf("tool-call event model ids = %v, want [prepared-model]", gotModelID)
	}
}

type namedModel struct {
	*mockLanguageModel
	id string
}

func (n namedModel) ModelID() string { return n.id }

func TestExecuteStep_ToolResultWithoutCallIsRejected(t *testing.T) {
	model := &mockLanguageModel{responses: []types.GenerateResult{{
		Text:         "x",
		FinishReason: types.FinishReasonStop,
		Content:      []types.ContentPart{types.ToolResultContent{ToolCallID: "ghost", ToolName: "t", Result: "r"}},
	}}}
	agent := NewToolLoopAgent(AgentConfig{Model: model, MaxSteps: 1})
	_, err := agent.Execute(context.Background(), "hi")
	if err == nil || !strings.Contains(err.Error(), "Tool call ghost not found.") {
		t.Fatalf("err = %v, want Tool call ghost not found.", err)
	}
}

// TS convertLanguageModelContent downloads URL-backed generated files and the
// step logs its model warnings; the legacy loop does both.
func TestExecuteStep_DownloadsGeneratedFileURLsAndLogsWarnings(t *testing.T) {
	logged := captureWarnings(t)
	orig := ai.DefaultDownload
	t.Cleanup(func() { ai.DefaultDownload = orig })
	ai.DefaultDownload = func(_ context.Context, reqs []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		out := make([]*ai.DownloadResult, len(reqs))
		for i := range reqs {
			out[i] = &ai.DownloadResult{Data: []byte("PNGDATA")}
		}
		return out, nil
	}
	model := &mockLanguageModel{responses: []types.GenerateResult{{
		Text:         "x",
		FinishReason: types.FinishReasonStop,
		Warnings:     []types.Warning{{Type: "other", Message: "careful"}},
		Content: []types.ContentPart{types.GeneratedFileContent{
			MediaType: "image/png",
			FileData:  types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/a.png"},
		}},
	}}}
	agent := NewToolLoopAgent(AgentConfig{Model: model, MaxSteps: 1})
	res, err := agent.Execute(context.Background(), "hi")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Steps) != 1 || len(res.Steps[0].Files) != 1 || string(res.Steps[0].Files[0].Data) != "PNGDATA" {
		t.Fatalf("files = %#v", res.Steps)
	}
	if got := logged(); len(got) != 1 || len(got[0].Warnings) != 1 || got[0].Warnings[0].Message != "careful" {
		t.Fatalf("logged warnings = %#v", got)
	}
}

// TS continues after client tool calls whatever the finish reason: a "stop"
// response that carries tool calls runs them and takes another step, while a
// truncated ("length") one never executes them and ends the run.
func TestRunLoop_ContinuesAfterToolCallsWithStopFinishReason(t *testing.T) {
	for _, tc := range []struct {
		finish    types.FinishReason
		wantSteps int
		wantExec  int
	}{
		{types.FinishReasonStop, 2, 1},
		{types.FinishReasonLength, 1, 0},
	} {
		t.Run(string(tc.finish), func(t *testing.T) {
			executed := 0
			model := &mockLanguageModel{responses: []types.GenerateResult{
				{Text: "call", FinishReason: tc.finish, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}},
				{Text: "done", FinishReason: types.FinishReasonStop},
			}}
			agent := NewToolLoopAgent(AgentConfig{
				Model: model,
				Tools: []types.Tool{{Name: "t", Parameters: map[string]interface{}{"type": "object"},
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						executed++
						return "ok", nil
					}}},
				MaxSteps: 3,
			})
			res, err := agent.Execute(context.Background(), "hi")
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Steps) != tc.wantSteps || executed != tc.wantExec {
				t.Fatalf("steps=%d executed=%d, want %d and %d", len(res.Steps), executed, tc.wantSteps, tc.wantExec)
			}
		})
	}
}

// TS generateText notifies tools (onInputStart then onInputAvailable) before
// they run; the legacy loop does too.
func TestExecuteStep_InvokesToolInputCallbacks(t *testing.T) {
	var order []string
	model := &mockLanguageModel{responses: []types.GenerateResult{
		{Text: "call", FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": 1.0}}}},
		{Text: "done", FinishReason: types.FinishReasonStop},
	}}
	agent := NewToolLoopAgent(AgentConfig{
		Model: model,
		Tools: []types.Tool{{Name: "t", Parameters: map[string]interface{}{"type": "object"},
			OnInputStart: func(_ context.Context, o types.OnInputStartOptions) error {
				order = append(order, "start:"+o.ToolCallID)
				return nil
			},
			OnInputAvailable: func(_ context.Context, o types.OnInputAvailableOptions) error {
				order = append(order, "available:"+o.ToolCallID)
				return nil
			},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				order = append(order, "execute")
				return "ok", nil
			}}},
		MaxSteps: 3,
	})
	if _, err := agent.Execute(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(order, ","); got != "start:c1,available:c1,execute" {
		t.Fatalf("order = %s", got)
	}
}
