package providerutils

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

type r118integGoexitText struct{}

func (r118integGoexitText) Error() string { runtime.Goexit(); return "" }

// Round 118 integration: RunGuarded reports exactly one error for a panic
// value whose own Error() calls runtime.Goexit (FaultError prints it with
// cycleguard.PanicText on a helper goroutine). Before, the Goexit ended the
// deferred report and the caller's report callback never ran.
func TestR118integRunGuardedPanicValueTextGoexit(t *testing.T) {
	snap := gosnap.Take()
	got := make(chan error, 2)
	go RunGuarded("cb", func() { panic(r118integGoexitText{}) }, func(err error) { got <- err })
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
