package acp

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// r117crExitedProc is a bridge process that has already exited.
type r117crExitedProc struct{ killed int }

func (*r117crExitedProc) PID() int          { return 0 }
func (*r117crExitedProc) Stdout() io.Reader { return strings.NewReader("") }
func (*r117crExitedProc) Stderr() io.Reader { return strings.NewReader("") }
func (*r117crExitedProc) Wait() (providerutils.SandboxProcessResult, error) {
	return providerutils.SandboxProcessResult{}, nil
}
func (*r117crExitedProc) ExitCode() (int, bool) { return 0, true }
func (p *r117crExitedProc) Kill() error         { p.killed++; return nil }

// DoDestroy of a session whose bridge process has already exited, inside the
// reconnect window of its channel, must not wait for the stop grace: the
// process handle says nobody is left to answer. The grace is raised to an hour
// so a wait cannot pass unnoticed (the test would hang to its failure net).
func TestR117crharnessDestroyOfAnExitedBridgeDoesNotWaitTheStopGrace(t *testing.T) {
	old := stopGrace
	stopGrace = time.Hour
	t.Cleanup(func() { stopGrace = old })
	for _, drop := range []bool{false, true} {
		mb := bridgetest.NewMemBridge()
		// a window that stays open for the whole test
		ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridge.ReconnectOptions{InitialDelay: time.Hour, MaxDelay: time.Hour, MaxElapsed: 2 * time.Hour}})
		if err := ch.Open(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		proc := &r117crExitedProc{}
		s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, proc: proc, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
		if drop {
			mb.RefuseConnections(errors.New("bridge gone"))
			mb.Drop(1006, "gone")
		}
		done := make(chan struct{})
		go func() { _ = s.DoDestroy(context.Background()); close(done) }()
		select {
		case <-done:
		case <-time.After(30 * time.Second): // failure net only
			t.Fatalf("drop=%v: DoDestroy waited for the stop grace although the bridge process had exited", drop)
		}
		if proc.killed == 0 {
			t.Errorf("drop=%v: the process was not killed after the grace", drop)
		}
		select {
		case <-ch.Done():
		case <-time.After(30 * time.Second): // failure net only
			t.Errorf("drop=%v: the channel is not closed after DoDestroy", drop)
		}
	}
}
