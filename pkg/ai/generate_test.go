package ai

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func TestGenerateText_BasicPrompt(t *testing.T) {
	t.Parallel()

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if len(opts.Prompt.Messages) != 1 {
				t.Errorf("expected 1 message, got %d", len(opts.Prompt.Messages))
			}
			if opts.Prompt.Messages[0].Role != types.RoleUser {
				t.Errorf("expected user role, got %s", opts.Prompt.Messages[0].Role)
			}
			input, output, total := int64(5), int64(10), int64(15)
			return &types.GenerateResult{
				Text:         "Hello! I'm an AI assistant.",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{InputTokens: &input, OutputTokens: &output, TotalTokens: &total},
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Hello, how are you?",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Text != "Hello! I'm an AI assistant." {
		t.Errorf("unexpected text: %s", result.Text)
	}
	if result.FinishReason != types.FinishReasonStop {
		t.Errorf("unexpected finish reason: %s", result.FinishReason)
	}
}

// TestGenerateText_AppendsAIUserAgent mirrors TS generate-text.ts, which
// tags every call's headers with `ai/${VERSION}` via withUserAgentSuffix
// before invoking the model (and before the onStart callbacks fire).
func TestGenerateText_AppendsAIUserAgent(t *testing.T) {
	t.Parallel()

	var capturedHeaders map[string]string
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			capturedHeaders = opts.Headers
			return &types.GenerateResult{Text: "hi", FinishReason: types.FinishReasonStop}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "hello",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedHeaders["user-agent"] != "ai/"+sdkversion.Version {
		t.Fatalf("user-agent = %q, want ai/<sdk version>", capturedHeaders["user-agent"])
	}

	// Existing user-agent values are kept as a prefix, not replaced.
	capturedHeaders = nil
	_, err = GenerateText(context.Background(), GenerateTextOptions{
		Model:   model,
		Prompt:  "hello",
		Headers: map[string]string{"User-Agent": "custom-agent"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedHeaders["user-agent"] != "custom-agent ai/"+sdkversion.Version {
		t.Fatalf("user-agent = %q, want custom-agent ai/<sdk version>", capturedHeaders["user-agent"])
	}
}

// TestGenerateText_CombinesConsecutiveToolMessagesForEveryProvider proves
// that consecutive tool-role messages are merged into one before ANY
// provider's DoGenerate is invoked -- mirroring TS convertToLanguageModelPrompt,
// which runs once in the shared core for every provider (packages/ai/src/prompt/
// convert-to-language-model-prompt.ts, hash 33647d7). The merge lives in
// promptutils.NormalizePrompt (called from GenerateText before model.DoGenerate),
// not in any one provider's own message converter, so it reaches providers with
// bespoke converters too (e.g. Bedrock Converse, Gateway, DeepSeek), not just the
// three that call ToOpenAIMessages/ConvertToAnthropicPrompt/ConvertToGoogleMessages.
func TestGenerateText_CombinesConsecutiveToolMessagesForEveryProvider(t *testing.T) {
	t.Parallel()

	var gotMessages []types.Message
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			gotMessages = opts.Prompt.Messages
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: model,
		Messages: []types.Message{
			{
				Role: types.RoleAssistant,
				Content: []types.ContentPart{
					types.ToolCallContent{ToolCallID: "call-1", ToolName: "t", Input: "{}"},
					types.ToolCallContent{ToolCallID: "call-2", ToolName: "t", Input: "{}"},
				},
			},
			{
				Role: types.RoleTool,
				Content: []types.ContentPart{
					types.ToolResultContent{ToolCallID: "call-1", ToolName: "t", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "r1"}},
				},
			},
			{
				Role: types.RoleTool,
				Content: []types.ContentPart{
					types.ToolResultContent{ToolCallID: "call-2", ToolName: "t", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "r2"}},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(gotMessages) != 2 {
		t.Fatalf("model saw %d messages, want 2 (assistant + one combined tool message); got %#v", len(gotMessages), gotMessages)
	}
	if gotMessages[1].Role != types.RoleTool {
		t.Fatalf("gotMessages[1].Role = %q, want tool", gotMessages[1].Role)
	}
	if len(gotMessages[1].Content) != 2 {
		t.Fatalf("gotMessages[1].Content has %d parts, want 2 (both tool results merged into one wire message)", len(gotMessages[1].Content))
	}
}

func TestGenerateText_GatewayRetryableErrorsRetry(t *testing.T) {
	t.Parallel()

	calls := 0
	maxRetries := 2
	model := &testutil.MockLanguageModel{
		ProviderName: "gateway",
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls < 2 {
				return nil, gatewayerrors.NewGatewayRateLimitError("", 429, nil, "")
			}
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", MaxRetries: &maxRetries})
	if err != nil {
		t.Fatalf("GenerateText error = %v", err)
	}
	if result.Text != "ok" || calls != 2 {
		t.Fatalf("result=%#v calls=%d, want success after one retry", result, calls)
	}
}

func TestGenerateText_GatewayHTTPStatusErrorsRetry(t *testing.T) {
	t.Parallel()

	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.Header().Set("Retry-After-Ms", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited","type":"rate_limit_exceeded"}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"text":"ok","finishReason":"stop","usage":{}}`))
	}))
	defer server.Close()

	p, err := gateway.New(gateway.Config{APIKey: "test-key", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("gateway.New error = %v", err)
	}
	model, err := p.LanguageModel("openai/gpt-4o")
	if err != nil {
		t.Fatalf("LanguageModel error = %v", err)
	}

	maxRetries := 1
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:      model,
		Prompt:     "hello",
		MaxRetries: &maxRetries,
	})
	if err != nil {
		t.Fatalf("GenerateText error = %v", err)
	}
	if result.Text != "ok" || calls != 2 {
		t.Fatalf("result=%#v calls=%d, want success after gateway HTTP retry", result, calls)
	}
}

func TestGenerateText_GatewayNonRetryableErrorsDoNotRetry(t *testing.T) {
	t.Parallel()

	calls := 0
	maxRetries := 2
	model := &testutil.MockLanguageModel{
		ProviderName: "gateway",
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			return nil, gatewayerrors.NewGatewayInvalidRequestError("", 400, nil, "")
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", MaxRetries: &maxRetries})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want no retry", calls)
	}
}

func TestGenerateText_GatewayPlainErrorsDoNotRetry(t *testing.T) {
	t.Parallel()

	calls := 0
	maxRetries := 2
	model := &testutil.MockLanguageModel{
		ProviderName: "gateway",
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			return nil, errors.New("plain failure")
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", MaxRetries: &maxRetries})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want no retry for untyped errors", calls)
	}
}

func TestGenerateText_GatewayZeroMaxRetriesDisablesRetry(t *testing.T) {
	t.Parallel()

	calls := 0
	maxRetries := 0
	model := &testutil.MockLanguageModel{
		ProviderName: "gateway",
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			return nil, gatewayerrors.NewGatewayRateLimitError("", 429, nil, "")
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", MaxRetries: &maxRetries})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want explicit zero retries", calls)
	}
}

func TestGenerateText_RejectsNegativeMaxRetries(t *testing.T) {
	t.Parallel()

	calls := 0
	maxRetries := -1
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			return &types.GenerateResult{Text: "should not run"}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", MaxRetries: &maxRetries})
	if err == nil || !strings.Contains(err.Error(), "maxRetries must be >= 0") {
		t.Fatalf("GenerateText error = %v, want maxRetries validation error", err)
	}
	if calls != 0 {
		t.Fatalf("DoGenerate calls = %d, want validation before provider call", calls)
	}
}

func TestGenerateText_RejectsSystemMessagesByDefault(t *testing.T) {
	t.Parallel()

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: &testutil.MockLanguageModel{
			DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				t.Fatal("DoGenerate should not be called when system messages are rejected")
				return nil, nil
			},
		},
		Messages: []types.Message{
			{
				Role:    types.RoleSystem,
				Content: []types.ContentPart{types.TextContent{Text: "be concise"}},
			},
		},
	})
	var unsupported *promptutils.UnsupportedSystemMessageError
	if !errors.As(err, &unsupported) {
		t.Fatalf("GenerateText() error = %T, want UnsupportedSystemMessageError", err)
	}
}

func TestGenerateText_AllowsSystemMessagesWithOptIn(t *testing.T) {
	t.Parallel()

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if !opts.AllowSystemMessages {
				t.Fatal("AllowSystemMessages was not forwarded to provider options")
			}
			if got := opts.Prompt.Messages[0].Role; got != types.RoleSystem {
				t.Fatalf("role = %q, want system", got)
			}
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:               model,
		AllowSystemMessages: true,
		Messages: []types.Message{
			{
				Role:    types.RoleSystem,
				Content: []types.ContentPart{types.TextContent{Text: "be concise"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("GenerateText() error = %v", err)
	}
	if result.Text != "ok" {
		t.Fatalf("Text = %q, want ok", result.Text)
	}
}

func TestGenerateText_AllowsSystemMessagesWithTypeScriptAlias(t *testing.T) {
	t.Parallel()

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if !opts.AllowSystemInMessages {
				t.Fatal("AllowSystemInMessages was not forwarded to provider options")
			}
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:                 model,
		AllowSystemInMessages: true,
		Messages: []types.Message{
			{
				Role:    types.RoleSystem,
				Content: []types.ContentPart{types.TextContent{Text: "be concise"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("GenerateText() error = %v", err)
	}
}

func TestGenerateText_NormalizesFileAndImagePartsBeforeProvider(t *testing.T) {
	t.Parallel()

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if len(opts.Prompt.Messages) != 1 || len(opts.Prompt.Messages[0].Content) != 2 {
				t.Fatalf("prompt content = %+v", opts.Prompt.Messages)
			}
			imageFile, ok := opts.Prompt.Messages[0].Content[0].(types.FileContent)
			if !ok {
				t.Fatalf("image part normalized type = %T, want FileContent", opts.Prompt.Messages[0].Content[0])
			}
			if imageFile.FileData.Type != types.FileDataTypeData || imageFile.MediaType != "image/png" {
				t.Fatalf("normalized image file = %+v", imageFile)
			}
			dataURLFile, ok := opts.Prompt.Messages[0].Content[1].(types.FileContent)
			if !ok {
				t.Fatalf("file part type = %T, want FileContent", opts.Prompt.Messages[0].Content[1])
			}
			if dataURLFile.FileData.Type != types.FileDataTypeData || string(dataURLFile.FileData.Data) != "hello" || dataURLFile.MediaType != "text/plain" {
				t.Fatalf("normalized data URL file = %+v", dataURLFile)
			}
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: model,
		Messages: []types.Message{
			{
				Role: types.RoleUser,
				Content: []types.ContentPart{
					types.ImageContent{Image: []byte{1, 2, 3}, MimeType: "image/png"},
					types.FileContent{
						FileData: types.FileData{Type: types.FileDataTypeURL, URL: "data:text/plain;base64,aGVsbG8="},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("GenerateText() error = %v", err)
	}
}

func TestGenerateText_MessagePrompt(t *testing.T) {
	t.Parallel()

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if len(opts.Prompt.Messages) != 2 {
				t.Errorf("expected 2 messages, got %d", len(opts.Prompt.Messages))
			}
			return &types.GenerateResult{
				Text:         "I can help with that!",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: model,
		Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "Hi!"}}},
		},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Text != "I can help with that!" {
		t.Errorf("unexpected text: %s", result.Text)
	}
}

func TestGenerateText_SystemMessage(t *testing.T) {
	t.Parallel()

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if opts.Prompt.System != "You are a helpful assistant." {
				t.Errorf("expected system message, got: %s", opts.Prompt.System)
			}
			return &types.GenerateResult{
				Text:         "Response with system context",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Hello",
		System: "You are a helpful assistant.",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Text != "Response with system context" {
		t.Errorf("unexpected text: %s", result.Text)
	}
}

func TestGenerateText_InstructionsAlias(t *testing.T) {
	t.Parallel()

	instructions := "Use instructions alias"
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if opts.Prompt.System != instructions {
				t.Errorf("expected instructions as system, got: %q", opts.Prompt.System)
			}
			return &types.GenerateResult{
				Text:         "ok",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:        model,
		Prompt:       "Hello",
		Instructions: &instructions,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Text != "ok" {
		t.Fatalf("unexpected text: %q", result.Text)
	}
}

func TestGenerateText_InstructionsTakesPrecedenceOverSystem(t *testing.T) {
	t.Parallel()

	instructions := "instructions"
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if opts.Prompt.System != instructions {
				t.Errorf("expected instructions to take precedence, got: %q", opts.Prompt.System)
			}
			return &types.GenerateResult{
				Text:         "ok",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:        model,
		Prompt:       "Hello",
		System:       "system",
		Instructions: &instructions,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGenerateText_NilModel(t *testing.T) {
	t.Parallel()

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  nil,
		Prompt: "Hello",
	})

	if err == nil {
		t.Fatal("expected error for nil model")
	}
	if err.Error() != "model is required" {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestGenerateText_TemperatureParams(t *testing.T) {
	t.Parallel()

	temp := 0.7
	topP := 0.9
	topK := 50

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if opts.Temperature == nil || *opts.Temperature != temp {
				t.Errorf("expected temperature %f, got %v", temp, opts.Temperature)
			}
			if opts.TopP == nil || *opts.TopP != topP {
				t.Errorf("expected topP %f, got %v", topP, opts.TopP)
			}
			if opts.TopK == nil || *opts.TopK != topK {
				t.Errorf("expected topK %d, got %v", topK, opts.TopK)
			}
			return &types.GenerateResult{
				Text:         "response",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:       model,
		Prompt:      "Hello",
		Temperature: &temp,
		TopP:        &topP,
		TopK:        &topK,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGenerateText_MaxTokens(t *testing.T) {
	t.Parallel()

	maxTokens := 100

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if opts.MaxTokens == nil || *opts.MaxTokens != maxTokens {
				t.Errorf("expected maxTokens %d, got %v", maxTokens, opts.MaxTokens)
			}
			return &types.GenerateResult{
				Text:         "response",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:     model,
		Prompt:    "Hello",
		MaxTokens: &maxTokens,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGenerateText_StopSequences(t *testing.T) {
	t.Parallel()

	stopSeqs := []string{"END", "STOP"}

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if len(opts.StopSequences) != 2 {
				t.Errorf("expected 2 stop sequences, got %d", len(opts.StopSequences))
			}
			return &types.GenerateResult{
				Text:         "response",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:         model,
		Prompt:        "Hello",
		StopSequences: stopSeqs,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGenerateText_ToolCalling(t *testing.T) {
	t.Parallel()

	toolCalled := false
	tools := []types.Tool{
		{
			Name:        "get_weather",
			Description: "Get the weather for a location",
			Parameters:  map[string]interface{}{"type": "object"},
			Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
				toolCalled = true
				return map[string]interface{}{"temperature": 72, "condition": "sunny"}, nil
			},
		},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount == 1 {
				// First call: model requests tool use
				return &types.GenerateResult{
					Text:         "",
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{
						{ID: "call_1", ToolName: "get_weather", Arguments: map[string]interface{}{"location": "NYC"}},
					},
				}, nil
			}
			// Second call: model uses tool result
			return &types.GenerateResult{
				Text:         "The weather in NYC is 72°F and sunny!",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "What's the weather in NYC?",
		Tools:    tools,
		StopWhen: []StopCondition{StepCountIs(5)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !toolCalled {
		t.Error("expected tool to be called")
	}
	if result.Text != "The weather in NYC is 72°F and sunny!" {
		t.Errorf("unexpected text: %s", result.Text)
	}
	if len(result.Steps) != 2 {
		t.Errorf("expected 2 steps, got %d", len(result.Steps))
	}
	if len(result.ToolResults) != 1 {
		t.Errorf("expected 1 tool result, got %d", len(result.ToolResults))
	}
}

func TestGenerateText_MultiStepToolCalling(t *testing.T) {
	t.Parallel()

	stepCount := 0
	tools := []types.Tool{
		{
			Name:        "step_tool",
			Description: "A tool that runs in steps",
			Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
				stepCount++
				return map[string]interface{}{"step": stepCount}, nil
			},
		},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount < 3 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{
						{ID: "call_" + string(rune('0'+callCount)), ToolName: "step_tool", Arguments: map[string]interface{}{}},
					},
				}, nil
			}
			return &types.GenerateResult{
				Text:         "All steps complete!",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Run steps",
		Tools:    tools,
		StopWhen: []StopCondition{StepCountIs(5)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stepCount != 2 {
		t.Errorf("expected 2 tool calls, got %d", stepCount)
	}
	if len(result.Steps) != 3 {
		t.Errorf("expected 3 steps, got %d", len(result.Steps))
	}
}

func TestGenerateText_ContinuesWhenToolCallFinishesWithStop(t *testing.T) {
	t.Parallel()

	toolCalled := 0
	tools := []types.Tool{
		{
			Name:        "get_weather",
			Description: "Get weather",
			Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
				toolCalled++
				return map[string]interface{}{"temperature": 72}, nil
			},
		},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			switch callCount {
			case 1:
				return &types.GenerateResult{
					Text:         "",
					FinishReason: types.FinishReasonStop,
					ToolCalls: []types.ToolCall{
						{ID: "call_1", ToolName: "get_weather", Arguments: map[string]interface{}{"location": "NYC"}},
					},
				}, nil
			case 2:
				return &types.GenerateResult{
					Text:         "The weather in NYC is 72°F and sunny!",
					FinishReason: types.FinishReasonStop,
				}, nil
			}
			t.Fatalf("unexpected call count: %d", callCount)
			return nil, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "What's the weather in NYC?",
		Tools:    tools,
		StopWhen: []StopCondition{StepCountIs(5)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if callCount != 2 {
		t.Fatalf("expected 2 model calls, got %d", callCount)
	}
	if toolCalled != 1 {
		t.Fatalf("expected tool to be called once, got %d", toolCalled)
	}
	if result.Text != "The weather in NYC is 72°F and sunny!" {
		t.Errorf("unexpected text: %s", result.Text)
	}
	if len(result.Steps) != 2 {
		t.Errorf("expected 2 steps, got %d", len(result.Steps))
	}
}

func TestGenerateText_ToolNotFound(t *testing.T) {
	t.Parallel()

	tools := []types.Tool{
		{Name: "existing_tool", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return nil, nil
		}},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount == 1 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{
						{ID: "call_1", ToolName: "nonexistent_tool", Arguments: map[string]interface{}{}},
					},
				}, nil
			}
			return &types.GenerateResult{
				Text:         "Done",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Call tool",
		Tools:  tools,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// A tool that is not found is a tool-error content part, not a tool
	// result (TS toolResults holds only tool-result parts).
	if len(result.ToolResults) != 0 {
		t.Fatalf("expected no tool results, got %+v", result.ToolResults)
	}
	if toolErrors := r71integToolErrors(result.Content); len(toolErrors) != 1 {
		t.Errorf("expected one tool error for the nonexistent tool, got %+v", toolErrors)
	}
}

func TestGenerateText_ToolExecutionError(t *testing.T) {
	t.Parallel()

	toolError := errors.New("tool execution failed")
	tools := []types.Tool{
		{
			Name: "failing_tool",
			Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
				return nil, toolError
			},
		},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount == 1 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{
						{ID: "call_1", ToolName: "failing_tool", Arguments: map[string]interface{}{}},
					},
				}, nil
			}
			return &types.GenerateResult{
				Text:         "Handled error",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Call failing tool",
		Tools:  tools,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.ToolResults) != 0 {
		t.Fatalf("expected no tool results, got %+v", result.ToolResults)
	}
	toolErrors := r71integToolErrors(result.Content)
	if len(toolErrors) != 1 || toolErrors[0].Error != "tool execution failed" || toolErrors[0].ErrorText != "Error: tool execution failed" {
		t.Errorf("tool errors = %+v, want the execution error", toolErrors)
	}
}

// BUG-T04: tool choice option must be forwarded to the provider (#12854)
func TestGenerateText_ToolChoiceForwardedToProvider(t *testing.T) {
	t.Parallel()

	var capturedChoice types.ToolChoice
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			capturedChoice = opts.ToolChoice
			return &types.GenerateResult{
				Text:         "ok",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:      model,
		Prompt:     "use a tool",
		ToolChoice: types.RequiredToolChoice(),
	})
	// The mock returns no tool call despite ToolChoice: required, so this now
	// correctly surfaces ToolChoiceViolationError (audit row 8b6b756 / WG3)
	// rather than silently succeeding.
	if !IsToolChoiceViolationError(err) {
		t.Fatalf("error = %v, want ToolChoiceViolationError", err)
	}
	if capturedChoice.Type != types.ToolChoiceRequired {
		t.Errorf("expected ToolChoiceRequired forwarded to provider, got %q", capturedChoice.Type)
	}
}

// TestGenerateText_ToolChoiceRequiredSatisfiedByAnyToolCall ports TS
// generate-text.test.ts's ToolChoiceViolationError happy path (audit row
// 8b6b756 / WG3): any tool call satisfies "required".
func TestGenerateText_ToolChoiceRequiredSatisfiedByAnyToolCall(t *testing.T) {
	t.Parallel()

	tools := []types.Tool{{
		Name: "search",
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "results", nil
		},
	}}
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "search", Arguments: map[string]interface{}{}}},
			}, nil
		},
	}
	maxSteps := 1

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:      model,
		Prompt:     "search something",
		Tools:      tools,
		ToolChoice: types.RequiredToolChoice(),
		MaxSteps:   &maxSteps,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].ToolName != "search" {
		t.Fatalf("ToolCalls = %+v", result.ToolCalls)
	}
}

// TestGenerateText_ToolChoiceSpecificToolViolation ports TS's specific-tool
// enforcement message (audit row 8b6b756 / WG3): a call to a different tool
// does not satisfy {type:"tool", toolName}.
func TestGenerateText_ToolChoiceSpecificToolViolation(t *testing.T) {
	t.Parallel()

	tools := []types.Tool{{Name: "search"}, {Name: "other"}}
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "other", Arguments: map[string]interface{}{}}},
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:      model,
		Prompt:     "search something",
		Tools:      tools,
		ToolChoice: types.SpecificToolChoice("search"),
	})
	var violation *ToolChoiceViolationError
	if !errors.As(err, &violation) {
		t.Fatalf("error = %v, want *ToolChoiceViolationError", err)
	}
	wantMsg := "Model response did not contain a call to the required tool 'search'."
	if violation.Error() != wantMsg {
		t.Fatalf("message = %q, want %q", violation.Error(), wantMsg)
	}
	if violation.ToolChoice.ToolName != "search" || violation.FinishReason != types.FinishReasonToolCalls {
		t.Fatalf("violation = %+v", violation)
	}
}

func TestGenerateText_MaxStepsLimit(t *testing.T) {
	t.Parallel()

	tools := []types.Tool{
		{Name: "tool", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}},
	}

	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			// Always request tool call
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{
					{ID: "call_1", ToolName: "tool", Arguments: map[string]interface{}{}},
				},
			}, nil
		},
	}

	maxSteps := 3
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Loop forever",
		Tools:    tools,
		MaxSteps: &maxSteps,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Steps) != maxSteps {
		t.Errorf("expected %d steps (max), got %d", maxSteps, len(result.Steps))
	}
	// MaxSteps is sugar for StopWhen{StepCountIs(N)}, so StopReason should be set
	if result.StopReason != "maximum number of steps (3) reached" {
		t.Errorf("expected StopReason for MaxSteps, got %q", result.StopReason)
	}
}

func TestGenerateText_OnStepFinishCallback(t *testing.T) {
	t.Parallel()

	stepCallbacks := 0
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				Text:         "response",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Hello",
		OnStepFinish: func(ctx context.Context, step types.StepResult, userContext interface{}) {
			stepCallbacks++
		},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stepCallbacks != 1 {
		t.Errorf("expected 1 step callback, got %d", stepCallbacks)
	}
}

func TestGenerateText_OnStepEndTakesPrecedenceOverDeprecatedOnStepFinish(t *testing.T) {
	t.Parallel()

	var stepEndCalls int
	var stepFinishCalls int
	var stepEndEventCalls int
	var stepFinishEventCalls int
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				Text:         "response",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Hello",
		OnStepEnd: func(ctx context.Context, step types.StepResult, userContext interface{}) {
			stepEndCalls++
		},
		OnStepFinish: func(ctx context.Context, step types.StepResult, userContext interface{}) {
			stepFinishCalls++
		},
		OnStepEndEvent: func(ctx context.Context, e OnStepFinishEvent) {
			stepEndEventCalls++
		},
		OnStepFinishEvent: func(ctx context.Context, e OnStepFinishEvent) {
			stepFinishEventCalls++
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stepEndCalls != 1 || stepFinishCalls != 0 {
		t.Fatalf("basic callbacks: OnStepEnd=%d OnStepFinish=%d", stepEndCalls, stepFinishCalls)
	}
	if stepEndEventCalls != 1 || stepFinishEventCalls != 0 {
		t.Fatalf("event callbacks: OnStepEndEvent=%d OnStepFinishEvent=%d", stepEndEventCalls, stepFinishEventCalls)
	}
}

func TestGenerateText_OnFinishCallback(t *testing.T) {
	t.Parallel()

	finishCalled := false
	var capturedResult *GenerateTextResult

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				Text:         "response",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Hello",
		OnFinish: func(ctx context.Context, result *GenerateTextResult, userContext interface{}) {
			finishCalled = true
			capturedResult = result
		},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !finishCalled {
		t.Error("expected OnFinish callback to be called")
	}
	if capturedResult == nil || capturedResult.Text != "response" {
		t.Error("callback did not receive correct result")
	}
}

func TestGenerateText_UsageTracking(t *testing.T) {
	t.Parallel()

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount == 1 {
				input1, output1, total1 := int64(10), int64(5), int64(15)
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					Usage:        types.Usage{InputTokens: &input1, OutputTokens: &output1, TotalTokens: &total1},
					ToolCalls: []types.ToolCall{
						{ID: "1", ToolName: "tool", Arguments: map[string]interface{}{}},
					},
				}, nil
			}
			input, output, total := int64(20), int64(10), int64(30)
			return &types.GenerateResult{
				Text:         "done",
				FinishReason: types.FinishReasonStop,
				Usage:        types.Usage{InputTokens: &input, OutputTokens: &output, TotalTokens: &total},
			}, nil
		},
	}

	tools := []types.Tool{
		{Name: "tool", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Hello",
		Tools:    tools,
		StopWhen: []StopCondition{StepCountIs(5)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Usage should be accumulated
	if result.Usage.InputTokens == nil || *result.Usage.InputTokens != 30 {
		t.Errorf("expected 30 input tokens, got %v", result.Usage.InputTokens)
	}
	if result.Usage.OutputTokens == nil || *result.Usage.OutputTokens != 15 {
		t.Errorf("expected 15 output tokens, got %v", result.Usage.OutputTokens)
	}
	if result.Usage.TotalTokens == nil || *result.Usage.TotalTokens != 45 {
		t.Errorf("expected 45 total tokens, got %v", result.Usage.TotalTokens)
	}
}

func TestGenerateText_GenerationError(t *testing.T) {
	t.Parallel()

	expectedError := errors.New("API error")
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return nil, expectedError
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Hello",
	})

	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, expectedError) {
		t.Errorf("expected wrapped error, got: %v", err)
	}
}

func TestBuildPrompt_TextPrompt(t *testing.T) {
	t.Parallel()

	prompt := buildPrompt("Hello", nil, "")

	if len(prompt.Messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(prompt.Messages))
	}
	if prompt.Messages[0].Role != types.RoleUser {
		t.Errorf("expected user role, got %s", prompt.Messages[0].Role)
	}
}

func TestBuildPrompt_MessagesPrompt(t *testing.T) {
	t.Parallel()

	messages := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
	}

	prompt := buildPrompt("", messages, "system")

	if len(prompt.Messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(prompt.Messages))
	}
	if prompt.System != "system" {
		t.Errorf("expected system message, got %s", prompt.System)
	}
}

func TestBuildPrompt_EmptyPrompt(t *testing.T) {
	t.Parallel()

	prompt := buildPrompt("", nil, "")

	if len(prompt.Messages) != 0 {
		t.Errorf("expected 0 messages, got %d", len(prompt.Messages))
	}
}

// --- StopWhen tests ---

func TestGenerateText_StopWhen_StepCountIs(t *testing.T) {
	t.Parallel()

	tools := []types.Tool{
		{Name: "tool", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}},
	}

	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "tool", Arguments: map[string]interface{}{}}},
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Loop",
		Tools:    tools,
		StopWhen: []StopCondition{StepCountIs(3)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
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

func TestGenerateText_StopWhen_CustomCondition(t *testing.T) {
	t.Parallel()

	callCount := 0
	tools := []types.Tool{
		{Name: "tool", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}},
	}

	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			input := int64(100 * callCount)
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "tool", Arguments: map[string]interface{}{}}},
				Usage:        types.Usage{InputTokens: &input},
			}, nil
		},
	}

	// Stop when accumulated input tokens reach 300+
	tokenLimit := func(state StopConditionState) string {
		if state.Usage.GetInputTokens() >= 300 {
			return "token_limit_reached"
		}
		return ""
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Loop",
		Tools:    tools,
		StopWhen: []StopCondition{tokenLimit},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.StopReason != "token_limit_reached" {
		t.Errorf("expected token_limit_reached, got %q", result.StopReason)
	}
	// Usage per step: 100, 200, 300... (100*callCount)
	// Accumulated after step 2: 100+200=300, which triggers >= 300
	if len(result.Steps) != 2 {
		t.Errorf("expected 2 steps to reach 300 tokens, got %d", len(result.Steps))
	}
}

func TestGenerateText_StopWhen_OverridesMaxSteps(t *testing.T) {
	t.Parallel()

	tools := []types.Tool{
		{Name: "tool", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}},
	}

	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "tool", Arguments: map[string]interface{}{}}},
			}, nil
		},
	}

	maxSteps := 2
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Loop",
		Tools:    tools,
		MaxSteps: &maxSteps,
		StopWhen: []StopCondition{StepCountIs(5)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// StopWhen should take precedence: 5 steps, not 2
	if len(result.Steps) != 5 {
		t.Errorf("expected 5 steps (StopWhen wins over MaxSteps=2), got %d", len(result.Steps))
	}
}

func TestGenerateText_StopWhen_HasToolCall(t *testing.T) {
	t.Parallel()

	tools := []types.Tool{
		{Name: "search", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		}},
		{Name: "finish", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "done", nil
		}},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount < 3 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "search", Arguments: map[string]interface{}{}}},
				}, nil
			}
			// Step 3: call the "finish" tool
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_2", ToolName: "finish", Arguments: map[string]interface{}{}}},
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Do work then finish",
		Tools:    tools,
		StopWhen: []StopCondition{HasToolCall("finish")},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.StopReason != "tool 'finish' was called" {
		t.Errorf("expected HasToolCall stop reason, got %q", result.StopReason)
	}
	if len(result.Steps) != 3 {
		t.Errorf("expected 3 steps, got %d", len(result.Steps))
	}
}

func TestGenerateText_RuntimeContextPrecedesExperimentalContext(t *testing.T) {
	t.Parallel()

	runtimeCtx := map[string]interface{}{"source": "runtime"}
	experimentalCtx := map[string]interface{}{"source": "experimental"}
	var capturedRuntime interface{}
	var capturedUser interface{}
	var capturedCallRuntime interface{}
	var capturedCallToolsContext map[string]interface{}

	tool := types.Tool{
		Name: "tool",
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			capturedRuntime = opts.RuntimeContext
			capturedUser = opts.UserContext
			return "ok", nil
		},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			capturedCallRuntime = opts.RuntimeContext
			capturedCallToolsContext = opts.ToolsContext
			callCount++
			if callCount == 1 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "tool", Arguments: map[string]interface{}{}}},
				}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:               model,
		Prompt:              "run",
		Tools:               []types.Tool{tool},
		RuntimeContext:      runtimeCtx,
		ExperimentalContext: experimentalCtx,
		StopWhen:            []StopCondition{StepCountIs(3)},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(capturedRuntime, runtimeCtx) {
		t.Fatalf("expected RuntimeContext to win, got %#v", capturedRuntime)
	}
	if !reflect.DeepEqual(capturedUser, runtimeCtx) {
		t.Fatalf("expected UserContext alias to use RuntimeContext, got %#v", capturedUser)
	}
	if !reflect.DeepEqual(capturedCallRuntime, runtimeCtx) {
		t.Fatalf("expected provider call RuntimeContext to win, got %#v", capturedCallRuntime)
	}
	if capturedCallToolsContext == nil {
		t.Fatal("expected provider call ToolsContext to be set")
	}
}

func TestGenerateText_ToolApprovalDeniedSkipsExecution(t *testing.T) {
	t.Parallel()

	denyReason := "policy blocked"
	approvalCalled := false
	tool := types.Tool{
		Name: "danger",
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			t.Fatal("denied tool should not execute")
			return nil, nil
		},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount == 1 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "danger", Arguments: map[string]interface{}{"x": 1}}},
				}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Prompt: "hi",
		Model:  model,
		Tools:  []types.Tool{tool},
		ToolApproval: types.ToolApprovalFunc(func(toolCall types.ToolCall, tools []types.Tool, messages []types.Message, runtimeCtx interface{}, toolsCtx map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // exercises the legacy function-type approval path for backward compatibility
			approvalCalled = true
			return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &denyReason}
		}),
		StopWhen: []StopCondition{StepCountIs(3)},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !approvalCalled {
		t.Fatal("expected approval function to be called")
	}
	// TS toolResults holds tool-result parts only: an auto-denied call is a
	// tool-approval-request + tool-approval-response pair in the content.
	if len(result.ToolResults) != 0 {
		t.Fatalf("expected no tool results, got %#v", result.ToolResults)
	}
	var resp *types.ToolApprovalResponseContent
	for _, part := range result.Content {
		if r, ok := part.(types.ToolApprovalResponseContent); ok {
			resp = &r
		}
	}
	if resp == nil || resp.Approved || resp.Reason != denyReason {
		t.Fatalf("expected denied approval response with reason %q, got %#v", denyReason, resp)
	}
}

func TestGenerateText_ToolApprovalUserApprovalPauses(t *testing.T) {
	t.Parallel()

	tool := types.Tool{
		Name: "needs_human",
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			t.Fatal("user-approval tool should not execute")
			return nil, nil
		},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "needs_human", Arguments: map[string]interface{}{}}},
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Prompt:       "hi",
		Model:        model,
		Tools:        []types.Tool{tool},
		ToolApproval: map[string]types.ToolApprovalValue{"needs_human": types.ToolApprovalStatusUserApproval},
		StopWhen:     []StopCondition{StepCountIs(3)},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if callCount != 1 {
		t.Fatalf("expected generation to pause after one call, got %d calls", callCount)
	}
	// TS parity: a step paused for approval keeps the model's finish reason.
	if result.FinishReason != types.FinishReasonToolCalls {
		t.Fatalf("expected tool-calls finish reason, got %s", result.FinishReason)
	}
	// TS toolResults holds tool-result parts only; the pending call is a
	// tool-approval-request part in the content.
	if len(result.ToolResults) != 0 {
		t.Fatalf("expected no tool results, got %#v", result.ToolResults)
	}
	var request *types.ToolApprovalRequestContent
	for _, part := range result.Content {
		if r, ok := part.(types.ToolApprovalRequestContent); ok {
			request = &r
		}
	}
	if request == nil {
		t.Fatalf("expected a tool-approval-request in content, got %#v", result.Content)
	}
	if request.ApprovalID == "" || request.ApprovalID == "call_1" || request.ToolCallID != "call_1" {
		t.Fatalf("unexpected approval request: %#v", request)
	}
}

// ports #105: a user-approval ToolApprovalResult with a Reason must land on
// ToolApprovalRequestContent.Reason (request reason), and the reason must
// survive into ResponseMessages so a resumed conversation still shows why
// approval was requested.
func TestGenerateText_ToolApprovalUserApprovalWithReason(t *testing.T) {
	t.Parallel()

	reviewReason := "requires operator review"
	tool := types.Tool{
		Name: "needs_human",
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			t.Fatal("user-approval tool should not execute")
			return nil, nil
		},
	}

	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "needs_human", Arguments: map[string]interface{}{"x": 1}}},
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Prompt: "hi",
		Model:  model,
		Tools:  []types.Tool{tool},
		ToolApproval: types.ToolApprovalFunc(func(toolCall types.ToolCall, tools []types.Tool, messages []types.Message, runtimeCtx interface{}, toolsCtx map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // exercises the legacy function-type approval path for backward compatibility
			return types.ToolApprovalResult{Status: types.ToolApprovalStatusUserApproval, Reason: &reviewReason}
		}),
		StopWhen: []StopCondition{StepCountIs(3)},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// TS parity: a step paused for approval keeps the model's finish reason.
	if result.FinishReason != types.FinishReasonToolCalls {
		t.Fatalf("expected tool-calls finish reason, got %s", result.FinishReason)
	}

	var req *types.ToolApprovalRequestContent
	for i := range result.Content {
		if r, ok := result.Content[i].(types.ToolApprovalRequestContent); ok {
			req = &r
			break
		}
	}
	if req == nil {
		t.Fatalf("no ToolApprovalRequestContent found in result.Content: %#v", result.Content)
	}
	if req.Reason != reviewReason {
		t.Fatalf("ToolApprovalRequestContent.Reason = %q, want %q", req.Reason, reviewReason)
	}

	// The reason must also survive into the accumulated response messages
	// (what a caller persists and resumes the conversation with).
	foundInResponseMessages := false
	for _, msg := range result.ResponseMessages {
		for _, part := range msg.Content {
			if r, ok := part.(types.ToolApprovalRequestContent); ok && r.ApprovalID == req.ApprovalID {
				if r.Reason != reviewReason {
					t.Fatalf("ResponseMessages ToolApprovalRequestContent.Reason = %q, want %q", r.Reason, reviewReason)
				}
				foundInResponseMessages = true
			}
		}
	}
	if !foundInResponseMessages {
		t.Fatalf("expected ToolApprovalRequestContent with reason in ResponseMessages: %#v", result.ResponseMessages)
	}
}

func TestGenerateText_ToolApprovalEmptySecretStillSigns(t *testing.T) {
	t.Parallel()

	tool := types.Tool{
		Name: "needs_human",
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			t.Fatal("tool should pause for user approval")
			return nil, nil
		},
	}

	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "needs_human", Arguments: map[string]interface{}{"value": "test"}}},
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Prompt:                         "hi",
		Model:                          model,
		Tools:                          []types.Tool{tool},
		ToolApproval:                   map[string]types.ToolApprovalValue{"needs_human": types.ToolApprovalStatusUserApproval},
		ExperimentalToolApprovalSecret: []byte{},
		StopWhen:                       []StopCondition{StepCountIs(1)},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Content) != 2 {
		t.Fatalf("content len = %d, want 2: %#v", len(result.Content), result.Content)
	}
	req, ok := result.Content[1].(types.ToolApprovalRequestContent)
	if !ok {
		t.Fatalf("content[1] = %T, want ToolApprovalRequestContent", result.Content[1])
	}
	// Round 116: an empty secret is a key anyone knows (TS: WebCrypto rejects a
	// zero-length HMAC key), so nothing is signed and nothing verifies with it.
	if req.Signature != "" {
		t.Fatal("an empty secret must not sign the approval request")
	}
	if valid, err := VerifyToolApprovalSignature([]byte{}, "AAAA", req.ApprovalID, req.ToolCallID, req.ToolCall.ToolName, req.ToolCall.Arguments); valid || err == nil {
		t.Fatalf("empty secret verified: valid = %v, err = %v", valid, err)
	}
}

func TestGenerateText_ToolApprovalOverridesNeedsApproval(t *testing.T) {
	t.Parallel()

	executed := false
	tool := types.Tool{
		Name:          "tool",
		NeedsApproval: true,
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			executed = true
			return "ok", nil
		},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount == 1 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "tool", Arguments: map[string]interface{}{}}},
				}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Prompt:       "hi",
		Model:        model,
		Tools:        []types.Tool{tool},
		ToolApproval: map[string]types.ToolApprovalValue{"tool": types.ToolApprovalStatusApproved},
		StopWhen:     []StopCondition{StepCountIs(3)},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !executed {
		t.Fatal("expected call-level approval to override deprecated NeedsApproval")
	}
}

func TestGenerateText_ProviderExecutedResolvesApproval(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		hosted     bool
		approved   bool
		executions int32
	}{
		{name: "unmarked call denied"},
		{name: "explicitly hosted call denied", hosted: true},
		{name: "unmarked call approved", approved: true, executions: 1},
		{name: "explicitly hosted call approved", hosted: true, approved: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var approvalCalls, executions atomic.Int32
			tool := types.Tool{
				Name:             "provider_tool",
				ProviderExecuted: true,
				Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
					executions.Add(1)
					return "local output", nil
				},
			}

			model := &testutil.MockLanguageModel{
				ToolSupport: true,
				DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
					return &types.GenerateResult{
						FinishReason: types.FinishReasonToolCalls,
						ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "provider_tool", Arguments: map[string]interface{}{}, ProviderExecuted: tc.hosted, ProviderExecutedSet: tc.hosted}},
					}, nil
				},
			}

			result, err := GenerateText(context.Background(), GenerateTextOptions{
				Prompt: "hi",
				Model:  model,
				Tools:  []types.Tool{tool},
				ToolApproval: types.ToolApprovalFunc(func(toolCall types.ToolCall, tools []types.Tool, messages []types.Message, runtimeCtx interface{}, toolsCtx map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // exercises the legacy function-type approval path for backward compatibility
					approvalCalls.Add(1)
					if tc.approved {
						return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
					}
					return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
				}),
				MaxSteps: intPtr(1),
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := approvalCalls.Load(); got != 1 {
				t.Fatalf("approval calls = %d, want 1", got)
			}
			if got := executions.Load(); got != tc.executions {
				t.Fatalf("local executions = %d, want %d", got, tc.executions)
			}
			if len(result.ToolResults) != int(tc.executions) {
				t.Fatalf("tool results = %#v, want %d", result.ToolResults, tc.executions)
			}
			if tc.executions == 1 {
				got := result.ToolResults[0]
				if got.ToolCallID != "call_1" || got.Result != "local output" || got.Error != nil || got.ProviderExecuted || got.ProviderExecutedSet {
					t.Fatalf("tool result = %+v, want local output for call_1", got)
				}
			}
			if got, want := len(result.Content), 3+int(tc.executions); got != want {
				t.Fatalf("content len = %d, want %d: %#v", got, want, result.Content)
			}
			if req, ok := result.Content[1].(types.ToolApprovalRequestContent); !ok || !req.IsAutomatic || req.ToolCallID != "call_1" ||
				req.ToolCall.ProviderExecuted != tc.hosted || req.ToolCall.ProviderExecutedSet != tc.hosted {
				t.Fatalf("approval request = %#v, want automatic request for call_1 (hosted %t)", result.Content[1], tc.hosted)
			}
			resp, ok := result.Content[2].(types.ToolApprovalResponseContent)
			if !ok {
				t.Fatalf("content[2] = %T, want ToolApprovalResponseContent", result.Content[2])
			}
			if resp.Approved != tc.approved || resp.ProviderExecuted != tc.hosted || resp.ProviderExecutedSet != tc.hosted ||
				resp.Reason != "" || resp.ReasonSet {
				t.Fatalf("approval response = %+v, want approved %t, hosted %t, and no reason", resp, tc.approved, tc.hosted)
			}
		})
	}
}

func TestGenerateText_StopWhen_NaturalStopFirst(t *testing.T) {
	t.Parallel()

	callCount := 0
	tools := []types.Tool{
		{Name: "tool", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}},
	}

	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount < 3 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "tool", Arguments: map[string]interface{}{}}},
				}, nil
			}
			// Natural stop at step 3
			return &types.GenerateResult{
				Text:         "Done",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Loop",
		Tools:    tools,
		StopWhen: []StopCondition{StepCountIs(10)},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.StopReason != "" {
		t.Errorf("expected empty StopReason for natural stop, got %q", result.StopReason)
	}
	if result.Text != "Done" {
		t.Errorf("expected 'Done', got %q", result.Text)
	}
	if len(result.Steps) != 3 {
		t.Errorf("expected 3 steps, got %d", len(result.Steps))
	}
}

// TS: generateText defaults to stopWhen = isStepCount(1), so without
// StopWhen/MaxSteps a tool call runs its tool but does not start a second step.
func TestGenerateText_DefaultStopWhenIsOneStep(t *testing.T) {
	t.Parallel()

	tools := []types.Tool{
		{Name: "tool", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			if callCount == 1 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "tool", Arguments: map[string]interface{}{}}},
				}, nil
			}
			return &types.GenerateResult{
				Text:         "Done",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "Loop",
		Tools:  tools,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if callCount != 1 {
		t.Fatalf("expected 1 model call, got %d", callCount)
	}
	if len(result.Steps) != 1 {
		t.Errorf("expected 1 step, got %d", len(result.Steps))
	}
	if len(result.ToolResults) != 1 {
		t.Errorf("expected the tool to run once, got %d tool results", len(result.ToolResults))
	}
	if result.StopReason == "" {
		t.Errorf("expected a step-count stop reason, got none")
	}
}

func TestGenerateText_StopWhen_ToolCallAndStepCount(t *testing.T) {
	t.Parallel()

	tools := []types.Tool{
		{Name: "search", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		}},
		{Name: "complete", Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return "done", nil
		}},
	}

	callCount := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			callCount++
			// Call "complete" on step 4, "search" on all other steps
			toolName := "search"
			if callCount == 4 {
				toolName = "complete"
			}
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "call_" + string(rune('0'+callCount)), ToolName: toolName, Arguments: map[string]interface{}{}}},
			}, nil
		},
	}

	// Stop only when "complete" has been called AND there are exactly 6 steps.
	// This verifies that calling "complete" at step 4 alone doesn't trigger the stop,
	// nor does reaching step 5 without the required count — both must be true.
	completeAtSixSteps := func(state StopConditionState) string {
		if len(state.Steps) != 6 {
			return ""
		}
		for _, step := range state.Steps {
			for _, tc := range step.ToolCalls {
				if tc.ToolName == "complete" {
					return "complete called and 6 steps reached"
				}
			}
		}
		return ""
	}

	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Prompt:   "Do work",
		Tools:    tools,
		StopWhen: []StopCondition{completeAtSixSteps},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Steps) != 6 {
		t.Errorf("expected 6 steps, got %d", len(result.Steps))
	}
	if result.StopReason != "complete called and 6 steps reached" {
		t.Errorf("expected custom stop reason, got %q", result.StopReason)
	}
}

// TestGenerateTextReasoningPropagated verifies that the Reasoning field is forwarded
// from GenerateTextOptions to the provider's DoGenerate call options.
func TestGenerateTextReasoningPropagated(t *testing.T) {
	t.Parallel()

	level := types.ReasoningLow
	var capturedReasoning *types.ReasoningLevel

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			capturedReasoning = opts.Reasoning
			return &types.GenerateResult{
				Text:         "ok",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:     model,
		Prompt:    "think carefully",
		Reasoning: &level,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedReasoning == nil {
		t.Fatal("expected Reasoning to be propagated, got nil")
	}
	if *capturedReasoning != types.ReasoningLow {
		t.Errorf("expected ReasoningLow, got %v", *capturedReasoning)
	}
}

// TestGenerateTextReasoningNilNotPropagated verifies that a nil Reasoning is not set
// (providers see nil, not a pointer to zero value).
func TestGenerateTextReasoningNilNotPropagated(t *testing.T) {
	t.Parallel()

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if opts.Reasoning != nil {
				t.Errorf("expected nil Reasoning, got %v", *opts.Reasoning)
			}
			return &types.GenerateResult{
				Text:         "ok",
				FinishReason: types.FinishReasonStop,
			}, nil
		},
	}

	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "hello",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestGenerateText_AbortEventCarriesCallIDAndReason ports TS's onAbort event
// shape to generateText (audit row a8e8ad0 / WG5): the stable OnAbortEvent
// must carry the call ID and abort reason, and take precedence over the
// deprecated OnAbort.
func TestGenerateText_AbortEventCarriesCallIDAndReason(t *testing.T) {
	t.Parallel()

	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return nil, context.Canceled
		},
	}

	var event *GenerateTextAbortEvent
	deprecatedCalled := false
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:  model,
		Prompt: "abort",
		OnAbort: func(context.Context, []types.StepResult) {
			deprecatedCalled = true
		},
		OnAbortEvent: func(ctx context.Context, e GenerateTextAbortEvent) {
			event = &e
		},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if event == nil {
		t.Fatal("OnAbortEvent was not called")
	}
	if event.CallID == "" {
		t.Error("GenerateTextAbortEvent.CallID is empty")
	}
	if event.Reason == nil {
		t.Error("GenerateTextAbortEvent.Reason is nil")
	}
	if deprecatedCalled {
		t.Error("deprecated OnAbort was called even though OnAbortEvent is set")
	}
}
