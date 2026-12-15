package codemode

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/third_party/qjs"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS #23812: executionPolicy.cpuTimeoutMs.

func cpuPolicy(cpuMs, wallMs int) *Options {
	return &Options{ExecutionPolicy: &ExecutionPolicy{CPUTimeoutMs: cpuMs, TimeoutMs: wallMs}}
}

// TS: packages/code-mode/src/run-compatibility.test.ts :: run compatibility adapter > maps CPU time limit failures to CodeModeCpuTimeoutError
func TestRunCodeModeMapsCPUTimeoutToCPUTimeoutError(t *testing.T) {
	// Warm the engine up first so only the loop is timed (setup is slow under -race).
	if _, err := RunCodeMode(context.Background(), RunInput{JS: `return 1;`, Tools: ToolSet{}}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := RunCodeMode(context.Background(), RunInput{
		JS:      `while (true) {}`,
		Tools:   ToolSet{},
		Options: cpuPolicy(50, 10_000),
	})
	var cpuErr *CPUTimeoutError
	if !errors.As(err, &cpuErr) {
		t.Fatalf("err = %T %v, want *CPUTimeoutError", err, err)
	}
	if cpuErr.Code != "CODE_MODE_CPU_TIMEOUT" {
		t.Fatalf("code = %q", cpuErr.Code)
	}
	if d, _ := cpuErr.Details.(map[string]interface{}); d["cpuTimeoutMs"] != 50 {
		t.Fatalf("details = %#v", cpuErr.Details)
	}
	if !strings.Contains(cpuErr.Error(), "CPU time limit of 50ms") {
		t.Fatalf("message = %q", cpuErr.Error())
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("took %v: the CPU limit did not stop the loop promptly", elapsed)
	}
}

func TestRunCodeModeWallTimeoutWinsWhenLowerThanCPUTimeout(t *testing.T) {
	_, err := RunCodeMode(context.Background(), RunInput{
		JS:      `while (true) {}`,
		Tools:   ToolSet{},
		Options: cpuPolicy(10_000, 100),
	})
	var timeoutErr *TimeoutError
	if !errors.As(err, &timeoutErr) {
		t.Fatalf("err = %T %v, want *TimeoutError", err, err)
	}
}

// TS: packages/code-mode/src/run-compatibility.test.ts :: run compatibility adapter > does not count tool wait time toward cpuTimeoutMs
func TestRunCodeModeToolWaitDoesNotCountTowardCPUTimeout(t *testing.T) {
	tools := ToolSet{
		"wait": {
			Name:       "wait",
			Parameters: map[string]interface{}{"type": "object"},
			Execute: func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
				select {
				case <-time.After(200 * time.Millisecond):
				case <-ctx.Done():
				}
				return "done", nil
			},
		},
	}
	got, err := RunCodeMode(context.Background(), RunInput{
		JS:      `return await tools.wait({});`,
		Tools:   tools,
		Options: cpuPolicy(50, 10_000),
	})
	if err != nil || got != "done" {
		t.Fatalf("got %v, err %v; a 200ms tool wait must not exhaust a 50ms CPU budget", got, err)
	}
}

func TestRunCodeModeCPUTimeoutCountsWorkAroundToolCalls(t *testing.T) {
	tools := ToolSet{
		"noop": {
			Name:       "noop",
			Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return 1, nil
			},
		},
	}
	_, err := RunCodeMode(context.Background(), RunInput{
		JS:      `await tools.noop({}); while (true) {}`,
		Tools:   tools,
		Options: cpuPolicy(100, 10_000),
	})
	var cpuErr *CPUTimeoutError
	if !errors.As(err, &cpuErr) {
		t.Fatalf("err = %T %v, want *CPUTimeoutError", err, err)
	}
}

func TestExecutionPolicyCPUTimeoutDefaultsAndValidation(t *testing.T) {
	r, err := resolveExecutionPolicy(nil)
	if err != nil || r.CPUTimeoutMs != DefaultCPUTimeoutMs || DefaultCPUTimeoutMs != 10_000 {
		t.Fatalf("default = %d, err %v", r.CPUTimeoutMs, err)
	}
	if _, err := resolveExecutionPolicy(&ExecutionPolicy{CPUTimeoutMs: -1}); err == nil || !strings.Contains(err.Error(), "executionPolicy.cpuTimeoutMs must be a positive integer") {
		t.Fatalf("err = %v", err)
	}
	if _, err := resolveExecutionPolicy(&ExecutionPolicy{CPUTimeoutMs: aboveRunLimit}); aboveRunLimit != 0 && err == nil {
		t.Fatal("expected a limit above the run maximum to be rejected")
	}
}

// TS `run` cpuTimeoutMs: "A pending interruption never hides an exceeded
// budget: the invocation fails instead of returning a continuation." The
// drive below stands in for a script that spends its whole budget and then
// stops at an interruption; it ignores the sandbox cancellation the budget
// triggers, so only the post-drive check can turn it into a CPU timeout.
func TestRunInSandboxInterruptionDoesNotHideExceededCPUBudget(t *testing.T) {
	policy, err := resolveExecutionPolicy(&ExecutionPolicy{CPUTimeoutMs: 10, TimeoutMs: 10_000})
	if err != nil {
		t.Fatal(err)
	}
	budget := newCPUBudget(policy.CPUTimeoutMs)
	ctx := withCPUBudget(context.Background(), budget)
	_, _, interrupted, err := runInSandbox(ctx, policy, func(*qjs.Context) (string, bool, bool, error) {
		// Guest CPU past the 10 ms budget (busy, since the budget counts the
		// sandbox thread's CPU time where the OS allows it).
		spinUntil(budget.exceeded)
		return "", false, true, nil
	})
	var cpuErr *CPUTimeoutError
	if interrupted || !errors.As(err, &cpuErr) {
		t.Fatalf("interrupted=%v err=%T %v, want *CPUTimeoutError and no continuation", interrupted, err, err)
	}

	// Within budget, the interruption is returned.
	ctx = withCPUBudget(context.Background(), newCPUBudget(10_000))
	policy.CPUTimeoutMs = 10_000
	_, _, interrupted, err = runInSandbox(ctx, policy, func(*qjs.Context) (string, bool, bool, error) {
		return "", false, true, nil
	})
	if err != nil || !interrupted {
		t.Fatalf("interrupted=%v err=%v, want the interruption", interrupted, err)
	}
}

// spinUntil burns CPU until cond holds, for at most 5 s of wall time.
func spinUntil(cond func() bool) {
	for deadline := time.Now().Add(5 * time.Second); !cond() && time.Now().Before(deadline); {
	}
}

func TestCPUBudgetExceededCountsRunningTime(t *testing.T) {
	// The meter reads the thread start runs on; keep the test on it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b := newCPUBudget(20)
	b.start(func() {})
	defer b.stop()
	if b.exceeded() {
		t.Fatal("exceeded right after start")
	}
	b.pause()
	time.Sleep(40 * time.Millisecond) // paused: a host call, not guest time
	if b.exceeded() {
		t.Fatal("paused time counted toward the budget")
	}
	b.resume()
	spinUntil(b.exceeded)
	if !b.exceeded() {
		t.Fatal("running time past the limit not reported")
	}
}
