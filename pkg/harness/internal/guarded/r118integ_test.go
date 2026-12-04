package guarded

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// r118integGoexitText is a panic value whose text method ends the goroutine
// that prints it.
type r118integGoexitText struct{}

func (r118integGoexitText) Error() string { runtime.Goexit(); return "" }

// Round 118 integration: a panic value whose own Error() calls runtime.Goexit
// still gives exactly one error (cycleguard.PanicText prints it on a helper
// goroutine); before, the deferred recover ended before its send and RunCaller
// waited for ever.
func TestR118integRunCallerPanicValueTextGoexit(t *testing.T) {
	for _, name := range []string{"RunCaller", "Run"} {
		name := name
		t.Run(name, func(t *testing.T) {
			snap := gosnap.Take()
			got := make(chan error, 1)
			go func() {
				if name == "Run" {
					got <- Run("cb", func() { panic(r118integGoexitText{}) })
					return
				}
				_, err := RunCaller("cb", func() (int, error) { panic(r118integGoexitText{}) })
				got <- err
			}()
			select {
			case err := <-got:
				if err == nil || !strings.HasPrefix(err.Error(), "cb panicked: ") {
					t.Fatalf("err = %v, want one 'cb panicked: ...' error", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("RunCaller never returned for a panic value whose Error() calls runtime.Goexit")
			}
			snap.Settled(t)
		})
	}
}
