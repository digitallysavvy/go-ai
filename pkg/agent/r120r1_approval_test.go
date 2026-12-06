package agent

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Round 120 r1 (see pkg/ai r120r1_approval_test.go for the construction): the
// legacy ToolLoopAgent loop (Execute) runs a tool after an approval decision
// at two places, the approval policy (ai.resolveToolApproval, through
// aibridge) and the caller's ToolApprover. Each is checked against every ctx
// of the loop's chain when it answers. The window is built with a caller's
// ctx whose AfterFunc is held: it is done, the loop's derived ctx is live.

type r120r1Held struct {
	parent context.Context
	mu     sync.Mutex
	done   chan struct{}
	err    error
	after  []func()
	ended  atomic.Bool
}

func newR120r1Held() *r120r1Held { return &r120r1Held{done: make(chan struct{})} }

func (c *r120r1Held) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *r120r1Held) Done() <-chan struct{}       { return c.done }
func (c *r120r1Held) Value(k any) any {
	if c.parent != nil {
		return c.parent.Value(k)
	}
	return nil
}
func (c *r120r1Held) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}
func (c *r120r1Held) AfterFunc(f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.after = append(c.after, f)
	return func() bool { return true }
}
func (c *r120r1Held) end() {
	if !c.ended.CompareAndSwap(false, true) {
		return
	}
	c.mu.Lock()
	c.err = context.Canceled
	c.mu.Unlock()
	close(c.done)
}
func (c *r120r1Held) release() {
	c.end()
	c.mu.Lock()
	fs := c.after
	c.after = nil
	c.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

// r120r1Tel hands back detached held contexts from OnStart (the loop's root)
// and OnStepStart (the step's ctx): two more contexts of the chain.
type r120r1Tel struct {
	telemetry.NoopTelemetryIntegration
	cell *r120r1Cell
}

func (t r120r1Tel) OnStart(ctx context.Context, _ telemetry.TelemetryStartEvent) context.Context {
	h := newR120r1Held()
	h.parent = ctx
	t.cell.root.Store(h)
	return h
}

func (t r120r1Tel) OnStepStart(ctx context.Context, _ telemetry.TelemetryStepStartEvent) context.Context {
	h := newR120r1Held()
	h.parent = ctx
	t.cell.step.Store(h)
	return h
}

type r120r1Cell struct {
	caller *r120r1Held
	root   atomic.Pointer[r120r1Held]
	step   atomic.Pointer[r120r1Held]
	ran    atomic.Int32
	asked  atomic.Int32
	// derivedLive: the ctx handed to a ctx-taking approval was live after the
	// ctx under test ended
	derivedLive atomic.Int32
}

// end ends the ctx the variant is about: the caller's ("caller", and
// "caller+root", where the integration's root is live and not linked to it), the
// loop's root or the step's.
func (c *r120r1Cell) end(variant string) {
	switch variant {
	case "root":
		c.root.Load().end()
	case "step":
		c.step.Load().end()
	default:
		c.caller.end()
	}
}

func (c *r120r1Cell) releaseAll() {
	c.caller.release()
	for _, h := range []*r120r1Held{c.root.Load(), c.step.Load()} {
		if h != nil {
			h.release()
		}
	}
}

type r120r1Outcome struct {
	name  string
	fault func()
	allow bool
}

func r120r1Outcomes(goexit bool) []r120r1Outcome {
	out := []r120r1Outcome{{name: "approve", allow: true}, {name: "deny"}}
	if goexit {
		out = append(out, r120r1Outcome{name: "goexit", fault: func() { runtime.Goexit() }})
	}
	for _, pv := range panicvals.All() {
		pv := pv
		out = append(out, r120r1Outcome{name: "panic-" + pv.Name, fault: func() { panic(pv.V) }})
	}
	return out
}

func (o r120r1Outcome) answer() types.ToolApprovalResult {
	if o.fault != nil {
		o.fault()
	}
	if o.allow {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	}
	return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
}

func r120r1Agent(cell *r120r1Cell, resume bool, variant, kind string, o r120r1Outcome, endCtx bool) *ToolLoopAgent {
	tool := types.Tool{
		Name:       "probe",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			cell.ran.Add(1)
			return "ok", nil
		},
	}
	call := types.ToolCall{ID: "call-1", ToolName: "probe", Arguments: map[string]interface{}{}}
	var calls atomic.Int32
	model := &testutil.MockLanguageModel{ToolSupport: true}
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		if !resume && calls.Add(1) == 1 {
			return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, FinishReason: types.FinishReasonToolCalls}, nil
		}
		return &types.GenerateResult{Text: "done", Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop}, nil
	}
	step := func() types.ToolApprovalResult {
		cell.asked.Add(1)
		if endCtx {
			cell.end(variant)
		}
		return o.answer()
	}
	d := time.Hour
	cfg := AgentConfig{Model: model, Tools: []types.Tool{tool}, Timeout: &ai.TimeoutConfig{Total: &d, PerStep: &d}}
	if variant != "caller" {
		on := true
		cfg.Telemetry = &ai.TelemetrySettings{IsEnabled: &on, Integrations: []telemetry.TelemetryIntegration{r120r1Tel{cell: cell}}}
	}
	fn := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { return step() })
	switch kind {
	case "direct":
		cfg.ToolApproval = fn
	case "shadow-enforce":
		cfg.ToolApproval = policy.Shadow(fn, policy.ShadowOptions{Enforce: true})
	case "wrapmcp":
		cfg.ToolApproval = policy.WrapMCPTools(map[string]types.Tool{"probe": tool}, fn).ToolApproval
	case "needs":
		// handed the loop's ctx: it proves that ctx is live when the ctx
		// under test ended
		cfg.Tools[0].NeedsApproval = types.ToolNeedsApprovalFunc(func(ctx context.Context, _ map[string]interface{}, _ types.ToolNeedsApprovalOptions) bool {
			cell.asked.Add(1)
			if endCtx {
				// read before the end: the loop's ctx may reach the held ctx
				// through a wrapper the context package watches on a goroutine
				// of its own (no AfterFunc on the wrapper), and that goroutine
				// cancels the derived ctx at some point after the end, so a read
				// after the end is a race, not a proof. Live just before the end
				// means the derived ctx was not already done, and nothing ends it
				// synchronously with the held ctx (end only closes Done).
				if ctx.Err() == nil {
					cell.derivedLive.Add(1)
				}
				cell.end(variant)
			}
			if o.fault != nil {
				o.fault()
			}
			return !o.allow
		})
	case "approver":
		// the Go-only ToolApprover: no ctx, no approval policy
		cfg.ToolApprovalRequired = true
		cfg.ToolApprover = func(types.ToolCall) bool { return step().Status == types.ToolApprovalStatusApproved }
	}
	return NewToolLoopAgent(cfg)
}

// r120r1Run runs Execute on a goroutine of its own (a Goexit of an approval
// function may end it) and returns the error and whether it returned.
func r120r1Run(ctx context.Context, a *ToolLoopAgent, resume bool) (err error, returned bool) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resume {
			// a history that ends with an approved approval response: the loop
			// resumes it (ai.ResumeToolApprovals) before its first step
			_, err = a.ExecuteWithMessages(ctx, []types.Message{
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
				{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ToolCallContent{ToolCallID: "call-1", ToolName: "probe", Arguments: map[string]interface{}{}},
					types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"},
				}},
				{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true}}},
			})
		} else {
			_, err = a.Execute(ctx, "p")
		}
		returned = true
	}()
	<-done
	return err, returned
}

func TestR120r1ApprovalChecksTheCallersCtx(t *testing.T) {
	for _, rk := range []string{"direct", "shadow-enforce", "wrapmcp", "needs", "approver", "resume/direct", "resume/needs", "resume/wrapmcp"} {
		rk := rk
		resume := strings.HasPrefix(rk, "resume/")
		kind := strings.TrimPrefix(rk, "resume/")
		for _, variant := range []string{"caller", "root", "step", "caller+root"} {
			variant := variant
			if variant != "caller" && kind != "direct" && kind != "approver" {
				continue
			}
			if resume && variant == "step" {
				continue // the resume runs before the first step opens
			}
			// a Goexit in a ToolApprover ends the loop's own goroutine by the
			// agent's design (guard.Call survives a panic only)
			for _, o := range r120r1Outcomes(kind != "approver") {
				o := o
				t.Run(rk+"/"+variant+"/"+o.name, func(t *testing.T) {
					cell := &r120r1Cell{caller: newR120r1Held()}
					a := r120r1Agent(cell, resume, variant, kind, o, true)
					err, returned := r120r1Run(cell.caller, a, resume)
					cell.releaseAll()
					if cell.asked.Load() == 0 {
						t.Fatalf("the approval was never asked (err=%v)", err)
					}
					if got := cell.ran.Load(); got != 0 {
						t.Fatalf("the tool ran %d time(s) after a ctx of the loop was done (outcome %s, err=%v)", got, o.name, err)
					}
					if kind == "needs" && cell.derivedLive.Load() == 0 {
						t.Fatal("the loop's derived ctx was already done when the ctx ended: the window was not built")
					}
					if o.name == "goexit" {
						return // the goroutine ended: no error to read
					}
					if o.fault != nil || (kind == "approver" && o.name != "approve") {
						// the Go-only ToolApprover has no ctx error today: a denial
						// or a panic is a denial result and the tool does not run
						return
					}
					if !returned || !errors.Is(err, context.Canceled) {
						t.Fatalf("Execute returned=%v err=%v, want the ctx error", returned, err)
					}
				})
			}
		}
		t.Run(rk+"/control-ctx-live", func(t *testing.T) {
			cell := &r120r1Cell{caller: newR120r1Held()}
			a := r120r1Agent(cell, resume, "caller", kind, r120r1Outcomes(false)[0], false)
			if err, _ := r120r1Run(cell.caller, a, resume); err != nil {
				t.Fatalf("control: %v", err)
			}
			cell.releaseAll()
			if got := cell.ran.Load(); got != 1 {
				t.Fatalf("control: the tool ran %d time(s), want 1", got)
			}
		})
	}
}
