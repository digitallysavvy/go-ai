package agent

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type core23Sandbox struct{ Description string }

func core23SandboxToolCfg(received *interface{}, mu *sync.Mutex) AgentConfig {
	return AgentConfig{Tools: []types.Tool{{
		Name:       "testTool",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}},
		Execute: func(_ context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			*received = o.ExperimentalSandbox
			mu.Unlock()
			return in["value"], nil
		},
	}}}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should pass sandbox to prepareCall
func TestTSPortCore23AgentGenerateSandboxToPrepareCall(t *testing.T) {
	sb := &core23Sandbox{"test sandbox"}
	var recorded interface{}
	_, _, err := core22Generate(t, AgentConfig{PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
		recorded = c.ExperimentalSandbox
		return c
	}}, AgentGenerateOptions{Prompt: "Hello, world!", ExperimentalSandbox: sb})
	if err != nil {
		t.Fatal(err)
	}
	if recorded != interface{}(sb) {
		t.Fatalf("prepareCall sandbox = %v, want the one passed to generate", recorded)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should pass sandbox to prepareCall
func TestTSPortCore23AgentStreamSandboxToPrepareCall(t *testing.T) {
	sb := &core23Sandbox{"test sandbox"}
	var recorded interface{}
	core22Stream(t, context.Background(), AgentConfig{PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
		recorded = c.ExperimentalSandbox
		return c
	}}, AgentGenerateOptions{Prompt: "Hello, world!", ExperimentalSandbox: sb})
	if recorded != interface{}(sb) {
		t.Fatalf("prepareCall sandbox = %v, want the one passed to stream", recorded)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should pass sandbox to tool execution
func TestTSPortCore23AgentGenerateSandboxToToolExecution(t *testing.T) {
	sb := &core23Sandbox{"test sandbox"}
	var mu sync.Mutex
	var received interface{}
	var calls int32
	cfg := core23SandboxToolCfg(&received, &mu)
	cfg.Model = &functionalAgentLanguageModel{doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "testTool", RawArguments: `{ "value": "test" }`}}, FinishReason: types.FinishReasonToolCalls}, nil
		}
		return &types.GenerateResult{Text: "done", Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"}, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := NewToolLoopAgent(cfg).Generate(ctx, AgentGenerateOptions{Prompt: "test", ExperimentalSandbox: sb}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if received != interface{}(sb) {
		t.Fatalf("tool received sandbox %v, want the one passed to generate", received)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should pass sandbox to tool execution
func TestTSPortCore23AgentStreamSandboxToToolExecution(t *testing.T) {
	sb := &core23Sandbox{"test sandbox"}
	var mu sync.Mutex
	var received interface{}
	var calls int32
	cfg := core23SandboxToolCfg(&received, &mu)
	cfg.Model = &functionalAgentLanguageModel{doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "testTool", RawArguments: `{ "value": "test" }`}},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
			}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "done"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := NewToolLoopAgent(cfg).Stream(ctx, AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{Prompt: "test", ExperimentalSandbox: sb}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Close() }()
	if err := res.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if received != interface{}(sb) {
		t.Fatalf("tool received sandbox %v, want the one passed to stream", received)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should pass experimental_download to generateText
func TestTSPortCore23AgentGenerateExperimentalDownload(t *testing.T) {
	var mu sync.Mutex
	var calls [][]ai.DownloadRequest
	download := func(_ context.Context, reqs []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		mu.Lock()
		calls = append(calls, append([]ai.DownloadRequest(nil), reqs...))
		mu.Unlock()
		return []*ai.DownloadResult{{Data: []byte{1, 2, 3}, MediaType: "image/png"}}, nil
	}
	_, _, err := core22Generate(t, AgentConfig{ExperimentalDownload: download}, AgentGenerateOptions{
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.ImageContent{URL: "https://example.com/image.png"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// TS toHaveBeenCalledWith: some call received exactly this request list.
	want := []ai.DownloadRequest{{URL: "https://example.com/image.png", IsURLSupportedByModel: false}}
	mu.Lock()
	defer mu.Unlock()
	for _, c := range calls {
		if reflect.DeepEqual(c, want) {
			return
		}
	}
	t.Fatalf("download calls = %+v, want one with %+v", calls, want)
}
