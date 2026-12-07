package providerutils

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// Round 119: the credential function's panic text is built without trusting
// the value (a Goexit in its Error method must not end the goroutine that
// delivers the result).
func TestR119providersCredentialPanicText(t *testing.T) {
	for _, pv := range panicvals.All() {
		pv := pv
		t.Run(pv.Name, func(t *testing.T) {
			_, err := callCredentialFunc(context.Background(), "test", func(context.Context) (string, error) { panic(pv.V) })
			if err == nil || !strings.Contains(err.Error(), "panicked") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
