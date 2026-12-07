package ai

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Round 116 verify-sweep-lifecycle. A tool whose goroutine ends with
// runtime.Goexit (t.FailNow in a test tool) is not a panic, so a
// recover()-gated settle never runs. Contract: the call still ends (no hang)
// and does not report a success that is missing the tool's result.
func r116vTwoToolModel() *testutil.MockLanguageModel {
	step := 0
	return &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			step++
			if step == 1 {
				return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{*r116pToolCall("c1", "t"), *r116pToolCall("c2", "t")}}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
			step++
			if step == 1 {
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeToolCall, ToolCall: r116pToolCall("c1", "t")},
					{Type: provider.ChunkTypeToolCall, ToolCall: r116pToolCall("c2", "t")},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}), nil
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
		},
	}
}

func r116vGoexitTool(only string) types.Tool {
	tl := r116pTool()
	tl.Execute = func(ctx context.Context, input map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		if only == "" || o.ToolCallID == only {
			runtime.Goexit()
		}
		return "ok", nil
	}
	return tl
}

func TestR116VerifyGoexitTool(t *testing.T) {
	for _, limit := range []int{1, 2, 3} {
		for _, only := range []string{"c1", "c2"} {
			for _, entry := range []string{"generate", "stream"} {
				name := entry + "/" + only
				lim := limit
				done := make(chan string, 1)
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					model := r116vTwoToolModel()
					if entry == "generate" {
						// a Goexit on the caller's own goroutine ends the caller: run it on a helper
						res := make(chan string, 1)
						go func() {
							defer func() { res <- "goexit-ended-caller" }()
							r, err := GenerateText(ctx, GenerateTextOptions{Model: model, Prompt: "p", Tools: []types.Tool{r116vGoexitTool(only)}, ToolCallConcurrency: &lim})
							if err != nil {
								res <- "error"
								return
							}
							res <- "success steps=" + string(rune('0'+len(r.Steps)))
						}()
						done <- <-res
						return
					}
					r, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "p", Tools: []types.Tool{r116vGoexitTool(only)}, ToolCallConcurrency: &lim})
					if err != nil {
						done <- "start-error"
						return
					}
					_, err = r.ReadAll()
					if err == nil {
						err = r.Err()
					}
					if err != nil {
						done <- "error"
						return
					}
					done <- "success"
				}()
				select {
				case out := <-done:
					t.Logf("limit=%d %s: %s", limit, name, out)
					if strings.HasPrefix(out, "success") {
						t.Errorf("limit=%d %s: reported success although a tool ended its goroutine without a result", limit, name)
					}
				case <-time.After(25 * time.Second):
					t.Errorf("limit=%d %s: HANG", limit, name)
				}
			}
		}
	}
}

// Goexit in a callback that runs during bootstrap (PrepareStep of the first
// step) or in a later step ends the stream with an error, never a clean end.
func TestR116VerifyGoexitPrepareStep(t *testing.T) {
	for _, at := range []int{1, 2} {
		calls := 0
		done := make(chan string, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			ms := 5
			r, err := StreamText(ctx, StreamTextOptions{Model: r116vTwoToolModel(), Prompt: "p", MaxSteps: &ms, Tools: []types.Tool{r116pTool()},
				PrepareStep: func(ctx context.Context, o PrepareStepOptions) PrepareStepOptions {
					calls++
					if calls == at {
						runtime.Goexit()
					}
					return PrepareStepOptions{}
				}})
			if err != nil {
				done <- "start-error"
				return
			}
			_, err = r.ReadAll()
			if err == nil {
				err = r.Err()
			}
			if err != nil {
				done <- "error"
				return
			}
			done <- "success"
		}()
		select {
		case out := <-done:
			if out == "success" {
				t.Errorf("PrepareStep call %d: Goexit ended the stream as a success", at)
			}
		case <-time.After(25 * time.Second):
			t.Errorf("PrepareStep call %d: HANG", at)
		}
	}
}
