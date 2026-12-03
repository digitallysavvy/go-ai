package workflow

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Per-call override helpers: the property is "a per-call value replaces the
// agent's only when the caller explicitly provided one". Every Go kind of
// "nothing" must leave the agent's value, an explicitly empty value (an empty
// non-nil map: the v0.5.3 way to clear approval rules) must still replace it, and
// a typed nil function stays set (its call panics, a panic denies).

type r116v3Model struct {
	wfMockModel
	mu   sync.Mutex
	step int
}

func (m *r116v3Model) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.step++
	if m.step == 1 {
		return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}}, nil
	}
	return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
}

func (m *r116v3Model) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.step++
	if m.step == 1 {
		c := types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &c},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
		}), nil
	}
	return testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeText, Text: "ok"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
	}), nil
}

type r116v3Sandbox struct{ n int }
type r116v3FnSandbox func()

// r116v3Run runs one call and reports whether the tool ran and the sandbox it saw.
func r116v3Run(entry string, agentApproval, override types.ToolApprovalConfig, agentSandbox, sandboxOverride interface{}) (ran bool, seen interface{}, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("PANIC %v", r)
		}
	}()
	var mu sync.Mutex
	tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			defer mu.Unlock()
			ran, seen = true, o.ExperimentalSandbox
			return "ok", nil
		}}
	if entry == "resume-generate" || entry == "resume-stream" {
		tool.ToolApproval = true
	}
	a, e := NewWorkflowAgent(WorkflowAgent{Model: &r116v3Model{}, Tools: []types.Tool{tool}, ToolApproval: agentApproval, ExperimentalSandbox: agentSandbox})
	if e != nil {
		return false, nil, e
	}
	ctx := context.Background()
	var msgs []types.Message
	if entry == "resume-generate" || entry == "resume-stream" {
		msgs = r116rpResumeMessages(true, "")
	}
	switch entry {
	case "generate", "resume-generate":
		_, err = a.GenerateWithOptions(ctx, WorkflowGenerateOptions{Prompt: map[bool]string{true: "", false: "go"}[msgs != nil], Messages: msgs, ToolApproval: override, ExperimentalSandbox: sandboxOverride})
	case "stream", "resume-stream":
		var st *WorkflowStreamResult
		st, err = a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: map[bool]string{true: "", false: "go"}[msgs != nil], Messages: msgs, ToolApproval: override, ExperimentalSandbox: sandboxOverride})
		if err == nil {
			err = st.ConsumeStream()
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return ran, seen, err
}

var r116v3Entries = []string{"generate", "stream", "resume-generate", "resume-stream"}

func TestR116verify3ApprovalOverrideKinds(t *testing.T) {
	deny := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: "denied"}
	})
	unset := map[string]types.ToolApprovalConfig{
		"nil":          nil,
		"nilmap-any":   map[string]interface{}(nil),
		"nilmap-tv":    map[string]types.ToolApprovalValue(nil),
		"nilmap-fn":    map[string]types.GenericToolApprovalFunc(nil),
		"nilmap-str":   map[string]string(nil),
		"nilmap-other": map[string]*int(nil),
	}
	cleared := map[string]types.ToolApprovalConfig{
		"emptymap-any": map[string]interface{}{},
		"emptymap-tv":  map[string]types.ToolApprovalValue{},
	}
	// still set: the call panics, a panic denies; a typed nil pointer approval
	// has no policy to ask and denies
	setNil := map[string]types.ToolApprovalConfig{
		"typed-nil-generic": types.GenericToolApprovalFunc(nil),
		"typed-nil-legacy":  types.ToolApprovalFunc(nil), //nolint:staticcheck // the legacy type is the case under test
		"typed-nil-literal": (func(types.ToolApprovalOptions) types.ToolApprovalResult)(nil),
		"typed-nil-opa":     (*policy.OPAApproval)(nil),
		"typed-nil-shadow":  (*policy.ShadowApproval)(nil),
	}
	for _, entry := range r116v3Entries {
		base, _, baseErr := r116v3Run(entry, deny, nil, nil, nil)
		none, _, noneErr := r116v3Run(entry, nil, nil, nil, nil)
		if baseErr != nil && len(fmt.Sprint(baseErr)) > 5 && fmt.Sprint(baseErr)[:5] == "PANIC" || noneErr != nil && fmt.Sprint(noneErr)[:1] == "P" && len(fmt.Sprint(noneErr)) > 5 && fmt.Sprint(noneErr)[:5] == "PANIC" {
			t.Fatalf("%s: baseline panicked: %v %v", entry, baseErr, noneErr)
		}
		if base {
			t.Fatalf("%s: baseline (agent denies) ran the tool", entry)
		}
		if !none {
			t.Fatalf("%s: baseline without configuration did not run the tool", entry)
		}
		for name, v := range unset {
			for _, where := range []string{"override"} {
				ran, _, err := r116v3Run(entry, deny, v, nil, nil)
				if err != nil && len(err.Error()) >= 5 && err.Error()[:5] == "PANIC" {
					t.Errorf("%s %s %s: %v", entry, where, name, err)
				}
				if ran {
					t.Errorf("%s %s %s: an unset override replaced the agent's denial and the tool ran", entry, where, name)
				}
			}
		}
		for name, v := range cleared {
			ran, _, err := r116v3Run(entry, deny, v, nil, nil)
			if err != nil || !ran {
				t.Errorf("%s %s: an explicitly empty override must still clear the agent's rules (ran=%v err=%v)", entry, name, ran, err)
			}
		}
		for name, v := range setNil {
			for _, where := range []string{"override", "config"} {
				var ran bool
				var err error
				if where == "override" {
					ran, _, err = r116v3Run(entry, nil, v, nil, nil)
				} else {
					ran, _, err = r116v3Run(entry, v, nil, nil, nil)
				}
				if err != nil && len(err.Error()) >= 5 && err.Error()[:5] == "PANIC" {
					t.Errorf("%s %s %s: %v", entry, where, name, err)
				}
				if ran {
					t.Errorf("%s %s %s: a typed nil approval let the tool run", entry, where, name)
				}
			}
		}
	}
}

func TestR116verify3SandboxOverrideKinds(t *testing.T) {
	agentBox := &r116v3Sandbox{n: 1}
	type kind struct {
		name string
		v    interface{}
		keep bool // the agent's sandbox stays
	}
	var emptyIface *interface{}
	kinds := []kind{
		{"nil", nil, true},
		{"typed-nil-ptr", (*r116v3Sandbox)(nil), true},
		{"typed-nil-map", map[string]interface{}(nil), true},
		{"typed-nil-slice", []string(nil), true},
		{"typed-nil-chan", (chan int)(nil), true},
		{"typed-nil-iface-ptr", emptyIface, true},
		{"empty-map", map[string]interface{}{}, false},
		{"empty-slice", []string{}, false},
		{"zero-struct", struct{ A int }{}, false},
		{"ptr-zero-struct", &struct{ A int }{}, false},
		{"typed-nil-func", r116v3FnSandbox(nil), false},
		{"real", &r116v3Sandbox{n: 2}, false},
	}
	for _, entry := range r116v3Entries {
		for _, k := range kinds {
			ran, seen, err := r116v3Run(entry, nil, nil, agentBox, k.v)
			if err != nil || !ran {
				t.Fatalf("%s %s: ran=%v err=%v", entry, k.name, ran, err)
			}
			got := seen == interface{}(agentBox)
			if k.keep != got {
				t.Errorf("%s %s: tool saw %#v; the agent's sandbox kept = %v, want %v", entry, k.name, seen, got, k.keep)
			}
		}
	}
}

// An approval secret override: only a non-empty one replaces the agent's.
func TestR116verify3SecretOverrideKinds(t *testing.T) {
	w := &WorkflowAgent{ExperimentalToolApprovalSecret: []byte("agent")}
	for name, v := range map[string][]byte{"nil": nil, "empty": {}, "empty-cap": make([]byte, 0, 8), "real": []byte("call")} {
		want := "agent"
		if name == "real" {
			want = "call"
		}
		for _, where := range []string{"stream", "generate"} {
			var got []byte
			if where == "stream" {
				got = w.effectiveToolApprovalSecret(WorkflowStreamOptions{ExperimentalToolApprovalSecret: v}, WorkflowGenerateOptions{})
			} else {
				got = w.effectiveToolApprovalSecret(WorkflowStreamOptions{}, WorkflowGenerateOptions{ExperimentalToolApprovalSecret: v})
			}
			if string(got) != want {
				t.Errorf("%s/%s: secret %q, want %q", name, where, got, want)
			}
		}
	}
}
