package providerutils

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

type r118integGoexitText struct{}

func (r118integGoexitText) Error() string { runtime.Goexit(); return "" }

// Round 118 integration: the guard reports exactly one error for a panic
// value whose own Error() calls runtime.Goexit (the fault text is printed with
// cycleguard.PanicText on a helper goroutine). Before, the Goexit ended the
// deferred report and the caller's report callback never ran.
func TestR118integRunGuardedPanicValueTextGoexit(t *testing.T) {
	snap := gosnap.Take()
	got := make(chan error, 2)
	guard.Go("cb", func() { panic(r118integGoexitText{}) }, func(f *guard.Fault) { got <- f })
	select {
	case err := <-got:
		if err == nil || !strings.Contains(err.Error(), "cb panicked: ") {
			t.Fatalf("err = %v, want one 'cb panicked: ...' error", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("report never ran for a panic value whose Error() calls runtime.Goexit")
	}
	snap.Settled(t)
	select {
	case err := <-got:
		t.Fatalf("a second report: %v", err)
	default:
	}
}
