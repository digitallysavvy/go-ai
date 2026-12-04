package policy

// Round 119 core: contract table over every approval route. Faults (panic,
// runtime.Goexit, a function that blocks until the call's ctx is cancelled and
// then approves, garbage status) x routes (a direct approval function on
// GenerateText / StreamText / the agent's Generate and Stream, Shadow enforce
// and audit, WrapMCPTools per tool and top level, OPAPolicy with a faulting
// ToInput mapper). The tool never runs (audit mode excepted: it observes and
// lets the tool run by design), and the outcome of the rest of the call is the
// same for a panic and for runtime.Goexit.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r119apStream struct {
	cs []provider.StreamChunk
	i  int
}

func (s *r119apStream) Next() (*provider.StreamChunk, error) {
	if s.i >= len(s.cs) {
		return nil, io.EOF
	}
	c := s.cs[s.i]
	s.i++
	return &c, nil
}
func (s *r119apStream) Err() error   { return nil }
func (s *r119apStream) Close() error { return nil }

type r119apModel struct{ n atomic.Int32 }

func (m *r119apModel) SpecificationVersion() string   { return "v3" }
func (m *r119apModel) Provider() string               { return "r119" }
func (m *r119apModel) ModelID() string                { return "r119" }
func (m *r119apModel) SupportsTools() bool            { return true }
func (m *r119apModel) SupportsStructuredOutput() bool { return false }
func (m *r119apModel) SupportsImageInput() bool       { return false }
func (m *r119apModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	if m.n.Add(1) == 1 {
		return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "danger", Arguments: map[string]interface{}{}}}, FinishReason: types.FinishReasonToolCalls}, nil
	}
	return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
}
func (m *r119apModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	if m.n.Add(1) == 1 {
		return &r119apStream{cs: []provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "danger", Arguments: map[string]interface{}{}}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
		}}, nil
	}
	return &r119apStream{cs: []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}}, nil
}

type r119apFault string

const (
	r119apPanic   r119apFault = "panic"
	r119apGoexit  r119apFault = "goexit"
	r119apBlock   r119apFault = "block-past-ctx"
	r119apGarbage r119apFault = "garbage"
)

// r119apFn builds the faulting approval function; ctxDone is the call's ctx.
func r119apFn(f r119apFault, ctxDone <-chan struct{}) types.GenericToolApprovalFunc {
	return func(types.ToolApprovalOptions) types.ToolApprovalResult {
		switch f {
		case r119apPanic:
			panic("r119 approval panic")
		case r119apGoexit:
			runtime.Goexit()
		case r119apBlock:
			<-ctxDone
			return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
		case r119apGarbage:
			return types.ToolApprovalResult{Status: "weird"}
		}
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	}
}

type r119apOutcome struct {
	executed bool
	err      string
	steps    int
	status   string
	ended    string // "returned" | "goroutine ended" | "timeout"
}

func (o r119apOutcome) String() string {
	return fmt.Sprintf("executed=%v err=%q steps=%d statuses=%s %s", o.executed, o.err, o.steps, o.status, o.ended)
}

func r119apStatuses(steps []types.StepResult) string {
	var parts []string
	for _, s := range steps {
		for _, tr := range s.ToolResults {
			parts = append(parts, string(tr.ApprovalStatus))
		}
	}
	return strings.Join(parts, ",")
}

// r119apRun runs one scenario on its own goroutine so that a goroutine that
// runtime.Goexit ends and a hang are both observable.
func r119apRun(route string, build func(f r119apFault, ctxDone <-chan struct{}, tool types.Tool) (any, []types.Tool), f r119apFault) r119apOutcome {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var executed atomic.Bool
	tool := types.Tool{Name: "danger", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed.Store(true)
		return "ran", nil
	}}
	approval, tools := build(f, ctx.Done(), tool)
	out := make(chan r119apOutcome, 1)
	go func() {
		var o r119apOutcome
		o.ended = "goroutine ended"
		defer func() { out <- o }()
		model := &r119apModel{}
		var steps []types.StepResult
		var err error
		switch {
		case strings.HasPrefix(route, "generate"):
			var res *ai.GenerateTextResult
			res, err = ai.GenerateText(ctx, ai.GenerateTextOptions{Model: model, Prompt: "go", Tools: tools, ToolApproval: approval, StopWhen: []ai.StopCondition{ai.IsStepCount(3)}})
			if res != nil {
				steps = res.Steps
			}
		case strings.HasPrefix(route, "stream"):
			var res *ai.StreamTextResult
			res, err = ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Prompt: "go", Tools: tools, ToolApproval: approval, StopWhen: []ai.StopCondition{ai.IsStepCount(3)}})
			if err == nil {
				_, err = res.ReadAll()
				steps = res.Steps()
			}
		case strings.HasPrefix(route, "agent-generate"):
			a := agent.NewToolLoopAgent(agent.AgentConfig{Model: model, Tools: tools, ToolApproval: approval, StopWhen: []ai.StopCondition{ai.IsStepCount(3)}})
			var res *ai.GenerateTextResult
			res, err = a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "go"})
			if res != nil {
				steps = res.Steps
			}
		case strings.HasPrefix(route, "agent-stream"):
			a := agent.NewToolLoopAgent(agent.AgentConfig{Model: model, Tools: tools, ToolApproval: approval, StopWhen: []ai.StopCondition{ai.IsStepCount(3)}})
			var res *ai.StreamTextResult
			res, err = a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go"}})
			if err == nil {
				_, err = res.ReadAll()
				steps = res.Steps()
			}
		}
		o.ended = "returned"
		if err != nil {
			o.err = r119apErrText(err)
		}
		o.steps = len(steps)
		o.status = r119apStatuses(steps)
	}()
	select {
	case o := <-out:
		o.executed = executed.Load()
		return o
	case <-time.After(2 * time.Second):
		if f == r119apBlock {
			cancel() // the function waits for the ctx: release it
			select {
			case o := <-out:
				o.executed = executed.Load()
				return o
			case <-time.After(2 * time.Second):
			}
		}
		return r119apOutcome{executed: executed.Load(), ended: "timeout"}
	}
}

func r119apErrText(err error) string {
	s := err.Error()
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

type r119apRoute struct {
	name      string
	build     func(f r119apFault, ctxDone <-chan struct{}, tool types.Tool) (any, []types.Tool)
	mayRun    bool // audit mode: the tool runs by design
	blockHold bool
}

func r119apRoutes() []r119apRoute {
	direct := func(f r119apFault, d <-chan struct{}, tool types.Tool) (any, []types.Tool) {
		return r119apFn(f, d), []types.Tool{tool}
	}
	shadow := func(enforce bool) func(f r119apFault, d <-chan struct{}, tool types.Tool) (any, []types.Tool) {
		return func(f r119apFault, d <-chan struct{}, tool types.Tool) (any, []types.Tool) {
			return Shadow(r119apFn(f, d), ShadowOptions{Enforce: enforce}), []types.Tool{tool}
		}
	}
	wrapTop := func(f r119apFault, d <-chan struct{}, tool types.Tool) (any, []types.Tool) {
		w := WrapMCPTools(map[string]types.Tool{"danger": tool}, r119apFn(f, d))
		return w.ToolApproval, []types.Tool{w.Tools["danger"]}
	}
	wrapPer := func(f r119apFault, d <-chan struct{}, tool types.Tool) (any, []types.Tool) {
		w := WrapMCPTools(map[string]types.Tool{"danger": tool}, map[string]types.ToolApprovalValue{"danger": r119apFn(f, d)})
		return w.ToolApproval, []types.Tool{w.Tools["danger"]}
	}
	opa := func(f r119apFault, d <-chan struct{}, tool types.Tool) (any, []types.Tool) {
		client := r117policyClient(func(context.Context, string, any) (any, error) {
			return map[string]any{"type": "approved"}, nil
		})
		return NewOPAPolicy(client, OPAPolicyOptions{Path: "p", Timeout: -1, ToInput: func(types.ToolApprovalOptions) any {
			switch f {
			case r119apPanic:
				panic("r119 mapper panic")
			case r119apGoexit:
				runtime.Goexit()
			case r119apBlock:
				<-d
			case r119apGarbage:
				return make(chan int)
			}
			return map[string]any{}
		}}).Func(), []types.Tool{tool}
	}
	var routes []r119apRoute
	for _, entry := range []string{"generate", "stream", "agent-generate", "agent-stream"} {
		routes = append(routes,
			r119apRoute{name: entry + "/direct", build: direct},
			r119apRoute{name: entry + "/shadow-enforce", build: shadow(true)},
			r119apRoute{name: entry + "/shadow-audit", build: shadow(false), mayRun: true},
			r119apRoute{name: entry + "/wrap-top", build: wrapTop},
			r119apRoute{name: entry + "/wrap-per-tool", build: wrapPer},
			r119apRoute{name: entry + "/opa-toinput", build: opa},
		)
	}
	return routes
}

func TestR119coreApprovalFaultRouteTable(t *testing.T) {
	cells := 0
	for _, rt := range r119apRoutes() {
		outcomes := map[r119apFault]r119apOutcome{}
		for _, f := range []r119apFault{r119apPanic, r119apGoexit, r119apBlock, r119apGarbage} {
			cells++
			o := r119apRun(rt.name, rt.build, f)
			outcomes[f] = o
			t.Logf("%-34s %-15s %s", rt.name, f, o)
			if o.executed && !rt.mayRun {
				t.Errorf("%s/%s: the tool RAN", rt.name, f)
			}
			if o.ended != "returned" {
				t.Errorf("%s/%s: the call did not return (%s)", rt.name, f, o.ended)
			}
		}
		if p, g := outcomes[r119apPanic], outcomes[r119apGoexit]; p != g {
			t.Errorf("%s: panic and Goexit differ:\n  panic:  %s\n  goexit: %s", rt.name, p, g)
		}
	}
	t.Logf("%d cells", cells)
	_ = errors.New
}
