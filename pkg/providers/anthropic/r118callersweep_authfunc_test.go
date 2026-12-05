package anthropic

import (
	"context"
	"testing"
)

// The AuthTokenFunc godoc says an empty result is an error: pin the behaviour.
func TestR118callersweepAuthTokenFuncEmptyIsAnError(t *testing.T) {
	for _, tok := range []string{"", "   "} {
		cfg := Config{AuthTokenFunc: func(context.Context) (string, error) { return tok, nil }}
		if _, err := requestAuthHeaders(context.Background(), cfg); err == nil {
			t.Errorf("token %q: no error", tok)
		}
	}
}
