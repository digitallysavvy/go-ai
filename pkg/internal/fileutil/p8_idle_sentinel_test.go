package fileutil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// BodyIdleTimeoutError is recognised through the exported sentinel, directly
// and wrapped; it is still a net.Error timeout and never the caller's cancel
// or deadline; another timeout does not match the sentinel.
func TestP8BodyIdleTimeoutErrorMatchesExportedSentinel(t *testing.T) {
	idle := &BodyIdleTimeoutError{Idle: time.Second}
	wrapped := &providererrors.ProviderError{Message: providererrors.FailedToProcessSuccessfulResponseMessage, StatusCode: 200, Cause: fmt.Errorf("read: %w", idle)}
	for name, err := range map[string]error{"direct": idle, "wrapped": wrapped} {
		if !errors.Is(err, providererrors.ErrBodyIdleTimeout) {
			t.Errorf("%s: errors.Is(ErrBodyIdleTimeout) = false", name)
		}
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Errorf("%s: not a net.Error timeout", name)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: matches the caller's cancel or deadline", name)
		}
	}
	if errors.Is(context.DeadlineExceeded, providererrors.ErrBodyIdleTimeout) {
		t.Error("a deadline matches the idle sentinel")
	}
}
