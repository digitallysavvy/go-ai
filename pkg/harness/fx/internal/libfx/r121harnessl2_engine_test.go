package libfx

import (
	"context"
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

type r121engineBlockErr struct{ entered, release chan struct{} }

func (e r121engineBlockErr) Error() string {
	select {
	case e.entered <- struct{}{}:
	default:
	}
	<-e.release
	return "late text"
}

// engine.go handleCoreRequest: a blocking Error() of a failed host tool ends
// with the effect context (AbortHostEffects) and the request goroutine ends.
func TestR121harnessL2EngineBlockedErrorReleasedByAbort(t *testing.T) {
	line := `{"jsonrpc":"2.0","id":7,"method":"libfx/tool_call","params":{"name":"t","input":{},"toolCallId":"c"}}` + "\n"
	wasm := pinnedGuest(code(fdCall(t, "fd_write", 1, 1032, 1104), fdCall(t, "fd_read", 0, 1024, 1100)), lineData(line))
	snap := gosnap.Take()
	bad := r121engineBlockErr{make(chan struct{}, 1), make(chan struct{})}
	e := startFake(t, wasm, Options{ExecuteTool: func(context.Context, string, json.RawMessage, string) (ToolResult, error) {
		return ToolResult{}, bad
	}})
	select {
	case <-bad.entered:
	case <-time.After(20 * time.Second):
		t.Fatal("tool error never read")
	}
	// effect slot is held while the read blocks
	e.inst.mu.Lock()
	n := len(e.inst.effects)
	e.inst.mu.Unlock()
	t.Logf("effects held while Error blocks: %d", n)
	e.inst.abortHostEffects()
	deadline := time.After(10 * time.Second)
	for {
		e.inst.mu.Lock()
		n = len(e.inst.effects)
		e.inst.mu.Unlock()
		if n == 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("effect slot still held after abort: %d", n)
		case <-time.After(10 * time.Millisecond):
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = e.Close(ctx)
	r121waitEnd(t, e)
	select {
	case <-e.dispatched:
	case <-time.After(10 * time.Second):
		t.Fatal("request goroutine still running after abort + close")
	}
	close(bad.release) // let the abandoned helper finish
	snap.Settled(t)
}

// Close without any abort while Error blocks: must not hang Close.
func TestR121harnessL2EngineBlockedErrorCloseDoesNotHang(t *testing.T) {
	line := `{"jsonrpc":"2.0","id":7,"method":"libfx/tool_call","params":{"name":"t","input":{},"toolCallId":"c"}}` + "\n"
	wasm := pinnedGuest(code(fdCall(t, "fd_write", 1, 1032, 1104), fdCall(t, "fd_read", 0, 1024, 1100)), lineData(line))
	bad := r121engineBlockErr{make(chan struct{}, 1), make(chan struct{})}
	e := startFake(t, wasm, Options{ExecuteTool: func(context.Context, string, json.RawMessage, string) (ToolResult, error) {
		return ToolResult{}, bad
	}})
	testwait.Recv(t, bad.entered)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	_ = e.Close(ctx)
	r121waitEnd(t, e)
	t.Logf("Close+end took %v", time.Since(start))
	select {
	case <-e.dispatched:
	case <-time.After(10 * time.Second):
		t.Fatal("request goroutine still running after Close")
	}
	close(bad.release) // let the abandoned helper finish
}
