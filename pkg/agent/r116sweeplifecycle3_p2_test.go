package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Round 116 sweep-lifecycle3 (P2): every func-typed exported field of the agent
// structs made to panic (cbcell). Each cell runs every entry point (Generate,
// GenerateAgent, Stream drained to the end, Execute) through scenarios that
// reach the callbacks (a tool step, a failing tool, a provider error, a
// cancelled context, an approval-required tool). The cell passes when the
// process survives and each entry returns, reports an error, or lets the
// caller recover the panic; a hang is a failure.

type r116sl3aScenario struct {
	name     string
	toolErr  bool
	provErr  bool
	cancel   bool
	approval bool
	unknown  bool // the model calls a tool that does not exist
	warn     bool
}

func r116sl3aScenarios() []r116sl3aScenario {
	return []r116sl3aScenario{
		{name: "tool"},
		{name: "tool-error", toolErr: true},
		{name: "approval", approval: true},
		{name: "unknown-tool", unknown: true, warn: true},
		{name: "provider-error", provErr: true},
		{name: "cancel", cancel: true},
	}
}

func r116sl3aTools(sc r116sl3aScenario) []types.Tool {
	return []types.Tool{{
		Name: "t", Description: "d",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			if sc.toolErr {
				return nil, errors.New("tool failed")
			}
			return "ok", nil
		},
	}}
}

func r116sl3aModel(sc r116sl3aScenario, cancel context.CancelFunc) *testutil.MockLanguageModel {
	step := 0
	call := func() *types.ToolCall {
		name := "t"
		if sc.unknown {
			name = "nope"
		}
		return &types.ToolCall{ID: "c1", ToolName: name, Arguments: map[string]interface{}{"a": 1}}
	}
	warnings := func() []types.Warning {
		if sc.warn {
			return []types.Warning{{Type: "other", Message: "w"}}
		}
		return nil
	}
	return &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			step++
			if sc.provErr {
				return nil, errors.New("provider call failed")
			}
			if sc.cancel {
				cancel()
				return nil, errors.New("provider failed")
			}
			if step == 1 {
				return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{*call()}, Warnings: warnings()}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			step++
			switch {
			case sc.provErr:
				return nil, errors.New("provider call failed")
			case sc.cancel:
				cancel()
				return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "a"}, {Type: provider.ChunkTypeText, Text: "b"}}), nil
			case step == 1:
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeStreamStart, Warnings: warnings()},
					{Type: provider.ChunkTypeToolInputStart, ToolCall: call()},
					{Type: provider.ChunkTypeToolCall, ToolCall: call()},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
				}), nil
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
		},
	}
}

func r116sl3aCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "recovered in the caller"
		}
	}()
	return fn()
}

// r116sl3aRun runs every entry point of the agent built from cfg through every
// scenario. gen / str are the per-call options (nil: defaults).
func r116sl3aRun(cfg AgentConfig, gen *AgentGenerateOptions, str *AgentStreamOptions) string {
	var out []string
	for _, sc := range r116sl3aScenarios() {
		ctx, cancel := context.WithCancel(context.Background())
		c := cfg
		c.Tools = r116sl3aTools(sc)
		c.ToolApprovalRequired = sc.approval
		g := AgentGenerateOptions{}
		if gen != nil {
			g = *gen
		}
		g.Prompt = "go"
		s := AgentStreamOptions{}
		if str != nil {
			s = *str
		}
		s.AgentGenerateOptions = g
		s.Prompt = "go"
		newAgent := func() *ToolLoopAgent {
			cc := c
			cc.Model = r116sl3aModel(sc, cancel)
			return NewToolLoopAgent(cc)
		}
		entries := map[string]func() string{
			"Generate": func() string {
				_, err := newAgent().Generate(ctx, g)
				return fmt.Sprint("err=", err != nil)
			},
			"GenerateAgent": func() string {
				_, err := newAgent().GenerateAgent(ctx, g)
				return fmt.Sprint("err=", err != nil)
			},
			"Stream": func() string {
				res, err := newAgent().Stream(ctx, s)
				if err != nil {
					return "err"
				}
				_, err = res.ReadAll()
				return fmt.Sprint("err=", err != nil)
			},
			"Execute": func() string {
				_, err := newAgent().Execute(ctx, "go")
				return fmt.Sprint("err=", err != nil)
			},
		}
		for _, name := range []string{"Generate", "GenerateAgent", "Stream", "Execute"} {
			r := r116sl3aCatch(entries[name])
			if strings.HasPrefix(r, "recovered") {
				out = append(out, sc.name+"/"+name+": "+r)
			}
		}
		cancel()
	}
	return "returned; " + strings.Join(out, "; ")
}

var r116sl3aTable = cbcell.Table{
	"AgentConfig": {Zero: AgentConfig{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var cfg AgentConfig
		plug(&cfg)
		return r116sl3aRun(cfg, nil, nil)
	}},
	"AgentGenerateOptions": {Zero: AgentGenerateOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var o AgentGenerateOptions
		plug(&o)
		return r116sl3aRun(AgentConfig{}, &o, nil)
	}},
	"AgentStreamOptions": {Zero: AgentStreamOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var o AgentStreamOptions
		plug(&o)
		return r116sl3aRun(AgentConfig{}, nil, &o)
	}},
	"PrepareCallConfig": {Zero: PrepareCallConfig{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var pc PrepareCallConfig
		plug(&pc)
		return r116sl3aRun(AgentConfig{PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
			dst, src := reflect.ValueOf(&c).Elem(), reflect.ValueOf(pc)
			for _, name := range cbcell.FuncFields(dst.Type()) {
				dst.FieldByName(name).Set(src.FieldByName(name))
			}
			return c
		}}, nil, nil)
	}},
	"Skill": {Zero: Skill{}, Run: func(_ *testing.T, plug func(interface{})) string {
		sk := Skill{Name: "s"}
		plug(&sk)
		a := NewToolLoopAgent(AgentConfig{})
		if err := a.AddSkill(&sk); err != nil {
			return "error: " + err.Error()
		}
		return r116sl3aCatch(func() string {
			_, err := a.ExecuteSkill(context.Background(), "s", "in")
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"CreateAgentUIStreamFromUIMessagesOptions": {Zero: CreateAgentUIStreamFromUIMessagesOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var o CreateAgentUIStreamFromUIMessagesOptions
		plug(&o)
		o.UIMessages = json.RawMessage(`[{"id":"1","role":"user","parts":[{"type":"text","text":"hi"},{"type":"data-context","data":{"project":"x"}}]}]`)
		return r116sl3aCatch(func() string {
			a := NewToolLoopAgent(AgentConfig{Model: r116sl3aModel(r116sl3aScenario{}, func() {})})
			chunks, errs, err := CreateAgentUIStreamFromUIMessages(context.Background(), a, o)
			if err != nil {
				return "error: " + err.Error()
			}
			for range chunks {
			}
			return fmt.Sprint("returned, err=", <-errs)
		})
	}},
}

func TestR116SweepLifecycle3P2AgentCallbackCellChild(t *testing.T) {
	cbcell.Child(t, r116sl3aTable)
}

func TestR116SweepLifecycle3P2AgentCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3aTable, "TestR116SweepLifecycle3P2AgentCallbackCellChild")
}

func TestR116SweepLifecycle3P2AgentCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3aTable, map[string]string{})
}

var _ = ai.StreamTextOptions{}
