package wslifecycle

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

func TestR117SettledUsesIdentity(t *testing.T) {
	snap := gosnap.Take()
	done := make(chan struct{})
	go func() { close(done) }()
	<-done
	settled(t, snap)
}
