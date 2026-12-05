package googlevertex

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// Round 120: the run goroutine of a WebSocket stream does not close the parts
// channel in a defer of its own: Session.Go's guard does, after a fault of the
// run is recorded.
func TestR120mprovRunDoesNotDeferCloseParts(t *testing.T) {
	faultcell.NoTerminalDefer(t, ".")
}
