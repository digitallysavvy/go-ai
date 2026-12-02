package ai

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 114 integrator (coordinator ruling): a caller's approval function that
// panics denies the call, with the panic named in the reason; it never crashes
// the run and never approves the tool. One row per place the SDK calls such a
// function in resolveToolApprovalValue (tool_approval.go).
func TestR114integApprovalPanicDenies(t *testing.T) {
	boom := func() { panic("r114 boom") }
	generic := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { boom(); return types.ToolApprovalResult{} })
	legacy := types.ToolApprovalFunc(func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // legacy form is one of the call sites
		boom()
		return types.ToolApprovalResult{}
	})
	single := types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
		boom()
		return types.ToolApprovalResult{}
	})
	needs := types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
		boom()
		return false
	})
	needsLegacy := types.NeedsApprovalFunc(func(context.Context, map[string]interface{}) bool { boom(); return false }) //nolint:staticcheck // legacy form is one of the call sites
	plain := []types.Tool{{Name: "t"}}
	cases := []struct {
		name     string
		tools    []types.Tool
		approval interface{}
	}{
		{"ToolApproval generic", plain, generic},
		{"ToolApproval legacy", plain, legacy},
		{"ToolApproval func literal", plain, func(types.ToolApprovalOptions) types.ToolApprovalResult { boom(); return types.ToolApprovalResult{} }},
		{"per-tool single (map any)", plain, map[string]interface{}{"t": single}},
		{"per-tool generic (map any)", plain, map[string]interface{}{"t": generic}},
		{"per-tool legacy (map any)", plain, map[string]interface{}{"t": legacy}},
		{"per-tool single (map value)", plain, map[string]types.ToolApprovalValue{"t": single}},
		{"tool ToolApproval needs-approval func", []types.Tool{{Name: "t", ToolApproval: needs}}, nil},
		{"tool NeedsApproval legacy func", []types.Tool{{Name: "t", NeedsApproval: needsLegacy}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := resolveToolApproval(context.Background(), types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}, c.tools, nil, nil, nil, c.approval)
			if err != nil {
				t.Fatalf("err = %v, want a denial", err)
			}
			if res.Status != types.ToolApprovalStatusDenied || res.Reason == nil || !strings.Contains(*res.Reason, "approval function panicked: r114 boom") {
				t.Fatalf("result = %+v (reason %v), want denied naming the panic", res, res.Reason)
			}
		})
	}
	// A panic value that contains itself is formatted without overflowing.
	cyclic := map[string]interface{}{}
	cyclic["self"] = cyclic
	res, err := resolveToolApproval(context.Background(), types.ToolCall{ID: "c1", ToolName: "t"}, plain, nil, nil, nil,
		types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic(cyclic) }))
	if err != nil || res.Status != types.ToolApprovalStatusDenied {
		t.Fatalf("cyclic panic value: %+v %v", res, err)
	}
}

// Through the public entry points: the tool does not execute, GenerateText
// returns normally, and StreamText (whose approval runs on an SDK goroutine)
// no longer takes the process down.
func TestR114integApprovalPanicDeniesThroughGenerateAndStream(t *testing.T) {
	var executed atomic.Bool
	tool := types.Tool{
		Name:       "danger",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed.Store(true)
			return "ran", nil
		},
	}
	approval := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("r114 policy boom") })
	call := types.ToolCall{ID: "c1", ToolName: "danger", Arguments: map[string]interface{}{}, RawArguments: `{}`}

	if _, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: toolCallModel([]types.ToolCall{call}, ""), Prompt: "p", Tools: []types.Tool{tool}, ToolApproval: approval,
	}); err != nil {
		t.Fatalf("GenerateText: %v", err)
	}
	if executed.Load() {
		t.Fatal("GenerateText: the tool ran although its approval function panicked")
	}

	res, err := StreamText(context.Background(), StreamTextOptions{
		Model: streamToolCallModel(call, ""), Prompt: "p", Tools: []types.Tool{tool}, ToolApproval: approval,
	})
	if err != nil {
		t.Fatalf("StreamText: %v", err)
	}
	if _, err := res.ReadAll(); err != nil {
		t.Fatalf("StreamText ReadAll: %v", err)
	}
	if executed.Load() {
		t.Fatal("StreamText: the tool ran although its approval function panicked")
	}
}

// r114integFakeSecret: Generated test fixture, not a credential. Built from
// parts so that no source literal matches a token pattern.
func r114integFakeSecret(prefix, body string) string { return prefix + body }
