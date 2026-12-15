package ai

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.stream > tool choice enforcement > should withhold tool parts with none and not repair or refine tool calls
func TestTSPortCore2_ToolChoiceNoneWithholdsToolParts(t *testing.T) {
	var repairs, refines atomic.Int32
	var errs r82streamErrors
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{
			{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1"}},
			{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: "invalid"},
			{Type: provider.ChunkTypeToolInputEnd, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1"}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", RawArguments: "invalid json"}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-2", ToolName: "tool2", RawArguments: `{"value":"x"}`}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-3", ToolName: "web_search", RawArguments: "{}", ProviderExecuted: true, Dynamic: true}},
			{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-3", ToolName: "web_search", Result: map[string]interface{}{"ok": true}, Dynamic: true}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool_calls", Usage: r72streamTestUsage},
		}),
		// client-side tools without execute
		Tools: []types.Tool{
			{Name: "tool1", Parameters: r82streamValueSchema},
			{Name: "tool2", Parameters: r82streamValueSchema},
		},
		ToolChoice: types.NoneToolChoice(),
		RepairToolCall: func(context.Context, ToolCallRepairOptions) (*types.ToolCall, error) {
			repairs.Add(1)
			return nil, nil
		},
		ExperimentalRefineToolInput: map[string]ToolInputRefiner{"tool2": func(_ context.Context, o ToolInputRefinementOptions) (map[string]interface{}, error) {
			refines.Add(1)
			return o.ToolCall.Arguments, nil
		}},
		Prompt:  "test-input",
		OnError: errs.onError,
	})
	if err != nil {
		t.Fatal(err)
	}
	var full []string
	s := r.FullStream()
	for {
		c, nerr := s.Next()
		if nerr != nil {
			break
		}
		full = append(full, tsPartName(c))
	}
	ui, uiErr := r.ToUIMessageStream(context.Background())
	var uiTypes []string
	for c := range ui {
		uiTypes = append(uiTypes, string(c["type"].(string)))
	}
	<-uiErr
	check := func(label string, types_ []string) {
		sawError := false
		for _, n := range types_ {
			n, _, _ = strings.Cut(n, ":")
			if n == "error" {
				sawError = true
			}
			if strings.HasPrefix(n, "tool-") {
				t.Errorf("%s contains tool part %q: %v", label, n, types_)
			}
		}
		if !sawError {
			t.Errorf("%s has no error part: %v", label, types_)
		}
	}
	check("full stream", full)
	check("ui stream", uiTypes)
	if repairs.Load() != 0 || refines.Load() != 0 {
		t.Fatalf("repairToolCall called %d times, refineToolInput %d times; want neither", repairs.Load(), refines.Load())
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.stream > tool choice enforcement > should allow prepareStep to replace none with auto
func TestTSPortCore2_ToolChoiceNonePrepareStepAuto(t *testing.T) {
	var executed, inputAvailable atomic.Int32
	var errs r82streamErrors
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", RawArguments: "{}"}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool_calls", Usage: r72streamTestUsage},
		}),
		Tools: []types.Tool{{
			Name: "tool1", Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				executed.Add(1)
				return "tool-result", nil
			},
			OnInputAvailable: func(context.Context, types.OnInputAvailableOptions) error { inputAvailable.Add(1); return nil },
		}},
		ToolChoice: types.NoneToolChoice(),
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			s.ToolChoice = types.AutoToolChoice()
			return s
		},
		Prompt:  "test-input",
		OnError: errs.onError,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.ConsumeStream()
	if executed.Load() != 1 || inputAvailable.Load() != 1 || len(errs.all()) != 0 {
		t.Fatalf("execute calls = %d, onInputAvailable calls = %d, onError = %v; want 1, 1, none", executed.Load(), inputAvailable.Load(), errs.all())
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.stream > tool choice enforcement > should not retry a tool choice violation
func TestTSPortCore2_ToolChoiceViolationNotRetried(t *testing.T) {
	calls := 0
	one := 1
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r82streamAttemptModel(&calls, func(int) []provider.StreamChunk {
			return []provider.StreamChunk{
				{Type: provider.ChunkTypeTextStart, ID: "1"},
				{Type: provider.ChunkTypeText, ID: "1", Text: "No tool call."},
				{Type: provider.ChunkTypeTextEnd, ID: "1"},
				r77streamFinishStop(),
			}
		}),
		Tools:         []types.Tool{{Name: "tool1", Parameters: r82streamValueSchema}},
		ToolChoice:    types.RequiredToolChoice(),
		StreamRetries: &one,
		Prompt:        "test-input",
		OnError:       func(context.Context, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.ConsumeStream()
	if calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > errors > should not call onStepError when the step completes
func TestTSPortCore2_OnStepErrorNotCalledWhenStepCompletes(t *testing.T) {
	var calls atomic.Int32
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model:       r71streamModel(nil, r71streamHelloWorld, r77streamFinishStopSlice()),
		Prompt:      "test-input",
		OnStepError: func(context.Context, OnStepErrorEvent) { calls.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.ConsumeStream()
	if r.Text() != "Hello, world!" || calls.Load() != 0 {
		t.Fatalf("text = %q, onStepError calls = %d; want Hello, world! and 0", r.Text(), calls.Load())
	}
}

func r77streamFinishStopSlice() []provider.StreamChunk {
	return []provider.StreamChunk{r77streamFinishStop()}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > retries > should preserve allowSystemInMessages when retrying after a 500 error
func TestTSPortCore2_RetryKeepsAllowSystemInMessages(t *testing.T) {
	var prompts [][]types.Message
	var mu sync.Mutex
	model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoStreamFunc: func(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		mu.Lock()
		prompts = append(prompts, o.Prompt.Messages)
		n := len(prompts)
		mu.Unlock()
		if n == 1 {
			return nil, r87cstreamAPICallError500()
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"},
			{Type: provider.ChunkTypeText, ID: "1", Text: "hello"},
			{Type: provider.ChunkTypeText, ID: "1", Text: " "},
			{Type: provider.ChunkTypeText, ID: "1", Text: "world"},
			{Type: provider.ChunkTypeTextEnd, ID: "1"},
			r87cstreamFinish(types.FinishReasonStop, "stop"),
		}), nil
	}}
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model:                 model,
		AllowSystemInMessages: true,
		Messages: []types.Message{
			{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "INSTRUCTIONS"}}},
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test-input"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, errCh := ToTextStream(context.Background(), r.FullStream())
	got := []string{}
	for s := range out {
		got = append(got, s)
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(got, "|") != "hello| |world" || len(got) != 3 || len(prompts) != 2 {
		t.Fatalf("textStream = %q, doStream calls = %d; want hello| |world and 2", got, len(prompts))
	}
	want := `[{"role":"system","content":[{"type":"text","text":"INSTRUCTIONS"}]},{"role":"user","content":[{"type":"text","text":"test-input"}]}]`
	r71streamAssertJSON(t, "first prompt", r76streamRoleText(prompts[0]), want)
	r71streamAssertJSON(t, "retry prompt", r76streamRoleText(prompts[1]), want)
}
