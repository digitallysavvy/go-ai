package harness

import (
	"context"
	"testing"
)

// Ports of TS packages/harness/src/agent/internal/run-prompt.test.ts, driving
// runPrompt directly like the TS tests (fixtures: newMockHarness, drainRunPrompt).

func tsRPTokens(input, noCache, cacheRead, cacheWrite, output, text, reasoning int) Usage {
	return Usage{
		InputTokens:  InputTokenUsage{Total: &input, NoCache: &noCache, CacheRead: &cacheRead, CacheWrite: &cacheWrite},
		OutputTokens: OutputTokenUsage{Total: &output, Text: &text, Reasoning: &reasoning},
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt usage > uses final total usage when it differs from received step usage
func TestTSRunPromptUsesFinalTotalUsageWhenItDiffersFromStepUsage(t *testing.T) {
	stop := FinishReason{Unified: FinishReasonStop, Raw: "stop"}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&FinishStepPart{FinishReason: stop, Usage: tsRPTokens(2, 2, 0, 0, 5, 5, 0)},
			&FinishPart{FinishReason: stop, TotalUsage: tsRPTokens(10, 4, 6, 0, 40, 30, 10)},
		}
	}})
	out := runPrompt(context.Background(), runPromptInput{Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox()})
	drainRunPrompt(t, out)
	u := out.Result.Usage()
	eq := func(name string, got *int64, want int64) {
		if got == nil || *got != want {
			t.Errorf("%s = %v, want %d", name, got, want)
		}
	}
	eq("inputTokens", u.InputTokens, 10)
	eq("outputTokens", u.OutputTokens, 40)
	eq("totalTokens", u.TotalTokens, 50)
	if u.InputDetails == nil || u.OutputDetails == nil {
		t.Fatalf("usage details missing: %+v", u)
	}
	eq("noCacheTokens", u.InputDetails.NoCacheTokens, 4)
	eq("cacheReadTokens", u.InputDetails.CacheReadTokens, 6)
	eq("cacheWriteTokens", u.InputDetails.CacheWriteTokens, 0)
	eq("textTokens", u.OutputDetails.TextTokens, 30)
	eq("reasoningTokens", u.OutputDetails.ReasoningTokens, 10)
}
