package fireworks

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS pollForImageUrl: a non-2xx poll response is an APICallError
// (createStatusCodeErrorResponseHandler) with status, headers and body; the
// Ready-without-sample and Error / Failed statuses are plain Errors.
func TestR102errPollHTTPFailureIsProviderError(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/workflows/"+modelID {
			_, _ = w.Write([]byte(`{"request_id":"r1"}`))
			return
		}
		w.Header().Set("Retry-After", "9")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"slow"}`))
	}))
	defer srv.Close()

	model := NewImageModel(providerForAsyncServer(srv.URL), modelID)
	_, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("want *ProviderError, got %T: %v", err, err)
	}
	if pe.StatusCode != 429 || pe.ResponseHeader("retry-after") != "9" || pe.ResponseBody != `{"error":"slow"}` || !pe.IsRetryable() {
		t.Fatalf("status=%d retry-after=%q body=%q retryable=%v", pe.StatusCode, pe.ResponseHeader("retry-after"), pe.ResponseBody, pe.IsRetryable())
	}
	if !providererrors.IsRateLimitError(err) {
		t.Fatal("429 poll failure must be a rate limit error")
	}
}

func TestR102errPollFailedStatusIsPlainError(t *testing.T) {
	const modelID = "accounts/fireworks/models/flux-kontext-pro"
	ts := newAsyncTestServer(t, modelID, "r2", []string{`{"id":"r2","status":"Failed","result":null}`})
	defer ts.server.Close()
	_, err := NewImageModel(providerForAsyncServer(ts.server.URL), modelID).DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
	var pe *providererrors.ProviderError
	if err == nil || errors.As(err, &pe) {
		t.Fatalf("TS throws a plain Error for status Failed; got %T: %v", err, err)
	}
}
