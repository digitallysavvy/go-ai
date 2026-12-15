package claudecode

import (
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// PortcarryharChannelKeepAlive is the heartbeat interval of a session's
// bridge channel.
func PortcarryharChannelKeepAlive(s harness.Session) time.Duration {
	return s.(*session).opts.channel.KeepAlive()
}

// TSPortChannelReconnect is the reconnect policy of a session's bridge channel.
func TSPortChannelReconnect(s harness.Session) bridge.ReconnectOptions {
	return s.(*session).opts.channel.ReconnectOptions()
}
