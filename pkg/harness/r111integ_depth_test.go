package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// r111integAcceptAll is a schema whose validator accepts every value and
// whose JSON schema declares a default, so the only thing that can refuse a
// value nested past cycleguard.MaxDepth is the defaults step itself.
type r111integAcceptAll struct{}

func (r111integAcceptAll) Validator() schema.Validator { return r111integAcceptAllV{} }

type r111integAcceptAllV struct{}

func (r111integAcceptAllV) Validate(interface{}) error { return nil }
func (r111integAcceptAllV) JSONSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{
		"z": map[string]interface{}{"type": "number", "default": 1},
	}}
}

// r111integDeep is an acyclic map chain n levels deep.
func r111integDeep(n int) map[string]interface{} {
	v := map[string]interface{}{"leaf": true}
	for i := 1; i < n; i++ {
		v = map[string]interface{}{"a": v}
	}
	return v
}

// r111integWantTooDeep: the error says the value is nested too deeply and
// never calls it a cycle (cr-r111-tail 1: ApplyDefaultsErr, not the silent
// ApplyDefaults).
func r111integWantTooDeep(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: a value nested 10,001 levels deep was accepted without its defaults", what)
	}
	if !strings.Contains(err.Error(), "nested more than 10000 levels deep") || strings.Contains(err.Error(), "cycle") {
		t.Fatalf("%s: err = %v, want \"nested more than 10000 levels deep\" and no cycle", what, err)
	}
}

func TestR111integHarnessCallOptionsTooDeepIsAnError(t *testing.T) {
	_, err := validateHarnessCallOptions(r111integAcceptAll{}, r111integDeep(10001))
	r111integWantTooDeep(t, "harness call options", err)
}

// A host tool's ToolsContext entry nested past the limit is a tool error
// (the context-validation outcome), not a tool run without the schema's
// defaults.
func TestR111integHostToolContextTooDeepIsAToolError(t *testing.T) {
	ran := make(chan struct{}, 1)
	tool := types.Tool{
		Name:          "greet",
		Parameters:    map[string]interface{}{"type": "object", "properties": map[string]interface{}{"name": map[string]interface{}{"type": "string"}}},
		ContextSchema: r111integAcceptAll{},
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			ran <- struct{}{}
			return map[string]interface{}{"ok": true}, nil
		},
	}
	mock := newMockHarness(mockHarnessOptions{
		script: func(submit func(string, interface{})) []StreamPart {
			return []StreamPart{
				&StreamStartPart{},
				&ToolCallPart{ToolCallID: "c1", ToolName: "greet", Input: `{"name":"world"}`},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls}, Usage: stringUsage(1, 1)},
				&ToolResultPart{ToolCallID: "c1", ToolName: "greet", Result: map[string]interface{}{"ok": true}},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(2, 2)},
			}
		},
	})
	tools := map[string]types.Tool{"greet": tool}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session,
		Prompt: TextPrompt("go"), Tools: tools, ActiveTools: tools,
		SandboxSession: testSandbox(),
		ToolsContext:   map[string]interface{}{"greet": r111integDeep(10001)},
	})
	chunks := drainRunPrompt(t, out)
	select {
	case <-ran:
		t.Fatal("the host tool ran with a context nested 10,001 levels deep (defaults silently skipped)")
	default:
	}
	_ = chunks
}
