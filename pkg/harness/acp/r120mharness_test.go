package acp

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Round 120: the bridge process Wait goroutine of DoDestroy is rooted in
// guard.Go and its channel is closed by the guard's done. Every kind of Wait
// (return, panic, runtime.Goexit) releases the teardown at once (the grace is an
// hour), the process is killed and no goroutine is left.
func TestR120mharnessDestroyProcWaitEndsEveryWay(t *testing.T) {
	old := stopGrace
	stopGrace = time.Hour
	t.Cleanup(func() { stopGrace = old })
	for name, do := range map[string]func(){"return": func() {}, "panic": func() { panic("r120") }, "goexit": runtime.Goexit} {
		t.Run(name, func(t *testing.T) {
			snap := gosnap.Take()
			mb := bridgetest.NewMemBridge()
			ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
			if err := ch.Open(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			proc := r119integWaitProc{do: do, killed: make(chan struct{})}
			s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, proc: proc, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
			done := make(chan struct{})
			go func() { defer close(done); _ = s.DoDestroy(context.Background()) }()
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
