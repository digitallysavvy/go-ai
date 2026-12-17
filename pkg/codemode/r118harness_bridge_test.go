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
	// "during" is "after" with the cancel held until the caller function has
	// started (the order CI run 49738001137 hit in schemaValidate/after): the
	// call is past invoke's first cancellation check, and the cancel must still
	// abort it.
	cancels := []string{"never", "before", "after", "during"}
	cells := 0
	for fname, do := range faults {
		for _, entry := range entries {
			for _, cancelAt := range cancels {
				cells++
				name := fname + "/" + entry + "/" + cancelAt
				t.Run(name, func(t *testing.T) {
					snap := gosnap.Take()
					do := do
					entered, release := make(chan struct{}), make(chan struct{})
					if cancelAt == "during" {
						fault := do
						do = func() { close(entered); <-release; fault() }
					}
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
					case "during":
						<-entered
						cancel()
						close(release)
						if err := b.waitCompletion(context.Background()); err != nil {
							t.Fatal(err)
						}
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
					// A call is settled exactly once: as the run's abort (fatal,
					// nothing recorded for the call), or as one call error. A
					// call error is one ledger entry (committed) plus its
					// response queued for the guest (ready): the same
					// settlement, so the two are checked together, not added.
					b.mu.Lock()
					fatal := b.fatalErr
					committed := len(b.committed)
					rec, hasRec := b.committed[0]
					resp, hasResp := b.ready[b.nextResponseOrder]
					queued, pending := len(b.ready), len(b.pendingBatch)
					b.mu.Unlock()
					switch {
					case cancelAt == "never" && fatal != nil:
						t.Fatalf("a call that was never cancelled ended the run (fatal=%v)", fatal)
					case cancelAt == "during" && fatal == nil:
						// TS races validation, needsApproval and the approval
						// callback against the abort signal alike: a cancel while
						// any of them runs aborts the call.
						t.Fatalf("a call cancelled while its caller function ran settled as a call error, want the abort")
					case fatal != nil:
						if committed+queued+pending != 0 {
							t.Fatalf("aborted run (%v) also settled the call: %d ledger, %d queued, %d pending", fatal, committed, queued, pending)
						}
					case committed != 1 || !hasRec || rec.Status != replayStatusRejected || queued != 1 || !hasResp || resp.id != 1 || resp.ok || pending != 0:
						t.Fatalf("call settled as %d ledger (%+v), %d queued (%+v), %d pending; want exactly one call error", committed, rec, queued, resp, pending)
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
