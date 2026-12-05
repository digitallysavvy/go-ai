package errors

import (
	"errors"
	"fmt"
	"testing"
)

type r102integClassified bool

func (e r102integClassified) Error() string     { return "classified" }
func (e r102integClassified) IsRetryable() bool { return bool(e) }

// TestR102integStatusZeroFollowsAPICallErrorDefault pins the TS APICallError
// default for an error without a status code: not retryable unless the
// Retryable override is set or the cause classifies itself.
func TestR102integStatusZeroFollowsAPICallErrorDefault(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		name string
		err  *ProviderError
		want bool
	}{
		{"no status, no cause", &ProviderError{Provider: "p"}, false},
		{"no status, plain cause", &ProviderError{Provider: "p", Cause: errors.New("dial")}, false},
		{"no status, retryable cause", &ProviderError{Provider: "p", Cause: r102integClassified(true)}, true},
		{"no status, wrapped retryable cause", &ProviderError{Provider: "p", Cause: fmt.Errorf("w: %w", r102integClassified(true))}, true},
		{"no status, non-retryable cause", &ProviderError{Provider: "p", Cause: r102integClassified(false)}, false},
		{"no status, override true", &ProviderError{Provider: "p", Retryable: &yes}, true},
		{"no status, override false beats retryable cause", &ProviderError{Provider: "p", Retryable: &no, Cause: r102integClassified(true)}, false},
		{"no status, nested status-0 provider error", &ProviderError{Provider: "p", Cause: &ProviderError{Provider: "q"}}, false},
		{"503 with non-retryable cause stays retryable", &ProviderError{Provider: "p", StatusCode: 503, Cause: r102integClassified(false)}, true},
		{"400 with retryable cause stays non-retryable", &ProviderError{Provider: "p", StatusCode: 400, Cause: r102integClassified(true)}, false},
	}
	for _, tt := range tests {
		if got := tt.err.IsRetryable(); got != tt.want {
			t.Errorf("%s: IsRetryable() = %v, want %v", tt.name, got, tt.want)
		}
	}
}
