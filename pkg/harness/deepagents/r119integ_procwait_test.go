package deepagents

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r119integWaitProc struct {
	providerutils.SandboxProcess
	do     func()
	killed chan struct{}
}

func (p r119integWaitProc) Wait() (providerutils.SandboxProcessResult, error) {
	p.do()
	return providerutils.SandboxProcessResult{}, nil
}
func (p r119integWaitProc) Kill() error { close(p.killed); return nil }

// Round 119 (harness T2, the deepagents copy): the bridge process is the
// caller's; a Wait that panics or ends its goroutine during teardown must not
// end the process or hang the teardown, and the process is still killed.
// Note: teardown's wait is bounded by a 5 s literal, so the Goexit cell can
// only show "returns and kills"; the panic cell is the one an unguarded Wait
// fails (the test process dies).
func TestR119harnessProcWaitFaultsDeepagents(t *testing.T) {
	for name, do := range map[string]func(){"panic": func() { panic("r119") }, "goexit": runtime.Goexit} {
		for _, op := range []string{bridge.TypeStopCommand, bridge.TypeDestroyCommand} {
			t.Run(name+"/"+op, func(t *testing.T) {
				mb := bridgetest.NewMemBridge()
				ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
				if err := ch.Open(context.Background(), false); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(ch.Close)
				proc := r119integWaitProc{do: do, killed: make(chan struct{})}
				done := make(chan struct{})
				go func() { defer close(done); teardown(ch, proc, op) }()
				select {
				case <-done:
				case <-time.After(30 * time.Second): // failure net only
					t.Fatal("HANG: teardown did not return after the process Wait faulted")
				}
				select {
				case <-proc.killed:
				default:
					t.Error("the process was not killed after its Wait faulted")
				}
				select {
				case <-ch.Done():
				case <-time.After(30 * time.Second): // failure net only
					t.Error("the channel was not closed by teardown")
				}
			})
		}
	}
}
