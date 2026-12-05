package ai

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Round 120 r1: a caller's approval function that waits on the ctx the caller
// handed to the public entry point returns the moment that ctx is done. Go
// closes a parent's Done before it cancels its children, so the SDK's derived
// ctx can still be live; the tool must not run (K1). The window is built on
// purpose, with no clock: the caller's ctx is a context.Context of its own
// whose AfterFunc (the hook the standard library uses to propagate a parent's
// end to the contexts derived from it) is HELD. end() makes the caller's ctx
// done (Done closed, Err set) and every derived ctx stays live until release().

type r120r1Held struct {
	parent context.Context // Value and Deadline only (nil: none)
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

// AfterFunc is the standard library's afterFuncer hook: the derived contexts
// register how they are ended with the parent and nothing runs until release.
func (c *r120r1Held) AfterFunc(f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.after = append(c.after, f)
	return func() bool { return true }
}

// end ends the caller's ctx (once): Err is set before Done is closed, as in
// the standard library.
func (c *r120r1Held) end() {
	if !c.ended.CompareAndSwap(false, true) {
		return
	}
	c.mu.Lock()
	c.err = context.Canceled
	c.mu.Unlock()
	close(c.done)
}

// release lets the end of the caller's ctx reach the contexts derived from it.
func (c *r120r1Held) release() {
	c.end() // a ctx that never ended ends now, as the caller's cleanup does
	c.mu.Lock()
	fs := c.after
	c.after = nil
	c.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

// r120r1Timeout gives every call a total and a per-step ctx of its own (derived
// from the caller's, never firing): the contexts the window is about.
func r120r1Timeout() *TimeoutConfig {
	d := time.Hour
	return &TimeoutConfig{Total: &d, PerStep: &d}
}

type r120r1Model struct{ *testutil.MockLanguageModel }

func newR120r1Model(withToolCall bool) *r120r1Model {
	call := types.ToolCall{ID: "call-1", ToolName: "probe", Arguments: map[string]interface{}{}}
	var calls atomic.Int32
	m := &testutil.MockLanguageModel{ToolSupport: true}
	m.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		if withToolCall && calls.Add(1) == 1 {
			return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, FinishReason: types.FinishReasonToolCalls}, nil
		}
		return &types.GenerateResult{Text: "done", Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop}, nil
	}
	m.DoStreamFunc = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		if withToolCall && calls.Add(1) == 1 {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &call},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
			}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeText, Text: "done"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
		}), nil
	}
	return &r120r1Model{m}
}

// r120r1Outcome is what the approval function does after the caller's ctx
// ended: it answers, or faults.
type r120r1Outcome struct {
	name  string
	fault func() // panic / Goexit
	allow bool   // the answer lets the tool run
}

func r120r1Outcomes() []r120r1Outcome {
	out := []r120r1Outcome{
		{name: "approve", allow: true},
		{name: "deny"},
		{name: "goexit", fault: func() { runtime.Goexit() }},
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
	reason := "no"
	return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
}

type r120r1Cell struct {
	held    *r120r1Held
	ran     atomic.Int32
	entered atomic.Int32
	// derivedLive: the ctx the SDK gave the approval function was still live
	// after the caller's ctx ended (only a ctx-taking approval can see it)
	derivedLive atomic.Int32
	// root: the ctx an integration's OnStart handed back as the call's root
	// (the "root" variant ends it instead of the caller's ctx)
	root atomic.Pointer[r120r1Held]
}

// r120r1Tel returns a held ctx of its own from OnStart: the SDK derives every
// ctx of the call from it, so it is one more ctx of the chain.
type r120r1Tel struct {
	telemetry.NoopTelemetryIntegration
	cell *r120r1Cell
}

func (t r120r1Tel) OnStart(ctx context.Context, _ telemetry.TelemetryStartEvent) context.Context {
	root := newR120r1Held()
	root.parent = ctx
	t.cell.root.Store(root)
	return root
}

// endCtx ends the ctx the variant is about.
func (c *r120r1Cell) endCtx(variant string) {
	if variant == "root" {
		c.root.Load().end()
		return
	}
	c.held.end()
}

// telemetry is the options of the "root" and "caller+root" variants ("caller+root":
// the integration's root is live and not linked to the caller's ctx, which ends).
func (c *r120r1Cell) telemetry(variant string) *telemetry.Options {
	if variant == "caller" {
		return nil
	}
	on := true
	return &telemetry.Options{IsEnabled: &on, Integrations: []telemetry.TelemetryIntegration{r120r1Tel{cell: c}}}
}

func (c *r120r1Cell) newTool() types.Tool {
	return types.Tool{
		Name:       "probe",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			c.ran.Add(1)
			return "ok", nil
		},
	}
}

// approval builds the approval of one kind: the approval function ends the
// caller's ctx (when end is set) and answers.
func (c *r120r1Cell) approval(kind, variant string, o r120r1Outcome, end bool, tool *types.Tool) types.ToolApprovalConfig {
	step := func() types.ToolApprovalResult {
		c.entered.Add(1)
		if end {
			c.endCtx(variant)
		}
		return o.answer()
	}
	fn := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { return step() })
	switch kind {
	case "direct":
		return fn
	case "shadow-enforce":
		return policy.Shadow(fn, policy.ShadowOptions{Enforce: true})
	case "wrapmcp":
		return policy.WrapMCPTools(map[string]types.Tool{"probe": *tool}, fn).ToolApproval
	case "needs":
		// the tool's own NeedsApprovalFunc is handed the SDK's ctx: it proves
		// that ctx is still live when the caller's is done
		tool.NeedsApproval = types.ToolNeedsApprovalFunc(func(ctx context.Context, _ map[string]interface{}, _ types.ToolNeedsApprovalOptions) bool {
			c.entered.Add(1)
			if end {
				c.endCtx(variant)
				if ctx.Err() == nil {
					c.derivedLive.Add(1)
				}
			}
			if o.fault != nil {
				o.fault()
			}
			// "no approval needed" lets the tool run: the answer "approve"
			return !o.allow
		})
		return nil
	}
	panic("unknown approval kind " + kind)
}

func r120r1ResumeHistory() []types.Message {
	return []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "probe", Arguments: map[string]interface{}{}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true},
		}},
	}
}

// r120r1Routes: every route in pkg/ai that runs a tool after an approval
// decision. Each returns the error the call ended with.
var r120r1Routes = []struct {
	name string
	run  func(ctx context.Context, tools []types.Tool, approval types.ToolApprovalConfig, tel *telemetry.Options) error
}{
	// resolveToolApproval at the tool-call chunk (stream_eager_approval.go)
	{"stream-eager", func(ctx context.Context, tools []types.Tool, approval types.ToolApprovalConfig, tel *telemetry.Options) error {
		res, err := StreamText(ctx, StreamTextOptions{Model: newR120r1Model(true), Prompt: "p", Tools: tools, ToolApproval: approval, Timeout: r120r1Timeout(), Telemetry: tel})
		if err != nil {
			return err
		}
		_, err = res.ReadAll()
		return err
	}},
	// resolveToolApproval inside executeTool (generate.go), the route of
	// WorkflowAgent's streams
	{"stream-deferred", func(ctx context.Context, tools []types.Tool, approval types.ToolApprovalConfig, tel *telemetry.Options) error {
		res, err := StreamText(ctx, StreamTextOptions{Model: newR120r1Model(true), Prompt: "p", Tools: tools, ToolApproval: approval, Timeout: r120r1Timeout(), Telemetry: tel, Internal: &InternalOptions{DeferApprovalRequests: true}})
		if err != nil {
			return err
		}
		_, err = res.ReadAll()
		return err
	}},
	// notifyToolCallsAndResolveApprovals (generate.go)
	{"generate", func(ctx context.Context, tools []types.Tool, approval types.ToolApprovalConfig, tel *telemetry.Options) error {
		_, err := GenerateText(ctx, GenerateTextOptions{Model: newR120r1Model(true), Prompt: "p", Tools: tools, ToolApproval: approval, Timeout: r120r1Timeout(), Telemetry: tel})
		return err
	}},
	// validateApprovedToolApprovals re-resolves the policy of a resumed call
	{"stream-resume", func(ctx context.Context, tools []types.Tool, approval types.ToolApprovalConfig, tel *telemetry.Options) error {
		res, err := StreamText(ctx, StreamTextOptions{Model: newR120r1Model(false), Messages: r120r1ResumeHistory(), Tools: tools, ToolApproval: approval, Timeout: r120r1Timeout(), Telemetry: tel})
		if err != nil {
			return err
		}
		_, err = res.ReadAll()
		return err
	}},
	{"generate-resume", func(ctx context.Context, tools []types.Tool, approval types.ToolApprovalConfig, tel *telemetry.Options) error {
		_, err := GenerateText(ctx, GenerateTextOptions{Model: newR120r1Model(false), Messages: r120r1ResumeHistory(), Tools: tools, ToolApproval: approval, Timeout: r120r1Timeout(), Telemetry: tel})
		return err
	}},
}

// TestR120r1ApprovalChecksTheCallersCtx: one cell per route x approval kind x
// outcome (approve, deny, goexit, every panic value kind). In every cell the
// caller's ctx is done when the approval function returns and the SDK's
// derived ctx is not (held propagation): the tool runs 0 times and the call
// ends with the context's error. The control cells (the caller's ctx never
// ends) run the tool once for an approving answer, which shows the cells can
// run it.
func TestR120r1ApprovalChecksTheCallersCtx(t *testing.T) {
	for _, route := range r120r1Routes {
		route := route
		for _, kind := range []string{"direct", "shadow-enforce", "wrapmcp", "needs"} {
			kind := kind
			for _, variant := range []string{"caller", "root", "caller+root"} {
				variant := variant
				for _, o := range r120r1Outcomes() {
					o := o
					if variant != "caller" && kind != "direct" && kind != "needs" {
						continue
					}
					t.Run(route.name+"/"+kind+"/"+variant+"/"+o.name, func(t *testing.T) {
						cell := &r120r1Cell{held: newR120r1Held()}
						tool := cell.newTool()
						approval := cell.approval(kind, variant, o, true, &tool)
						err := route.run(cell.held, []types.Tool{tool}, approval, cell.telemetry(variant))
						cell.held.release()
						if r := cell.root.Load(); r != nil {
							r.release()
						}
						if cell.entered.Load() == 0 {
							t.Fatalf("the approval function was never called (err=%v)", err)
						}
						// GenerateText resumes approvals on the root ctx itself (no
						// derived ctx of its own there): the ctx the function is
						// handed is the ended one, and the guard catches that
						if kind == "needs" && (route.name != "generate-resume" || variant != "root") && cell.derivedLive.Load() == 0 {
							t.Fatal("the SDK's derived ctx was already done when the ctx ended: the window was not built")
						}
						if got := cell.ran.Load(); got != 0 {
							t.Fatalf("the tool ran %d time(s) after a ctx of the call was done (approval outcome %s, err=%v)", got, o.name, err)
						}
						// an answer after a done ctx is the ctx error; a fault (a panic,
						// a Goexit) stays the denial it always was (the tool does not
						// run either way)
						if o.fault == nil && !errors.Is(err, context.Canceled) {
							t.Fatalf("the call ended with %v, want the ctx error", err)
						}
					})
				}
			}
			t.Run(route.name+"/"+kind+"/control-ctx-live", func(t *testing.T) {
				cell := &r120r1Cell{held: newR120r1Held()}
				tool := cell.newTool()
				approval := cell.approval(kind, "caller", r120r1Outcomes()[0], false, &tool)
				if err := route.run(cell.held, []types.Tool{tool}, approval, nil); err != nil {
					t.Fatalf("control: %v", err)
				}
				cell.held.release()
				if got := cell.ran.Load(); got != 1 {
					t.Fatalf("control: the tool ran %d time(s), want 1", got)
				}
			})
		}
	}
}
