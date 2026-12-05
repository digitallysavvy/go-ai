package deepagents

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Round 120: the bridge process Wait goroutine of teardown is rooted in
// guard.Go and its channel is closed by the guard's done. Every kind of Wait
// (return, panic, runtime.Goexit) releases the teardown, the process is killed
// and no goroutine is left once the channel is closed.
func TestR120mharnessTeardownProcWaitEndsEveryWay(t *testing.T) {
	for name, do := range map[string]func(){"return": func() {}, "panic": func() { panic("r120") }, "goexit": runtime.Goexit} {
		t.Run(name, func(t *testing.T) {
			snap := gosnap.Take()
			mb := bridgetest.NewMemBridge()
			ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
			if err := ch.Open(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			proc := r119integWaitProc{do: do, killed: make(chan struct{})}
			done := make(chan struct{})
			go func() { defer close(done); teardown(ch, proc, bridge.TypeStopCommand) }()
			select {
			case <-done:
			case <-time.After(30 * time.Second): // failure net only
				t.Fatal("HANG")
			}
			select {
			case <-proc.killed:
			default:
				t.Error("the process was not killed")
			}
			ch.Close()
			snap.Settled(t)
		})
	}
}
