package agent

// Differential probe for the per-call override helpers: runs on the v0.5.3
// export and on the tip (public API only). R116V3_OUT names the row file.

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r116v3Box struct{ n int }
type r116v3FnBox func()
type r116v3Static struct{ A int }

func r116v3ApprovalKinds() []struct {
	name string
	v    types.ToolApprovalConfig
} {
	deny := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: "denied"}
	})
	allow := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: "approved"}
	})
	return []struct {
		name string
		v    types.ToolApprovalConfig
	}{
		{"nil", nil},
		{"nilmap-any", map[string]interface{}(nil)},
		{"nilmap-tv", map[string]types.ToolApprovalValue(nil)},
		{"nilmap-fn", map[string]types.GenericToolApprovalFunc(nil)},
		{"nilmap-str", map[string]string(nil)},
		{"emptymap-any", map[string]interface{}{}},
		{"emptymap-tv", map[string]types.ToolApprovalValue{}},
		{"map-denied", map[string]interface{}{"t": "denied"}},
		{"map-approved", map[string]interface{}{"t": "approved"}},
		{"map-other-tool", map[string]interface{}{"u": "denied"}},
		{"fn-deny", deny},
		{"fn-allow", allow},
		{"typed-nil-generic", types.GenericToolApprovalFunc(nil)},
		{"typed-nil-legacy", types.ToolApprovalFunc(nil)}, //nolint:staticcheck // testing deprecated ToolApprovalFunc compatibility
		{"typed-nil-literal", (func(types.ToolApprovalOptions) types.ToolApprovalResult)(nil)},
		{"shadow-deny-enforce", policy.Shadow(deny, policy.ShadowOptions{Enforce: true})},
		{"string-approved", "approved"},
	}
}

// r116v3RunApproval returns "ran", "blocked" or "error:<class>".
func r116v3RunApproval(entry string, cfgApproval, callApproval types.ToolApprovalConfig) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "PANIC"
		}
	}()
	var mu sync.Mutex
	ran := false
	tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			ran = true
			mu.Unlock()
			return "ok", nil
		}}
	step := 0
	call := types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}
	model := &testutil.MockLanguageModel{ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			step++
			if step == 1 {
				return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, FinishReason: types.FinishReasonToolCalls}, nil
			}
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			step++
			if step == 1 {
				c := call
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeToolCall, ToolCall: &c},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
				}), nil
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "ok"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
	a := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{tool}, MaxSteps: 3, ToolApproval: cfgApproval})
	opts := AgentGenerateOptions{Prompt: "go", ToolApproval: callApproval}
	var err error
	if entry == "stream" {
		var res interface{ ConsumeStream() error }
		r, e := a.Stream(context.Background(), AgentStreamOptions{AgentGenerateOptions: opts})
		if e == nil {
			res = r
			err = res.ConsumeStream()
		} else {
			err = e
		}
	} else {
		_, err = a.GenerateAgent(context.Background(), opts)
	}
	mu.Lock()
	defer mu.Unlock()
	if ran {
		return "ran"
	}
	if err != nil {
		return "blocked(err)"
	}
	return "blocked"
}

func r116v3RunSandbox(entry string, agentBox, override interface{}) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "PANIC"
		}
	}()
	var seen interface{}
	ran := false
	tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			ran = true
			seen = o.ExperimentalSandbox
			return "ok", nil
		}}
	step := 0
	call := types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}
	model := &testutil.MockLanguageModel{ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			step++
			if step == 1 {
				return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, FinishReason: types.FinishReasonToolCalls}, nil
			}
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			step++
			if step == 1 {
				c := call
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeToolCall, ToolCall: &c},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
				}), nil
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "ok"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
	a := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{tool}, MaxSteps: 3, ExperimentalSandbox: agentBox})
	opts := AgentGenerateOptions{Prompt: "go", ExperimentalSandbox: override}
	if entry == "stream" {
		r, e := a.Stream(context.Background(), AgentStreamOptions{AgentGenerateOptions: opts})
		if e != nil {
			return "err"
		}
		_ = r.ConsumeStream()
	} else {
		_, _ = a.GenerateAgent(context.Background(), opts)
	}
	if !ran {
		return "tool-not-run"
	}
	switch {
	case seen == nil:
		return "nil"
	case fmt.Sprintf("%v", seen) == fmt.Sprintf("%v", agentBox) && fmt.Sprintf("%T", seen) == fmt.Sprintf("%T", agentBox) && sameSandbox(seen, agentBox):
		return "agent"
	case sameSandbox(seen, override):
		return "override"
	}
	return fmt.Sprintf("other(%T)", seen)
}

func sameSandbox(a, b interface{}) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

func r116v3SandboxKinds() []struct {
	name string
	v    interface{}
} {
	return []struct {
		name string
		v    interface{}
	}{
		{"nil", nil},
		{"typed-nil-ptr", (*r116v3Box)(nil)},
		{"typed-nil-map", map[string]interface{}(nil)},
		{"typed-nil-slice", []string(nil)},
		{"typed-nil-chan", (chan int)(nil)},
		{"typed-nil-func", r116v3FnBox(nil)},
		{"typed-nil-iface-ptr", (*interface{})(nil)},
		{"empty-map", map[string]interface{}{}},
		{"empty-slice", []string{}},
		{"zero-struct", r116v3Static{}},
		{"ptr-zero-struct", &r116v3Static{}},
		{"zero-int", 0},
		{"empty-string", ""},
		{"false", false},
		{"real-ptr", &r116v3Box{n: 2}},
		{"real-struct", r116v3Static{A: 1}},
	}
}

func r116v3Rows() []string {
	var rows []string
	cfgDeny := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: "denied"}
	})
	for _, entry := range []string{"generate", "stream"} {
		for _, k := range r116v3ApprovalKinds() {
			if os.Getenv("R116V3_V053") != "" && strings.HasPrefix(k.name, "typed-nil") && entry == "stream" {
				continue // v0.5.3 crashes the process on a typed nil function in a stream goroutine
			}
			rows = append(rows, fmt.Sprintf("approval-override|%s|%s|%s", entry, k.name, r116v3RunApproval(entry, cfgDeny, k.v)))
			rows = append(rows, fmt.Sprintf("approval-config|%s|%s|%s", entry, k.name, r116v3RunApproval(entry, k.v, nil)))
		}
		agentBox := &r116v3Box{n: 1}
		for _, k := range r116v3SandboxKinds() {
			rows = append(rows, fmt.Sprintf("sandbox-override|%s|%s|%s", entry, k.name, r116v3RunSandbox(entry, agentBox, k.v)))
		}
	}
	sort.Strings(rows)
	return rows
}

func TestR116verify3AgentProbeWrite(t *testing.T) {
	out := os.Getenv("R116V3_OUT")
	if out == "" {
		t.Skip("probe output not requested")
	}
	if err := os.WriteFile(out, []byte(strings.Join(r116v3Rows(), "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
