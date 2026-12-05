package acp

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

// Round 119 (harness T2, the acp copy): the bridge process is the caller's; a
// Wait that panics or ends its goroutine during DoDestroy must not end the
// process or hang the teardown. The stop grace is raised to an hour, so a
// Wait goroutine that never reports "exited" hangs to the failure net instead
// of passing after the grace.
func TestR119harnessProcWaitFaultsACP(t *testing.T) {
	old := stopGrace
	stopGrace = time.Hour
	t.Cleanup(func() { stopGrace = old })
	for name, do := range map[string]func(){"panic": func() { panic("r119") }, "goexit": runtime.Goexit} {
		t.Run(name, func(t *testing.T) {
			mb := bridgetest.NewMemBridge()
			ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
			if err := ch.Open(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(ch.Close)
			proc := r119integWaitProc{do: do, killed: make(chan struct{})}
			s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, proc: proc, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
			done := make(chan struct{})
			go func() { defer close(done); _ = s.DoDestroy(context.Background()) }()
			select {
			case <-done:
			case <-time.After(30 * time.Second): // failure net only
				t.Fatal("HANG: DoDestroy did not return after the process Wait faulted")
			}
			select {
			case <-proc.killed:
			default:
				t.Error("the process was not killed after its Wait faulted")
			}
		})
	}
}
