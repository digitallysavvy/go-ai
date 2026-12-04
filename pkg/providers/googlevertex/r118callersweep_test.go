package googlevertex

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// Round 118 caller sweep: the goroutines of the WebSocket streams start through
// Session.Go, so a panic or runtime.Goexit of the caller's audio or text source
// fails the stream (cells: wslifecycle peer/source-goexits, source-panics,
// source-cancel-* in this package's lifecycle test).
func TestR118callersweepNoBareGoroutines(t *testing.T) {
	faultcell.NoBareGo(t, ".", 0)
}
