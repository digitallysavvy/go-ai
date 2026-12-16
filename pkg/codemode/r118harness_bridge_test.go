package codemode

import (
	"context"
	"runtime"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118 harness: the caller functions the tool bridge runs that the
// round-117 lifecycle matrix does not name: a needs-approval function and an
// approval callback that end their goroutine, a custom Parameters validator
// that panics or ends its goroutine. Fault x entry point x cancel timing
// (cancelled before the call, after the start, never). Contracts: the call
// is settled exactly once with an error (never approved, never run), the
// bridge shuts down, and no goroutine of the call is left.

type r118hPanicValidator struct{ do func() }

func (v r118hPanicValidator) Validate(interface{}) error { v.do(); return nil }
func (v r118hPanicValidator) JSONSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object"}
}

func TestR118harnessBridgeCallerFunctions(t *testing.T) {
	faults := map[string]func(){
		"panic":  func() { panic("r118 boom") },
		"goexit": func() { runtime.Goexit() },
	}
	entries := []string{"needsApproval", "approvalCallback", "schemaValidate"}
	cancels := []string{"never", "before", "after"}
	cells := 0
	for fname, do := range faults {
		for _, entry := range entries {
			for _, cancelAt := range cancels {
				cells++
				name := fname + "/" + entry + "/" + cancelAt
				t.Run(name, func(t *testing.T) {
					snap := gosnap.Take()
					var ran sync.Mutex
					executed := 0
					tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
						Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
							ran.Lock()
							executed++
							ran.Unlock()
							return 1, nil
						}}
					opts := &Options{Approval: &ApprovalOptions{Mode: ApprovalModeCallback, OnApprovalRequired: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
						return ApprovalDecision{Approved: true}, nil
					}}}
					switch entry {
					case "needsApproval":
						tool.NeedsApproval = func(context.Context, map[string]interface{}) bool { do(); return false }
					case "approvalCallback":
						tool.NeedsApproval = true
						opts.Approval.OnApprovalRequired = func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
							do()
							return ApprovalDecision{Approved: true}, nil
						}
					case "schemaValidate":
						tool.Parameters = r118hPanicValidator{do: do}
					}
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					b := newToolBridge(ctx, RunInput{Tools: ToolSet{"t": tool}}, opts, resolvedPolicy{}, "outer", nil, nil, nil)
					if cancelAt == "before" {
						cancel()
					}
					b.start("t", "{}", nil)
					switch cancelAt {
					case "after":
						cancel()
					case "never":
						// Never cancelled: the call runs into its fault before
						// shutdown cancels the host calls. Without this wait
						// shutdown's cancel could win the race and the call
						// ended as an abort, the "before" cell again.
						if err := b.waitCompletion(context.Background()); err != nil {
							t.Fatal(err)
						}
					}
					b.shutdown()
					for b.takeCompletion() {
					}
					b.mu.Lock()
					routed := len(b.ready) + len(b.committed) + len(b.pendingBatch)
					fatal := b.fatalErr
					b.mu.Unlock()
					if routed != 1 && fatal == nil {
						t.Fatalf("call routed %d times (fatal=%v), want exactly once", routed, fatal)
					}
					if n := b.inFlightCount(); n != 0 {
						t.Fatalf("%d calls still in flight", n)
					}
					ran.Lock()
					if executed != 0 {
						t.Fatalf("the tool ran %d times although its approval / validation ended abnormally", executed)
					}
					ran.Unlock()
					snap.Settled(t)
				})
			}
		}
	}
	t.Logf("r118harness bridge caller-function cells: %d", cells)
}
