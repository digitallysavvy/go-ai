package errors

import (
	stderrors "errors"
	"fmt"
	"testing"
)

// ErrBodyIdleTimeout is a sentinel: it matches itself through a wrap chain
// and no other error.
func TestP8ErrBodyIdleTimeoutSentinel(t *testing.T) {
	wrapped := &ProviderError{Message: FailedToProcessSuccessfulResponseMessage, StatusCode: 200, Cause: fmt.Errorf("read: %w", ErrBodyIdleTimeout)}
	if !stderrors.Is(wrapped, ErrBodyIdleTimeout) {
		t.Fatal("errors.Is does not reach ErrBodyIdleTimeout through a ProviderError")
	}
	if stderrors.Is(stderrors.New("response body idle timeout"), ErrBodyIdleTimeout) {
		t.Fatal("an error with the same text matches the sentinel")
	}
}
