package libfx

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tetratelabs/wazero/api"
)

// Round 120: the host tool goroutine of fx_host_tool_call is rooted in the
// guard. A tool that ends the goroutine (runtime.Goexit) used to send nothing: the
// call then waited for the effect context for good. It is -1 now, like a panic.
func TestR120mharnessHostToolGoexitIsMinusOne(t *testing.T) {
	r112fmtcycleHostTool("warm up the shared guest module")
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inst := &instance{
		args: []string{"fx", "acp"}, stdin: newByteQueue(), runCtx: runCtx,
		effects: map[int]context.CancelFunc{}, streams: map[int32]*stream{},
		inbound: map[uint32][]byte{}, outbound: map[int32][]byte{}, nextOutbound: 1,
	}
	inst.out = &coreOutput{handle: func([]byte, int) error { return nil }}
	inst.executeTool = func(context.Context, string, json.RawMessage, string) (ToolResult, error) {
		runtime.Goexit()
		return ToolResult{}, nil
	}
	ctx := context.WithValue(runCtx, instanceKey{}, inst)
	mem := r112fmtcycleMod.Memory()
	mem.Write(4096, []byte("bash"))
	mem.Write(8192, []byte("{}"))
	mem.Write(12288, []byte("c1"))
	stack := []uint64{4096, 4, 8192, 2, 100, 64, 50, 12288, 2}
	got := make(chan string, 1)
	go func() {
		hostToolCall(ctx, r112fmtcycleMod, stack)
		got <- fmt.Sprint(api.DecodeI32(stack[0]))
	}()
	select {
	case s := <-got:
		if s != "-1" {
			t.Fatalf("status %s, want -1", s)
		}
	case <-time.After(30 * time.Second): // failure net only
		inst.abortHostEffects()
		t.Fatal("the host tool call waited for a tool that ended its goroutine")
	}
}

// A runtime.Goexit of the notification handler ends the dispatcher loop: the
// guard's done stops the core as for a panic and starts the loop again, so the
// engine still ends and Close / Done are never left waiting.
func TestR120mharnessNotificationHandlerGoexit(t *testing.T) {
	line := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","n":1}}` + "\n"
	wasm := pinnedGuest(code(
		fdCall(t, "fd_write", 1, 1032, 1104),
		fdCall(t, "fd_read", 0, 1024, 1100),
	), lineData(line))
	e := startFake(t, wasm, Options{OnNotification: func(string, json.RawMessage) { runtime.Goexit() }})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = e.Close(ctx)
	waitDone(t, e)
	testwait.Recv(t, e.dispatched)
	if e.Err() == nil || !strings.Contains(e.Err().Error(), "OnNotification ended its goroutine") {
		t.Fatalf("engine error = %v, want the handler Goexit", e.Err())
	}
}

// r120closePanicBody blocks in Read until its Close, which panics (a caller's
// response body whose Close is faulty).
type r120closePanicBody struct {
	once    sync.Once
	unblock chan struct{}
}

func (b *r120closePanicBody) Read([]byte) (int, error) { <-b.unblock; return 0, io.EOF }
func (b *r120closePanicBody) Close() error {
	b.once.Do(func() { close(b.unblock) })
	panic("r120 body close boom")
}

// Round 120: aborting a stream closes the caller's response body from a
// context.AfterFunc goroutine, and the pump's own end closes it again. A Close
// that panics must end neither the process nor the pump: pumped still closes.
func TestR120mharnessAbortClosesAFaultyBodyWithoutEndingTheProcess(t *testing.T) {
	mod := memoryGuest(t)
	inst, ctx := testInstance(t)
	inst.fetch = func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: &r120closePanicBody{unblock: make(chan struct{})}, Header: http.Header{}}, nil
	}
	h := callHost(ctx, mod, streamOpen, putRequestArgs(t, mod, "GET", "https://ai-gateway.vercel.sh/x", "", "")...)
	stop := make(chan struct{})
	status := pollUntil(func() int32 { return callHost(ctx, mod, streamStatus, uint64(h), 0) }, 0, stop)
	expectRelease(t, "stream status", status, stop, 1)
	st := inst.stream(h)
	inst.abortHostEffects()
	select {
	case <-st.pumped:
	case <-time.After(30 * time.Second): // failure net only
		t.Fatal("HANG: the pump never ended after the abort")
	}
	callHost(ctx, mod, streamClose, uint64(h))
}
