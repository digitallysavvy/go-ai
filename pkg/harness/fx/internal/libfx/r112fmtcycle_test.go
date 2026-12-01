package libfx

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/fmtcheck"
)

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

var (
	r112fmtcycleOnce sync.Once
	r112fmtcycleMod  api.Module
)

// r112fmtcycleHostTool calls fx_host_tool_call with an executor that panics
// with v. The text of the failure is dropped (the core only sees -1), so the
// only observable is that the call returns -1 and the process survives.
func r112fmtcycleHostTool(v any) string {
	r112fmtcycleOnce.Do(func() {
		ctx := context.Background()
		rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter())
		mod, err := rt.InstantiateWithConfig(ctx, guestSpec{noStart: true}.encode(), wazero.NewModuleConfig().WithStartFunctions())
		if err != nil {
			panic(err)
		}
		r112fmtcycleMod = mod
	})
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inst := &instance{
		args: []string{"fx", "acp"}, stdin: newByteQueue(), runCtx: runCtx,
		effects: map[int]context.CancelFunc{}, streams: map[int32]*stream{},
		inbound: map[uint32][]byte{}, outbound: map[int32][]byte{}, nextOutbound: 1,
	}
	inst.out = &coreOutput{handle: func([]byte, int) error { return nil }}
	inst.executeTool = func(context.Context, string, json.RawMessage, string) (ToolResult, error) {
		panic(v)
	}
	ctx := context.WithValue(runCtx, instanceKey{}, inst)
	mem := r112fmtcycleMod.Memory()
	mem.Write(4096, []byte("bash"))
	mem.Write(8192, []byte("{}"))
	mem.Write(12288, []byte("c1"))
	stack := []uint64{4096, 4, 8192, 2, 100, 64, 50, 12288, 2}
	hostToolCall(ctx, r112fmtcycleMod, stack)
	return fmt.Sprint(api.DecodeI32(stack[0]))
}

func init() {
	fmtcheck.Child(fmtcheck.SilentEntry("harness/fx/internal/libfx.r112fmtcycleHostTool", r112fmtcycleHostTool))
	fmtcheck.Child(fmtcheck.SilentChainEntry("harness/fx/internal/libfx.r112fmtcycleHostToolChain", r112fmtcycleHostTool))
}

// A host tool that panics with a self-referential value used to be formatted
// with %v: a fatal stack overflow that kills the process (round 112, fmt
// class).
func TestR112fmtcycleHostToolPanicValue(t *testing.T) {
	fmtcheck.Run(t, fmtcheck.SilentEntry("harness/fx/internal/libfx.r112fmtcycleHostTool", r112fmtcycleHostTool))
	fmtcheck.Run(t, fmtcheck.SilentChainEntry("harness/fx/internal/libfx.r112fmtcycleHostToolChain", r112fmtcycleHostTool))
}

func TestR112fmtcycleHostToolPanicIsMinusOne(t *testing.T) {
	for _, v := range []any{"boom", fmt.Errorf("bad"), 3} {
		if got := r112fmtcycleHostTool(v); got != "-1" {
			t.Errorf("panic(%v): status %s, want -1", v, got)
		}
	}
}
