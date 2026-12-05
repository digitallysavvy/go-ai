package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102f2Mock() *mockHarnessResult {
	return newMockHarness(mockHarnessOptions{
		script: func(submit func(string, interface{})) []StreamPart {
			return []StreamPart{
				&StreamStartPart{},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)},
			}
		},
		builtinTools: map[string]BuiltinTool{
			"askUserQuestions": {Tool: types.Tool{Name: "askUserQuestions"}},
			"read":             {Tool: types.Tool{Name: "read"}},
		},
	})
}

func r102f2Generate(t *testing.T, a *Agent) error {
	t.Helper()
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	_, err = a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "hi", HarnessSession: session})
	return err
}

// TS passes user tools only to prepareCall, so a hook echoing opts.Tools is
// legal, and a returned set naming the reserved tool is rejected.
func TestR102f2PrepareCallGetsUserToolsAndEchoIsLegal(t *testing.T) {
	mock := r102f2Mock()
	var seen map[string]types.Tool
	a, err := NewAgent(AgentSettings{
		Harness:   mock.harness,
		UserTools: map[string]types.Tool{"mine": {Description: "x"}},
		PrepareCall: func(_ context.Context, opts PrepareCallOptions) (PrepareCallResult, error) {
			seen = opts.Tools
			return PrepareCallResult{Tools: opts.Tools}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r102f2Generate(t, a); err != nil {
		t.Fatalf("echoing opts.Tools must stay legal: %v", err)
	}
	if _, ok := seen["mine"]; !ok || len(seen) != 1 {
		t.Fatalf("PrepareCallOptions.Tools = %v, want user tools only", seen)
	}
}

func TestR102f2PrepareCallReturningReservedToolRejected(t *testing.T) {
	mock := r102f2Mock()
	a, err := NewAgent(AgentSettings{
		Harness: mock.harness,
		PrepareCall: func(_ context.Context, _ PrepareCallOptions) (PrepareCallResult, error) {
			return PrepareCallResult{Tools: map[string]types.Tool{"askUserQuestions": {}}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = r102f2Generate(t, a)
	if err == nil || !strings.Contains(err.Error(), "'askUserQuestions' is reserved") {
		t.Fatalf("err = %v, want reserved-name error", err)
	}
}
