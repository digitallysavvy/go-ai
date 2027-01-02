//go:build tsportred

package replicate

import (
	"errors"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/replicate/src/replicate-provider.test.ts :: createReplicate > rejects an empty baseURL during provider creation
func TestTSPortCodexTailReplicateExplicitEmptyBaseURL(t *testing.T) {
	var calls int
	p := New(Config{BaseURL: "", APIKey: codexTailReplicateFixture("test-", "token"), HTTPClient: &http.Client{Transport: roundTripFn(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected request")
	})}})
	// New cannot return an error, so check the first public use of the
	// resulting model. An invalid base URL must never reach the transport.
	m, err := p.ImageModel("black-forest-labs/flux-schnell")
	if err == nil {
		_, err = m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{Prompt: "a cat", N: new(1)})
	}
	var invalid *providererrors.InvalidArgumentError
	if calls != 0 || !errors.As(err, &invalid) || invalid.Field != "baseURL" || invalid.Message != "baseURL must be a non-empty string." {
		t.Fatalf("requests=%d, error=%v, want baseURL argument error before fetch", calls, err)
	}
}

func codexTailReplicateFixture(prefix, body string) string { return prefix + body }
