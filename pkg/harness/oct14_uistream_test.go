package harness

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Ports TS #23081: step callbacks fire from the harness result's UI stream
// helpers. In Go the harness result is a *ai.StreamTextResult, so
// UIMessageStreamResultOptions.OnStepEnd / deprecated OnStepFinish apply.
// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > $name
func TestRunPrompt_UIStreamStepCallbacks(t *testing.T) {
	for _, tc := range []struct {
		name               string
		response           bool
		useEnd, useFinish  bool
		wantEnd, wantFinal int
	}{
		{"direct UI stream forwards onStepEnd", false, true, false, 2, 0},
		{"response UI stream forwards onStepEnd", true, true, false, 2, 0},
		{"direct UI stream forwards deprecated onStepFinish", false, false, true, 0, 2},
		{"response UI stream forwards deprecated onStepFinish", true, false, true, 0, 2},
		{"direct UI stream prefers onStepEnd over onStepFinish", false, true, true, 2, 0},
		{"response UI stream prefers onStepEnd over onStepFinish", true, true, true, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockHarness(mockHarnessOptions{
				script: func(submit func(string, interface{})) []StreamPart {
					return []StreamPart{
						&StreamStartPart{},
						&TextStartPart{ID: "first"}, &TextDeltaPart{ID: "first", Delta: "First"}, &TextEndPart{ID: "first"},
						&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls}, Usage: stringUsage(1, 1)},
						&TextStartPart{ID: "second"}, &TextDeltaPart{ID: "second", Delta: "Second"}, &TextEndPart{ID: "second"},
						&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)},
						&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(2, 2)},
					}
				},
			})
			out := runPrompt(context.Background(), runPromptInput{
				Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
			})
			var mu sync.Mutex
			var ends, finishes int
			opts := ai.UIMessageStreamResultOptions{}
			if tc.useEnd {
				opts.OnStepEnd = func(map[string]interface{}) { mu.Lock(); ends++; mu.Unlock() }
			}
			if tc.useFinish {
				opts.OnStepFinish = func(map[string]interface{}) { mu.Lock(); finishes++; mu.Unlock() } //nolint:staticcheck // deprecated alias under test
			}
			finishSteps := 0
			if tc.response {
				// TS toUIMessageStreamResponse(...).text(): count the SSE
				// finish-step lines of the response body.
				resp, err := out.Result.ToUIMessageStreamResponse(context.Background(), nil, opts) //nolint:staticcheck // the response entry point with step callbacks
				if err != nil {
					t.Fatalf("ui stream response: %v", err)
				}
				body, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if err != nil {
					t.Fatalf("read response: %v", err)
				}
				for _, line := range strings.Split(string(body), "\n") {
					if strings.Contains(line, `"type":"finish-step"`) {
						finishSteps++
					}
				}
			} else {
				chunks, errs := out.Result.ToUIMessageStream(context.Background(), opts) //nolint:staticcheck // the only UI stream entry point with step callbacks
				for c := range chunks {
					if c["type"] == "finish-step" {
						finishSteps++
					}
				}
				if err := <-errs; err != nil {
					t.Fatalf("ui stream error: %v", err)
				}
			}
			testwait.Recv(t, out.Done)
			mu.Lock()
			defer mu.Unlock()
			if finishSteps != 2 || ends != tc.wantEnd || finishes != tc.wantFinal {
				t.Fatalf("finish-step=%d ends=%d finishes=%d, want 2/%d/%d", finishSteps, ends, finishes, tc.wantEnd, tc.wantFinal)
			}
		})
	}
}
