package codex

import (
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// Port2toolsChannelKeepAlive is the heartbeat interval of a session's bridge
// channel.
func Port2toolsChannelKeepAlive(s harness.Session) time.Duration {
	return s.(*session).opts.channel.KeepAlive()
}

// TSCXChannelReconnect is the reconnect tuning of a session's bridge channel.
func TSCXChannelReconnect(s harness.Session) bridge.ReconnectOptions {
	return s.(*session).opts.channel.ReconnectOptions()
}
