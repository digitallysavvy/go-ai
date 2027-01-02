package replicate

import (
	"errors"
	"net/http"
	"testing"
	"testing/synctest"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// TS: packages/replicate/src/cancel-prediction.test.ts :: cancelReplicatePrediction > swallows errors while resolving the headers
func TestTSPortCodexTailReplicateCancelHeaderFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reads, requests int
		p := New(Config{})
		p.client = internalhttp.NewClient(internalhttp.Config{
			BaseURL:     "https://api.replicate.com/v1",
			HeadersFunc: func() (map[string]string, error) { reads++; return nil, errors.New("token unavailable") },
			HTTPClient: &http.Client{Transport: roundTripFn(func(*http.Request) (*http.Response, error) {
				requests++
				return nil, errors.New("unexpected request")
			})},
		})
		m := NewImageModel(p, "black-forest-labs/flux-schnell")
		m.cancelPrediction(t.Context(), "s7x1e3dcmhrmc0cm8rbatcneec")
		synctest.Wait()
		if reads != 1 || requests != 0 {
			t.Fatalf("header reads=%d, requests=%d; want one failed header resolution and no request", reads, requests)
		}
	})
}
