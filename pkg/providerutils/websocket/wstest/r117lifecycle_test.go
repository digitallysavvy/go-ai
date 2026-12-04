package wstest

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// SettledSince is the identity check: a goroutine the test started and that has
// ended leaves nothing behind.
func TestR117SettledSinceAfterAGoroutineEnded(t *testing.T) {
	snap := gosnap.Take()
	done := make(chan struct{})
	go func() { close(done) }()
	<-done
	SettledSince(t, snap)
}
