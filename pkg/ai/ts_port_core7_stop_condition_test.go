package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of stop-condition.test.ts. Go idiom: a StopCondition returns a
// reason string, empty for false; isStopConditionMet is EvaluateStopConditions
// (synchronous, no rejection).

func tsp7Steps(n int) []types.StepResult { return make([]types.StepResult, n) }

func tsp7StepCalling(name string) types.StepResult {
	return types.StepResult{ToolCalls: []types.ToolCall{{ToolName: name}}}
}

func TestTSPortCore7_StopConditions(t *testing.T) {
	met := func(c StopCondition, steps []types.StepResult) bool { return c(StopConditionState{Steps: steps}) != "" }

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > isStepCount > should return true when the step count matches exactly
	t.Run("isStepCount matches exactly", func(t *testing.T) {
		if !met(IsStepCount(2), tsp7Steps(2)) {
			t.Fatal("want true")
		}
	})

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > isStepCount > should return false when the step count does not match exactly
	t.Run("isStepCount does not match", func(t *testing.T) {
		c := IsStepCount(2)
		if met(c, tsp7Steps(1)) || met(c, tsp7Steps(3)) {
			t.Fatal("want false for 1 and 3 steps")
		}
	})

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > isLoopFinished > should always return false
	t.Run("isLoopFinished is always false", func(t *testing.T) {
		c := IsLoopFinished()
		if met(c, nil) || met(c, tsp7Steps(1)) {
			t.Fatal("want false")
		}
	})

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > hasToolCall > should return true when the last step contains the specified tool call
	t.Run("hasToolCall last step", func(t *testing.T) {
		if !met(HasToolCall("finalAnswer"), []types.StepResult{{}, tsp7StepCalling("finalAnswer")}) {
			t.Fatal("want true")
		}
	})

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > hasToolCall > should return false when the specified tool call only appears in earlier steps
	t.Run("hasToolCall only in earlier steps", func(t *testing.T) {
		if met(HasToolCall("finalAnswer"), []types.StepResult{tsp7StepCalling("finalAnswer"), {}}) {
			t.Fatal("want false")
		}
	})

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > hasToolCall > should return true when the last step contains any tool call from the provided tool names
	t.Run("hasToolCall any of several names", func(t *testing.T) {
		if !met(HasToolCall("search", "finalAnswer"), []types.StepResult{{}, tsp7StepCalling("finalAnswer")}) {
			t.Fatal("want true")
		}
	})

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > hasToolCall > should return false when the last step does not contain any tool call from the provided tool names
	t.Run("hasToolCall none of several names", func(t *testing.T) {
		if met(HasToolCall("search", "finalAnswer"), []types.StepResult{{}, tsp7StepCalling("weather")}) {
			t.Fatal("want false")
		}
	})

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > hasToolCall > should return false when there are no steps
	t.Run("hasToolCall no steps", func(t *testing.T) {
		if met(HasToolCall("finalAnswer"), nil) {
			t.Fatal("want false")
		}
	})

	yes := func(StopConditionState) string { return "stop" }
	no := func(StopConditionState) string { return "" }

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > isStopConditionMet > should return true when any stop condition returns true
	t.Run("isStopConditionMet any true", func(t *testing.T) {
		if EvaluateStopConditions([]StopCondition{no, yes, no}, StopConditionState{Steps: tsp7Steps(1)}) == "" {
			t.Fatal("want true")
		}
	})

	// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > isStopConditionMet > should return false when all stop conditions return false
	t.Run("isStopConditionMet all false", func(t *testing.T) {
		if got := EvaluateStopConditions([]StopCondition{no, no}, StopConditionState{Steps: tsp7Steps(1)}); got != "" {
			t.Fatalf("got %q, want false", got)
		}
	})
}
