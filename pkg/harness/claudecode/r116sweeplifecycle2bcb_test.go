package claudecode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

// Settings.OnDebug is passed straight to bridge.ChannelOptions.OnDebug: a
// panic in it is recovered and routed by Channel.safe (bridge
// TestR116Sweep2bChannelPanicRouting, OnDebug rows).
func TestR116Sweep2bClaudecodeCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", cbcell.Table{}, map[string]string{
		"Settings": "OnDebug goes to bridge.ChannelOptions.OnDebug (Channel.safe; TestR116Sweep2bChannelCallbackPanic and ...PanicRouting)",
	})
}
