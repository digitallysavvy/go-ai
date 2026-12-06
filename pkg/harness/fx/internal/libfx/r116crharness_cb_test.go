package libfx

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

var r116cbTable = cbcell.Table{
	"Options": {Zero: Options{}, Run: func(t *testing.T, plug func(interface{})) string {
		return func() (out string) {
			defer func() {
				if r := recover(); r != nil {
					out = fmt.Sprint("recovered in the caller: ", r)
				}
			}()
			line := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","n":1}}` + "\n"
			wasm := pinnedGuest(code(
				fdCall(t, "fd_write", 1, 1032, 1104),
				fdCall(t, "fd_read", 0, 1024, 1100),
			), lineData(line))
			var o Options
			plug(&o)
			e := startFake(t, wasm, o)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = e.Close(ctx)
			waitDone(t, e)
			testwait.Recv(t, e.dispatched)
			return fmt.Sprint("completed, err=", e.Err())
		}()
	}},
}

func TestR116crharnessCallbackCellChild(t *testing.T) { cbcell.Child(t, r116cbTable) }

func TestR116crharnessCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116cbTable, "TestR116crharnessCallbackCellChild")
}

// Options: OnNotification and OnGuestNotification are reached by the cell;
// Fetch and ExecuteTool run on goroutines that recover (TestR116crharness
// StreamReleasedWhenFetchPanics, HTTPRequestReleasedWhenFetchPanics and the
// "panics" row of the host tool test in abi_test.go).
func TestR116crharnessCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116cbTable, map[string]string{
		"Tool":             "Execute runs on the host tool goroutine, which recovers (abi_test.go, the \"panics\" tool: the call fails with -1)",
		"AgentOptions":     "Fetch runs under the recovered fetch goroutines; OnHook and OnReceive run inside OnGuestNotification on the guest goroutine, where a panic ends the core with an error (TestR116crharnessNotificationHandlerPanics/OnGuestNotification)",
		"SubscriptionAuth": "every callback runs inside the Fetch path (the authorizer wraps the caller's Fetch), under the recovered fetch goroutines",
	})
}
