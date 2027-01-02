package replicate

import (
	"errors"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestTSPortCodexTailReplicateExplicitEmptyBaseURL(t *testing.T) {
	key := codexTailReplicateFixture("test-", "token")
	for _, tc := range []struct{ name, base string }{{"explicit_empty", ""}, {"whitespace", "  "}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			stop := errors.New("offline fixture stopped request")
			p := New(Config{BaseURL: tc.base, APIKey: key, HTTPClient: &http.Client{Transport: roundTripFn(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != "https://api.replicate.com/v1/models/black-forest-labs/flux-schnell/predictions" {
					t.Errorf("request URL=%s", req.URL)
				}
				return nil, stop
			})}})
			m, err := p.ImageModel("black-forest-labs/flux-schnell")
			if err == nil {
				_, err = m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{Prompt: "a cat", N: new(1)})
			}
			if tc.base == "" {
				if calls != 1 || !errors.Is(err, stop) {
					t.Fatalf("requests=%d, error=%v; want default endpoint request", calls, err)
				}
			} else {
				var invalid *providererrors.InvalidArgumentError
				if calls != 0 || !errors.As(err, &invalid) || invalid.Field != "baseURL" || invalid.Message != "baseURL must be a non-empty string." {
					t.Fatalf("requests=%d, error=%v; want baseURL validation before request", calls, err)
				}
			}
		})
	}
}

func codexTailReplicateFixture(prefix, body string) string { return prefix + body }
