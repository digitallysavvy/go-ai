package claudecode

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// A DoStop that fails (the bridge never answers `stop`) has already marked the
// session stopped, so DoDestroy does nothing afterwards: DoStop itself must
// release the bridge process and the channel.
func TestR116SweepLifecycleFailedStopReleasesBridge(t *testing.T) {
	old := stopReplyTimeout
	stopReplyTimeout = 50 * time.Millisecond
	defer func() { stopReplyTimeout = old }()

	mb := bridgetest.NewMemBridge()
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	proc := bridgetest.NewProcess()
	s := newSession(sessionOptions{sessionID: "s1", channel: ch, proc: proc, sandboxHomeDir: "/home/user", sandbox: bridgetest.NewSandbox()})
	if _, err := s.DoStop(context.Background()); err == nil {
		t.Fatal("DoStop without a bridge reply returned no error")
	}
	if !proc.Killed() {
		t.Fatal("bridge process still running after the failed stop")
	}
	select {
	case <-ch.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("channel still open after the failed stop")
	}
	if err := s.DoDestroy(context.Background()); err != nil {
		t.Fatal(err)
	}
}
